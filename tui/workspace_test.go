package tui

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/ngavilan-dogfy/datadog-cli/internal/demo"
)

type budgetFake struct {
	*fakeDD
	requests atomic.Int32
}

func (b *budgetFake) ListMonitors(s string, n int) ([]datadog.Monitor, error) {
	b.requests.Add(1)
	return b.fakeDD.ListMonitors(s, n)
}
func (b *budgetFake) ListDashboards() ([]datadog.DashboardSummary, error) {
	b.requests.Add(1)
	return b.fakeDD.ListDashboards()
}
func (b *budgetFake) ListDowntimes() ([]datadog.DowntimeData, error) {
	b.requests.Add(1)
	return b.fakeDD.ListDowntimes()
}
func (b *budgetFake) ListIncidents() ([]datadog.IncidentData, error) {
	b.requests.Add(1)
	return b.fakeDD.ListIncidents()
}
func (b *budgetFake) ListSLOs(s string) ([]datadog.SLO, error) {
	b.requests.Add(1)
	return b.fakeDD.ListSLOs(s)
}
func (b *budgetFake) ListEvents(f, t int64, s string) ([]datadog.Event, error) {
	b.requests.Add(1)
	return b.fakeDD.ListEvents(f, t, s)
}
func (b *budgetFake) AggregateLogs(q, f, t string, g []string, n int) (*datadog.LogsAggregateResponse, error) {
	b.requests.Add(1)
	return b.fakeDD.AggregateLogs(q, f, t, g, n)
}
func (b *budgetFake) SearchLogsCursor(q, f, to string, n int, c string) (*datadog.LogsResponse, error) {
	b.requests.Add(1)
	return b.fakeDD.SearchLogsCursor(q, f, to, n, c)
}
func (b *budgetFake) QueryTimeseries(q datadog.FormulaRequest) (*datadog.TimeseriesResult, error) {
	b.requests.Add(1)
	return b.fakeDD.QueryTimeseries(q)
}
func TestUIRequestBudget(t *testing.T) {
	b := &budgetFake{fakeDD: newFakeDD()}
	h := newHarnessWith(t, b, Options{}, 140, 44)
	if got := b.requests.Swap(0); got != 6 {
		t.Fatalf("started with %d reads", got)
	}
	h.keys("3")
	h.expect("High CPU on api")
	if got := b.requests.Swap(0); got != 0 {
		t.Fatalf("expected shared snapshot, got %d calls", got)
	}
	h.keys("5")
	h.dispatch(homeTickMsg{})
	h.dispatch(monTickMsg{})
	if got := b.requests.Load(); got != 0 {
		t.Fatalf("inactive tabs fetched %d times", got)
	}
}
func TestIncidentScreens(t *testing.T) {
	for _, size := range [][2]int{{60, 20}, {80, 24}, {140, 44}, {203, 61}} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			h := newHarnessWith(t, demo.New(), Options{Site: "demo", Profile: "demo", Tab: "incident", Demo: true, OnCall: true}, size[0], size[1])
			h.expect("Traffic", "Mean p95", "Changes", "Deployed checkout")
			h.reject("Deploy · Autoscaled")
			h.keys("<right><right>")
			h.expect("sampled trace", "checkout")
			h.keys("j<left>s")
			h.expect("Split", "Errors")
			h.keys("bbb")
			h.expect("pre-deploy")
			h.keys("bJKT12345678<enter>")
			h.expect("Traces")
			h.keys("Fservice:checkout<enter>")
			h.expect("checkout")
			h.keys("W")
			h.screen()
			h.keys("<esc>")
			h.expect("Alerting")
			h.keys("4")
			h.screen()
			h.keys("6r")
			h.screen()
			h.dispatch(incidentTick{})
			h.screen()
		})
	}
}
func TestFavoritesScopeAndAgent(t *testing.T) {
	h := newHarnessWith(t, newFakeDD(), Options{Profile: "demo", Agent: "codex", KeepHistory: true}, 112, 36)
	h.keys("3C")
	if !strings.Contains(h.clipboard, "codex") {
		t.Fatal("Codex hand-off missing")
	}
	h.keys("4*H")
	h.expect("Favorites", "status:error")
	h.keys("<enter>")
	h.expect("status:error")
	h.keys("5system.cpu<tab><enter>*")
	h.keys("H")
	h.expect("Favorites", "metrics")
	h.keys("<esc>4")
	h.dispatch(scopeMsg{Scope{Service: "api", Team: "platform"}})
	if h.app.ctx.scope.query() != "service:api team:platform" {
		t.Fatal("scope missing")
	}
	if got := h.app.ctx.scope.metric("sum:requests{*} by {host}"); got != "sum:requests{service:api,team:platform} by {host}" {
		t.Fatal(got)
	}
	h.keys("3")
	h.expect("High CPU")
	h.reject("Queue depth")
	h.keys("F<enter>")
	h.expect("Queue depth")
	h.keys("4*")
	h.screen()
}
func TestWaterfallAndLiveCursor(t *testing.T) {
	t0 := time.Now()
	raw := &datadog.SpansResponse{}
	for i := 0; i < 3; i++ {
		raw.Data = append(raw.Data, datadog.SpanData{Attributes: datadog.SpanAttributes{SpanID: fmt.Sprint(i + 1), ParentID: fmt.Sprint(i), Service: fmt.Sprintf("service%d", i), ResourceName: "query", StartTimestamp: t0.Add(time.Duration(i) * time.Millisecond).Format(time.RFC3339Nano), EndTimestamp: t0.Add(30 * time.Millisecond).Format(time.RFC3339Nano)}})
	}
	lines := waterfall("123", raw)
	if len(lines) != 4 || !strings.Contains(lines[3], "service2") {
		t.Fatal(lines)
	}
	h := newHarness(t, 80, 24)
	h.keys("4L")
	v := h.app.top().(*logsView)
	v.logs = make([]datadog.LogData, 2000)
	v.cur = 1999
	h.dispatch(logsLiveMsg{gen: v.gen, logs: []datadog.LogData{{ID: "fresh"}}})
	if v.selected() == nil {
		t.Fatal("lost selected log at ring buffer limit")
	}
	h.dispatch(tea.WindowSizeMsg{Width: 80, Height: 24})
	h.screen()
}

func BenchmarkIncidentView(b *testing.B) {
	v := &incidentView{w: 100, h: 30, page: 3, ctx: &appCtx{}, services: []serviceRow{{name: "api", team: "web", state: "Alert"}}, detail: &evidence{at: time.Now(), name: "api", logs: []string{"test event", "another event"}}}
	b.ReportAllocs()
	for b.Loop() {
		_ = v.View()
	}
}
