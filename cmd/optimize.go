package cmd

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/spf13/cobra"
)

type replay struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	Before     float64 `json:"before"`
	After      float64 `json:"after"`
	Operator   string  `json:"operator"`
	Points     int     `json:"points"`
	Current    int     `json:"current_breaches"`
	Proposed   int     `json:"proposed_breaches"`
	Avoided    int     `json:"avoided_breaches"`
	Duplicates []int64 `json:"duplicates,omitempty"`
	Note       string  `json:"note,omitempty"`
	Diff       string  `json:"diff,omitempty"`
}

func crossed(op string, v, t float64) bool {
	switch op {
	case ">":
		return v > t
	case ">=":
		return v >= t
	case "<":
		return v < t
	case "<=":
		return v <= t
	}
	return false
}
func replayMonitor(m datadog.Monitor, values []float64, change float64) replay {
	out := replay{ID: m.ID, Name: m.Name}
	match := reMetricMonitor.FindStringSubmatch(m.Query)
	if match == nil || !strings.ContainsAny(match[4], "<>") {
		out.Note = "requires a supported numeric comparison"
		return out
	}
	t, err := strconv.ParseFloat(match[5], 64)
	if err != nil {
		out.Note = "invalid threshold"
		return out
	}
	out.Before = t
	out.Operator = match[4]
	shift := math.Abs(t) * change / 100
	if strings.HasPrefix(out.Operator, "<") {
		shift = -shift
	}
	out.After = t + shift
	for _, v := range values {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		out.Points++
		if crossed(out.Operator, v, t) {
			out.Current++
		}
		if crossed(out.Operator, v, out.After) {
			out.Proposed++
		}
	}
	out.Avoided = out.Current - out.Proposed
	switch {
	case out.Points == 0:
		out.Note = "no comparable historical points"
	case t == 0:
		out.Note = "zero threshold needs manual review"
	case out.Avoided > 0:
		out.Diff = fmt.Sprintf("critical %s %g → %g", out.Operator, t, out.After)
	default:
		out.Note = "no reduction in sampled breaches"
	}
	return out
}

var optimizationWindow windowFlags
var optJSON, optDiff, optDry bool
var optService, optTag string
var optShift float64
var optimizeMonitorsCmd = &cobra.Command{
	Use: "optimize [monitor-id...]", Short: "Replay proposed thresholds against historical metric windows, read-only",
	Long: `Simulate a percentage adjustment to critical thresholds. Each hit represents one evaluated series bucket. Breaches are not notifications. Check historical incidents before accepting any change. Never updates monitors.

Output:
  TSV or JSON. --diff shows changes and duplicate queries. Unsupported monitors are labeled.

Examples:
  datadog monitors optimize --since 30d --service checkout --diff --dry-run
  datadog monitors optimize 123 --adjust-pct 5 --json`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if optShift <= 0 || optShift > 100 || math.IsNaN(optShift) {
			return fmt.Errorf("--adjust-pct must be in (0,100]")
		}
		from, to, err := optimizationWindow.resolve()
		if err != nil {
			return err
		}
		ids := map[int64]bool{}
		for _, s := range args {
			n, e := strconv.ParseInt(s, 10, 64)
			if e != nil || n <= 0 {
				return fmt.Errorf("invalid monitor id %q", s)
			}
			ids[n] = true
		}
		ms, err := client.ListMonitors("", 0)
		if err != nil {
			return err
		}
		duplicates := map[string][]int64{}
		var scope []datadog.Monitor
		for _, m := range ms {
			if len(ids) > 0 && !ids[m.ID] || optService != "" && !monitorServices(m)[optService] || optTag != "" && !hasTag(m.Tags, optTag) {
				continue
			}
			key := normalizeQuery(m.Query)
			if key != "" {
				duplicates[key] = append(duplicates[key], m.ID)
			}
			scope = append(scope, m)
		}
		if len(scope) == 0 {
			return fmt.Errorf("no monitors matched the selected scope")
		}
		type job struct {
			index int
			query string
		}
		rows := make([]replay, len(scope))
		var jobs []job
		for i, m := range scope {
			rows[i] = replayMonitor(m, nil, optShift)
			p := reMetricMonitor.FindStringSubmatch(m.Query)
			if p == nil || m.Type != "metric alert" && m.Type != "query alert" {
				rows[i].Note = "unsupported monitor type or expression"
				continue
			}
			q, ok := monitorWindowQuery(p[1], p[2], strings.TrimSpace(p[3]))
			if !ok {
				rows[i].Note = "cannot reproduce evaluation window"
				continue
			}
			jobs = append(jobs, job{i, q})
		}
		for start := 0; start < len(jobs); start += 10 {
			batch := jobs[start:min(start+10, len(jobs))]
			var queries []string
			for _, j := range batch {
				queries = append(queries, j.query)
			}
			result, e := client.QueryMetrics(strings.Join(queries, ","), from.Unix(), to.Unix())
			if e != nil {
				return fmt.Errorf("threshold simulation: %w", e)
			}
			vals := make([][]float64, len(batch))
			for _, sr := range result.Series {
				k := sr.QueryIndex
				if k < 0 || k >= len(batch) {
					continue
				}
				for _, p := range sr.Pointlist {
					if len(p) > 1 {
						vals[k] = append(vals[k], p[1])
					}
				}
			}
			for i, j := range batch {
				rows[j.index] = replayMonitor(scope[j.index], vals[i], optShift)
			}
		}
		var out []replay
		var ts [][]string
		for i, r := range rows {
			for _, id := range duplicates[normalizeQuery(scope[i].Query)] {
				if id != r.ID {
					r.Duplicates = append(r.Duplicates, id)
				}
			}
			if optDiff && r.Diff == "" && len(r.Duplicates) == 0 {
				continue
			}
			out = append(out, r)
			ts = append(ts, []string{fmt.Sprint(r.ID), r.Name, fmt.Sprint(r.Points), fmt.Sprint(r.Current), fmt.Sprint(r.Proposed), fmt.Sprint(r.Avoided), fmt.Sprint(r.Duplicates), r.Diff + r.Note})
		}
		if optJSON {
			return printJSON(map[string]any{"read_only": true, "window": finOpsWindow{rfc(from), rfc(to)}, "adjust_pct": optShift, "examined": len(scope), "monitors": out, "unit": "sampled threshold breaches, not notifications"})
		}
		printTSV([]string{"ID", "NAME", "POINTS", "BEFORE", "AFTER", "AVOIDED", "DUPLICATES", "DIFF / NOTES"}, ts)
		return nil
	},
}

type logScenario struct {
	Name     string   `json:"name"`
	Team     string   `json:"team,omitempty"`
	Logs     int      `json:"logs"`
	Prior    *int     `json:"previous,omitempty"`
	Eligible int      `json:"low_severity_logs"`
	Removed  int      `json:"estimated_reduction"`
	Cost     *float64 `json:"modeled_usd,omitempty"`
	Saving   *float64 `json:"modeled_savings_usd,omitempty"`
}
type costPlan struct {
	Window      finOpsWindow       `json:"window"`
	Cost        *finOpsCostSummary `json:"cost,omitempty"`
	Services    []logScenario      `json:"services"`
	Teams       []logScenario      `json:"teams"`
	Metrics     []finOpsMetric     `json:"cardinality,omitempty"`
	Gaps        []finOpsSkip       `json:"could_not_check,omitempty"`
	Findings    []finOpsFinding    `json:"findings,omitempty"`
	Assumptions []string           `json:"assumptions"`
}

func modelLogs(service, team string, n, eligible int, price, pct float64) logScenario {
	r := logScenario{Name: service, Team: team, Logs: n, Eligible: eligible, Removed: int(math.Floor(float64(eligible) * pct / 100))}
	if price > 0 {
		cost, savings := round2(float64(n)*price/1e6), round2(float64(r.Removed)*price/1e6)
		r.Cost = &cost
		r.Saving = &savings
	}
	return r
}

var costWindow windowFlags
var costJSON, costMD bool
var costRate, cutPct float64
var optimizeCostCmd = &cobra.Command{
	Use: "optimize", Short: "Model indexed-log cost by service/team, changes and potential volume reductions",
	Long: `Compare the selected window with the preceding equal-length window. An optional user-supplied USD rate models variable indexed-log costs only. Service and team allocations are estimates, not attributed invoices. No changes are made.

Output:
  TSV, --md or --json with assumptions and missing sources.

Examples:
  datadog finops optimize --since 30d --json
  datadog finops optimize --since 7d --reduce-pct 10 --usd-per-million 0.8 --md`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if cutPct < 0 || cutPct > 100 || costRate < 0 || math.IsNaN(cutPct) || math.IsNaN(costRate) || math.IsInf(costRate, 0) {
			return fmt.Errorf("rate must be non-negative and reduction must be 0..100")
		}
		from, to, err := costWindow.resolve()
		if err != nil {
			return err
		}
		var facts finOpsFacts
		var catalog []datadog.ServiceCatalogEntry
		var previous *datadog.LogsAggregateResponse
		var ce, pe error
		var wg sync.WaitGroup
		wg.Go(func() { facts = gatherFinOps(to, from, 2, 100) })
		wg.Go(func() { catalog, ce = client.ListServices() })
		wg.Go(func() {
			previous, pe = client.AggregateLogs("*", rfc(from.Add(-to.Sub(from))), rfc(from), []string{"service"}, 100)
		})
		wg.Wait()
		rep := analyzeFinOps(facts, 100)
		out := costPlan{Window: rep.Window, Cost: rep.Cost, Metrics: rep.TopCustomMetrics, Gaps: rep.CouldNotCheck, Findings: rep.Findings, Assumptions: []string{
			"Observed service buckets only. The previous window has the same duration. Unmatched services stay unassigned.",
			fmt.Sprintf("Scenario: remove %.1f%% of debug, info, notice and OK logs after review. No alerts or errors included.", cutPct),
			"Modeled USD excludes commitments, ingestion, retention tiers and fixed fees. Forecast is organization-wide.",
		}}
		if price := costRate; price > 0 {
			out.Assumptions = append(out.Assumptions, fmt.Sprintf("User rate: %.4f USD per million indexed logs.", price))
		} else {
			out.Assumptions = append(out.Assumptions, "No per-million rate supplied. USD allocation and savings omitted.")
		}
		if ce != nil {
			out.Gaps = append(out.Gaps, finOpsSkip{"catalog", ce.Error()})
		}
		if pe != nil {
			out.Gaps = append(out.Gaps, finOpsSkip{"prior_logs", pe.Error()})
		}
		owners, prior, low := map[string]string{}, map[string]int{}, map[string]int{}
		for _, e := range catalog {
			s := e.Attributes.Schema
			owners[s.DDService] = s.Team
		}
		if previous != nil {
			for _, b := range previous.Data.Buckets {
				prior[b.By["service"]] += bucketCount(b)
			}
		}
		for _, b := range facts.LogBuckets {
			switch strings.ToLower(b.By["status"]) {
			case "info", "debug", "notice", "ok":
				low[b.By["service"]] += bucketCount(b)
			}
		}
		teams := map[string]*logScenario{}
		for _, v := range rep.TopLogServices {
			team := owners[v.Service]
			if team == "" {
				team = "unassigned"
			}
			r := modelLogs(v.Service, team, v.Total, low[v.Service], costRate, cutPct)
			if n, ok := prior[v.Service]; ok {
				r.Prior = &n
			}
			out.Services = append(out.Services, r)
			a := teams[team]
			if a == nil {
				a = &logScenario{}
				teams[team] = a
			}
			a.Logs += r.Logs
			a.Eligible += r.Eligible
		}
		for team, r := range teams {
			out.Teams = append(out.Teams, modelLogs(team, "", r.Logs, r.Eligible, costRate, cutPct))
		}
		sort.Slice(out.Teams, func(i, j int) bool { return out.Teams[i].Name < out.Teams[j].Name })
		if len(out.Services) == 0 && out.Cost == nil && len(out.Metrics) == 0 && len(out.Gaps) > 0 {
			return fmt.Errorf("no usable cost, log or metric data: %s", out.Gaps[0].Reason)
		}
		if costJSON {
			return printJSON(out)
		}
		if costMD {
			fmt.Println("# Indexed log optimization")
			fmt.Println()
		}
		for _, s := range out.Assumptions {
			fmt.Println(s)
		}
		if out.Cost != nil {
			fmt.Printf("Organization · %s · $%.2f to date · $%.2f projected\n", out.Cost.CurrentMonth, out.Cost.CurrentCostUSD, out.Cost.ProjectedMonthUSD)
		}
		for _, part := range []struct {
			name string
			rows []logScenario
		}{{"SERVICE", out.Services}, {"TEAM", out.Teams}} {
			if costMD {
				fmt.Printf("\n## %s\n\n", part.name)
				fmt.Println("~~~tsv")
			}
			var rows [][]string
			for _, v := range part.rows {
				prev, cost, savings := "n/a", "n/a", "n/a"
				if v.Prior != nil {
					prev = fmt.Sprint(*v.Prior)
				}
				if v.Cost != nil {
					cost = fmt.Sprintf("%.2f", *v.Cost)
					savings = fmt.Sprintf("%.2f", *v.Saving)
				}
				rows = append(rows, []string{v.Name, v.Team, fmt.Sprint(v.Logs), prev, fmt.Sprint(v.Removed), cost, savings})
			}
			printTSV([]string{part.name, "OWNER", "LOGS", "PREVIOUS", "REMOVABLE", "EST_USD", "SAVINGS_USD"}, rows)
			if costMD {
				fmt.Println("~~~")
			}
		}
		for _, m := range out.Metrics[:min(len(out.Metrics), 5)] {
			fmt.Printf("- %s · %d average active series/hour\n", m.Name, m.AvgPerHour)
		}
		for _, g := range out.Gaps {
			fmt.Printf("Unavailable · %s · %s\n", g.Section, g.Reason)
		}
		return nil
	},
}

func init() {
	optimizationWindow.register(optimizeMonitorsCmd, 30*24*time.Hour)
	f := optimizeMonitorsCmd.Flags()
	f.BoolVar(&optJSON, "json", false, "Structured simulation")
	f.BoolVar(&optDry, "dry-run", false, "Preview only (always read-only)")
	f.BoolVar(&optDiff, "diff", false, "Show only differences and duplicates")
	f.Float64Var(&optShift, "adjust-pct", 10, "Critical threshold adjustment in percent")
	f.StringVar(&optService, "service", "", "Filter by service")
	f.StringVar(&optTag, "tag", "", "Filter by tag")
	monitorsCmd.AddCommand(optimizeMonitorsCmd)
	costWindow.register(optimizeCostCmd, 30*24*time.Hour)
	f = optimizeCostCmd.Flags()
	f.BoolVar(&costJSON, "json", false, "Machine-readable cost model")
	f.BoolVar(&costMD, "md", false, "Markdown cost model")
	f.Float64Var(&costRate, "usd-per-million", 0, "Contract rate per million indexed logs for estimates")
	f.Float64Var(&cutPct, "reduce-pct", 10, "Share of low severity logs to model removing")
	finopsCmd.AddCommand(optimizeCostCmd)
}
