package datadog

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"
)

func TestAPIErrorMessage(t *testing.T) {
	if got := apiErrorMessage([]byte(`{"errors":["bad query","try again"]}`)); got != "bad query; try again" {
		t.Errorf("got %q", got)
	}
	// v2 object shape: {title, detail}
	if got := apiErrorMessage([]byte(`{"errors":[{"title":"Generic Error","detail":"service [api] not found"}]}`)); got != "service [api] not found" {
		t.Errorf("v2 shape: got %q", got)
	}
	if got := apiErrorMessage([]byte(`{"errors":[{"title":"Forbidden"}]}`)); got != "Forbidden" {
		t.Errorf("title-only: got %q", got)
	}
	if got := apiErrorMessage([]byte(`plain text error`)); got != "plain text error" {
		t.Errorf("fallback: got %q", got)
	}
}

func TestAuditEventAttrs(t *testing.T) {
	a := AuditEventAttrs{Attributes: map[string]interface{}{
		"action": "modified",
		"asset":  map[string]interface{}{"type": "monitor", "name": "CPU high"},
		"evt": map[string]interface{}{
			"name":  "Monitor",
			"actor": map[string]interface{}{"type": "USER"},
		},
		"usr": map[string]interface{}{"email": "ana@example.com"},
	}}
	if got := a.Product(); got != "Monitor" {
		t.Errorf("Product: %q", got)
	}
	if got := a.Action(); got != "modified" {
		t.Errorf("Action: %q", got)
	}
	if got := a.Actor(); got != "ana@example.com" {
		t.Errorf("Actor: %q", got)
	}
	if got := a.ResourceName(); got != "CPU high" {
		t.Errorf("ResourceName: %q", got)
	}

	// SYSTEM event without usr falls back to actor type
	sys := AuditEventAttrs{Attributes: map[string]interface{}{
		"evt": map[string]interface{}{
			"name":  "Datadog Agent",
			"actor": map[string]interface{}{"type": "SYSTEM"},
		},
		"usr": map[string]interface{}{},
	}}
	if got := sys.Actor(); got != "SYSTEM" {
		t.Errorf("system Actor: %q", got)
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("hello", 10); got != "hello" {
		t.Errorf("short: got %q", got)
	}
	if got := truncate("hello world", 5); got != "hello..." {
		t.Errorf("long: got %q", got)
	}
}

func TestDoRetriesOn429(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(429)
			w.Write([]byte(`{"errors":["rate limited"]}`))
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.URL, "k", "k")
	body, err := c.do("GET", "/test", nil)
	if err != nil {
		t.Fatalf("expected retry to succeed: %v", err)
	}
	if string(body) != `{"ok":true}` {
		t.Errorf("got %q", body)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Errorf("expected 2 calls, got %d", calls)
	}
}

func TestDoNoRetryOn400(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(400)
		w.Write([]byte(`{"errors":["bad request"]}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.URL, "k", "k")
	_, err := c.do("GET", "/test", nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Errorf("400 must not retry: got %d calls", calls)
	}
}

func TestDoSendsAuthAndUserAgent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("DD-API-KEY") != "api" || r.Header.Get("DD-APPLICATION-KEY") != "app" {
			t.Error("missing auth headers")
		}
		if r.Header.Get("User-Agent") == "" {
			t.Error("missing User-Agent")
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.URL, "api", "app")
	if _, err := c.do("GET", "/test", nil); err != nil {
		t.Fatal(err)
	}
}

func TestDoDoesNotRetry5xxOnMutatingPOST(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(502)
		w.Write([]byte(`{"errors":["bad gateway"]}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.URL, "api", "app")
	if _, err := c.do("POST", "/api/v1/events", map[string]string{"title": "deploy"}); err == nil {
		t.Fatal("expected error on 502")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("mutating POST must not retry on 5xx: got %d calls", got)
	}
}

func TestDoRetries5xxOnReadOnlySearchPOST(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(503)
			return
		}
		w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.URL, "api", "app")
	if _, err := c.do("POST", "/api/v2/logs/events/search", map[string]string{}); err != nil {
		t.Fatalf("read-only search POST should retry 503: %v", err)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("expected 2 calls, got %d", got)
	}
}

func TestDoRespectsContextCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Reset", "30")
		w.WriteHeader(429)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := NewClient(srv.URL, srv.URL, "api", "app")
	c.SetContext(ctx)
	if _, err := c.do("GET", "/test", nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestTruncateUTF8Safe(t *testing.T) {
	s := strings.Repeat("áéíóúñ🚀", 20)
	got := truncate(s, 15)
	if !utf8.ValidString(got) {
		t.Fatalf("truncate produced invalid UTF-8: %q", got)
	}
}

func TestFinOpsEndpoints(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/usage/estimated_cost":
			w.Write([]byte(`{"data":[{"attributes":{"date":"2026-06","org_name":"acme","total_cost":1234.5,"charges":[{"charge_type":"total","product_name":"logs_indexed_15day","cost":500.25}]}}]}`))
		case "/api/v1/usage/top_avg_metrics":
			w.Write([]byte(`{"usage":[{"metric_name":"custom.foo","metric_category":"custom","avg_metric_hour":120,"max_metric_hour":480}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.URL, "api", "app")
	costs, err := c.GetEstimatedCost("2026-06", "2026-06")
	if err != nil || len(costs) != 1 || costs[0].TotalCost != 1234.5 {
		t.Fatalf("GetEstimatedCost = %+v, %v", costs, err)
	}
	metrics, err := c.GetTopAvgMetrics("2026-06", 10)
	if err != nil || len(metrics) != 1 || metrics[0].MetricName != "custom.foo" || metrics[0].MaxMetricHour != 480 {
		t.Fatalf("GetTopAvgMetrics = %+v, %v", metrics, err)
	}
}

func TestNewCapabilityEndpoints(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/error-tracking/issues/search":
			w.Write([]byte(`{"data":[{"id":"r1","attributes":{"total_count":42},"relationships":{"issue":{"data":{"id":"iss-1"}}}}],"included":[{"id":"iss-1","type":"issue","attributes":{"error_type":"TimeoutError","error_message":"db timeout","service":"checkout","state":"OPEN"}}]}`))
		case "/api/v2/containers":
			w.Write([]byte(`{"data":[{"id":"c1","attributes":{"name":"api-pod","image_name":"gcr.io/app/api","image_tag":"v2","state":"running","host":"node-1"}}]}`))
		case "/api/v1/dashboard/abc-123":
			w.Write([]byte(`{"id":"abc-123","title":"Updated"}`))
		case "/api/v1/notebooks":
			w.Write([]byte(`{"data":{"id":777,"attributes":{"name":"Incident"}}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "https://app.datadoghq.eu", "api", "app")
	errs, err := c.SearchErrorTrackingIssues("service:checkout", 1, 2, 10)
	if err != nil || len(errs) != 1 || errs[0].ErrorType != "TimeoutError" || errs[0].Count != 42 {
		t.Fatalf("SearchErrorTrackingIssues = %+v, %v", errs, err)
	}
	conts, err := c.ListContainers("env:prod", 10)
	if err != nil || len(conts) != 1 || conts[0].Name != "api-pod" {
		t.Fatalf("ListContainers = %+v, %v", conts, err)
	}
	dash, err := c.UpdateDashboard("abc-123", map[string]any{"title": "Updated"})
	if err != nil || dash["title"] != "Updated" {
		t.Fatalf("UpdateDashboard = %+v, %v", dash, err)
	}
	nb, err := c.CreateNotebook("Incident", "# Title\n\nIntro\n\n## Details\nBody")
	if err != nil || nb.ID != 777 || !strings.HasSuffix(nb.URL, "/notebook/777") {
		t.Fatalf("CreateNotebook = %+v, %v", nb, err)
	}
}
