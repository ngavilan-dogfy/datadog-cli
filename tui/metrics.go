package tui

import (
	"context"
	"math"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/viz"

	tea "github.com/charmbracelet/bubbletea"
)

// metricsView explores one metric query: type a metric (names complete as
// you type), see it across the time range, read values under a cursor,
// change the aggregation or the grouping with a key.
type metricsView struct {
	hit                   hitRows
	seriesIdx, presetIdx  int
	cancel, suggestCancel context.CancelFunc
	ctx                   *appCtx
	query                 string
	draft                 string
	editing               bool
	sugg                  []string
	suggCur               int
	suggGen               int
	data                  *widgetData
	loading               bool
	gen                   int
	cursor                int
	w, h                  int
}

type metricsDataMsg struct {
	gen int
	d   *widgetData
}

type metricSuggestMsg struct {
	gen   int
	names []string
}

func newMetrics(ctx *appCtx, q string) screen {
	v := &metricsView{ctx: ctx, query: q, cursor: -1}
	if q == "" {
		v.editing = true
	}
	return v
}

func (v *metricsView) Title() string    { return "Metrics" }
func (v *metricsView) Typing() bool     { return v.editing }
func (v *metricsView) SetSize(w, h int) { v.w, v.h = w, h }

func (v *metricsView) Init() tea.Cmd {
	if v.query == "" {
		return nil
	}
	return v.run()
}

func (v *metricsView) run() tea.Cmd {
	v.gen++
	v.loading = true
	v.data = nil
	api, q, gen, tr := scopedAPI(v.ctx.api, &v.cancel), v.ctx.scope.metric(v.query), v.gen, v.ctx.tr
	v.ctx.remember("metrics", v.query, false)
	return func() tea.Msg {
		from, to := tr.bounds()
		d := &widgetData{}
		res, err := api.QueryMetrics(q, from/1000, to/1000)
		if err != nil {
			d.err = err
			return metricsDataMsg{gen, d}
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
				name = s.Expression
			}
			if name == "" || name == q {
				if term := strings.IndexByte(q, '{'); term > 0 {
					name = q[:term]
				} else {
					name = q
				}
			}
			d.series = append(d.series, viz.Series{Name: name, Color: pal[i%len(pal)], Points: pts})
			if d.unit == (viz.Unit{}) && len(s.Unit) > 0 && s.Unit[0].Name != "" {
				u := s.Unit[0]
				d.unit = viz.Unit{Family: u.Family, Name: u.Name, Short: u.ShortName, Scale: u.ScaleFactor}
			}
		}
		return metricsDataMsg{gen, d}
	}
}

// suggest completes the metric name being typed.
func (v *metricsView) suggest() tea.Cmd {
	if v.suggestCancel != nil {
		v.suggestCancel()
	}
	v.suggGen++
	v.sugg, v.suggCur = nil, 0
	word := metricWord(v.draft)
	if len(word) < 2 {
		return nil
	}
	api, gen := scopedAPI(v.ctx.api, &v.suggestCancel), v.suggGen
	return tickFn(250*time.Millisecond, func(time.Time) tea.Msg {
		names, _ := api.SearchMetrics(word)
		return metricSuggestMsg{gen, names}
	})
}

var reMetricWord = regexp.MustCompile(`([a-zA-Z0-9_.]+)$`)

// metricWord is the metric name at the end of the draft ("avg:sys" → "sys").
func metricWord(s string) string {
	if strings.ContainsAny(s, "{(") && !strings.HasSuffix(s, ":") {
		if i := strings.LastIndexAny(s, "{}()"); i >= 0 && s[i] != ')' {
			return "" // typing a scope or a function argument
		}
	}
	m := reMetricWord.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	return m[1]
}

// completeWith puts a metric name in place of the word being typed, adding
// avg: and {*} when the query had neither.
func completeWith(draft, name string) string {
	word := metricWord(draft)
	q := strings.TrimSuffix(draft, word) + name
	if !strings.Contains(q, ":") {
		q = "avg:" + q
	}
	if !strings.Contains(q, "{") {
		q += "{*}"
	}
	return q
}

var reAggr = regexp.MustCompile(`^(avg|sum|min|max):`)

// cycleAggregation rotates the space aggregator: avg → sum → min → max.
func cycleAggregation(q string) string {
	order := []string{"avg", "sum", "min", "max"}
	m := reAggr.FindStringSubmatch(q)
	if m == nil {
		return "sum:" + q
	}
	for i, a := range order {
		if a == m[1] {
			return order[(i+1)%len(order)] + ":" + q[len(m[0]):]
		}
	}
	return q
}

var reByClause = regexp.MustCompile(`\s+by\s+\{[^}]*\}`)

// setGroupBy replaces (or removes, for "") the "by {tag}" clause.
func setGroupBy(q, tag string) string {
	q = reByClause.ReplaceAllString(q, "")
	if tag == "" {
		return q
	}
	// Before .as_count()/.rollup() and friends.
	if i := strings.Index(q, "}."); i >= 0 {
		return q[:i+1] + " by {" + tag + "}" + q[i+1:]
	}
	return q + " by {" + tag + "}"
}

func (v *metricsView) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case metricsDataMsg:
		if msg.gen == v.gen {
			v.data, v.loading = msg.d, false
			if v.cursor < 0 && v.data.err == nil {
				v.cursor = max(0, v.w*3/4)
			}
		}
	case metricSuggestMsg:
		if msg.gen == v.suggGen && v.editing {
			v.sugg, v.suggCur = msg.names, 0
			if len(v.sugg) > 8 {
				v.sugg = v.sugg[:8]
			}
		}
	case rangeChangedMsg:
		if v.query != "" {
			return v, v.run()
		}
	case tea.MouseMsg:
		if i, ok := v.hit.index(msg); ok {
			if v.editing || v.query == "" {
				if len(v.sugg) > 0 && i < len(v.sugg) {
					v.suggCur = i
					return v.editKey(tea.KeyMsg{Type: tea.KeyTab})
				}
				return v, v.applyPreset(i)
			}
			v.seriesIdx = i
		}
		if k, ok := scrollKey(msg); ok {
			return v.Update(k)
		}
	case tea.KeyMsg:
		if v.editing {
			return v.editKey(msg)
		}
		switch msg.String() {
		case "up", "k", "down", "j":
			delta := 1
			if msg.String() == "up" || msg.String() == "k" {
				delta = -1
			}
			if v.query == "" {
				v.presetIdx = max(0, min(len(v.presets())-1, v.presetIdx+delta))
			} else if v.data != nil {
				v.seriesIdx = max(0, min(len(v.data.series)-1, v.seriesIdx+delta))
			}
		case "/", "e", "enter":
			if msg.String() == "enter" && v.query == "" {
				return v, v.applyPreset(v.presetIdx)
			}
			v.editing, v.draft, v.sugg = true, v.query, nil
		case "left", "h":
			v.cursor = max(0, v.cursor-1)
		case "right", "l":
			v.cursor = min(v.w, v.cursor+1)
		case "H":
			v.cursor = max(0, v.cursor-10)
		case "L":
			v.cursor = min(v.w, v.cursor+10)
		case "a":
			if v.query != "" {
				v.query = cycleAggregation(v.query)
				return v, v.run()
			}
		case "b":
			if v.query != "" {
				return v, openModal(newGroupByPicker(v))
			}
		case "r":
			if v.query != "" {
				return v, v.run()
			}
		case "o":
			if v.query != "" {
				return v, openURL(v.ctx.api.BrowseURL("/metric/explorer?exp_metric=" + url.QueryEscape(v.query)))
			}
		}
	}
	return v, nil
}

func (v *metricsView) editKey(k tea.KeyMsg) (screen, tea.Cmd) {
	switch k.String() {
	case "esc":
		v.editing, v.sugg = false, nil
		return v, nil
	case "enter":
		if strings.TrimSpace(v.draft) == "" {
			return v, v.applyPreset(v.presetIdx)
		}
		if len(v.sugg) > 0 && metricWord(v.draft) != "" && !strings.Contains(v.draft, "{") {
			v.draft = completeWith(v.draft, v.sugg[v.suggCur])
		}
		v.query = strings.TrimSpace(v.draft)
		if v.query == "" {
			return v, nil
		}
		v.editing, v.sugg = false, nil
		return v, v.run()
	case "tab":
		if len(v.sugg) > 0 {
			v.draft = completeWith(v.draft, v.sugg[v.suggCur])
			v.sugg = nil
		}
		return v, nil
	case "down", "ctrl+n":
		if len(v.sugg) == 0 {
			v.presetIdx = min(v.presetIdx+1, len(v.presets())-1)
			return v, nil
		}
		v.suggCur = max(0, min(len(v.sugg)-1, v.suggCur+1))
		return v, nil
	case "up", "ctrl+p":
		if len(v.sugg) == 0 {
			v.presetIdx = max(0, v.presetIdx-1)
			return v, nil
		}
		v.suggCur = max(0, v.suggCur-1)
		return v, nil
	case "backspace":
		if r := []rune(v.draft); len(r) > 0 {
			v.draft = string(r[:len(r)-1])
		}
	case "ctrl+u":
		v.draft = ""
	default:
		if k.Type == tea.KeyRunes {
			v.draft += string(k.Runes)
		} else if k.String() == " " {
			v.draft += " "
		} else {
			return v, nil
		}
	}
	return v, v.suggest()
}

func newGroupByPicker(v *metricsView) modal {
	var items []pickItem
	for _, t := range []string{"host", "service", "env", "availability-zone", "region", "device", "container_name", "kube_namespace", "pod_name"} {
		items = append(items, pickItem{label: t, value: t})
	}
	items = append([]pickItem{{label: v.ctx.label("(no grouping)", "Sin agrupación"), value: "-"}}, items...)
	return newPickList(v.ctx.label("Group by · pick or type a tag", "Agrupar · elige o escribe una etiqueta"), items, true, func(tag string) tea.Cmd {
		if tag == "-" {
			tag = ""
		}
		v.query = setGroupBy(v.query, tag)
		return v.run()
	})
}

type metricPreset struct{ title, query string }

func (v *metricsView) presets() []metricPreset {
	c := v.ctx
	out := []metricPreset{}
	seen := map[string]bool{}
	add := func(title, q string) {
		if q != "" && !seen[q] {
			out = append(out, metricPreset{title, q})
			seen[q] = true
		}
	}
	for _, q := range c.saved.Favorites {
		if q.Kind == "metrics" {
			add("★ "+q.Query, q.Query)
		}
	}
	for _, q := range c.saved.Recent {
		if q.Kind == "metrics" {
			add(q.Query, q.Query)
		}
	}
	add(c.label("CPU by host", "CPU por host"), "avg:system.cpu.user{*} by {host}")
	add(c.label("HTTP requests", "Peticiones HTTP"), "sum:trace.http.request.hits{*}.as_count()")
	add(c.label("p95 latency", "Latencia p95"), "p95:trace.http.request{env:prod}")
	return out
}
func (v *metricsView) applyPreset(i int) tea.Cmd {
	items := v.presets()
	if i < 0 || i >= len(items) {
		return nil
	}
	v.query = items[i].query
	v.editing = false
	v.draft = v.query
	v.sugg = nil
	v.seriesIdx = 0
	v.cursor = -1
	return v.run()
}
func (v *metricsView) View() string {
	c, d := v.ctx, layoutDesk(v.w, v.h)
	var rail []string
	var series []viz.Series
	if v.data != nil {
		series = v.data.series
	}
	choosing := v.query == "" || v.editing
	if choosing {
		if len(v.sugg) > 0 {
			rail = d.list(&v.hit, c.label("Suggestions", "Sugerencias"), len(v.sugg), v.suggCur, 2, func(i int) navEntry {
				return navEntry{headline(v.sugg[i]), c.label("Tab to complete", "Tab para completar")}
			})
		} else {
			items := v.presets()
			v.presetIdx = min(max(0, v.presetIdx), max(0, len(items)-1))
			rail = d.list(&v.hit, c.label("Queries", "Consultas"), len(items), v.presetIdx, 3, func(i int) navEntry {
				return navEntry{headline(items[i].title), items[i].query}
			}, sectionTitle(c.label("Saved", "Guardadas")), secondary(c.label("Esc H · history", "Esc H · historial")))
		}
	} else {
		v.seriesIdx = max(0, min(v.seriesIdx, len(series)-1))
		rail = d.list(&v.hit, c.label("Series", "Series"), len(series), v.seriesIdx, 3, func(i int) navEntry {
			s := series[i]
			last := viz.Format(lastValue(s.Points), v.data.unit)
			return navEntry{fg(s.Color).Render("■ ") + headline(s.Name), c.label("Latest ", "Último ") + last}
		}, sectionTitle(c.label("Range", "Periodo")), secondary(strings.Replace(v.ctx.tr.label(), "Past ", c.label("Past ", "Últimos "), 1)))
	}
	q := v.query
	if v.editing {
		q = v.draft + accentText("▏")
	}
	if q == "" || q == accentText("▏") {
		q = secondary(c.label("Type a metric name", "Escribe una métrica")) + " " + accentText("▏")
	}
	out := blank(d.first())
	out = append(out, accentText("› ")+truncLeft(q, max(4, d.main-2)), rule(d.main))
	if choosing {
		out = append(out, "", headline(c.label("Query explorer", "Explorar consultas")), secondary(c.label("↑↓ choose   Tab completes   Enter runs", "↑↓ elegir   Tab completar   Intro ejecutar")), "")
		if len(v.sugg) > 0 {
			out = append(out, accentText(c.label("Suggested query", "Consulta sugerida")), rule(d.main))
			out = append(out, wrapPlain(completeWith(v.draft, v.sugg[v.suggCur]), d.main)...)
			if d.rail == 0 {
				out = append(out, v.sugg...)
			}
		} else {
			out = append(out, accentText(c.label("Examples", "Ejemplos")), rule(d.main))
			items := v.presets()
			from := max(0, min(v.presetIdx-1, len(items)-3))
			for i := from; i < min(from+4, len(items)); i++ {
				item := items[i]
				out = append(out, navLine(headline(item.title), d.main, i == v.presetIdx))
				out = append(out, "  "+fg(th.cyan).Render(item.query), "")
			}
		}
		return d.body(rail, out)
	}
	switch {
	case v.loading:
		out = append(out, secondary(c.label("Loading…", "Cargando…")))
	case v.data == nil:
		out = append(out, secondary(c.label("Press / to enter a query.", "Pulsa / para escribir una consulta.")))
	case v.data.err != nil:
		out = append(out, fg(th.red).Render("△ "+plainLine(v.data.err.Error())), secondary(c.label("Edit the query with /.", "Edita la consulta con /.")))
	case len(series) == 0:
		out = append(out, secondary(c.label("No data in this window.", "Sin datos en este intervalo.")))
	default:
		selected := series[v.seriesIdx]
		chartH := max(5, d.height-len(out)-8)
		graph := viz.Chart{Width: d.main, Height: chartH, Series: series, Style: c.style, Unit: v.data.unit, Cursor: v.cursor, Axis: th.muted, CursorBG: th.sel}
		graph.From, graph.To = c.tr.bounds()
		v.cursor = max(0, min(v.cursor, graph.PlotWidth()-1))
		graph.Cursor = v.cursor
		t, vals := graph.At(v.cursor)
		at := "—"
		if v.seriesIdx < len(vals) {
			at = viz.Format(vals[v.seriesIdx], v.data.unit)
		}
		title := selected.Name
		if title == v.query || title == c.scope.metric(v.query) {
			title = c.label("Value at cursor", "Valor en el cursor")
		}
		out = append(out, d.headline(title, time.UnixMilli(t).Local().Format("15:04:05")+" · "+at))
		out = append(out, graph.Render()...)
		out = append(out, "", accentText(c.label("min / avg / max", "mínimo / media / máximo")), rule(d.main))
		lo, hi, sum, n := math.Inf(1), math.Inf(-1), 0.0, 0
		for _, pt := range selected.Points {
			if !math.IsNaN(pt.V) {
				lo = min(lo, pt.V)
				hi = max(hi, pt.V)
				sum += pt.V
				n++
			}
		}
		if n > 0 {
			nums := []navEntry{{c.label("Min", "Mín."), fg(th.cyan).Bold(true).Render(viz.Format(lo, v.data.unit))}, {c.label("Average", "Media"), headline(viz.Format(sum/float64(n), v.data.unit))}, {c.label("Max", "Máx."), fg(th.red).Bold(true).Render(viz.Format(hi, v.data.unit))}}
			out = append(out, deskSummary(d.main, nums...)...)
		}
	}
	return d.body(rail, out)
}

func (v *metricsView) Hints() []hint {
	if v.editing {
		return []hint{{"↑↓", "choose"}, {"tab", "complete"}, {"⏎", "run"}, {"esc", "cancel"}}
	}
	return []hint{{"/", "query"}, {"←→", "cursor"}, {"↑↓", "series"}, {"a", "aggregation"}, {"b", "group by"}, {"o", "browser"}}
}
