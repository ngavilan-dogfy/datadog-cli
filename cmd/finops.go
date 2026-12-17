package cmd

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/ngavilan-dogfy/datadog-cli/ui"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/lipgloss/table"
	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/cobra"
)

var (
	finopsSince  string
	finopsMonths int
	finopsTop    int
	finopsJSON   bool
	finopsMD     bool
	finopsPlain  bool
)

var finopsCmd = &cobra.Command{
	Use:     "finops",
	Aliases: []string{"costs", "cost"},
	Short:   "FinOps audit: estimated costs, log/span volume, custom metric cardinality and cost-alert gaps",
	Long: `Audit where your Datadog spend and volume go, and get concrete commands to
cut noise and alert on bill spikes before the invoice arrives.

Correlates in parallel (gracefully skipping any section your key lacks scope for):
  • Estimated monthly USD cost by product + projected end-of-month run-rate
  • Monthly usage summary (hosts, containers, custom metrics, logs, APM, synthetics)
  • Top custom metrics by active time series (flags cardinality explosions)
  • Top services by indexed log volume & non-error noise ratio (info/debug/ok)
  • Top services by indexed APM span volume
  • Missing FinOps guardrail monitors (datadog.estimated_usage.*), with ready-to-run
    'datadog monitors create --dry-run' commands

Output:
  • TTY    → visual report with proportion bars, findings and suggested monitors
  • --md   → markdown report ready for Slack, Jira or AI agents
  • --json → full structured JSON report
  • --plain / piped → TSV summary

Examples:
  datadog finops                            # 24h logs/spans + 2-month cost/usage trend
  datadog finops --since 7d --months 3      # 7-day volume breakdown + 3-month spend
  datadog finops --md                       # markdown report
  datadog finops --json                     # structured JSON for scripts/agents
  datadog costs --top 15                    # alias + top 15 services/metrics`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		now := time.Now()
		from, _, err := (windowFlags{since: finopsSince}).resolveAt(now)
		if err != nil {
			return fmt.Errorf("invalid --since %q: %w", finopsSince, err)
		}
		if finopsMonths < 1 {
			finopsMonths = 1
		}
		if finopsTop < 1 {
			finopsTop = 10
		}

		facts := gatherFinOps(now, from, finopsMonths, finopsTop)
		report := analyzeFinOps(facts, finopsTop)

		switch {
		case finopsJSON:
			return printJSON(report)
		case finopsMD:
			fmt.Print(renderFinOpsMarkdown(report))
			return nil
		case !isTTY() || finopsPlain:
			return printFinOpsTSV(report)
		default:
			renderFinOpsTTY(report)
			return nil
		}
	},
}

// --- Gathering (I/O, concurrent, tolerant of missing scopes) ---

type finOpsFacts struct {
	Now           time.Time
	WindowFrom    time.Time
	WindowTo      time.Time
	Costs         []datadog.EstimatedCostMonth
	Usage         []datadog.UsageSummary
	TopMetrics    []datadog.TopAvgMetric
	LogBuckets    []datadog.LogsAggregateBucket
	SpanCounts    []datadog.SpanCount
	Monitors      []datadog.Monitor
	CouldNotCheck []finOpsSkip
}

type finOpsSkip struct {
	Section string `json:"section"`
	Reason  string `json:"reason"`
}

func gatherFinOps(now, from time.Time, months, top int) finOpsFacts {
	facts := finOpsFacts{
		Now:        now,
		WindowFrom: from,
		WindowTo:   now,
	}

	startMonth := now.AddDate(0, -(months - 1), 0).Format("2006-01")
	endMonth := now.Format("2006-01")
	fromStr := from.UTC().Format(time.RFC3339)
	toStr := now.UTC().Format(time.RFC3339)

	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	recordSkip := func(section string, err error) {
		mu.Lock()
		facts.CouldNotCheck = append(facts.CouldNotCheck, finOpsSkip{Section: section, Reason: err.Error()})
		mu.Unlock()
	}

	metricLimit := top
	if metricLimit < 25 {
		metricLimit = 25
	}

	wg.Add(6)
	go func() {
		defer wg.Done()
		costs, err := client.GetEstimatedCost(startMonth, endMonth)
		if err != nil {
			recordSkip("estimated_cost", err)
			return
		}
		mu.Lock()
		facts.Costs = costs
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		res, err := client.GetUsageSummary(startMonth, endMonth)
		if err != nil {
			recordSkip("usage_summary", err)
			return
		}
		mu.Lock()
		facts.Usage = res.Usage
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		ms, err := client.GetTopAvgMetrics(endMonth, metricLimit)
		if err != nil {
			recordSkip("top_custom_metrics", err)
			return
		}
		mu.Lock()
		facts.TopMetrics = ms
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		res, err := client.AggregateLogs("*", fromStr, toStr, []string{"service", "status"}, 100)
		if err != nil {
			recordSkip("logs_volume", err)
			return
		}
		mu.Lock()
		facts.LogBuckets = res.Data.Buckets
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		spans, err := client.AggregateSpans("*", fromStr, toStr, []string{"service"}, 50)
		if err != nil {
			recordSkip("apm_spans", err)
			return
		}
		mu.Lock()
		facts.SpanCounts = spans
		mu.Unlock()
	}()
	go func() {
		defer wg.Done()
		ms, err := client.ListMonitors("", 0)
		if err != nil {
			recordSkip("monitors", err)
			return
		}
		mu.Lock()
		facts.Monitors = ms
		mu.Unlock()
	}()
	wg.Wait()

	sort.Slice(facts.CouldNotCheck, func(i, j int) bool {
		return facts.CouldNotCheck[i].Section < facts.CouldNotCheck[j].Section
	})
	return facts
}

// --- Pure analysis ---

type finOpsReport struct {
	Window            finOpsWindow       `json:"window"`
	Cost              *finOpsCostSummary `json:"cost,omitempty"`
	Usage             []finOpsUsageRow   `json:"usage,omitempty"`
	TopLogServices    []finOpsLogService `json:"top_log_services,omitempty"`
	TotalLogs         int                `json:"total_logs,omitempty"`
	TopCustomMetrics  []finOpsMetric     `json:"top_custom_metrics,omitempty"`
	TopSpanServices   []finOpsSpanSvc    `json:"top_span_services,omitempty"`
	TotalSpans        int                `json:"total_spans,omitempty"`
	Findings          []finOpsFinding    `json:"findings,omitempty"`
	SuggestedMonitors []finOpsMonitor    `json:"suggested_monitors,omitempty"`
	CouldNotCheck     []finOpsSkip       `json:"could_not_check,omitempty"`
}

type finOpsWindow struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type finOpsProductCost struct {
	Product string  `json:"product"`
	CostUSD float64 `json:"cost_usd"`
	Share   float64 `json:"share_pct"`
}

type finOpsCostSummary struct {
	CurrentMonth      string              `json:"current_month"`
	CurrentCostUSD    float64             `json:"current_cost_usd"`
	ProjectedMonthUSD float64             `json:"projected_month_usd,omitempty"`
	PreviousMonth     string              `json:"previous_month,omitempty"`
	PreviousCostUSD   float64             `json:"previous_cost_usd,omitempty"`
	ProjectedDeltaPct *float64            `json:"projected_delta_pct,omitempty"`
	Products          []finOpsProductCost `json:"products,omitempty"`
}

type finOpsUsageRow struct {
	Date         string `json:"date"`
	Hosts        *int64 `json:"hosts,omitempty"`
	Containers   *int64 `json:"containers,omitempty"`
	CustomTS     *int64 `json:"custom_ts,omitempty"`
	IndexedLogs  *int64 `json:"indexed_logs,omitempty"`
	IngestedByte *int64 `json:"ingested_bytes,omitempty"`
	APMHosts     *int64 `json:"apm_hosts,omitempty"`
}

type finOpsLogService struct {
	Service  string  `json:"service"`
	Total    int     `json:"total"`
	SharePct float64 `json:"share_pct"`
	Errors   int     `json:"errors"`
	Warns    int     `json:"warns"`
	Noise    int     `json:"noise"` // info + debug + ok + notice
	NoisePct float64 `json:"noise_pct"`
}

type finOpsMetric struct {
	Name       string  `json:"name"`
	Category   string  `json:"category,omitempty"`
	AvgPerHour int64   `json:"avg_per_hour"`
	MaxPerHour int64   `json:"max_per_hour"`
	SpikeRatio float64 `json:"spike_ratio,omitempty"`
}

type finOpsSpanSvc struct {
	Service  string  `json:"service"`
	Count    int     `json:"count"`
	SharePct float64 `json:"share_pct"`
}

type finOpsFinding struct {
	Severity string `json:"severity"` // high, medium, info
	Area     string `json:"area"`     // cost, logs, metrics, spans
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Command  string `json:"command,omitempty"`
}

type finOpsMonitor struct {
	Area    string `json:"area"`
	Name    string `json:"name"`
	Query   string `json:"query"`
	Reason  string `json:"reason"`
	Command string `json:"command"`
}

func analyzeFinOps(f finOpsFacts, top int) finOpsReport {
	if top <= 0 {
		top = 10
	}
	rep := finOpsReport{
		Window: finOpsWindow{
			From: f.WindowFrom.UTC().Format(time.RFC3339),
			To:   f.WindowTo.UTC().Format(time.RFC3339),
		},
		CouldNotCheck: f.CouldNotCheck,
	}

	// 1. Estimated cost summary & projected run-rate.
	if len(f.Costs) > 0 {
		costs := append([]datadog.EstimatedCostMonth(nil), f.Costs...)
		sort.Slice(costs, func(i, j int) bool { return costs[i].Date < costs[j].Date })
		cur := costs[len(costs)-1]
		cs := &finOpsCostSummary{
			CurrentMonth:   cur.Date,
			CurrentCostUSD: round2(cur.TotalCost),
		}

		// Project current month to end-of-month if cur.Date matches now's YYYY-MM.
		nowYM := f.Now.Format("2006-01")
		if strings.HasPrefix(cur.Date, nowYM) && cur.TotalCost > 0 {
			daysInMonth := daysIn(f.Now.Year(), f.Now.Month())
			elapsedDays := float64(f.Now.Day()-1) + float64(f.Now.Hour())/24.0
			if elapsedDays >= 1.0 {
				cs.ProjectedMonthUSD = round2(cur.TotalCost * float64(daysInMonth) / elapsedDays)
			}
		}

		if len(costs) >= 2 {
			prev := costs[len(costs)-2]
			cs.PreviousMonth = prev.Date
			cs.PreviousCostUSD = round2(prev.TotalCost)
			if prev.TotalCost > 0 && cs.ProjectedMonthUSD > 0 {
				delta := round1((cs.ProjectedMonthUSD - prev.TotalCost) / prev.TotalCost * 100)
				cs.ProjectedDeltaPct = &delta
				if delta >= 20 {
					rep.Findings = append(rep.Findings, finOpsFinding{
						Severity: "high",
						Area:     "cost",
						Title:    fmt.Sprintf("Projected spend is +%.1f%% vs %s", delta, prev.Date),
						Detail:   fmt.Sprintf("Month-to-date $%.2f projects to $%.2f (previous month: $%.2f).", cs.CurrentCostUSD, cs.ProjectedMonthUSD, prev.TotalCost),
					})
				}
			}
		}

		// Aggregate product charges (prefer charge_type=="total" when present).
		byProd := map[string]float64{}
		hasTotalType := false
		for _, ch := range cur.Charges {
			if ch.ChargeType == "total" {
				hasTotalType = true
				break
			}
		}
		for _, ch := range cur.Charges {
			if ch.Cost <= 0 {
				continue
			}
			if hasTotalType && ch.ChargeType != "total" {
				continue
			}
			byProd[ch.ProductName] += ch.Cost
		}
		var prods []finOpsProductCost
		for p, c := range byProd {
			share := 0.0
			if cur.TotalCost > 0 {
				share = round1(c / cur.TotalCost * 100)
			}
			prods = append(prods, finOpsProductCost{Product: p, CostUSD: round2(c), Share: share})
		}
		sort.Slice(prods, func(i, j int) bool { return prods[i].CostUSD > prods[j].CostUSD })
		if len(prods) > top {
			prods = prods[:top]
		}
		cs.Products = prods
		rep.Cost = cs
	}

	// 2. Usage summary rows.
	for _, u := range f.Usage {
		d := u.Date
		if len(d) > 10 {
			d = d[:10]
		}
		rep.Usage = append(rep.Usage, finOpsUsageRow{
			Date:         d,
			Hosts:        u.AgentHostCount,
			Containers:   u.ContainerCount,
			CustomTS:     u.CustomTSCount,
			IndexedLogs:  u.IndexedEventsCount,
			IngestedByte: u.IngestedEventsBytes,
			APMHosts:     u.APMHostCount,
		})
	}

	// 3. Log volume & noise ratio per service.
	bySvc := map[string]*finOpsLogService{}
	totalLogs := 0
	for _, b := range f.LogBuckets {
		cnt := bucketCount(b)
		if cnt <= 0 {
			continue
		}
		svc := b.By["service"]
		if svc == "" {
			svc = "(untagged)"
		}
		st := strings.ToLower(b.By["status"])
		row, ok := bySvc[svc]
		if !ok {
			row = &finOpsLogService{Service: svc}
			bySvc[svc] = row
		}
		row.Total += cnt
		totalLogs += cnt
		switch st {
		case "error", "err", "critical", "crit", "alert", "emerg", "emergency", "fatal":
			row.Errors += cnt
		case "warn", "warning":
			row.Warns += cnt
		default:
			row.Noise += cnt
		}
	}
	rep.TotalLogs = totalLogs
	var logSvcs []finOpsLogService
	for _, row := range bySvc {
		if totalLogs > 0 {
			row.SharePct = round1(float64(row.Total) / float64(totalLogs) * 100)
		}
		if row.Total > 0 {
			row.NoisePct = round1(float64(row.Noise) / float64(row.Total) * 100)
		}
		logSvcs = append(logSvcs, *row)
	}
	sort.Slice(logSvcs, func(i, j int) bool {
		if logSvcs[i].Total != logSvcs[j].Total {
			return logSvcs[i].Total > logSvcs[j].Total
		}
		return logSvcs[i].Service < logSvcs[j].Service
	})
	if len(logSvcs) > top {
		logSvcs = logSvcs[:top]
	}
	rep.TopLogServices = logSvcs

	for _, s := range logSvcs {
		if s.NoisePct >= 85 && (s.SharePct >= 20 || s.Total >= 50000) {
			sev := "medium"
			if s.SharePct >= 35 || s.Total >= 250000 {
				sev = "high"
			}
			cmd := fmt.Sprintf("datadog logs patterns \"service:%s status:info\" --since 1h --md", s.Service)
			if s.Service == "(untagged)" {
				cmd = "datadog logs patterns \"-service:*\" --since 1h --md"
			}
			rep.Findings = append(rep.Findings, finOpsFinding{
				Severity: sev,
				Area:     "logs",
				Title:    fmt.Sprintf("%s produces %.1f%% of logs (%.0f%% info/debug noise)", s.Service, s.SharePct, s.NoisePct),
				Detail:   fmt.Sprintf("%s logs in window (%s non-error). Strong candidate for exclusion filter or sampling.", humanCount(s.Total), humanCount(s.Noise)),
				Command:  cmd,
			})
		}
	}

	// 4. Top custom metrics & cardinality explosions.
	var metrics []finOpsMetric
	for _, m := range f.TopMetrics {
		ratio := 0.0
		if m.AvgMetricHour > 0 {
			ratio = round1(float64(m.MaxMetricHour) / float64(m.AvgMetricHour))
		}
		metrics = append(metrics, finOpsMetric{
			Name:       m.MetricName,
			Category:   m.MetricCategory,
			AvgPerHour: m.AvgMetricHour,
			MaxPerHour: m.MaxMetricHour,
			SpikeRatio: ratio,
		})
	}
	sort.Slice(metrics, func(i, j int) bool {
		if metrics[i].AvgPerHour != metrics[j].AvgPerHour {
			return metrics[i].AvgPerHour > metrics[j].AvgPerHour
		}
		return metrics[i].Name < metrics[j].Name
	})
	if len(metrics) > top {
		metrics = metrics[:top]
	}
	rep.TopCustomMetrics = metrics

	for _, m := range metrics {
		if m.MaxPerHour >= 500 || (m.AvgPerHour >= 50 && m.SpikeRatio >= 3.0) {
			sev := "medium"
			if m.MaxPerHour >= 2000 || m.AvgPerHour >= 500 {
				sev = "high"
			}
			rep.Findings = append(rep.Findings, finOpsFinding{
				Severity: sev,
				Area:     "metrics",
				Title:    fmt.Sprintf("High-cardinality custom metric: %s (%d avg / %d max series/hr)", m.Name, m.AvgPerHour, m.MaxPerHour),
				Detail:   "Check which high-cardinality tag (user_id, request_id, pod…) is multiplying active series.",
				Command:  fmt.Sprintf("datadog metrics tags %s", m.Name),
			})
		}
	}

	// 5. APM span volume per service.
	totalSpans := 0
	for _, sc := range f.SpanCounts {
		totalSpans += sc.Count
	}
	rep.TotalSpans = totalSpans
	var spanSvcs []finOpsSpanSvc
	for _, sc := range f.SpanCounts {
		svc := sc.By["service"]
		if svc == "" {
			svc = "(untagged)"
		}
		share := 0.0
		if totalSpans > 0 {
			share = round1(float64(sc.Count) / float64(totalSpans) * 100)
		}
		spanSvcs = append(spanSvcs, finOpsSpanSvc{Service: svc, Count: sc.Count, SharePct: share})
	}
	sort.Slice(spanSvcs, func(i, j int) bool {
		if spanSvcs[i].Count != spanSvcs[j].Count {
			return spanSvcs[i].Count > spanSvcs[j].Count
		}
		return spanSvcs[i].Service < spanSvcs[j].Service
	})
	if len(spanSvcs) > top {
		spanSvcs = spanSvcs[:top]
	}
	rep.TopSpanServices = spanSvcs

	// 6. Check for missing FinOps guardrail monitors on free datadog.estimated_usage.* metrics.
	hasMonitorMatching := func(substr string) bool {
		for _, m := range f.Monitors {
			if strings.Contains(strings.ToLower(m.Query), substr) {
				return true
			}
		}
		return false
	}

	guardrails := []struct {
		substr string
		area   string
		name   string
		query  string
		reason string
	}{
		{
			substr: "datadog.estimated_usage.logs",
			area:   "logs",
			name:   "[FinOps] Daily log ingestion anomaly",
			query:  "avg(last_4h):anomalies(sum:datadog.estimated_usage.logs.ingested_bytes{*}.as_count(), 'agile', 3, direction='above') >= 0.8",
			reason: "No monitor watches datadog.estimated_usage.logs.* — a noisy deploy can 10x your log bill overnight.",
		},
		{
			substr: "datadog.estimated_usage.metrics.custom",
			area:   "metrics",
			name:   "[FinOps] Custom metrics cardinality spike",
			query:  "avg(last_4h):anomalies(max:datadog.estimated_usage.metrics.custom{*}, 'agile', 3, direction='above') >= 0.8",
			reason: "No monitor watches datadog.estimated_usage.metrics.custom — catches unbounded tags (user_id, path) early.",
		},
		{
			substr: "datadog.estimated_usage.apm",
			area:   "apm",
			name:   "[FinOps] APM ingested spans anomaly",
			query:  "avg(last_4h):anomalies(sum:datadog.estimated_usage.apm.ingested_bytes{*}.as_count(), 'agile', 3, direction='above') >= 0.8",
			reason: "No monitor watches datadog.estimated_usage.apm.* — alerts when trace ingestion spikes unexpectedly.",
		},
	}

	for _, g := range guardrails {
		if !hasMonitorMatching(g.substr) {
			rep.SuggestedMonitors = append(rep.SuggestedMonitors, finOpsMonitor{
				Area:    g.area,
				Name:    g.name,
				Query:   g.query,
				Reason:  g.reason,
				Command: fmt.Sprintf("datadog monitors create --name %q --type 'query alert' --query %q --dry-run", g.name, g.query),
			})
		}
	}

	return rep
}

// --- Rendering ---

func renderFinOpsTTY(rep finOpsReport) {
	fmt.Println(ui.Title.Render(" Datadog FinOps Audit"))
	fmt.Println(ui.Dimmed.Render(fmt.Sprintf("  Window: %s → %s", rep.Window.From, rep.Window.To)))
	fmt.Println()

	if rep.Cost != nil {
		c := rep.Cost
		line := fmt.Sprintf("  %s  $%.2f", lipgloss.NewStyle().Bold(true).Render(c.CurrentMonth), c.CurrentCostUSD)
		if c.ProjectedMonthUSD > 0 {
			line += fmt.Sprintf("  ·  projected: %s", lipgloss.NewStyle().Bold(true).Foreground(ui.Secondary).Render(fmt.Sprintf("$%.2f", c.ProjectedMonthUSD)))
		}
		if c.PreviousCostUSD > 0 && c.ProjectedDeltaPct != nil {
			deltaStr := fmt.Sprintf("%+.1f%% vs %s ($%.2f)", *c.ProjectedDeltaPct, c.PreviousMonth, c.PreviousCostUSD)
			style := ui.SuccessStyle
			if *c.ProjectedDeltaPct >= 15 {
				style = ui.ErrorStyle
			} else if *c.ProjectedDeltaPct >= 5 {
				style = lipgloss.NewStyle().Foreground(ui.Warning).Bold(true)
			}
			line += "  ·  " + style.Render(deltaStr)
		}
		fmt.Println(line)
		fmt.Println()

		if len(c.Products) > 0 {
			var rows [][]string
			for _, p := range c.Products {
				rows = append(rows, []string{
					ansi.Truncate(p.Product, 30, "…"),
					fmt.Sprintf("$%.2f", p.CostUSD),
					fmt.Sprintf("%5.1f%%  %s", p.Share, proportionBar(p.Share, 14)),
				})
			}
			printFinOpsTable("Estimated Cost by Product", []string{"PRODUCT", "COST (USD)", "SHARE"}, rows)
		}
	}

	if len(rep.TopLogServices) > 0 {
		var rows [][]string
		for _, s := range rep.TopLogServices {
			rows = append(rows, []string{
				ansi.Truncate(s.Service, 28, "…"),
				humanCount(s.Total),
				fmt.Sprintf("%5.1f%%  %s", s.SharePct, proportionBar(s.SharePct, 12)),
				fmt.Sprintf("%5.1f%%", s.NoisePct),
				humanCount(s.Errors),
			})
		}
		printFinOpsTable(fmt.Sprintf("Top Services by Log Volume (%s total)", humanCount(rep.TotalLogs)),
			[]string{"SERVICE", "LOGS", "SHARE", "NOISE", "ERRORS"}, rows)
	}

	if len(rep.TopCustomMetrics) > 0 {
		var rows [][]string
		for _, m := range rep.TopCustomMetrics {
			spike := "—"
			if m.SpikeRatio > 0 {
				spike = fmt.Sprintf("%.1fx", m.SpikeRatio)
			}
			rows = append(rows, []string{
				ansi.Truncate(m.Name, 40, "…"),
				fmt.Sprintf("%d", m.AvgPerHour),
				fmt.Sprintf("%d", m.MaxPerHour),
				spike,
			})
		}
		printFinOpsTable("Top Custom Metrics (active series / hour)",
			[]string{"METRIC", "AVG/HR", "MAX/HR", "SPIKE"}, rows)
	}

	if len(rep.TopSpanServices) > 0 {
		var rows [][]string
		for _, s := range rep.TopSpanServices {
			rows = append(rows, []string{
				ansi.Truncate(s.Service, 30, "…"),
				humanCount(s.Count),
				fmt.Sprintf("%5.1f%%  %s", s.SharePct, proportionBar(s.SharePct, 12)),
			})
		}
		printFinOpsTable(fmt.Sprintf("Top Services by Indexed APM Spans (%s total)", humanCount(rep.TotalSpans)),
			[]string{"SERVICE", "SPANS", "SHARE"}, rows)
	}

	if len(rep.Findings) > 0 {
		fmt.Println(ui.Title.Render(" Findings & Optimization Leads"))
		for _, f := range rep.Findings {
			badge := lipgloss.NewStyle().Foreground(ui.Warning).Bold(true).Render("MED ")
			if f.Severity == "high" {
				badge = ui.ErrorStyle.Render("HIGH")
			}
			fmt.Printf("  %s  %s\n", badge, lipgloss.NewStyle().Bold(true).Render(f.Title))
			fmt.Printf("        %s\n", ui.Dimmed.Render(f.Detail))
			if f.Command != "" {
				fmt.Printf("        %s\n", lipgloss.NewStyle().Foreground(ui.Secondary).Render("→ "+f.Command))
			}
		}
		fmt.Println()
	}

	if len(rep.SuggestedMonitors) > 0 {
		fmt.Println(ui.Title.Render(" Missing FinOps Guardrail Monitors"))
		for _, m := range rep.SuggestedMonitors {
			fmt.Printf("  • %s\n", lipgloss.NewStyle().Bold(true).Render(m.Name))
			fmt.Printf("    %s\n", ui.Dimmed.Render(m.Reason))
			fmt.Printf("    %s\n", lipgloss.NewStyle().Foreground(ui.Secondary).Render("→ "+m.Command))
		}
		fmt.Println()
	}

	if len(rep.CouldNotCheck) > 0 {
		fmt.Println(ui.Dimmed.Render("  Skipped sections (missing scope or unavailable):"))
		for _, s := range rep.CouldNotCheck {
			fmt.Println(ui.Dimmed.Render(fmt.Sprintf("    - %s: %s", s.Section, s.Reason)))
		}
		fmt.Println()
	}
}

func printFinOpsTable(title string, headers []string, rows [][]string) {
	fmt.Println(lipgloss.NewStyle().Bold(true).Foreground(ui.Secondary).Render("  " + title))
	t := table.New().
		Headers(headers...).
		Rows(rows...).
		Border(lipgloss.RoundedBorder()).
		BorderStyle(lipgloss.NewStyle().Foreground(ui.Subtle)).
		StyleFunc(func(row, col int) lipgloss.Style {
			if row == table.HeaderRow {
				return lipgloss.NewStyle().Bold(true).Foreground(ui.Secondary).Padding(0, 1)
			}
			s := lipgloss.NewStyle().Padding(0, 1)
			if col == 0 {
				return s.Foreground(ui.Text)
			}
			return s.Foreground(ui.Muted)
		})
	fmt.Println(t)
	fmt.Println()
}

func renderFinOpsMarkdown(rep finOpsReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Datadog FinOps Audit\n\n")
	fmt.Fprintf(&b, "- **Window:** %s → %s\n", rep.Window.From, rep.Window.To)
	if rep.Cost != nil {
		c := rep.Cost
		fmt.Fprintf(&b, "- **Month-to-date (%s):** $%.2f\n", c.CurrentMonth, c.CurrentCostUSD)
		if c.ProjectedMonthUSD > 0 {
			fmt.Fprintf(&b, "- **Projected month-end:** $%.2f", c.ProjectedMonthUSD)
			if c.ProjectedDeltaPct != nil {
				fmt.Fprintf(&b, " (%+.1f%% vs %s $%.2f)", *c.ProjectedDeltaPct, c.PreviousMonth, c.PreviousCostUSD)
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("\n")

	if rep.Cost != nil && len(rep.Cost.Products) > 0 {
		b.WriteString("## Estimated Cost by Product\n\n| Product | Cost (USD) | Share |\n|---|---:|---:|\n")
		for _, p := range rep.Cost.Products {
			fmt.Fprintf(&b, "| %s | $%.2f | %.1f%% |\n", p.Product, p.CostUSD, p.Share)
		}
		b.WriteString("\n")
	}

	if len(rep.TopLogServices) > 0 {
		fmt.Fprintf(&b, "## Top Log Volume Services (%s total)\n\n| Service | Logs | Share | Non-error noise | Errors |\n|---|---:|---:|---:|---:|\n", humanCount(rep.TotalLogs))
		for _, s := range rep.TopLogServices {
			fmt.Fprintf(&b, "| %s | %s | %.1f%% | %.1f%% | %s |\n", s.Service, humanCount(s.Total), s.SharePct, s.NoisePct, humanCount(s.Errors))
		}
		b.WriteString("\n")
	}

	if len(rep.TopCustomMetrics) > 0 {
		b.WriteString("## Top Custom Metrics\n\n| Metric | Avg/hr | Max/hr | Spike |\n|---|---:|---:|---:|\n")
		for _, m := range rep.TopCustomMetrics {
			fmt.Fprintf(&b, "| `%s` | %d | %d | %.1fx |\n", m.Name, m.AvgPerHour, m.MaxPerHour, m.SpikeRatio)
		}
		b.WriteString("\n")
	}

	if len(rep.TopSpanServices) > 0 {
		fmt.Fprintf(&b, "## Top Indexed APM Span Services (%s total)\n\n| Service | Spans | Share |\n|---|---:|---:|\n", humanCount(rep.TotalSpans))
		for _, s := range rep.TopSpanServices {
			fmt.Fprintf(&b, "| %s | %s | %.1f%% |\n", s.Service, humanCount(s.Count), s.SharePct)
		}
		b.WriteString("\n")
	}

	if len(rep.Findings) > 0 {
		b.WriteString("## Findings\n\n")
		for _, f := range rep.Findings {
			fmt.Fprintf(&b, "- **[%s · %s] %s** — %s", strings.ToUpper(f.Severity), f.Area, f.Title, f.Detail)
			if f.Command != "" {
				fmt.Fprintf(&b, " (`%s`)", f.Command)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
	}

	if len(rep.SuggestedMonitors) > 0 {
		b.WriteString("## Missing FinOps Guardrail Monitors\n\n")
		for _, m := range rep.SuggestedMonitors {
			fmt.Fprintf(&b, "- **%s**: %s\n  ```bash\n  %s\n  ```\n", m.Name, m.Reason, m.Command)
		}
		b.WriteString("\n")
	}

	if len(rep.CouldNotCheck) > 0 {
		b.WriteString("## Could not check\n\n")
		for _, s := range rep.CouldNotCheck {
			fmt.Fprintf(&b, "- **%s**: %s\n", s.Section, s.Reason)
		}
	}
	return b.String()
}

func printFinOpsTSV(rep finOpsReport) error {
	headers := []string{"AREA", "NAME", "VALUE", "SHARE_PCT", "DETAIL"}
	var rows [][]string
	if rep.Cost != nil {
		for _, p := range rep.Cost.Products {
			rows = append(rows, []string{"cost", p.Product, fmt.Sprintf("%.2f", p.CostUSD), fmt.Sprintf("%.1f", p.Share), "USD"})
		}
	}
	for _, s := range rep.TopLogServices {
		rows = append(rows, []string{"logs", s.Service, fmt.Sprintf("%d", s.Total), fmt.Sprintf("%.1f", s.SharePct), fmt.Sprintf("noise=%.1f%%", s.NoisePct)})
	}
	for _, m := range rep.TopCustomMetrics {
		rows = append(rows, []string{"metric", m.Name, fmt.Sprintf("%d", m.AvgPerHour), "", fmt.Sprintf("max=%d", m.MaxPerHour)})
	}
	for _, s := range rep.TopSpanServices {
		rows = append(rows, []string{"spans", s.Service, fmt.Sprintf("%d", s.Count), fmt.Sprintf("%.1f", s.SharePct), ""})
	}
	printTSV(headers, rows)
	return nil
}

// --- pure helpers ---

func proportionBar(pct float64, width int) string {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	filled := int(math.Round(pct / 100.0 * float64(width)))
	if filled > width {
		filled = width
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func humanCount(n int) string {
	f := float64(n)
	switch {
	case f >= 1e9:
		return fmt.Sprintf("%.1fB", f/1e9)
	case f >= 1e6:
		return fmt.Sprintf("%.1fM", f/1e6)
	case f >= 1e3:
		return fmt.Sprintf("%.1fK", f/1e3)
	default:
		return fmt.Sprintf("%d", n)
	}
}

func daysIn(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }

func init() {
	finopsCmd.Flags().StringVar(&finopsSince, "since", "24h", "Window for log/span volume breakdown (e.g. 24h, 7d, 'yesterday 00:00')")
	finopsCmd.Flags().IntVar(&finopsMonths, "months", 2, "Months of estimated cost and usage summary to compare")
	finopsCmd.Flags().IntVar(&finopsTop, "top", 10, "Max services/metrics/products per section")
	finopsCmd.Flags().BoolVar(&finopsJSON, "json", false, "Output structured JSON")
	finopsCmd.Flags().BoolVar(&finopsMD, "md", false, "Output markdown report")
	finopsCmd.Flags().BoolVar(&finopsPlain, "plain", false, "Force TSV output")
	rootCmd.AddCommand(finopsCmd)
}
