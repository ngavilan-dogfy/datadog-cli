package cmd

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/config"
	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/ngavilan-dogfy/datadog-cli/internal/testsite"
)

func TestDoctorIsolated(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TERM_PROGRAM", "")
	srv := httptest.NewServer(http.HandlerFunc(testsite.Serve))
	defer srv.Close()
	prev, oldCfg, oldPerf, probe, lookup, probeBinary := client, cfg, doctorPerf, siteProbe, lookTool, probeTool
	defer func() {
		client, cfg, doctorPerf, siteProbe, lookTool, probeTool = prev, oldCfg, oldPerf, probe, lookup, probeBinary
	}()
	siteProbe = func(string) error { return nil }
	lookTool = func(s string) (string, error) { return "/mock/" + s, nil }
	probeTool = func(time.Duration, string, ...string) (string, error) { return "1.0\nmock", nil }
	cfg = &config.Profile{Name: "env", Site: "datadoghq.eu", APIKey: "private-example-api-key", AppKey: "private-example-app-key", ReadOnly: true}
	client = datadog.NewClient(srv.URL, "https://demo.invalid", "fake", "fake")
	doctorPerf = true
	out, e := auditOutput(t, func() error { return runDoctor(cfg, true) })
	if e != nil || !json.Valid([]byte(out)) || !strings.Contains(out, "timings_ms") || strings.Contains(out, "private-example") {
		t.Fatalf("diagnostic report invalid: %v", e)
	}
	if n := client.Stats().Requests; n != 9 {
		t.Fatalf("unexpected probe count %d", n)
	}
	siteProbe = func(string) error { return errors.New("offline") }
	for _, p := range []*config.Profile{nil, {}, cfg} {
		b, err := auditOutput(t, func() error { return runDoctor(p, true) })
		if err == nil || !strings.Contains(b, `"ok": false`) {
			t.Fatal("failure did not propagate")
		}
	}
}
func TestScenarioBoundaries(t *testing.T) {
	for _, test := range []struct {
		q             string
		before, after int
	}{
		{"avg(last_5m):avg:system.cpu.user{*} > 80", 2, 1},
		{"avg(last_5m):avg:system.cpu.user{*} >= 80", 3, 1},
		{"sum(last_5m):sum:requests{*} < 80", 2, 1},
		{"sum(last_5m):sum:requests{*} <= 80", 3, 1},
	} {
		r := replayMonitor(datadog.Monitor{Query: test.q}, []float64{60, 79, 80, 81, 91, math.NaN()}, 10)
		if r.Current != test.before || r.Proposed != test.after || r.Points != 5 || r.Diff == "" {
			t.Fatalf("%+v", r)
		}
	}
	if row := modelLogs("a", "b", 1000, 300, 0, 50); row.Saving != nil || row.Removed != 150 {
		t.Fatalf("invented a price: %+v", row)
	}
	r := comparison{}
	compareSignals(&r)
	if r.Verdict != "unknown" {
		t.Fatal("missing signals marked healthy")
	}
	r = comparison{Versions: [2]versionSignals{
		{Values: map[string]float64{"requests": 200, "error_pct": .1, "p95_ms": 100}, patterns: map[string]bool{"old": true}},
		{Values: map[string]float64{"requests": 150, "error_pct": 4, "p95_ms": 400}, patterns: map[string]bool{"old": true, "new": true}},
	}}
	compareSignals(&r)
	if r.Verdict != "degraded" || len(r.Reasons) != 2 || len(r.NewErrors) != 1 || r.NewErrors[0] != "new" {
		t.Fatal(r)
	}
}
func TestRedactionCompressionAndBudget(t *testing.T) {
	oldRedact, oldGzip, oldBytes, oldMax := redact, gzipOutput, outputBytes, maxBytes
	defer func() {
		redact, gzipOutput, outputBytes, maxBytes = oldRedact, oldGzip, oldBytes, oldMax
		compressor = nil
	}()
	redact, gzipOutput, outputBytes, maxBytes = true, true, 0, 1000
	out, e := auditOutput(t, func() error {
		e := emitJSON(map[string]any{"Authorization": "Bearer abc", "text": "mail@example.invalid 10.1.1.2 api_key=aaaa", "other": json.Number("9007199254740993")}, true)
		if e != nil {
			return e
		}
		return compressor.Close()
	})
	if e != nil {
		t.Fatal(e)
	}
	g, e := gzip.NewReader(bytes.NewBufferString(out))
	if e != nil {
		t.Fatal(e)
	}
	data, e := io.ReadAll(g)
	g.Close()
	if e != nil {
		t.Fatal(e)
	}
	b := string(data)
	for _, secret := range []string{"abc", "mail@", "10.1.1.2", "aaaa"} {
		if strings.Contains(b, secret) {
			t.Errorf("unmasked field %s", secret)
		}
	}
	if !strings.Contains(b, "9007199254740993") {
		t.Error("lost numeric precision")
	}
	maxBytes = 1
	if err := emitJSON("test", true); err == nil {
		t.Fatal("ignored budget")
	}
}

func TestSetupWithIsolatedProfile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, k := range []string{"DD_API_KEY", "DD_APP_KEY", "DD_SITE", "DD_PROFILE", "DATADOG_PROFILE"} {
		t.Setenv(k, "")
	}
	a, b, c := siteProbe, validateAPIKey, whoAmI
	defer func() { siteProbe, validateAPIKey, whoAmI = a, b, c }()
	siteProbe = func(string) error { return nil }
	validateAPIKey = func(string, string) (bool, error) { return true, nil }
	whoAmI = func(*config.Profile) (identity, error) { return identity{name: "Sam", org: "Demo"}, nil }
	if e := setupNonInteractive("local", nil); e == nil {
		t.Fatal("accepted missing configuration")
	}
	t.Setenv("DD_SITE", "eu")
	t.Setenv("DD_API_KEY", "example-api")
	t.Setenv("DD_APP_KEY", "example-app")
	out, err := auditOutput(t, func() error { return setupNonInteractive("local", nil) })
	if err != nil || strings.Contains(out, "example-api") || !strings.Contains(out, "Demo") {
		t.Fatalf("setup: %v", err)
	}
	p, e := config.Load("local")
	if e != nil || p.Site != "datadoghq.eu" {
		t.Fatalf("saved profile: %v", e)
	}
	old := logoutProfile
	defer func() { logoutProfile = old }()
	logoutProfile = "local"
	if _, e := auditOutput(t, func() error { return logoutCmd.RunE(logoutCmd, nil) }); e != nil {
		t.Fatal(e)
	}
	p, e = config.Load("local")
	if e != nil || p.IsAuthenticated() {
		t.Fatal("logout did not remove keys")
	}
	if _, err := os.Stat(config.ProfileDir()); err != nil {
		t.Fatal(err)
	}
}
func BenchmarkCompactTriage(b *testing.B) {
	input := triageSnapshot{Summary: map[string]int{"monitors_alerting": 2}, ErrorLogs: make([]logJSONOut, 20)}
	prev := summaryOnly
	summaryOnly = true
	defer func() { summaryOnly = prev }()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := shapeJSON(input); err != nil {
			b.Fatal(err)
		}
	}
}
