package cmd

import (
	"testing"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
)

func TestEvaluateDeployVerify(t *testing.T) {
	now := time.Date(2026, 6, 16, 12, 0, 0, 0, time.UTC)
	okRate, baseRate := 0.2, 0.2
	okP95, baseP95 := 120.0, 110.0

	healthy := evaluateDeployVerify(deployVerifyFacts{
		Service:        "checkout",
		From:           now.Add(-15 * time.Minute),
		To:             now,
		LogsChecked:    true,
		CurErrors:      5,
		BaseErrors:     4,
		CurErrRatePct:  &okRate,
		BaseErrRatePct: &baseRate,
		CurP95Ms:       &okP95,
		BaseP95Ms:      &baseP95,
	})
	if !healthy.Healthy {
		t.Fatalf("expected healthy, got %+v", healthy)
	}

	badRate := 4.5
	badP95 := 450.0
	degraded := evaluateDeployVerify(deployVerifyFacts{
		Service:          "checkout",
		From:             now.Add(-15 * time.Minute),
		To:               now,
		AlertingMonitors: []datadog.Monitor{{ID: 42, Name: "Checkout errors", OverallState: "Alert"}},
		LogsChecked:      true,
		CurErrors:        120,
		BaseErrors:       10,
		CurErrRatePct:    &badRate,
		BaseErrRatePct:   &baseRate,
		CurP95Ms:         &badP95,
		BaseP95Ms:        &baseP95,
	})
	if degraded.Healthy {
		t.Fatalf("expected degraded, got %+v", degraded)
	}
	failed := 0
	for _, c := range degraded.Checks {
		if c.Status == "fail" {
			failed++
		}
	}
	if failed != 4 {
		t.Fatalf("expected all 4 checks to fail, got %d: %+v", failed, degraded.Checks)
	}
}

func TestMonitorWaitStateMatching(t *testing.T) {
	targets := normalizeWaitTargets([]string{"OK, No Data"})
	if !matchesWaitState("ok", targets) || !matchesWaitState("No Data", targets) {
		t.Fatalf("expected OK and No Data to match %v", targets)
	}
	if matchesWaitState("Alert", targets) {
		t.Fatal("Alert should not match")
	}
}

func TestDiffDashboards(t *testing.T) {
	cur := map[string]any{
		"title": "Old",
		"widgets": []any{
			map[string]any{"definition": map[string]any{"type": "timeseries", "title": "CPU", "q": "a"}},
			map[string]any{"definition": map[string]any{"type": "query_value", "title": "Removed"}},
		},
	}
	prop := map[string]any{
		"title": "New",
		"widgets": []any{
			map[string]any{"definition": map[string]any{"type": "timeseries", "title": "CPU", "q": "b"}},
			map[string]any{"definition": map[string]any{"type": "toplist", "title": "Added"}},
		},
	}
	d := diffDashboards(cur, prop)
	if !d.TitleChanged || len(d.Added) != 1 || len(d.Removed) != 1 || len(d.Modified) != 1 {
		t.Fatalf("unexpected diff: %+v", d)
	}
}
