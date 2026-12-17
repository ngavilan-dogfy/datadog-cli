package cmd

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/spf13/cobra"
)

var validScope = regexp.MustCompile(`^[a-zA-Z0-9_./@-]+$`)
var versionWindow windowFlags
var versions, compareEnv, compareOp string
var comparisonJSON bool

type versionSignals struct {
	Version   string             `json:"version"`
	Values    map[string]float64 `json:"metrics"`
	Missing   []string           `json:"missing,omitempty"`
	Query     string             `json:"query"`
	LogQuery  string             `json:"log_query"`
	LogSample int                `json:"sampled_errors"`
	patterns  map[string]bool
}
type comparison struct {
	Service   string            `json:"service"`
	Env       string            `json:"env,omitempty"`
	From      time.Time         `json:"from"`
	To        time.Time         `json:"to"`
	Versions  [2]versionSignals `json:"versions"`
	Verdict   string            `json:"verdict"`
	Reasons   []string          `json:"reasons"`
	NewErrors []string          `json:"new_error_patterns,omitempty"`
	Gaps      []string          `json:"could_not_check,omitempty"`
}

var signalNames = []string{"requests", "errors", "p50_ms", "p95_ms", "p99_ms", "cpu_cores", "memory_bytes"}

func versionMetrics(scope, op string) string {
	var qs []string
	for _, q := range []string{"sum:trace." + op + ".hits", "sum:trace." + op + ".errors", "p50:trace." + op, "p95:trace." + op, "p99:trace." + op, "avg:container.cpu.usage", "avg:container.memory.usage"} {
		q += "{" + scope + "}"
		if len(qs) < 2 {
			q += ".as_count()"
		}
		qs = append(qs, q)
	}
	return strings.Join(qs, ",")
}
func summarizeSignals(res *datadog.MetricsQueryResponse) map[string]float64 {
	sums := make([]float64, len(signalNames))
	counts := make([]int, len(signalNames))
	if res != nil {
		for _, sr := range res.Series {
			i := sr.QueryIndex
			if i < 0 || i >= len(sums) {
				continue
			}
			for _, pt := range sr.Pointlist {
				if len(pt) > 1 && !math.IsNaN(pt[1]) && !math.IsInf(pt[1], 0) {
					sums[i] += pt[1]
					counts[i]++
				}
			}
		}
	}
	out := map[string]float64{}
	for i, k := range signalNames {
		if counts[i] == 0 {
			continue
		}
		v := sums[i]
		if i >= 2 {
			v /= float64(counts[i])
		}
		if i >= 2 && i <= 4 {
			v *= 1000
		}
		if i == 5 {
			v /= 1e9
		}
		out[k] = v
	}
	if n := out["requests"]; n > 0 {
		if e, ok := out["errors"]; ok {
			out["error_pct"] = 100 * e / n
		}
	}
	return out
}
func compareSignals(rep *comparison) {
	old, newer := rep.Versions[0], rep.Versions[1]
	rep.Verdict = "healthy"
	for _, v := range rep.Versions {
		_, hasErrors := v.Values["error_pct"]
		if v.Values["requests"] <= 0 || v.Values["p95_ms"] <= 0 || !hasErrors {
			rep.Verdict = "unknown"
			rep.Reasons = append(rep.Reasons, "insufficient trace metrics for "+v.Version)
		}
	}
	if rep.Verdict != "unknown" {
		if newer.Values["p95_ms"] >= 200 && newer.Values["p95_ms"] >= 1.5*old.Values["p95_ms"] {
			rep.Verdict = "degraded"
			rep.Reasons = append(rep.Reasons, "p95 increased at least 50% to 200ms or more")
		}
		if newer.Values["error_pct"]-old.Values["error_pct"] >= 1 {
			rep.Verdict = "degraded"
			rep.Reasons = append(rep.Reasons, "error rate increased by at least 1 percentage point")
		}
		if rep.Verdict == "healthy" {
			rep.Reasons = []string{"no p95 or error-rate regression at configured thresholds"}
		}
	}
	if old.patterns != nil && newer.patterns != nil {
		for k := range newer.patterns {
			if !old.patterns[k] {
				rep.NewErrors = append(rep.NewErrors, k)
			}
		}
		sort.Strings(rep.NewErrors)
	}
}
func readVersion(service, env, version, op string, from, to time.Time) (versionSignals, []string) {
	scope := "service:" + service + ",version:" + version
	if env != "" {
		scope += ",env:" + env
	}
	v := versionSignals{Version: version, Query: versionMetrics(scope, op), LogQuery: strings.ReplaceAll(scope, ",", " ") + " status:error"}
	var errs [2]error
	var wg sync.WaitGroup
	wg.Go(func() {
		res, e := client.QueryMetrics(v.Query, from.Unix(), to.Unix())
		errs[0] = e
		v.Values = summarizeSignals(res)
	})
	wg.Go(func() {
		logs, e := client.SearchLogs(v.LogQuery, rfc(from), rfc(to), 100)
		errs[1] = e
		if e != nil {
			return
		}
		v.patterns = map[string]bool{}
		v.LogSample = len(logs.Data)
		for _, l := range logs.Data {
			p := oneLine(scrub(l.Attributes.Message), 160)
			if p != "" {
				v.patterns[variableNumber.ReplaceAllString(p, "#")] = true
			}
		}
	})
	wg.Wait()
	for _, k := range signalNames {
		if _, ok := v.Values[k]; !ok {
			v.Missing = append(v.Missing, k)
		}
	}
	var gaps []string
	for i, e := range errs {
		if e != nil {
			gaps = append(gaps, version+" "+[]string{"metrics", "logs"}[i]+": "+e.Error())
		}
	}
	return v, gaps
}

var variableNumber = regexp.MustCompile(`\b[0-9]+\b`)
var deployCompareCmd = &cobra.Command{
	Use: "compare <service>", Short: "Compare two deployed versions in the same window",
	Long: `Compare version-tagged request totals, error rates, mean time-bucket p50/p95/p99, container CPU and memory. New error patterns are sample differences (up to 100 logs/version). An absent series stays missing.

Output:
  JSON or a metric comparison. Exit 0 healthy, 1 unknown, 2 degraded.

Examples:
  datadog deploy compare checkout --versions v1,v2 --env prod --since 2h --json`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ver := strings.Split(versions, ",")
		if len(ver) != 2 || ver[0] == ver[1] {
			return fmt.Errorf("provide two different versions with --versions old,new")
		}
		for _, v := range []string{args[0], ver[0], ver[1], compareOp} {
			if !validScope.MatchString(v) {
				return fmt.Errorf("invalid metric tag or operation %q", v)
			}
		}
		if compareEnv != "" && !validScope.MatchString(compareEnv) {
			return fmt.Errorf("invalid environment")
		}
		from, to, err := versionWindow.resolve()
		if err != nil {
			return err
		}
		rep := comparison{Service: args[0], Env: compareEnv, From: from, To: to}
		var wg sync.WaitGroup
		var gaps [2][]string
		for i := range ver {
			wg.Go(func() { rep.Versions[i], gaps[i] = readVersion(args[0], compareEnv, ver[i], compareOp, from, to) })
		}
		wg.Wait()
		rep.Gaps = append(gaps[0], gaps[1]...)
		compareSignals(&rep)
		if comparisonJSON {
			if e := printJSON(rep); e != nil {
				return e
			}
		} else {
			var rows [][]string
			for _, k := range append(append([]string{}, signalNames...), "error_pct") {
				row := []string{k}
				for _, v := range rep.Versions {
					if n, ok := v.Values[k]; ok {
						row = append(row, fmt.Sprintf("%.3g", n))
					} else {
						row = append(row, "n/a")
					}
				}
				rows = append(rows, row)
			}
			printTSV([]string{"METRIC", ver[0], ver[1]}, rows)
			fmt.Println(rep.Verdict, strings.Join(rep.Reasons, ", "))
			for _, p := range rep.NewErrors {
				fmt.Println("new in log sample", p)
			}
			for _, g := range rep.Gaps {
				fmt.Println("unavailable", g)
			}
		}
		switch rep.Verdict {
		case "unknown":
			return fmt.Errorf("comparison lacks required metrics")
		case "degraded":
			return errExitCode2
		}
		return nil
	},
}

func init() {
	versionWindow.register(deployCompareCmd, time.Hour)
	f := deployCompareCmd.Flags()
	f.StringVar(&versions, "versions", "", "Baseline and candidate tags, comma-separated")
	f.StringVar(&compareEnv, "env", "", "Filter both versions by environment")
	f.StringVar(&compareOp, "operation", "http.request", "Trace entry operation")
	f.BoolVar(&comparisonJSON, "json", false, "Structured comparison")
	deployCmd.AddCommand(deployCompareCmd)
}
