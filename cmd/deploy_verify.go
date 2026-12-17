package cmd

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/ngavilan-dogfy/datadog-cli/ui"

	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
)

var (
	verifyEnv     string
	verifySince   string
	verifyCompare string
	verifyJSON    bool
	verifyMD      bool
)

var deployVerifyCmd = &cobra.Command{
	Use:   "verify <service>",
	Short: "Post-deploy health gate: compare errors, latency and alerts vs baseline",
	Long: `Check whether a service looks healthy after a deploy by comparing the
recent window (default 15m) against a baseline (default 24h earlier):
  • Alerting monitors mentioning the service
  • Error log volume vs baseline
  • APM error rate and p95 latency vs baseline (when trace metrics exist)

Exit codes:
  0  healthy
  1  incomplete evidence, API/auth/argument error
  2  degraded (at least one check failed — ideal for CI/CD gates)

Examples:
  datadog deploy verify checkout
  datadog deploy verify checkout --env prod --since 15m --compare 24h
  datadog deploy verify checkout --json`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		service := strings.TrimSpace(args[0])
		if !validScope.MatchString(service) || verifyEnv != "" && !validScope.MatchString(verifyEnv) {
			return fmt.Errorf("invalid service or environment tag")
		}
		now := time.Now()
		from, _, err := (windowFlags{since: verifySince}).resolveAt(now)
		if err != nil {
			return fmt.Errorf("invalid --since %q: %w", verifySince, err)
		}
		compDur, err := parseDuration(verifyCompare)
		if err != nil {
			return fmt.Errorf("invalid --compare %q: %w", verifyCompare, err)
		}
		if compDur <= 0 {
			return fmt.Errorf("--compare must be positive")
		}
		winDur := now.Sub(from)
		baseTo := now.Add(-compDur)
		baseFrom := baseTo.Add(-winDur)

		facts := gatherDeployVerify(service, verifyEnv, from, now, baseFrom, baseTo)
		report := evaluateDeployVerify(facts)
		if githubPR != "" {
			pr, e := readPR(cmd.Context(), githubPR)
			if e != nil {
				return e
			}
			report.PullRequest = pr
			pr.correlate(service, verifyEnv, from, now)
			report.Checks = append(report.Checks, deployCheck{Name: "github_pr", Status: "info", Detail: pr.URL + " · " + pr.State + " · " + pr.Title + " · " + pr.Evidence})
		}

		switch {
		case verifyJSON:
			if err := printJSON(report); err != nil {
				return err
			}
		case verifyMD:
			fmt.Print(renderDeployVerifyMD(report))
		default:
			renderDeployVerifyTTY(report)
		}

		if report.Verdict == "unknown" {
			return fmt.Errorf("deployment unverified: incomplete evidence")
		}
		if !report.Healthy {
			return errExitCode2
		}
		return nil
	},
}

type deployVerifyFacts struct {
	Service                        string
	Env                            string
	From, To                       time.Time
	BaseFrom, BaseTo               time.Time
	AlertingMonitors               []datadog.Monitor
	CurErrors                      int
	BaseErrors                     int
	LogsChecked                    bool
	MonitorErr, LogErr, BaseLogErr string
	BaseLogsChecked                bool
	Gathered                       bool
	CurErrRatePct                  *float64
	BaseErrRatePct                 *float64
	CurP95Ms                       *float64
	BaseP95Ms                      *float64
}

type deployCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // pass, fail, skip
	Detail string `json:"detail"`
}

type deployVerifyReport struct {
	Service     string          `json:"service"`
	Env         string          `json:"env,omitempty"`
	Healthy     bool            `json:"healthy"`
	Verdict     string          `json:"verdict"`
	PullRequest *pullRequestRef `json:"pullRequest,omitempty"`
	Window      finOpsWindow    `json:"window"`
	Checks      []deployCheck   `json:"checks"`
}

func gatherDeployVerify(service, env string, from, to, baseFrom, baseTo time.Time) deployVerifyFacts {
	f := deployVerifyFacts{Gathered: true,
		Service:  service,
		Env:      env,
		From:     from,
		To:       to,
		BaseFrom: baseFrom,
		BaseTo:   baseTo,
	}

	logQuery := fmt.Sprintf("service:%s status:error", service)
	scope := fmt.Sprintf("service:%s", service)
	if env != "" {
		logQuery += " env:" + env
		scope += ",env:" + env
	}

	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	wg.Add(5)

	// 1. Alerting monitors mentioning the service.
	go func() {
		defer wg.Done()
		ms, err := client.ListMonitors("", 0)
		if err != nil {
			f.MonitorErr = err.Error()
			return
		}
		needle := strings.ToLower(service)
		var alerting []datadog.Monitor
		for _, m := range ms {
			if m.OverallState != "Alert" {
				continue
			}
			if env != "" {
				if v := tagValue(strings.Join(m.Tags, ","), "env"); v != "" && !strings.EqualFold(v, env) {
					continue
				}
			}
			names := monitorServices(m)
			if names[service] || names[needle] || len(names) == 0 && strings.Contains(strings.ToLower(m.Name), needle) {
				alerting = append(alerting, m)
			}
		}
		mu.Lock()
		f.AlertingMonitors = alerting
		mu.Unlock()
	}()

	// 2. Current error log count.
	go func() {
		defer wg.Done()
		res, err := client.AggregateLogs(logQuery, from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339), nil, 1)
		if err != nil {
			f.LogErr = err.Error()
			return
		}
		cnt := 0
		for _, b := range res.Data.Buckets {
			cnt += bucketCount(b)
		}
		mu.Lock()
		f.CurErrors = cnt
		f.LogsChecked = true
		mu.Unlock()
	}()

	// 3. Baseline error log count.
	go func() {
		defer wg.Done()
		res, err := client.AggregateLogs(logQuery, baseFrom.UTC().Format(time.RFC3339), baseTo.UTC().Format(time.RFC3339), nil, 1)
		if err != nil {
			f.BaseLogErr = err.Error()
			return
		}
		cnt := 0
		for _, b := range res.Data.Buckets {
			cnt += bucketCount(b)
		}
		mu.Lock()
		f.BaseErrors = cnt
		f.BaseLogsChecked = true
		mu.Unlock()
	}()

	// 4. APM error rate % (current & baseline).
	go func() {
		defer wg.Done()
		q := fmt.Sprintf("sum:trace.http.request.errors{%s}.as_count() / sum:trace.http.request.hits{%s}.as_count() * 100", scope, scope)
		if cur, ok := queryMean(q, from.Unix(), to.Unix()); ok {
			mu.Lock()
			f.CurErrRatePct = &cur
			mu.Unlock()
		}
		if base, ok := queryMean(q, baseFrom.Unix(), baseTo.Unix()); ok {
			mu.Lock()
			f.BaseErrRatePct = &base
			mu.Unlock()
		}
	}()

	// 5. APM p95 latency (seconds → ms).
	go func() {
		defer wg.Done()
		q := fmt.Sprintf("p95:trace.http.request{%s}", scope)
		if cur, ok := queryMean(q, from.Unix(), to.Unix()); ok {
			ms := cur * 1000
			mu.Lock()
			f.CurP95Ms = &ms
			mu.Unlock()
		}
		if base, ok := queryMean(q, baseFrom.Unix(), baseTo.Unix()); ok {
			ms := base * 1000
			mu.Lock()
			f.BaseP95Ms = &ms
			mu.Unlock()
		}
	}()

	wg.Wait()
	return f
}

func queryMean(query string, from, to int64) (float64, bool) {
	res, err := client.QueryMetrics(query, from, to)
	if err != nil || len(res.Series) == 0 {
		return 0, false
	}
	var sum float64
	var n int
	for _, s := range res.Series {
		for _, pt := range s.Pointlist {
			if len(pt) >= 2 && !math.IsNaN(pt[1]) {
				sum += pt[1]
				n++
			}
		}
	}
	if n == 0 {
		return 0, false
	}
	return sum / float64(n), true
}

func evaluateDeployVerify(f deployVerifyFacts) deployVerifyReport {
	rep := deployVerifyReport{
		Service: f.Service,
		Env:     f.Env,
		Healthy: true,
		Window: finOpsWindow{
			From: f.From.UTC().Format(time.RFC3339),
			To:   f.To.UTC().Format(time.RFC3339),
		},
	}

	// Check 1: Alerting monitors.
	if f.MonitorErr != "" {
		rep.Checks = append(rep.Checks, deployCheck{Name: "monitors", Status: "unknown", Detail: f.MonitorErr})
	} else if len(f.AlertingMonitors) > 0 {
		names := make([]string, 0, len(f.AlertingMonitors))
		for _, m := range f.AlertingMonitors {
			names = append(names, fmt.Sprintf("#%d %s", m.ID, m.Name))
		}
		rep.Healthy = false
		rep.Checks = append(rep.Checks, deployCheck{
			Name:   "monitors",
			Status: "fail",
			Detail: fmt.Sprintf("%d alerting: %s", len(f.AlertingMonitors), strings.Join(names, ", ")),
		})
	} else {
		rep.Checks = append(rep.Checks, deployCheck{
			Name:   "monitors",
			Status: "pass",
			Detail: "0 monitors in Alert",
		})
	}

	// Check 2: Error logs vs baseline (require absolute floor >= 20 errors and >= 2x baseline).
	if f.Gathered && (!f.LogsChecked || !f.BaseLogsChecked) {
		rep.Checks = append(rep.Checks, deployCheck{Name: "error_logs", Status: "unknown", Detail: "missing current or baseline logs " + f.LogErr + " " + f.BaseLogErr})
	} else if !f.LogsChecked {
		rep.Checks = append(rep.Checks, deployCheck{Name: "error_logs", Status: "skip", Detail: "log search unavailable"})
	} else if f.CurErrors >= 20 && (f.BaseErrors == 0 || float64(f.CurErrors) >= float64(f.BaseErrors)*2.0) {
		rep.Healthy = false
		rep.Checks = append(rep.Checks, deployCheck{
			Name:   "error_logs",
			Status: "fail",
			Detail: fmt.Sprintf("%d error logs vs %d baseline", f.CurErrors, f.BaseErrors),
		})
	} else {
		rep.Checks = append(rep.Checks, deployCheck{
			Name:   "error_logs",
			Status: "pass",
			Detail: fmt.Sprintf("%d error logs (baseline %d)", f.CurErrors, f.BaseErrors),
		})
	}

	// Check 3: APM error rate (fail if >= 1% AND >= 2x baseline or +1pp).
	if f.CurErrRatePct == nil || f.BaseErrRatePct == nil {
		rep.Checks = append(rep.Checks, deployCheck{Name: "apm_error_rate", Status: "skip", Detail: "no HTTP trace metrics"})
	} else {
		cur := *f.CurErrRatePct
		base := 0.0
		if f.BaseErrRatePct != nil {
			base = *f.BaseErrRatePct
		}
		if cur >= 1.0 && cur >= base*2.0 && cur-base >= 1.0 {
			rep.Healthy = false
			rep.Checks = append(rep.Checks, deployCheck{
				Name:   "apm_error_rate",
				Status: "fail",
				Detail: fmt.Sprintf("%.2f%% error rate (baseline %.2f%%)", cur, base),
			})
		} else {
			rep.Checks = append(rep.Checks, deployCheck{
				Name:   "apm_error_rate",
				Status: "pass",
				Detail: fmt.Sprintf("%.2f%% error rate (baseline %.2f%%)", cur, base),
			})
		}
	}

	// Check 4: APM p95 latency (fail if >= 200ms AND >= 1.5x baseline).
	if f.CurP95Ms == nil {
		rep.Checks = append(rep.Checks, deployCheck{Name: "apm_p95_latency", Status: "skip", Detail: "no HTTP trace metrics"})
	} else {
		cur := *f.CurP95Ms
		if f.BaseP95Ms != nil && *f.BaseP95Ms > 0 {
			base := *f.BaseP95Ms
			if cur >= 200 && cur >= base*1.5 {
				rep.Healthy = false
				rep.Checks = append(rep.Checks, deployCheck{
					Name:   "apm_p95_latency",
					Status: "fail",
					Detail: fmt.Sprintf("p95 %.0fms vs %.0fms baseline (%.1fx)", cur, base, cur/base),
				})
			} else {
				rep.Checks = append(rep.Checks, deployCheck{
					Name:   "apm_p95_latency",
					Status: "pass",
					Detail: fmt.Sprintf("p95 %.0fms (baseline %.0fms)", cur, base),
				})
			}
		} else {
			rep.Checks = append(rep.Checks, deployCheck{
				Name:   "apm_p95_latency",
				Status: "skip", Detail: fmt.Sprintf("p95 %.0fms (no baseline)", cur),
			})
		}
	}

	rep.Verdict = "healthy"
	if !rep.Healthy {
		rep.Verdict = "degraded"
	} else {
		for _, check := range rep.Checks {
			if check.Status != "pass" {
				rep.Verdict = "unknown"
				rep.Healthy = false
				break
			}
		}
	}
	return rep
}

func renderDeployVerifyTTY(rep deployVerifyReport) {
	verdict := ui.SuccessStyle.Render("HEALTHY")
	if !rep.Healthy {
		verdict = ui.ErrorStyle.Render(strings.ToUpper(rep.Verdict))
	}
	fmt.Printf("\n  %s  %s\n", lipgloss.NewStyle().Bold(true).Render(rep.Service), verdict)
	fmt.Println(ui.Dimmed.Render(fmt.Sprintf("  Window: %s → %s", rep.Window.From, rep.Window.To)))
	fmt.Println()
	for _, c := range rep.Checks {
		var icon string
		switch c.Status {
		case "pass":
			icon = ui.SuccessStyle.Render("PASS")
		case "fail":
			icon = ui.ErrorStyle.Render("FAIL")
		default:
			icon = ui.Dimmed.Render("SKIP")
		}
		fmt.Printf("  %s  %-16s %s\n", icon, c.Name, c.Detail)
	}
	fmt.Println()
}

func renderDeployVerifyMD(rep deployVerifyReport) string {
	var b strings.Builder
	verdict := "HEALTHY"
	if !rep.Healthy {
		verdict = strings.ToUpper(rep.Verdict)
	}
	fmt.Fprintf(&b, "# Deploy verify: %s — **%s**\n\n", rep.Service, verdict)
	fmt.Fprintf(&b, "- Window: %s → %s\n\n", rep.Window.From, rep.Window.To)
	for _, c := range rep.Checks {
		fmt.Fprintf(&b, "- **[%s]** `%s`: %s\n", strings.ToUpper(c.Status), c.Name, c.Detail)
	}
	return b.String()
}

func init() {
	deployVerifyCmd.Flags().StringVar(&verifyEnv, "env", "", "Environment filter (e.g. prod)")
	deployVerifyCmd.Flags().StringVar(&verifySince, "since", "15m", "Post-deploy window to check")
	deployVerifyCmd.Flags().StringVar(&verifyCompare, "compare", "24h", "Baseline offset (e.g. 24h, 7d)")
	deployVerifyCmd.Flags().BoolVar(&verifyJSON, "json", false, "Output as JSON")
	deployVerifyCmd.Flags().BoolVar(&verifyMD, "md", false, "Output as Markdown")
	deployVerifyCmd.Flags().StringVar(&githubPR, "github-pr", "", "Read PR metadata with gh, without posting")
	deployCmd.AddCommand(deployVerifyCmd)
}
