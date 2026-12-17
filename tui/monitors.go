package tui

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/ngavilan-dogfy/datadog-cli/viz"

	tea "github.com/charmbracelet/bubbletea"
)

// ─── shared ──────────────────────────────────────────────────────

type monitorsMsg struct {
	mons  []datadog.Monitor
	muted map[int64][]string // monitor id → active downtime ids
	err   error
}

func fetchMonitors(api API) tea.Cmd {
	return func() tea.Msg {
		mons, err := api.ListMonitors("", 1000)
		if err != nil {
			return monitorsMsg{err: err}
		}
		return monitorsMsg{mons: mons, muted: activeDowntimes(api)}
	}
}

// activeDowntimes maps monitors to the downtimes silencing them now.
func activeDowntimes(api API) map[int64][]string {
	out := map[int64][]string{}
	dts, err := api.ListDowntimes()
	if err != nil {
		return out
	}
	for _, d := range dts {
		a := d.Attributes
		if a.Canceled != nil || (a.Status != "" && a.Status != "active") {
			continue
		}
		if a.MonitorIdentifier != nil && a.MonitorIdentifier.MonitorID != nil {
			id := *a.MonitorIdentifier.MonitorID
			out[id] = append(out[id], d.ID)
		}
	}
	return out
}

func priorityLabel(p *int) string {
	if p == nil || *p <= 0 {
		return "  "
	}
	c := th.muted
	switch *p {
	case 1:
		c = th.red
	case 2:
		c = th.yellow
	}
	return fg(c).Render(fmt.Sprintf("P%d", *p))
}

func monitorKind(t string) string {
	switch t {
	case "query alert", "metric alert":
		return "metric"
	case "log alert":
		return "logs"
	case "trace-analytics alert", "apm alert":
		return "apm"
	case "event-v2 alert", "event alert":
		return "events"
	case "rum alert":
		return "rum"
	case "service check":
		return "check"
	case "synthetics alert":
		return "synthetics"
	case "slo alert":
		return "slo"
	}
	return strings.TrimSuffix(t, " alert")
}

// tagValue finds key:value among tags.
func tagValue(tags []string, key string) string {
	for _, t := range tags {
		if strings.HasPrefix(t, key+":") {
			return t[len(key)+1:]
		}
	}
	return ""
}

// serviceOf guesses a monitor's service from its tags or query.
func serviceOf(m datadog.Monitor) string {
	if s := tagValue(m.Tags, "service"); s != "" {
		return s
	}
	if i := strings.Index(m.Query, "service:"); i >= 0 {
		s := m.Query[i+len("service:"):]
		if j := strings.IndexAny(s, ",} \")"); j >= 0 {
			s = s[:j]
		}
		return s
	}
	return ""
}

// ─── mute ────────────────────────────────────────────────────────

type mutedMsg struct {
	id   int64
	what string
	err  error
}

func newMutePicker(ctx *appCtx, m datadog.Monitor) modal {
	tomorrow9 := time.Date(now().Year(), now().Month(), now().Day()+1, 9, 0, 0, 0, time.Local)
	items := []pickItem{
		{label: ctx.label("For 1 hour", "Una hora"), value: "1h"},
		{label: ctx.label("For 4 hours", "Cuatro horas"), value: "4h"},
		{label: ctx.label("Until tomorrow 09:00", "Hasta mañana a las 09:00"), right: sMuted().Render(tomorrow9.Format("Mon 15:04")), value: "t9"},
		{label: ctx.label("For 1 day", "Un día"), value: "24h"},
		{label: ctx.label("For 1 week", "Una semana"), value: "168h"},
		{label: ctx.label("Until I unmute it", "Hasta que lo reactive"), value: "forever"},
	}
	api, id, name := ctx.api, m.ID, m.Name
	p := newPickList(ctx.label("Mute «", "Silenciar «")+trunc(name, 40)+"»", items, false, func(v string) tea.Cmd {
		return func() tea.Msg {
			var end time.Time
			what := "until you unmute it"
			switch v {
			case "t9":
				end, what = tomorrow9, "until tomorrow 09:00"
			case "forever":
			default:
				d, _ := time.ParseDuration(v)
				end, what = now().Add(d), "for "+viz.FormatSpan(d)
			}
			_, err := api.ScheduleDowntime("*", "Muted from datadog ui", now(), end, &id)
			return mutedMsg{id: id, what: "Muted " + what, err: err}
		}
	})
	p.width = 56
	return p
}

func (c *appCtx) readOnlyToast() tea.Cmd {
	return toast(c.label("Read-only profile: muting is off (read_only in the profile, or DATADOG_READ_ONLY)", "Perfil de solo lectura · No se pueden silenciar ni reactivar monitores"), toastInfo)
}

func cmdUnmute(api API, id int64, downtimes []string) tea.Cmd {
	return func() tea.Msg {
		if len(downtimes) == 0 {
			return mutedMsg{id: id, err: fmt.Errorf("no active downtime silences this monitor")}
		}
		for _, d := range downtimes {
			if err := api.CancelDowntime(d); err != nil {
				return mutedMsg{id: id, err: err}
			}
		}
		return mutedMsg{id: id, what: "Unmuted"}
	}
}

// ─── the list ────────────────────────────────────────────────────

type monitorList struct {
	hit     hitRows
	ctx     *appCtx
	mons    []datadog.Monitor
	muted   map[int64][]string
	err     error
	loading bool
	at      time.Time

	rows    []monRow
	cur     int
	folded  map[string]bool
	filter  string
	editing bool
	w, h    int
}

type monRow struct {
	group string // header row when mon == nil
	count int
	mon   *datadog.Monitor
}

type monTickMsg struct{}

func newMonitors(ctx *appCtx) screen {
	return &monitorList{ctx: ctx, loading: true, folded: map[string]bool{"OK": true}, muted: map[int64][]string{}}
}

func (l *monitorList) Title() string    { return "Monitors" }
func (l *monitorList) Typing() bool     { return l.editing }
func (l *monitorList) SetSize(w, h int) { l.w, l.h = w, h }

func (l *monitorList) Init() tea.Cmd {
	fetch := fetchMonitors(l.ctx.api)
	if l.ctx.monitors != nil && now().Sub(l.ctx.monitorAt) < 30*time.Second {
		snapshot := monitorsMsg{mons: l.ctx.monitors, muted: l.ctx.muted}
		fetch = func() tea.Msg { return snapshot }
	}
	return tea.Batch(fetch, tickFn(time.Minute, func(time.Time) tea.Msg { return monTickMsg{} }))
}

func (l *monitorList) rebuild() {
	terms := queryTerms(l.filter)
	groups := map[string][]*datadog.Monitor{}
	for i := range l.mons {
		m := &l.mons[i]
		if !l.ctx.scope.matches(m.Tags) {
			continue
		}
		if len(terms) > 0 {
			hay := fold(m.Name + " " + strings.Join(m.Tags, " ") + " " + m.Type + " " + monitorState(m.OverallState))
			ok := true
			for _, t := range terms {
				if !strings.Contains(hay, t) {
					ok = false
				}
			}
			if !ok {
				continue
			}
		}
		st := monitorState(m.OverallState)
		groups[st] = append(groups[st], m)
	}
	var names []string
	for g := range groups {
		names = append(names, g)
	}
	sort.Slice(names, func(i, j int) bool {
		ri, rj := stateRank(names[i]), stateRank(names[j])
		if ri != rj {
			return ri < rj
		}
		return names[i] < names[j]
	})
	var cur *datadog.Monitor
	curGroup := ""
	if l.cur < len(l.rows) {
		cur, curGroup = l.rows[l.cur].mon, l.rows[l.cur].group
	}
	l.rows = l.rows[:0]
	for _, g := range names {
		ms := groups[g]
		sort.SliceStable(ms, func(i, j int) bool { return byPriority(*ms[i], *ms[j]) })
		l.rows = append(l.rows, monRow{group: g, count: len(ms)})
		if l.folded[g] && len(terms) == 0 {
			continue
		}
		for _, m := range ms {
			l.rows = append(l.rows, monRow{mon: m})
		}
	}
	l.cur = 0
	for i, r := range l.rows {
		if (cur != nil && r.mon != nil && r.mon.ID == cur.ID) || (cur == nil && r.mon == nil && r.group == curGroup && curGroup != "") {
			l.cur = i
			break
		}
	}
	// Start on the first monitor that needs attention.
	if cur == nil && curGroup == "" && len(l.rows) > 1 {
		l.cur = 1
	}
}

func (l *monitorList) selected() *datadog.Monitor {
	if l.cur < len(l.rows) {
		return l.rows[l.cur].mon
	}
	return nil
}

func (l *monitorList) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case monitorsMsg:
		l.loading = false
		if msg.err != nil {
			l.err = msg.err
			return l, nil
		}
		l.err, l.mons, l.muted, l.at = nil, msg.mons, msg.muted, now()
		l.ctx.monitors = msg.mons
		l.ctx.muted = msg.muted
		l.ctx.monitorAt = l.at
		l.rebuild()
	case rangeChangedMsg:
		l.rebuild()
		return l, nil
	case monTickMsg:
		if l.ctx.active != 2 {
			return l, tickFn(time.Minute, func(time.Time) tea.Msg { return monTickMsg{} })
		}
		return l, tea.Batch(fetchMonitors(l.ctx.api), tickFn(60*time.Second, func(time.Time) tea.Msg { return monTickMsg{} }))
	case mutedMsg:
		if l.ctx.active != 2 {
			l.at = time.Time{}
			return l, nil
		}
		if msg.err != nil {
			return l, toast("Couldn't change the mute: "+msg.err.Error(), toastErr)
		}
		return l, tea.Batch(toast(msg.what, toastOK), fetchMonitors(l.ctx.api))
	case investigatedMsg:
		return l, investigatedToast(msg)
	case tea.MouseMsg:
		if i, ok := l.hit.index(msg); ok && i < len(l.rows) {
			old := l.cur
			l.cur = i
			if !l.editing && (old == i || l.rows[i].mon == nil) {
				return l.Update(tea.KeyMsg{Type: tea.KeyEnter})
			}
		}
		if k, ok := scrollKey(msg); ok && !l.editing {
			return l.Update(k)
		}
	case tea.KeyMsg:
		if l.editing {
			switch msg.String() {
			case "esc":
				l.editing, l.filter = false, ""
			case "enter":
				l.editing = false
			case "backspace":
				if r := []rune(l.filter); len(r) > 0 {
					l.filter = string(r[:len(r)-1])
				}
			default:
				if isPrintable(msg.String()) || msg.String() == " " {
					l.filter += msg.String()
				}
			}
			l.rebuild()
			return l, nil
		}
		switch msg.String() {
		case "/":
			l.editing = true
		case "down", "j":
			l.cur = max(0, min(len(l.rows)-1, l.cur+1))
		case "up", "k":
			l.cur = max(0, l.cur-1)
		case "g", "home":
			l.cur = 0
		case "G", "end":
			l.cur = max(0, len(l.rows)-1)
		case "enter", "l", "right":
			if l.cur >= len(l.rows) {
				return l, nil
			}
			if r := l.rows[l.cur]; r.mon == nil {
				l.folded[r.group] = !l.folded[r.group]
				l.rebuild()
				return l, nil
			}
			return l, push(newMonitorView(l.ctx, l.rows[l.cur].mon.ID))
		case "m", "u":
			if l.ctx.readOnly {
				return l, l.ctx.readOnlyToast()
			}
			m := l.selected()
			switch {
			case m == nil:
			case msg.String() == "m":
				return l, openModal(newMutePicker(l.ctx, *m))
			default:
				return l, cmdUnmute(l.ctx.api, m.ID, l.muted[m.ID])
			}
		case "o":
			if m := l.selected(); m != nil {
				return l, openURL(l.ctx.api.BrowseURL(fmt.Sprintf("/monitors/%d", m.ID)))
			}
			return l, openURL(l.ctx.api.BrowseURL("/monitors/manage"))
		case "C":
			if m := l.selected(); m != nil {
				return l, cmdInvestigate(l.ctx, monitorInvestigation(l.ctx.site, factsOf(*m, nil)))
			}
		case "r":
			l.loading = true
			return l, fetchMonitors(l.ctx.api)
		}
	}
	return l, nil
}

func factsOf(m datadog.Monitor, groups []datadog.MonitorGroup) monitorFacts {
	f := monitorFacts{id: m.ID, name: m.Name, state: monitorState(m.OverallState), query: m.Query, service: serviceOf(m)}
	var th []string
	for _, k := range []string{"critical", "warning"} {
		if v, ok := m.Options.Thresholds[k]; ok && v != nil {
			th = append(th, fmt.Sprintf("%s %v", k, v))
		}
	}
	f.thresholds = strings.Join(th, ", ")
	for _, g := range groups {
		if st := monitorState(g.Status); st != "OK" {
			f.groups = append(f.groups, g.Name+" ("+st+")")
		}
	}
	return f
}

func monitorEntry(c *appCtx, m datadog.Monitor, muted bool) navEntry {
	svc := serviceOf(m)
	if svc == "" {
		svc = monitorKind(m.Type)
	}
	mark := stateMark(m.OverallState)
	if m.Priority != nil {
		mark += " " + priorityLabel(m.Priority)
	}
	if muted {
		mark += " " + secondary(c.label("muted", "silenciado"))
	}
	return navEntry{mark + " " + headline(svc), plainLine(m.Name)}
}

func (l *monitorList) View() string {
	c, g := l.ctx, layoutDesk(l.w, l.h)
	counts := map[string]int{}
	muted := 0
	for _, m := range l.mons {
		if !c.scope.matches(m.Tags) {
			continue
		}
		counts[monitorState(m.OverallState)]++
		if len(l.muted[m.ID]) > 0 {
			muted++
		}
	}
	step := 2
	if g.height >= 30 {
		step = 3
	}
	mutedLabel := c.label("muted", "silenciados")
	if muted == 1 {
		mutedLabel = c.label("muted", "silenciado")
	}
	rail := g.list(&l.hit, c.label("Monitors", "Monitores"), len(l.rows), l.cur, step, func(i int) navEntry {
		row := l.rows[i]
		if row.mon != nil {
			return monitorEntry(c, *row.mon, len(l.muted[row.mon.ID]) > 0)
		}
		arrow := gOpen
		if l.folded[row.group] && l.filter == "" {
			arrow = gClosed
		}
		return navEntry{fg(stateColor(row.group)).Bold(true).Render(arrow + " " + c.state(row.group) + fmt.Sprintf("  %d", row.count)), ""}
	}, secondary(fmt.Sprintf("%d %s", muted, mutedLabel)), secondary(c.label("Updated ", "Actualizado ")+c.ago(l.at)))
	out := blank(g.first())
	var states []string
	for _, s := range []string{"Alert", "Warn", "No Data", "OK"} {
		label := c.state(s)
		if c.es && counts[s] != 1 && (s == "Alert" || s == "Warn") {
			label += "s"
		}
		states = append(states, fg(stateColor(s)).Bold(true).Render(fmt.Sprintf("%d %s", counts[s], label)))
	}
	out = append(out, strings.Join(states, "  "), deskSearch(c, l.filter, l.editing), rule(g.main))
	if l.loading {
		out = append(out, secondary(c.label("Loading monitors…", "Cargando monitores…")))
	}
	if l.err != nil {
		out = append(out, fg(th.red).Render("△ "+plainLine(l.err.Error())))
	}
	if len(l.rows) == 0 && !l.loading && l.err == nil {
		out = append(out, c.label("No matching monitors.", "Sin monitores para este filtro."))
	}
	if m := l.selected(); m != nil {
		label := c.state(m.OverallState)
		if len(l.muted[m.ID]) > 0 {
			label += " · " + c.label("muted", "silenciado")
		}
		out = append(out, "", highlight(plainLine(m.Name), queryTerms(l.filter), sBold(), fg(th.cyan).Bold(true)), fg(stateColor(m.OverallState)).Render(label)+"  "+priorityLabel(m.Priority)+"  "+secondary(fmt.Sprintf("#%d · %s", m.ID, monitorKind(m.Type))))
		out = append(out, "")
		var indicators []navEntry
		for _, key := range []string{"critical", "warning"} {
			if val, ok := m.Options.Thresholds[key]; ok {
				title := key
				clr := th.red
				if key == "warning" {
					title = c.label("Warning", "Aviso")
					clr = th.yellow
				} else {
					title = c.label("Critical", "Crítico")
				}
				indicators = append(indicators, navEntry{title, fg(clr).Bold(true).Render(fmt.Sprint(val))})
			}
		}
		indicators = append(indicators, navEntry{c.label("Service", "Servicio"), fg(th.cyan).Render(orDash(serviceOf(*m)))}, navEntry{c.label("Team", "Equipo"), headline(orDash(tagValue(m.Tags, "team")))})
		out = append(out, deskSummary(g.main, indicators...)...)
		out = append(out, "", accentText(c.label("Query", "Consulta")), rule(g.main))
		for _, line := range wrapPlain(plainLine(m.Query), g.main) {
			out = append(out, fg(th.cyan).Render(line))
		}
		message := cleanMonitorMessage(m.Message, m.OverallState, m.Priority)
		if message != "" {
			out = append(out, "", accentText(c.label("Message", "Mensaje")), rule(g.main))
			out = append(out, noteLines(message, g.main, max(1, g.height-len(out)))...)
		}
	} else if l.cur >= 0 && l.cur < len(l.rows) {
		group := l.rows[l.cur].group
		out = append(out, "", headline(c.state(group))+"  "+secondary(c.label("Enter to fold / expand", "Intro para plegar o desplegar")), "")
		if !l.folded[group] || l.filter != "" {
			for _, r := range l.rows {
				if r.mon != nil && monitorState(r.mon.OverallState) == group {
					out = append(out, stateMark(group)+" "+r.mon.Name)
				}
			}
		}
	}
	return g.body(rail, out)
}

func (l *monitorList) Hints() []hint {
	return []hint{{"⏎", "open"}, {"/", "filter"}, {"m", "mute"}, {"u", "unmute"}, {"C", "investigate"}, {"o", "browser"}}
}

// ─── one monitor ─────────────────────────────────────────────────

type monitorView struct {
	ctx     *appCtx
	id      int64
	mon     *datadog.Monitor
	groups  []datadog.MonitorGroup
	muted   []string
	chart   *widgetData
	mc      *monitorChart
	err     error
	loading bool
	scroll  int
	w, h    int
}

type monitorDetailMsg struct {
	id     int64
	mon    *datadog.Monitor
	groups []datadog.MonitorGroup
	muted  []string
	chart  *widgetData
	err    error
}

func newMonitorView(ctx *appCtx, id int64) screen {
	return &monitorView{ctx: ctx, id: id, loading: true}
}

func (v *monitorView) Title() string {
	if v.mon != nil {
		return trunc(v.mon.Name, 40)
	}
	return fmt.Sprintf("Monitor %d", v.id)
}

func (v *monitorView) SetSize(w, h int) { v.w, v.h = w, h }

func (v *monitorView) Init() tea.Cmd { return v.load() }

func (v *monitorView) load() tea.Cmd {
	api, id, tr, w := v.ctx.api, v.id, v.ctx.tr, v.w
	return func() tea.Msg {
		m, err := api.GetMonitor(id)
		if err != nil {
			return monitorDetailMsg{id: id, err: err}
		}
		msg := monitorDetailMsg{id: id, mon: m}
		if groups, err := api.GetMonitorGroups(id); err == nil {
			msg.groups = groups
		}
		msg.muted = activeDowntimes(api)[id]
		if mc := parseMonitorQuery(m.Query, m.Options.Thresholds); mc != nil {
			msg.chart = monitorChartData(api, mc, tr, max(40, w))
		}
		return msg
	}
}

// monitorChartData fetches what the monitor watches over the time range.
func monitorChartData(api API, mc *monitorChart, tr timeRange, cols int) *widgetData {
	from, to := tr.bounds()
	if mc.events != nil {
		def := map[string]any{"requests": []any{map[string]any{
			"queries":      []any{mc.events},
			"formulas":     []any{map[string]any{"formula": "a"}},
			"display_type": "bars",
		}}}
		return fetchTimeseries(api, def, nil, from, to, cols)
	}
	d := &widgetData{}
	res, err := api.QueryMetrics(mc.metric, from/1000, to/1000)
	if err != nil {
		d.err = err
		return d
	}
	pal := uiSeries()
	for i, s := range res.Series {
		pts := make([]viz.Point, 0, len(s.Pointlist))
		for _, p := range s.Pointlist {
			if len(p) == 2 {
				pts = append(pts, viz.Point{T: int64(p[0]), V: p[1]})
			}
		}
		name := s.Scope
		if name == "" || name == "*" {
			name = s.DisplayName
		}
		d.series = append(d.series, viz.Series{Name: name, Color: pal[i%len(pal)], Points: pts})
		if i == 0 && len(s.Unit) > 0 && s.Unit[0].Name != "" {
			u := s.Unit[0]
			d.unit = viz.Unit{Family: u.Family, Name: u.Name, Short: u.ShortName, Scale: u.ScaleFactor}
		}
	}
	return d
}

func (v *monitorView) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case monitorDetailMsg:
		if msg.id != v.id {
			return v, nil
		}
		v.loading = false
		v.err = msg.err
		if msg.mon != nil {
			v.mon, v.groups, v.muted, v.chart = msg.mon, msg.groups, msg.muted, msg.chart
			v.mc = parseMonitorQuery(msg.mon.Query, msg.mon.Options.Thresholds)
		}
	case rangeChangedMsg:
		v.loading = true
		return v, v.load()
	case mutedMsg:
		if msg.id == v.id && msg.err == nil {
			return v, v.load()
		}
	case investigatedMsg:
		return v, investigatedToast(msg)
	case tea.KeyMsg:
		switch msg.String() {
		case "down", "j":
			v.scroll++
		case "up", "k":
			v.scroll = max(0, v.scroll-1)
		case "r":
			v.loading = true
			return v, v.load()
		case "o":
			return v, openURL(v.ctx.api.BrowseURL(fmt.Sprintf("/monitors/%d", v.id)))
		case "m":
			if v.ctx.readOnly {
				return v, v.ctx.readOnlyToast()
			}
			if v.mon != nil {
				return v, openModal(newMutePicker(v.ctx, *v.mon))
			}
		case "u":
			if v.ctx.readOnly {
				return v, v.ctx.readOnlyToast()
			}
			return v, cmdUnmute(v.ctx.api, v.id, v.muted)
		case "C":
			if v.mon != nil {
				return v, cmdInvestigate(v.ctx, monitorInvestigation(v.ctx.site, factsOf(*v.mon, v.groups)))
			}
		}
	}
	return v, nil
}

func (v *monitorView) View() string {
	c, g := v.ctx, layoutDesk(v.w, v.h)
	if v.mon == nil {
		if v.err != nil {
			return noData(g, "△ "+v.err.Error())
		}
		return noData(g, c.label("Loading monitor…", "Cargando monitor…"))
	}
	m := v.mon
	st := monitorState(m.OverallState)
	status := stateMark(st) + " " + fg(stateColor(st)).Bold(true).Render(c.state(st)) + "  " + priorityLabel(m.Priority)
	if len(v.muted) > 0 {
		status += " " + secondary(c.label("muted", "silenciado"))
	}
	left := blank(g.first())
	left = append(left, "  "+sectionTitle(c.label("Monitor", "Monitor")), "", "  "+status, "  "+secondary(fmt.Sprintf("#%d · %s", m.ID, monitorKind(m.Type))), "")
	for _, name := range []string{"service", "team", "env"} {
		value := tagValue(m.Tags, name)
		if name == "service" {
			value = serviceOf(*m)
		}
		if value != "" {
			left = append(left, "  "+secondary(map[string]string{"service": c.label("Service", "Servicio"), "team": c.label("Team", "Equipo"), "env": c.label("Environment", "Entorno")}[name]), "  "+headline(value), "")
		}
	}
	if len(v.groups) > 1 {
		left = append(left, "  "+rule(g.rail-4))
		left = append(left, v.groupLines(g.rail)...)
	}
	var body []string
	chartH := max(5, min(14, g.height/3))
	switch {
	case v.mc == nil:
		body = append(body, secondary(c.label("No chart for this type · o opens Datadog", "Sin gráfica para este tipo · o abre Datadog")))
	case v.chart == nil:
		body = append(body, secondary(c.label("Loading chart…", "Cargando gráfica…")))
	case v.chart.err != nil:
		body = append(body, fg(th.red).Render(plainLine(v.chart.err.Error())))
	default:
		var markers []viz.Marker
		var captions []string
		if v.mc.critical != nil {
			label := c.label("critical", "crítico")
			markers = append(markers, viz.Marker{Value: *v.mc.critical, Color: th.red, Label: label})
			captions = append(captions, fg(th.red).Render("╌ "+label+" "+viz.Format(*v.mc.critical, v.chart.unit)))
		}
		if v.mc.warning != nil {
			label := c.label("warning", "aviso")
			markers = append(markers, viz.Marker{Value: *v.mc.warning, Color: th.yellow, Label: label})
			captions = append(captions, fg(th.yellow).Render("╌ "+label+" "+viz.Format(*v.mc.warning, v.chart.unit)))
		}
		graph := viz.Chart{Width: g.main, Height: chartH, Series: v.chart.series, Kind: v.chart.kind, Style: c.style, Unit: v.chart.unit, Markers: markers, FitMarkers: true, Cursor: -1, Axis: th.muted}
		graph.From, graph.To = c.tr.bounds()
		body = append(body, graph.Render()...)
		if v.mc.window != "" {
			captions = append(captions, secondary(strings.TrimPrefix(v.mc.window, "last_")))
		}
		body = append(body, strings.Join(captions, "   "))
	}
	body = append(body, "")
	body = append(body, v.detailLines(g.main)...)
	if len(m.Tags) > 0 {
		body = append(body, "", accentText(c.label("Tags", "Etiquetas")), rule(g.main))
		body = append(body, wrapPlain(strings.Join(m.Tags, "   "), g.main)...)
	}
	if len(v.groups) > 1 && (g.rail == 0 || len(left) > g.height) {
		body = append(body, v.groupLines(g.main)...)
	}
	out := blank(g.first())
	out = append(out, headline(plainLine(m.Name)))
	if g.rail == 0 {
		out = append(out, status)
	}
	out = append(out, rule(g.main))
	v.scroll = min(max(0, v.scroll), max(0, len(body)-max(1, g.height-len(out))))
	out = append(out, body[v.scroll:]...)
	return g.body(left, out)
}

func (v *monitorView) detailLines(width int) []string {
	m := v.mon
	var out []string
	out = append(out, accentText(v.ctx.label("Query", "Consulta")), rule(width))
	for _, l := range wrapPlain(m.Query, width-4) {
		out = append(out, fg(th.cyan).Render(l))
	}
	out = append(out, "", accentText(v.ctx.label("Message", "Mensaje")), rule(width))
	msg := cleanMonitorMessage(m.Message, m.OverallState, m.Priority)
	if msg == "" {
		out = append(out, "    "+sMuted().Render("(none)"))
	}
	for _, l := range noteLines(msg, width-2, 40) {
		out = append(out, l)
	}
	return out
}

var reTemplateTag = regexp.MustCompile(`\{\{\s*([#/^])\s*([a-z_]+)([^}]*)\}\}`)

// cleanMonitorMessage shows the message as it reads in the current state:
// {{#is_alert}} text when alerting, {{#is_warning}} text when warning, and
// so on; conditions it can't judge (is_match…) keep their text. When
// nothing is left (an OK monitor whose message only speaks of alerts),
// every block shows instead. @handles are kept: they say who gets paged.
func cleanMonitorMessage(s, state string, priority *int) string {
	if out := tidyMessage(renderConditionals(s, state, priority)); out != "" {
		return out
	}
	return tidyMessage(reTemplateTag.ReplaceAllString(s, ""))
}

func renderConditionals(s, state string, priority *int) string {
	state = monitorState(state)
	holds := func(name, args string) bool {
		switch name {
		case "is_alert":
			return state == "Alert"
		case "is_warning", "is_alert_to_warning":
			return state == "Warn"
		case "is_no_data":
			return state == "No Data"
		case "is_recovery", "is_alert_recovery", "is_warning_recovery", "is_no_data_recovery":
			return state == "OK"
		case "is_renotify", "is_warning_to_alert":
			return false
		case "is_priority":
			p := strings.Trim(strings.TrimSpace(args), `'"`)
			return priority != nil && strings.EqualFold(p, fmt.Sprintf("P%d", *priority))
		}
		return true // is_match, is_exact_match…: depends on the group
	}
	var out []string
	var stack []bool
	visible := func() bool {
		for _, v := range stack {
			if !v {
				return false
			}
		}
		return true
	}
	// Line by line, so a line that only held hidden template disappears
	// instead of leaving a gap; blank lines stay where they're visible.
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) == "" {
			if visible() {
				out = append(out, "")
			}
			continue
		}
		var b strings.Builder
		last := 0
		for _, m := range reTemplateTag.FindAllStringSubmatchIndex(line, -1) {
			if visible() {
				b.WriteString(line[last:m[0]])
			}
			last = m[1]
			kind, name, args := line[m[2]:m[3]], line[m[4]:m[5]], line[m[6]:m[7]]
			switch kind {
			case "#":
				stack = append(stack, holds(name, args))
			case "^":
				stack = append(stack, !holds(name, args))
			case "/":
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
			}
		}
		if visible() {
			b.WriteString(line[last:])
		}
		if strings.TrimSpace(b.String()) != "" {
			out = append(out, b.String())
		}
	}
	return strings.Join(out, "\n")
}

func tidyMessage(s string) string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" || (len(lines) > 0 && lines[len(lines)-1] != "") {
			lines = append(lines, strings.TrimRight(l, " "))
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func (v *monitorView) groupLines(width int) []string {
	if len(v.groups) <= 1 {
		return nil
	}
	gs := append([]datadog.MonitorGroup(nil), v.groups...)
	sort.SliceStable(gs, func(i, j int) bool {
		if stateRank(gs[i].Status) != stateRank(gs[j].Status) {
			return stateRank(gs[i].Status) < stateRank(gs[j].Status)
		}
		return gs[i].Name < gs[j].Name
	})
	out := []string{"  " + sBold().Render(fmt.Sprintf("%s  %d", v.ctx.label("Groups", "Grupos"), len(gs)))}
	for i, g := range gs {
		if i == 30 {
			out = append(out, sMuted().Render(fmt.Sprintf("    … %d more", len(gs)-30)))
			break
		}
		when := ""
		if g.LastTriggeredTS > 0 {
			when = sMuted().Render(age(time.Unix(g.LastTriggeredTS, 0)))
		}
		out = append(out, "  "+stateIcon(g.Status)+" "+fit(g.Name, max(10, width-12))+" "+fitRight(when, 5))
	}
	return out
}

func (v *monitorView) Hints() []hint {
	return []hint{{"m", "mute"}, {"u", "unmute"}, {"C", "investigate"}, {"o", "browser"}, {"r", "refresh"}, {"esc", "back"}}
}

// byPriority orders monitors P1 first (no priority last), then by name.
func byPriority(a, b datadog.Monitor) bool {
	pa, pb := 9, 9
	if a.Priority != nil && *a.Priority > 0 {
		pa = *a.Priority
	}
	if b.Priority != nil && *b.Priority > 0 {
		pb = *b.Priority
	}
	if pa != pb {
		return pa < pb
	}
	return a.Name < b.Name
}
