package tui

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/ngavilan-dogfy/datadog-cli/internal/demo"
)

func TestIncidentDesktopNavigation(t *testing.T) {
	for _, size := range [][2]int{{48, 15}, {60, 20}, {80, 24}, {120, 31}, {160, 50}} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			h := newHarnessWith(t, demo.New(), Options{Tab: "incident", Demo: true, Language: "es"}, size[0], size[1])
			v := h.app.top().(*incidentView)
			start := h.screen()
			if size[0] >= 56 {
				h.expect("SERVICIOS", "checkout", "payments", "P1", "Errores", "Peticiones", "Cambios")
				if !strings.Contains(start, "│") {
					t.Fatal("missing vertical rail")
				}
				if size[0] >= 80 {
					h.expect("Latencia p95", "Misma hora de ayer", "Ayer", "El p95 supera")
				}
				g := v.grid()
				h.dispatch(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionPress, X: 4, Y: 3 + g.pad + 1 + g.item})
				if v.services[v.cur].name != "payments" {
					t.Fatal("row click selected wrong service")
				}
				h.dispatch(tea.MouseMsg{Button: tea.MouseButtonLeft, Action: tea.MouseActionPress, X: g.rail + g.pad + 1 + sw(v.tabLabels(v.w - g.rail - 1 - 2*g.pad)[0]) + 4, Y: g.tab + 3})
				if v.page != 1 {
					t.Fatal("log tab did not respond to pointer")
				}
			}
			h.keys("123")
			if v.page != 2 || h.app.active != 5 {
				t.Fatal("local numeric shortcuts changed application tab")
			}
			h.screen()
			h.keys("1")
			if v.page != 0 {
				t.Fatal("did not return to Changes")
			}
			h.keys("jjjjjjjjjjjjjj")
			h.screen()
			if v.cur != len(v.services)-1 {
				t.Fatal("could not reach last service")
			}
			h.keys("<esc>")
			h.expect("Alerting")
			h.keys("2")
			h.expect("Checkout")
			h.keys("6")
			h.expect("Incidente")
		})
	}
}

func TestIncidentPlotAlignment(t *testing.T) {
	start := time.Unix(0, 0)
	rows := []datadog.MetricsSeries{
		{QueryIndex: 0, Pointlist: datadog.PointList{{2000, 200}, {0, 100}, {1000, 0}}},
		{QueryIndex: 1, Pointlist: datadog.PointList{{0, 1}, {1000, 0}, {2000, 6}}},
		{QueryIndex: 2, Pointlist: datadog.PointList{{0, .5}, {1000, math.NaN()}, {2000, 1.5}}},
	}
	values, plots, err := signalSeries(rows, start, start.Add(3*time.Second))
	if err != nil || values != [3]string{"100.0/s", "2.33%", "1.00 s"} {
		t.Fatalf("%v %v", values, err)
	}
	if plots[1][0] != 1 || !math.IsNaN(plots[1][1]) || plots[1][2] != 3 || plots[2][2] != 1500 {
		t.Fatalf("bad bucket alignment %v", plots)
	}
	chart := barStrip(plots[2], 3, 2)
	if chart[1] != "▆ █" && chart[1] != "▅ █" {
		t.Fatalf("missing sample should be blank: %q", chart)
	}
	values, plots, err = signalSeries(rows[:1], start, start.Add(time.Minute))
	if err != nil || values[1] != "—" || values[2] != "—" || !math.IsNaN(plots[1][0]) {
		t.Fatal("missing metric appeared measured")
	}
}
