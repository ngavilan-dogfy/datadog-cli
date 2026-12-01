package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
)

func TestAnalyzeFinOps_CostProjectionNoiseCardinalityAndMonitors(t *testing.T) {
	now := time.Date(2026, 6, 16, 0, 0, 0, 0, time.UTC) // 15 full days elapsed in 30-day month → 2x projection
	facts := finOpsFacts{
		Now:        now,
		WindowFrom: now.Add(-24 * time.Hour),
		WindowTo:   now,
		Costs: []datadog.EstimatedCostMonth{
			{Date: "2026-05", TotalCost: 1000},
			{
				Date:      "2026-06",
				TotalCost: 700, // projects to $1400 (+40% vs May)
				Charges: []datadog.EstimatedCostCharge{
					{ChargeType: "total", ProductName: "logs_indexed_15day", Cost: 400},
					{ChargeType: "total", ProductName: "timeseries", Cost: 300},
					{ChargeType: "on_demand", ProductName: "timeseries", Cost: 150}, // should not double-count
				},
			},
		},
		LogBuckets: []datadog.LogsAggregateBucket{
			{By: map[string]string{"service": "chatty-api", "status": "info"}, Computes: map[string]any{"c0": float64(400000)}},
			{By: map[string]string{"service": "chatty-api", "status": "error"}, Computes: map[string]any{"c0": float64(10000)}},
			{By: map[string]string{"service": "payments", "status": "error"}, Computes: map[string]any{"c0": float64(20000)}},
		},
		TopMetrics: []datadog.TopAvgMetric{
			{MetricName: "app.request.by_user", AvgMetricHour: 200, MaxMetricHour: 1200},
			{MetricName: "app.healthy.metric", AvgMetricHour: 10, MaxMetricHour: 12},
		},
		SpanCounts: []datadog.SpanCount{
			{By: map[string]string{"service": "chatty-api"}, Count: 80000},
			{By: map[string]string{"service": "payments"}, Count: 20000},
		},
		Monitors: []datadog.Monitor{
			// Already watching logs estimated usage; custom metrics & APM are missing.
			{ID: 1, Name: "Log bill", Query: "avg(last_4h):sum:datadog.estimated_usage.logs.ingested_bytes{*}.as_count() > 1000"},
		},
	}

	rep := analyzeFinOps(facts, 10)

	if rep.Cost == nil {
		t.Fatal("expected Cost summary")
	}
	if rep.Cost.ProjectedMonthUSD != 1400 {
		t.Errorf("ProjectedMonthUSD = %.2f, want 1400.00", rep.Cost.ProjectedMonthUSD)
	}
	if rep.Cost.ProjectedDeltaPct == nil || *rep.Cost.ProjectedDeltaPct != 40.0 {
		t.Errorf("ProjectedDeltaPct = %v, want +40.0", rep.Cost.ProjectedDeltaPct)
	}
	if len(rep.Cost.Products) != 2 || rep.Cost.Products[0].Product != "logs_indexed_15day" || rep.Cost.Products[1].CostUSD != 300 {
		t.Errorf("unexpected products (double count?): %+v", rep.Cost.Products)
	}

	// Should produce 3 findings: projected spend spike, chatty-api log noise, and high-cardinality metric.
	areas := map[string]bool{}
	for _, f := range rep.Findings {
		areas[f.Area] = true
	}
	for _, want := range []string{"cost", "logs", "metrics"} {
		if !areas[want] {
			t.Errorf("expected finding in area %q, got %+v", want, rep.Findings)
		}
	}

	// Logs monitor already exists → only metrics and apm guardrails should be suggested.
	if len(rep.SuggestedMonitors) != 2 {
		t.Fatalf("expected 2 suggested monitors (metrics, apm), got %d: %+v", len(rep.SuggestedMonitors), rep.SuggestedMonitors)
	}
	for _, m := range rep.SuggestedMonitors {
		if m.Area == "logs" {
			t.Errorf("should not suggest logs guardrail when one already exists: %+v", m)
		}
		if !strings.Contains(m.Command, "--dry-run") {
			t.Errorf("suggested monitor command should include --dry-run: %s", m.Command)
		}
	}

	md := renderFinOpsMarkdown(rep)
	if !strings.Contains(md, "chatty-api") || !strings.Contains(md, "app.request.by_user") || !strings.Contains(md, "$1400.00") {
		t.Errorf("markdown missing key sections:\n%s", md)
	}
}
