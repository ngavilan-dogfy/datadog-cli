package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/ngavilan-dogfy/datadog-cli/viz"

	tea "github.com/charmbracelet/bubbletea"
)

// home ("Now") answers "is anything wrong right now?" in one screen: what's
// alerting, incidents, SLOs at risk, which services log errors, and what
// changed recently. Everything loads in parallel; enter opens the monitor.

type home struct {
	hit     hitRows
	cancel  context.CancelFunc
	gen     int
	ctx     *appCtx
	data    *homeData
	loading bool
	cur     int
	w, h    int
}

type homeData struct {
	gen       int
	at        time.Time
	mons      []datadog.Monitor
	muted     map[int64][]string
	monErr    error
	incidents []datadog.IncidentData
	incErr    error
	slos      []datadog.SLO
	sloErr    error
	errsBySvc []scalarRow
	errTotal  float64
	logErr    error
	events    []datadog.Event
	evErr     error
}

type homeMsg struct{ d *homeData }
type homeTickMsg struct{}

func newHome(ctx *appCtx) screen { return &home{ctx: ctx, loading: true} }

func (h *home) Title() string     { return "Now" }
func (h *home) SetSize(w, hh int) { h.w, h.h = w, hh }

func (h *home) Init() tea.Cmd {
	d := time.Minute
	if h.ctx.onCall {
		d = 15 * time.Second
	}
	return tea.Batch(h.load(), tickFn(d, func(time.Time) tea.Msg { return homeTickMsg{} }))
}

func (h *home) load() tea.Cmd {
	h.gen++
	api, gen := scopedAPI(h.ctx.api, &h.cancel), h.gen
	scope := h.ctx.scope
	return func() tea.Msg {
		d := &homeData{at: now(), gen: gen}
		var wg sync.WaitGroup
		run := func(fn func()) {
			wg.Add(1)
			go func() { defer wg.Done(); fn() }()
		}
		run(func() {
			d.mons, d.monErr = api.ListMonitors("", 1000)
			d.muted = activeDowntimes(api)
		})
		run(func() { d.incidents, d.incErr = api.ListIncidents() })
		run(func() { d.slos, d.sloErr = api.ListSLOs("") })
		run(func() {
			res, err := api.AggregateLogs(scope.logs("status:error"), "now-15m", "now", []string{"service"}, 8)
			if err != nil {
				d.logErr = err
				return
			}
			for _, b := range res.Data.Buckets {
				n := 0.0
				for _, v := range b.Computes {
					n = num(v)
				}
				d.errTotal += n
				d.errsBySvc = append(d.errsBySvc, scalarRow{label: b.By["service"], value: n})
			}
			sort.SliceStable(d.errsBySvc, func(i, j int) bool { return d.errsBySvc[i].value > d.errsBySvc[j].value })
		})
		run(func() {
			end := now()
			d.events, d.evErr = api.ListEvents(end.Add(-6*time.Hour).Unix(), end.Unix(), "")
		})
		wg.Wait()
		return homeMsg{d}
	}
}

// attention lists monitors that aren't OK, worst first.
func (h *home) attention() []datadog.Monitor {
	if h.data == nil {
		return nil
	}
	var out []datadog.Monitor
	for _, m := range h.data.mons {
		if h.ctx.scope.matches(m.Tags) && stateRank(m.OverallState) < 3 {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if stateRank(out[i].OverallState) != stateRank(out[j].OverallState) {
			return stateRank(out[i].OverallState) < stateRank(out[j].OverallState)
		}
		return byPriority(out[i], out[j])
	})
	return out
}

func (h *home) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case homeMsg:
		if msg.d.gen != 0 && msg.d.gen != h.gen {
			return h, nil
		}
		h.data, h.loading = msg.d, false
		if msg.d.mons != nil {
			h.ctx.monitors = msg.d.mons
			h.ctx.muted = msg.d.muted
			h.ctx.monitorAt = msg.d.at
		}
	case rangeChangedMsg:
		return h, h.load()
	case homeTickMsg:
		if h.ctx.active != 0 {
			return h, tickFn(time.Minute, func(time.Time) tea.Msg { return homeTickMsg{} })
		}
		interval := time.Minute
		if h.ctx.onCall && h.data != nil && h.data.monErr == nil {
			interval = 15 * time.Second
		}
		return h, tea.Batch(h.load(), tickFn(interval, func(time.Time) tea.Msg { return homeTickMsg{} }))
	case mutedMsg:
		if h.ctx.active != 0 {
			h.data = nil
			return h, nil
		}
		if msg.err == nil {
			return h, h.load()
		}
	case investigatedMsg:
		return h, investigatedToast(msg)
	case tea.MouseMsg:
		if idx, ok := h.hit.index(msg); ok {
			h.cur = idx
			return h, nil
		}
		if key, ok := scrollKey(msg); ok {
			return h.Update(key)
		}
	case tea.KeyMsg:
		att := h.attention()
		switch msg.String() {
		case "down", "j":
			h.cur = max(0, min(len(att)-1, h.cur+1))
		case "up", "k":
			h.cur = max(0, h.cur-1)
		case "enter", "l":
			if h.cur >= 0 && h.cur < len(att) {
				return h, push(newMonitorView(h.ctx, att[h.cur].ID))
			}
		case "m":
			if h.ctx.readOnly {
				return h, h.ctx.readOnlyToast()
			}
			if h.cur >= 0 && h.cur < len(att) {
				return h, openModal(newMutePicker(h.ctx, att[h.cur]))
			}
		case "C":
			if h.cur >= 0 && h.cur < len(att) {
				return h, cmdInvestigate(h.ctx, monitorInvestigation(h.ctx.site, factsOf(att[h.cur], nil)))
			}
		case "r":
			h.loading = true
			return h, h.load()
		case "e":
			return h, switchTab(3)
		}
	}
	return h, nil
}

func (h *home) View() string {
	c, d, g := h.ctx, h.data, layoutDesk(h.w, h.h)
	if d == nil {
		return noData(g, spinnerFrames[c.spin%len(spinnerFrames)]+" "+c.label("Checking signals…", "Consultando señales…"))
	}
	counts := map[string]int{}
	for _, m := range d.mons {
		if c.scope.matches(m.Tags) {
			counts[monitorState(m.OverallState)]++
		}
	}
	active, risk := 0, 0
	for _, i := range d.incidents {
		if !strings.EqualFold(i.Attributes.Status, "resolved") {
			active++
		}
	}
	for _, s := range d.slos {
		if !c.scope.matches(s.Tags) {
			continue
		}
		for _, st := range s.OverallStatus {
			if st.Status == "WARNING" || st.Status == "BREACHED" {
				risk++
				break
			}
		}
	}
	att := h.attention()
	h.cur = max(0, min(h.cur, len(att)-1))
	title := c.label("Every monitor is OK", "Todos los monitores están en orden")
	if d.monErr != nil {
		title = c.label("Monitors unavailable", "Monitores no disponibles")
	}
	if len(att) > 0 {
		title = plainLine(att[h.cur].Name)
	}
	status := fg(th.green).Render("● " + c.label("Updated ", "Actualizado ") + c.ago(d.at))
	if now().Sub(d.at) > 2*time.Minute || d.monErr != nil || d.logErr != nil || d.incErr != nil || d.sloErr != nil || d.evErr != nil {
		status = fg(th.yellow).Render("△ " + c.label("Stale / partial", "Parcial o antiguo"))
	}
	if h.loading {
		status = secondary(c.label("Refreshing…", "Actualizando…"))
	}
	step := 3
	if g.height < 22 {
		step = 2
	}
	rail := g.list(&h.hit, c.label("Needs attention", "Prioridades"), len(att), h.cur, step, func(i int) navEntry {
		return monitorEntry(c, att[i], len(d.muted[att[i].ID]) > 0)
	}, sectionTitle(c.label("Coverage", "Cobertura")), status)
	counter := func(name string, n float64, clr lipglossColor, err error) navEntry {
		val := viz.Format(n, viz.Unit{})
		if n == 0 {
			clr = th.green
		}
		if err != nil {
			val = "—"
			clr = th.muted
		}
		return navEntry{name, fg(clr).Bold(true).Render(val)}
	}
	lines := blank(g.first())
	lines = append(lines, g.headline(title, ""), "")
	summary := []navEntry{counter(c.label("Alerting", "Alertas"), float64(counts["Alert"]), th.red, d.monErr), counter(c.label("Warning", "Avisos"), float64(counts["Warn"]), th.yellow, d.monErr),
		counter(c.label("No data", "Sin datos"), float64(counts["No Data"]), th.accent, d.monErr), counter(c.label("Incidents", "Incidentes"), float64(active), th.red, d.incErr),
		counter(c.label("SLOs at risk", "SLO en riesgo"), float64(risk), th.yellow, d.sloErr), counter(c.label("Error logs", "Logs de error"), d.errTotal, th.red, d.logErr)}
	if g.main >= 84 {
		lines = append(lines, deskSummary(g.main, summary...)...)
	} else {
		lines = append(lines, deskSummary(g.main, summary[:3]...)...)
		if g.height >= 23 {
			lines = append(lines, "")
		}
		lines = append(lines, deskSummary(g.main, summary[3:]...)...)
	}
	if g.height >= 23 {
		lines = append(lines, "")
	}
	lines = append(lines, spread(accentText(c.label("Errors by service", "Errores por servicio")), secondary("15 min"), g.main), rule(g.main))
	switch {
	case d.logErr != nil:
		lines = append(lines, fg(th.red).Render(plainLine(d.logErr.Error())))
	case len(d.errsBySvc) == 0:
		lines = append(lines, fg(th.green).Render("● "+c.label("No error logs", "Sin logs de error")))
	default:
		nameW := min(24, max(9, g.main/4))
		maxV := d.errsBySvc[0].value
		for i, r := range d.errsBySvc {
			if i >= max(2, min(8, (g.height-len(summary)-5)/2)) {
				break
			}
			name := r.label
			if name == "" {
				name = c.label("(no service)", "(sin servicio)")
			}
			lines = append(lines, fit(name, nameW)+" "+strings.ReplaceAll(viz.HBar(r.value, maxV, max(1, g.main-nameW-10), th.red), "█", "▆")+fitRight(viz.Format(r.value, viz.Unit{}), 8))
		}
	}
	if g.height-len(lines) >= 4 {
		lines = append(lines, "", spread(accentText(c.label("Recent events", "Eventos recientes")), secondary("6 h"), g.main), rule(g.main))
		if d.evErr != nil {
			lines = append(lines, fg(th.red).Render(plainLine(d.evErr.Error())))
		}
		for _, e := range groupEvents(d.events) {
			if len(lines) >= g.height {
				break
			}
			clr := th.cyan
			if e.alertType == "error" {
				clr = th.red
			} else if e.alertType == "warning" {
				clr = th.yellow
			}
			label := e.title
			if e.count > 1 {
				label = fmt.Sprintf("%d × %s", e.count, e.pattern)
			}
			lines = append(lines, secondary(fitRight(c.ago(time.Unix(e.latest, 0)), 5))+"  "+fg(clr).Render("●")+" "+plainLine(label))
		}
	}
	return g.body(rail, lines)
}

func (h *home) Hints() []hint {
	return []hint{{"⏎", "open"}, {"m", "mute"}, {"C", "investigate"}, {"e", "error logs"}, {"r", "refresh"}}
}

type eventGroup struct {
	title, pattern, source, alertType string
	count                             int
	latest                            int64
}

// groupEvents folds events that differ only in their middle words, newest
// group first: integrations can post dozens of near-identical events.
func groupEvents(evs []datadog.Event) []eventGroup {
	var groups []*eventGroup
	byKey := map[string]*eventGroup{}
	sorted := append([]datadog.Event(nil), evs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].DateHappened > sorted[j].DateHappened })
	for _, e := range sorted {
		words := strings.Fields(e.Title)
		key, pattern := e.Source+"|"+e.Title, strings.Join(words, " ")
		if len(words) >= 4 {
			tail := strings.Join(words[len(words)-2:], " ")
			key = e.Source + "|" + words[0] + "|" + tail
			pattern = words[0] + " " + gEllipsis + " " + tail
		}
		if g, ok := byKey[key]; ok {
			g.count++
			continue
		}
		g := &eventGroup{title: strings.Join(words, " "), pattern: pattern, source: e.Source, alertType: e.AlertType, count: 1, latest: e.DateHappened}
		byKey[key] = g
		groups = append(groups, g)
	}
	out := make([]eventGroup, len(groups))
	for i, g := range groups {
		out[i] = *g
	}
	return out
}
