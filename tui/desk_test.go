package tui

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/ngavilan-dogfy/datadog-cli/internal/demo"
)

func clickAt(h *harness, x, y int) {
	h.dispatch(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionPress, X: x, Y: y})
}
func TestDeskAllViews(t *testing.T) {
	for _, size := range [][2]int{{48, 15}, {60, 20}, {80, 24}, {109, 31}, {110, 31}, {140, 44}, {203, 61}} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			h := newHarnessWith(t, demo.New(), Options{Site: "demo", Profile: "demo", Language: "es", Tab: "incident", Demo: true, ReadOnly: true}, size[0], size[1])
			check := func(title string, rail string) {
				t.Helper()
				s := h.screen()
				if !strings.Contains(s, "datadog  /  "+title) || !strings.Contains(s, "DEMO") {
					t.Fatalf("bad shared title on %s:\n%s", title, s)
				}
				if size[0] >= 56 && rail != "" {
					if !strings.Contains(s, rail) || !strings.Contains(s, "│") {
						t.Fatalf("missing rail %s:\n%s", rail, s)
					}
					if !strings.Contains(s, "solo lectura") {
						t.Fatalf("missing read-only marker on %s", title)
					}
				}
			}
			check("Incidente", "SERVICIOS")
			h.keys("<esc>")
			check("Ahora", "PRIORIDADES")
			h.keys("<enter>")
			check("Ahora", "MONITOR")
			h.keys("<esc>2")
			check("Paneles", "PANELES")
			h.keys("<enter>")
			h.screen()
			if size[0] >= 110 {
				h.expect("WIDGETS")
			}
			h.keys("v")
			h.expect("Variables de plantilla")
			h.keys("<esc>jjj<enter>")
			check("Paneles", "")
			h.keys("<esc><esc>3")
			check("Monitores", "MONITORES")
			h.keys("<enter>")
			check("Monitores", "MONITOR")
			h.keys("<esc>4")
			check("Logs", "REGISTROS")
			h.keys("<enter>")
			check("Logs", "REGISTROS")
			h.keys("<esc>")
			if h.app.top().(*logsView).detail {
				t.Fatal("Esc failed to close log detail")
			}
			h.keys("5")
			check("Métricas", "CONSULTAS")
			h.keys("<enter>")
			check("Métricas", "SERIES")
			h.keys("H")
			h.expect("Favoritos")
			h.keys("<esc>")
			h.keys("?")
			h.expect("Atajos")
			h.keys("<down><esc>")
			h.keys("F")
			h.expect("Filtros")
			h.keys("<esc>")
			h.keys("t")
			h.expect("Periodo")
			h.keys("<esc>")
			h.keys(":")
			h.expect("Ir a")
			h.keys("<esc>6")
			check("Incidente", "SERVICIOS")
		})
	}
}
func TestDeskPointerAndReadOnly(t *testing.T) {
	h := newHarnessWith(t, newFakeDD(), Options{ReadOnly: true, Language: "en"}, 120, 34)
	h.screen()
	v := h.app.top().(*home)
	clickAt(h, 4, bodyTop+6)
	if v.cur != 1 {
		t.Fatalf("home selection %d", v.cur)
	}
	h.keys("m")
	h.expect("Read-only profile")
	if h.app.modal != nil {
		t.Fatal("read-only view exposed mute dialog")
	}
	clickAt(h, 5, 0)
	h.expect("Jump to")
	old := v.cur
	clickAt(h, 4, bodyTop+3)
	if v.cur != old {
		t.Fatal("modal click reached background")
	}
	h.keys("<esc>2")
	h.screen()
	clickAt(h, 4, bodyTop+6)
	h.expect("Billing")
	if h.app.top().(*dashList).cur != 1 {
		t.Fatal("dashboard click did not select billing")
	}
	h.keys("3")
	h.screen()
	clickAt(h, 4, bodyTop+6)
	if _, ok := h.app.top().(*monitorView); !ok {
		t.Fatal("click selected monitor to open")
	}
	h.keys("<esc>4")
	h.screen()
	clickAt(h, 2, bodyTop+5)
	log := h.app.top().(*logsView)
	if log.cur != 1 {
		t.Fatalf("log click %d", log.cur)
	}
	clickAt(h, 2, bodyTop+5)
	if !log.detail {
		t.Fatal("log detail")
	}
	h.keys("5")
	h.screen()
	clickAt(h, 4, bodyTop+3)
	if h.app.top().(*metricsView).editing {
		t.Fatal("preset did not run")
	}
	h.screen()
	clickAt(h, 4, 1)
	h.expect("Time range")
	h.keys("<esc>")
}

type previewCounter struct {
	*fakeDD
	definitions atomic.Int32
}

func (b *previewCounter) GetDashboard(id string) (map[string]any, error) {
	b.definitions.Add(1)
	return b.fakeDD.GetDashboard(id)
}
func TestDashboardPreviewReusedAndStaleResultsIgnored(t *testing.T) {
	b := &previewCounter{fakeDD: newFakeDD()}
	h := newHarnessWith(t, b, Options{Tab: "dashboards", Language: "en"}, 140, 40)
	h.expect("Service health", "Contents", "Requests by host")
	l := h.app.top().(*dashList)
	h.dispatch(previewReady{id: l.previewID, gen: l.gen - 1, doc: map[string]any{"title": "obsolete"}})
	if l.parsed == nil || l.parsed.Title != "Service health" {
		t.Fatal("late response replaced current selection")
	}
	h.keys("<enter>")
	h.expect("WIDGETS", "Runbook")
	if calls := b.definitions.Load(); calls != 1 {
		t.Fatalf("fetched same definition %d times", calls)
	}
	h.keys("<esc>j")
	h.expect("Billing", "No widgets.")
	h.keys("/zzzz")
	h.expect("No dashboards match.")
	h.keys("<esc>")
	h.screen()
}
func TestDeskEmptyAndErrorStates(t *testing.T) {
	h := newHarness(t, 80, 24)
	h.keys("2/zzzz")
	h.screen()
	h.keys("<down><enter><enter>")
	h.screen()
	h.keys("3/zzzz")
	h.expect("No matching monitors.")
	h.keys("<down><enter><enter>")
	h.screen()
	h.keys("4")
	v := h.app.top().(*logsView)
	h.dispatch(logsMsg{gen: v.gen, err: fmt.Errorf("offline")})
	h.expect("offline")
	h.dispatch(logsMsg{gen: v.gen - 1, logs: []datadog.LogData{{ID: "old"}}})
	if v.selected() != nil && v.selected().ID == "old" {
		t.Fatal("stale log")
	}
	h.keys("5<enter>")
	m := h.app.top().(*metricsView)
	h.dispatch(metricsDataMsg{gen: m.gen, d: &widgetData{err: fmt.Errorf("denied")}})
	h.expect("denied")
	h.dispatch(metricsDataMsg{gen: m.gen, d: &widgetData{}})
	h.expect("No data")
}

func TestDashboardDirectOpenSkipsHiddenPreview(t *testing.T) {
	b := &previewCounter{fakeDD: newFakeDD()}
	h := newHarnessWith(t, b, Options{Dashboard: "def-456", Language: "en"}, 120, 32)
	h.expect("Billing")
	if calls := b.definitions.Load(); calls != 1 {
		t.Fatalf("hidden dashboard list fetched a definition, total %d", calls)
	}
	h.keys("<esc>")
	h.expect("Service health", "Requests by host")
	if calls := b.definitions.Load(); calls != 2 {
		t.Fatalf("visible selection did not load exactly once, total %d", calls)
	}
}

func TestDeskJumpFromInputAndResize(t *testing.T) {
	h := newHarnessWith(t, demo.New(), Options{Tab: "metrics", Demo: true, Language: "es"}, 120, 35)
	h.keys("cpu")
	h.dispatch(tea.KeyMsg{Type: tea.KeyCtrlK})
	h.expect("Ir a")
	h.keys("monitores<enter>")
	h.expect("MONITORES")
	h.reject("m silenciar", "u reactivar")
	h.keys("m")
	h.expect("Perfil de solo lectura")
	h.keys("2<enter>jjj<enter>")
	h.expect("Ampliado")
	for _, width := range []int{70, 140} {
		h.w = width
		h.dispatch(tea.WindowSizeMsg{Width: h.w, Height: h.h})
		h.expect("Ampliado")
		h.reject("WIDGETS")
	}
	h.keys("<esc>")
	h.expect("WIDGETS")
	h.keys("5")
	if v := h.app.top().(*metricsView); !v.editing || v.draft != "cpu" {
		t.Fatal("lost draft on tab switch")
	}
}

func TestDeskDoesNotShowPreviousSearch(t *testing.T) {
	h := newHarness(t, 120, 32)
	h.keys("4")
	v := h.app.top().(*logsView)
	if v.selected() == nil {
		t.Fatal("missing initial search results")
	}
	v.query = "service:other"
	_ = v.run()
	h.dispatch(logsMsg{gen: v.gen, err: fmt.Errorf("offline")})
	h.expect("offline")
	if v.selected() != nil || v.hist != nil {
		t.Fatal("previous query visible after failed search")
	}
	h.keys("5")
	m := h.app.top().(*metricsView)
	h.keys("cpu")
	old := m.suggGen
	h.dispatch(tea.KeyMsg{Type: tea.KeyCtrlU})
	h.dispatch(metricSuggestMsg{old, []string{"obsolete.metric"}})
	h.reject("obsolete.metric")
}
