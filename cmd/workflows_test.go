package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ngavilan-dogfy/datadog-cli/config"
	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/ngavilan-dogfy/datadog-cli/internal/testsite"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Exercise actual Cobra commands with an isolated home, fake identities,
// a local endpoint and a write counter. No user profile is loaded.
func TestCLIWorkflows(t *testing.T) {
	if rootCmd.PersistentFlags().Lookup("max-requests") == nil {
		registerRuntimeFlags()
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", home)
	t.Setenv("PATH", home)
	var writes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !datadog.ReadOnlyRequest(r.Method, r.URL.Path) {
			writes.Add(1)
		}
		testsite.Serve(w, r)
	}))
	defer srv.Close()
	prev, conf, hook, silence, usage := client, cfg, rootCmd.PersistentPreRunE, rootCmd.SilenceErrors, rootCmd.SilenceUsage
	defer func() {
		client, cfg, rootCmd.PersistentPreRunE, rootCmd.SilenceErrors, rootCmd.SilenceUsage = prev, conf, hook, silence, usage
		rootCmd.SetArgs(nil)
		rootCmd.SetIn(nil)
	}()
	rootCmd.SilenceErrors, rootCmd.SilenceUsage = true, true
	cfg = &config.Profile{Name: "local", Site: "datadoghq.eu", APIKey: "fake-api", AppKey: "fake-app", ReadOnly: true}
	rootCmd.PersistentPreRunE = func(c *cobra.Command, args []string) error {
		if err := prepareRuntime(c, args); err != nil {
			return err
		}
		client = datadog.NewClient(srv.URL, "https://demo.invalid", "fake-api", "fake-app")
		configureRuntime(c)
		return guardReadOnly(c)
	}
	for _, v := range []struct{ name, reply string }{
		{"jira", `{"key":"PROJ-7","summary":"Demo","url":"https://demo.invalid/browse/PROJ-7","status":"Done"}`},
		{"gh", `{"url":"https://github.com/example/demo/pull/42","title":"Fix","state":"MERGED","headRefOid":"aabb","mergeCommit":{"oid":"ccdd"}}`},
	} {
		if err := os.WriteFile(filepath.Join(home, v.name), []byte("#!/bin/sh\necho '"+v.reply+"'\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	run := func(t *testing.T, args string) (string, error) {
		t.Helper()
		rootCmd.SetArgs(strings.Fields(args))
		rootCmd.SetIn(strings.NewReader("7\n"))
		outputBytes = 0
		var c *cobra.Command
		out, err := auditOutput(t, func() error { var e error; c, e = rootCmd.ExecuteContextC(context.Background()); return e })
		if cmdCancel != nil {
			cmdCancel()
			cmdCancel = nil
		}
		if c != nil {
			c.Flags().VisitAll(func(f *pflag.Flag) {
				if !f.Changed {
					return
				}
				if list, ok := f.Value.(pflag.SliceValue); ok {
					_ = list.Replace(nil)
				} else {
					_ = f.Value.Set(f.DefValue)
				}
				f.Changed = false
			})
		}
		if errors.Is(err, errPlan) {
			err = nil
		}
		return out, err
	}
	cases := []string{
		"monitors -n 1", "monitors search API", "monitors show 7", "monitors explain 7", "monitors review 7", "monitors optimize --since 7d --diff", "monitors wait 7 --state Alert",
		"logs status:error --deduplicate", "logs aggregate * --groupby service", "logs patterns * --compare 1d", "status --owner me", "status --team web", "triage --since 15m", "last",
		"dashboards", "dashboards get abc-def-ghi", "dashboards read abc-def-ghi", "dashboards lint abc-def-ghi",
		"metrics search system", "metrics query avg:system.cpu.user{*}", "metrics describe avg:system.cpu.user{*} --compare 1d", "metrics meta system.cpu.user", "metrics tags system.cpu.user",
		"deploy compare api --versions v1,v2", "dependencies api --depth 3", "incident timeline --since 1d", "incident postmortem --id i7",
		"find api", "investigate api --env prod", "diagnose api --since 1h --jira PROJ-7", "trace 8202096045573558039", "traces service:api",
		"coverage", "services", "services show api", "services context api", "errors --since 4h", "containers",
		"incidents", "incidents show i7", "slos", "slos show slo1", "hosts", "events", "events search *", "audit", "security", "pipelines", "notebooks",
		"downtimes", "finops", "finops optimize --usd-per-million 2 --reduce-pct 20", "usage", "rum *", "synthetics", "synthetics show t1", "tags get one",
		"integrations gcp", "integrations gcp show gcp1", "integrations gcp host-filters get gcp1", "integrations gcp projects gcp1", "integrations gcp resource-filter get gcp1",
		"read https://app.datadoghq.eu/monitors/7", "whoami", "version", "correlate --around 1747632000",
	}
	for _, args := range cases {
		t.Run(args, func(t *testing.T) {
			out, err := run(t, args+" --json")
			if err != nil {
				t.Errorf("%s: %v", args, err)
				return
			}
			if !json.Valid([]byte(out)) {
				t.Errorf("non-JSON result %q", out[:min(120, len(out))])
			}
			if strings.HasPrefix(args, "diagnose") && !strings.Contains(out, "PROJ-7") {
				t.Error("missing Jira reference")
			}
			if strings.HasPrefix(args, "dependencies") && !strings.Contains(out, `"to": "db"`) {
				t.Error("missing dependency")
			}
			if strings.HasPrefix(args, "finops optimize") && !strings.Contains(out, `"modeled_savings_usd": 0.4`) {
				t.Error("wrong savings estimate")
			}
			plain, err := run(t, args)
			if err != nil {
				t.Errorf("plain %s: %v", args, err)
			}
			if strings.Contains(plain, "\x1b[") {
				t.Errorf("terminal escapes leaked to pipe")
			}
		})
	}
	for _, args := range []string{"deploy verify api --github-pr 42 --json", "deploy verify api --md", "deploy verify api"} {
		out, e := run(t, args)
		if !errors.Is(e, errExitCode2) || !strings.Contains(strings.ToLower(out), "degraded") {
			t.Errorf("%s verdict: %v %s", args, e, out[:min(80, len(out))])
		}
		if strings.Contains(args, "github-pr") && !strings.Contains(out, "/pull/42") {
			t.Error("missing PR")
		}
	}
	for _, args := range []string{"incident postmortem --id i7", "monitors review 7", "monitors explain 7", "logs patterns *", "finops", "finops optimize", "investigate api", "trace 8202096045573558039", "dashboards read abc-def-ghi", "coverage", "find api", "metrics describe avg:system.cpu.user{*}", "errors", "events search *"} {
		t.Run("markdown "+args, func(t *testing.T) {
			out, e := run(t, args+" --md")
			if e != nil || len(out) == 0 {
				t.Errorf("markdown: %v, %d bytes", e, len(out))
			}
		})
	}
	for _, args := range []string{"monitors mute 7", "monitors edit 7 --priority 1", "batch unmute", "deploy --service api --env prod --version v2 --repo example", "api /api/v1/events -X POST", "tags add one x", "incident create Test", "synthetics trigger t1"} {
		out, e := run(t, args+" --dry-run")
		if e != nil || out == "" {
			t.Errorf("preview %s: %v %q", args, e, out)
		}
	}
	if _, e := run(t, "monitors mute 7"); e == nil {
		t.Fatal("write allowed")
	}
	if writes.Load() != 0 {
		t.Fatalf("unexpected writes: %d", writes.Load())
	}
	for _, args := range []string{"schema --compact", "schema monitors --full", "status --explain", "logs * --jsonl --deduplicate --redact", "monitors --fields id,name --compact", "investigate api --summary-only", "triage --redact --summary-only"} {
		out, e := run(t, args)
		if e != nil || !json.Valid([]byte(out)) {
			t.Errorf("%s: %v", args, e)
		}
		if strings.Contains(args, "redact") && (strings.Contains(out, "hide-me") || strings.Contains(out, "user@example.invalid")) {
			t.Errorf("private data in %s", args)
		}
		if strings.Contains(args, "--fields") && strings.Contains(out, "creator") {
			t.Error("ignored projection")
		}
	}
	for _, args := range []string{"monitors --max-bytes 10", "deploy compare api --versions v1,v1", "status --max-requests -1", "dependencies api --depth 12", "finops optimize --reduce-pct 102", "logs * --limit 0", "monitors wait abc", "monitors optimize --adjust-pct 0"} {
		if _, e := run(t, args); e == nil {
			t.Error(fmt.Sprintf("%s should fail", args))
		}
	}
	// Check the user-facing plans, then exercise the actual write paths only
	// against our loopback test server. No tools on PATH other than the two mocks.
	dash := filepath.Join(home, "dashboard.json")
	monitor := filepath.Join(home, "monitor.json")
	note := filepath.Join(home, "note.md")
	for path, b := range map[string]string{
		dash:    `{"title":"Updated","layout_type":"ordered","widgets":[{"definition":{"type":"note","content":"Demo"}}]}`,
		monitor: `{"type":"metric alert","name":"API","query":"avg(last_5m):avg:system.cpu.user{*} > 90"}`,
		note:    "## Demo report",
	} {
		if err := os.WriteFile(path, []byte(b), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mutations := []string{
		"monitors mute 7 -d 30m", "monitors unmute 7", "monitors create Demo --type metric --query test --message Demo --priority 2 --tags env:demo",
		"monitors edit 7 --name Updated --message Demo --tags team:web --priority 2 --option renotify_interval=30 --threshold critical=95",
		"monitors import --file " + monitor, "monitors delete 7 --force",
		"batch mute --json -d 30m", "batch unmute --json", "hosts mute one -d 1h -m test", "hosts unmute one",
		"dashboards create --file " + dash + " --json", "dashboards update abc-def-ghi --file " + dash + " --json --yes", "dashboards clone abc-def-ghi --name copy --json",
		"dashboards import " + dash + " --json", "dashboards delete abc-def-ghi --force",
		"notebooks create --from-md " + note + " --name Test --json", "incident create Demo --severity SEV-2 --json", "incident update i7 --status stable --title Test --severity SEV-3",
		"events post Demo Rollout --tags service:api --alert-type info", "deploy --service api --env prod --version v2 --repo example --json", "synthetics trigger t1",
		"tags add one env:demo", "tags set one env:demo", "tags rm one", "downtimes schedule --scope service:api --duration 1h --monitor 7", "downtimes cancel d",
		"integrations gcp host-filters set gcp1 env:demo", "integrations gcp host-filters clear gcp1",
		"integrations gcp resource-filter set gcp1 cloud_run_revision env:prod", "integrations gcp resource-filter clear gcp1 cloud_run_revision",
	}
	if len(mutations) != len(mutatingCommands) {
		t.Fatal("every registered write needs a contract test")
	}
	for _, args := range mutations {
		out, e := run(t, args+" --dry-run")
		if e != nil || len(out) == 0 || writes.Load() != 0 {
			t.Errorf("preview %s: %v, output=%s", args, e, out[:min(65, len(out))])
		}
		if _, e = run(t, args); e == nil {
			t.Errorf("unguarded write %s", args)
		}
	}
	if writes.Load() != 0 {
		t.Fatal("write leaked out of read-only mode")
	}
	cfg.ReadOnly = false
	for _, args := range mutations {
		before := writes.Load()
		_, e := run(t, args)
		if e != nil || writes.Load() != before+1 {
			t.Errorf("local write %s: err=%v delta=%d", args, e, writes.Load()-before)
		}
	}
	cfg.ReadOnly = true
	for _, args := range []string{"api /api/v1/monitor/7 -X GET -q foo=one -F x.count=1 -f type=cpu --compact", "api /api/v2/logs/events/search -X POST -F filter.query=service:api -F page.limit=1 --include", "dashboards export abc-def-ghi", "monitors export 7", "dashboards lint --file " + dash + " --json", "read https://app.datadoghq.eu/apm/trace/8202096045573558039 --md", "read https://app.datadoghq.eu/dashboard/abc-def-ghi/demo --md", "read https://app.datadoghq.eu/logs?query=service%3Aapi --md", "read https://app.datadoghq.eu/apm/services/api --md", "read https://app.datadoghq.eu/monitors/7 --md"} {
		out, e := run(t, args)
		if e != nil || len(out) == 0 {
			t.Errorf("%s: %v, %d bytes", args, e, len(out))
		}
	}
}
