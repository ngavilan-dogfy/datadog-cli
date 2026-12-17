package datadog

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/internal/testsite"
)

func okResult[T any](t *testing.T, v T, e error) T {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func must[T any](v T, err error) func(*testing.T) T {
	return func(t *testing.T) T { t.Helper(); return okResult(t, v, err) }
}
func TestClientReadContracts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(testsite.Serve))
	defer server.Close()
	c := NewClient(server.URL, "https://demo.invalid", "fake", "fake")
	c.Configure(Policy{ReadOnly: true})
	if !must(c.Validate())(t).Valid || must(c.CurrentUser())(t).Handle != "sam" || must(c.OrgName())(t) != "Demo" {
		t.Fatal("identity")
	}
	if e := c.Probe("/api/v1/validate"); e != nil {
		t.Fatal(e)
	}
	if must(c.GetMonitor(7))(t).ID != 7 || len(must(c.GetMonitorGroups(7))(t)) != 1 || len(must(c.MonitorOptionsRaw(7))(t)) != 1 {
		t.Fatal("monitor")
	}
	if len(must(c.ListMonitors("API", 5))(t)) != 1 || must(c.SearchMonitorsRich("tag:service:api", 0))(t).Metadata.TotalCount != 1 {
		t.Fatal("monitor search")
	}
	if must(c.GetDashboard("abc-def-ghi"))(t)["title"] != "API health" || len(must(c.ListDashboards())(t)) != 1 || !strings.HasSuffix(c.DashboardURL("abc-def-ghi"), "abc-def-ghi") {
		t.Fatal("dashboard")
	}
	if len(must(c.ListHosts("env:prod", 10))(t).HostList) != 1 || must(c.GetHostTotals())(t).TotalUp != 2 || len(must(c.GetHostTags("one"))(t)) != 1 {
		t.Fatal("hosts")
	}
	if len(must(c.ListEvents(1, 2, "normal"))(t)) != 1 || len(must(c.SearchEvents("*", "now-1h", "now", 12))(t)) != 1 {
		t.Fatal("events")
	}
	if len(must(c.ListDowntimes())(t)) != 1 || len(must(c.ListIncidents())(t)) != 1 || must(c.GetIncident("i7"))(t).ID != "i7" {
		t.Fatal("incidents")
	}
	if len(must(c.ListSLOs("api"))(t)) != 1 || must(c.GetSLO("slo1"))(t).Name != "API reliability" {
		t.Fatal("slo")
	}
	if len(must(c.SearchLogs("*", "now-1h", "now", 0))(t).Data) != 2 || len(must(c.AggregateLogs("*", "now-1h", "now", []string{"service"}, 10))(t).Data.Buckets) != 1 {
		t.Fatal("logs")
	}
	if len(must(c.CountLogsSeries("*", "now-1h", "now", "1m"))(t)) != 1 {
		t.Fatal("volume")
	}
	spans := must(c.SearchSpans("*", "now-1h", "now", 0))(t)
	if len(spans.Data) != 2 || spans.Data[0].Attributes.TraceID() == "" || spans.Data[1].Attributes.DurationNS() == 0 || spans.Data[0].Attributes.Timestamp() == "" {
		t.Fatal("spans")
	}
	if len(must(c.AggregateSpans("*", "now-1h", "now", []string{"service", "env", "status", "operation_name"}, 30))(t)) != 1 {
		t.Fatal("span groups")
	}
	if len(must(c.SearchRUM("*", "now-1h", "now", 20))(t).Data) != 1 || len(must(c.SearchAuditEvents("*", "now-1h", "now", 0))(t)) != 1 {
		t.Fatal("signals")
	}
	if len(must(c.SearchSecuritySignals("*", "now-1h", "now", 10))(t).Data) != 1 || len(must(c.SearchPipelines("*", "now-1h", "now", 10))(t)) != 1 {
		t.Fatal("security/CI")
	}
	if len(must(c.ListServices())(t)) != 1 || must(c.GetService("api"))(t).ID != "api" || len(must(c.ListNotebooks("Demo"))(t)) != 1 {
		t.Fatal("catalog")
	}
	if len(must(c.ListSynthetics())(t)) != 1 || must(c.GetSynthetic("t1"))(t).Name != "Web" {
		t.Fatal("synthetics")
	}
	if len(must(c.ListGCPAccounts())(t)) != 1 || len(must(c.GetUsageSummary("2026-02", "2026-03"))(t).Usage) != 1 {
		t.Fatal("usage")
	}
	if len(must(c.SearchMetrics("system"))(t)) != 2 || len(must(c.QueryMetrics("avg:system.cpu.user{*}", 1, 2))(t).Series) != 7 || must(c.GetMetricMetadata("system.cpu.user"))(t).Unit != "percent" {
		t.Fatal("metrics")
	}
	query := FormulaRequest{From: 1, To: 2, Interval: 1, Queries: []map[string]any{{"name": "a"}}, Formulas: []map[string]any{{"formula": "a"}}}
	if must(c.QueryScalar(query))(t).Rows() != 1 || must(c.QueryTimeseries(query))(t).Series[0].Unit.Name != "second" {
		t.Fatal("formula")
	}
	if len(must(c.ListContainers("env:prod", 1))(t)) != 1 || len(must(c.SearchErrorTrackingIssues("", 1, 2, 1))(t)) != 1 {
		t.Fatal("tracking")
	}
}
func TestWriteContractsAndReadOnly(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); testsite.Serve(w, r) }))
	defer server.Close()
	c := NewClient(server.URL, "https://demo.invalid", "fake", "fake")
	id := int64(7)
	now := time.Now()
	for _, ro := range []bool{false, true} {
		c.Configure(Policy{ReadOnly: ro})
		calls.Store(0)
		check := func(e error) {
			t.Helper()
			if (e != nil) != ro {
				t.Fatalf("read-only=%t got %v", ro, e)
			}
		}
		check(c.MuteMonitor(id, 10))
		check(c.UnmuteMonitor(id))
		check(c.UpdateMonitor(id, map[string]any{"name": "demo"}))
		check(c.DeleteMonitor(id))
		check(c.MuteHost("one", 30, "test"))
		check(c.UnmuteHost("one"))
		check(c.AddHostTags("one", []string{"x"}))
		check(c.UpdateHostTags("one", []string{"y"}))
		check(c.RemoveHostTags("one"))
		check(c.CancelDowntime("d"))
		check(c.DeleteDashboard("abc-def-ghi"))
		_, e := c.CreateMonitor(CreateMonitorRequest{Name: "demo"})
		check(e)
		_, e = c.CreateDashboard(map[string]any{"title": "t"})
		check(e)
		_, e = c.UpdateDashboard("abc-def-ghi", map[string]any{"title": "t"})
		check(e)
		_, e = c.PostEvent(PostEventRequest{Title: "test"})
		check(e)
		_, e = c.TriggerSynthetics([]string{"t1"})
		check(e)
		_, e = c.ScheduleDowntime("*", "test", now, now.Add(time.Hour), &id)
		check(e)
		_, e = c.CreateIncident("test", true, "SEV-2")
		check(e)
		_, e = c.UpdateIncident("i7", "active", "title", "SEV-3")
		check(e)
		_, e = c.UpdateGCPAccount("gcp1", GCPAccountPatchAttributes{})
		check(e)
		_, e = c.CreateNotebook("demo", "note")
		check(e)
		if ro && calls.Load() != 0 || !ro && calls.Load() != 21 {
			t.Fatalf("unexpected writes: %d", calls.Load())
		}
	}
}
func TestMetadataAndSharedReads(t *testing.T) {
	dir := t.TempDir()
	var reads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		time.Sleep(15 * time.Millisecond)
		testsite.Serve(w, r)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "", "key-private", "app-private")
	p := Policy{Profile: "one", CacheDir: dir, CacheTTL: time.Minute, ReadOnly: true}
	c.Configure(p)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			if _, err := c.GetMonitor(7); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if reads.Load() != 1 || c.Stats().Shared != 7 {
		t.Fatalf("inflight %+v", c.Stats())
	}
	for i := 0; i < 2; i++ {
		if _, e := c.ListDashboards(); e != nil {
			t.Fatal(e)
		}
	}
	if c.Stats().Hits != 1 {
		t.Fatal("no cache hit")
	}
	p.Profile = "two"
	c.Configure(p)
	must(c.ListDashboards())(t)
	if c.Stats().Hits != 0 {
		t.Fatal("cross-profile hit")
	}
	p.Refresh = true
	c.Configure(p)
	must(c.ListDashboards())(t)
	if c.Stats().Requests != 1 {
		t.Fatal("refresh ignored")
	}
	items, _ := os.ReadDir(dir)
	if len(items) != 2 {
		t.Fatal("bad cache size")
	}
	for _, f := range items {
		if strings.Contains(f.Name(), "private") {
			t.Fatal("key in filename")
		}
	}
}
func TestPolicyCooldownAndBudget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Reset", "90")
		w.Header().Set("X-RateLimit-Name", "search")
		w.WriteHeader(429)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "", "fake", "fake")
	c.Configure(Policy{MaxRequests: 2})
	var api *APIError
	for _, path := range []string{"/api/v1/monitor/7", "/api/v1/monitor/8", "/api/v1/slo"} {
		if e := c.Probe(path); !errors.As(e, &api) || api.Status != 429 {
			t.Fatal(e)
		}
	}
	if c.Stats().Requests != 2 || c.Stats().Limited != 2 {
		t.Fatal(c.Stats())
	}
	if e := c.Probe("/other"); e == nil || !strings.Contains(e.Error(), "budget") {
		t.Fatal("budget not enforced")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := c.WithContext(ctx).Raw("GET", "test", url.Values{"a": {"b"}}, nil); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
func TestPagingAndDenials(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/slo" {
			n := 100
			if r.URL.Query().Get("offset") == "100" {
				n = 1
			}
			fmt.Fprint(w, `{"data":[`)
			for i := 0; i < n; i++ {
				if i != 0 {
					fmt.Fprint(w, ",")
				}
				fmt.Fprintf(w, `{"id":"%d-%d"}`, n, i)
			}
			fmt.Fprint(w, "]}")
			return
		}
		w.WriteHeader(403)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "", "fake", "fake")
	if len(must(c.ListSLOs(""))(t)) != 101 {
		t.Fatal("paging")
	}
	if _, err := c.ListIncidents(); err == nil {
		t.Fatal("missing denial")
	}
}
