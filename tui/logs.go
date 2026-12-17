package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/ngavilan-dogfy/datadog-cli/viz"

	tea "github.com/charmbracelet/bubbletea"
)

// logsView is a log explorer: a query, a histogram of volume by status,
// the matching logs and one log's detail — with a live tail.
type logsView struct {
	hit      hitRows
	cancel   context.CancelFunc
	current  API
	polling  bool
	ctx      *appCtx
	query    string
	draft    string
	editing  bool
	logs     []datadog.LogData
	after    string // cursor for the next page
	hist     *widgetData
	histCols int // the width the histogram was asked for
	err      error
	loading  bool
	more     bool
	live     bool
	gen      int // query generation, so stale answers are dropped
	cur      int
	detail   bool
	dscroll  int
	w, h     int
}

type logsMsg struct {
	gen    int
	logs   []datadog.LogData
	after  string
	append bool
	err    error
}

type logsHistMsg struct {
	gen  int
	cols int
	d    *widgetData
}

type logsLiveMsg struct {
	err  error
	gen  int
	logs []datadog.LogData
}

type logsTickMsg struct{ gen int }

func newLogs(ctx *appCtx, q string) screen {
	if q == "" {
		q = "status:error"
	}
	return &logsView{ctx: ctx, query: q, loading: true}
}

func (v *logsView) Title() string    { return "Logs" }
func (v *logsView) Typing() bool     { return v.editing }
func (v *logsView) SetSize(w, h int) { v.w, v.h = w, h }

func (v *logsView) Init() tea.Cmd { return v.run() }

// run starts a new search: the list and the histogram.
func (v *logsView) run() tea.Cmd {
	v.gen++
	v.loading, v.err, v.cur, v.dscroll, v.after = true, nil, 0, 0, ""
	// A failed or pending search must not show the previous query's records.
	v.logs, v.hist, v.more = nil, nil, false
	v.current = scopedAPI(v.ctx.api, &v.cancel)
	v.ctx.remember("logs", v.query, false)
	v.polling = false
	api, q, gen, tr := v.current, v.ctx.scope.logs(v.query), v.gen, v.ctx.tr
	from, to := tr.bounds()
	fetch := func() tea.Msg {
		resp, err := api.SearchLogsCursor(q, strconv.FormatInt(from, 10), strconv.FormatInt(to, 10), 100, "")
		if err != nil {
			return logsMsg{gen: gen, err: err}
		}
		return logsMsg{gen: gen, logs: resp.Data, after: resp.Meta.Page.After}
	}
	if v.live {
		return tea.Batch(fetch, v.histogram(), v.liveTick())
	}
	return tea.Batch(fetch, v.histogram())
}

// histogram asks for the volume by status, about one bar per column.
func (v *logsView) histogram() tea.Cmd {
	api, q, gen, tr, cols := v.current, v.ctx.scope.logs(v.query), v.gen, v.ctx.tr, max(20, v.w-8)
	v.histCols = cols
	from, to := tr.bounds()
	return func() tea.Msg {
		def := map[string]any{"requests": []any{map[string]any{
			"display_type": "bars",
			"queries": []any{map[string]any{
				"data_source": "logs", "name": "a", "indexes": []any{"*"},
				"compute": map[string]any{"aggregation": "count"}, "search": map[string]any{"query": q},
				"group_by": []any{map[string]any{"facet": "status", "limit": 6, "sort": map[string]any{"aggregation": "count", "order": "desc"}}},
			}},
			"formulas": []any{map[string]any{"formula": "a"}},
		}}}
		return logsHistMsg{gen: gen, cols: cols, d: limited(func() *widgetData { return fetchTimeseries(api, def, nil, from, to, cols) })}
	}
}

func (v *logsView) loadMore() tea.Cmd {
	if v.after == "" || v.more {
		return nil
	}
	v.more = true
	api, q, gen, after := v.current, v.ctx.scope.logs(v.query), v.gen, v.after
	from, to := v.ctx.tr.bounds()
	return func() tea.Msg {
		resp, err := api.SearchLogsCursor(q, strconv.FormatInt(from, 10), strconv.FormatInt(to, 10), 100, after)
		if err != nil {
			return logsMsg{gen: gen, err: err, append: true}
		}
		return logsMsg{gen: gen, logs: resp.Data, after: resp.Meta.Page.After, append: true}
	}
}

func (v *logsView) liveTick() tea.Cmd {
	gen := v.gen
	return tickFn(3*time.Second, func(time.Time) tea.Msg { return logsTickMsg{gen} })
}

// poll fetches what arrived since the newest log shown.
func (v *logsView) poll() tea.Cmd {
	if v.polling {
		return nil
	}
	v.polling = true
	api, q, gen := v.current, v.ctx.scope.logs(v.query), v.gen
	since := now().Add(-2 * time.Minute)
	if len(v.logs) > 0 {
		if t, err := time.Parse(time.RFC3339Nano, v.logs[0].Attributes.Timestamp); err == nil {
			since = t.Add(-2 * time.Second)
		}
	}
	return func() tea.Msg {
		resp, err := api.SearchLogs(q, strconv.FormatInt(since.UnixMilli(), 10), "now", 100)
		if err != nil {
			return logsLiveMsg{gen: gen, err: err}
		}
		result := resp.Data
		next := resp.Meta.Page.After
		for next != "" && len(result) < 2000 {
			more, err := api.SearchLogsCursor(q, strconv.FormatInt(since.UnixMilli(), 10), "now", min(500, 2000-len(result)), next)
			if err != nil {
				return logsLiveMsg{gen: gen, err: err}
			}
			if len(more.Data) == 0 || more.Meta.Page.After == next {
				return logsLiveMsg{gen: gen, err: fmt.Errorf("incomplete live stream, narrow the query")}
			}
			result = append(result, more.Data...)
			next = more.Meta.Page.After
		}
		if next != "" {
			return logsLiveMsg{gen: gen, err: fmt.Errorf("over 2000 logs per refresh, narrow the query")}
		}
		return logsLiveMsg{gen: gen, logs: result}
	}
}

func (v *logsView) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case logsMsg:
		if msg.gen != v.gen {
			return v, nil
		}
		v.loading, v.more = false, false
		if msg.err != nil {
			v.err = msg.err
			return v, nil
		}
		if msg.append {
			v.logs = append(v.logs, msg.logs...)
		} else {
			v.logs = msg.logs
		}
		v.after = msg.after
	case logsHistMsg:
		if msg.gen == v.gen && msg.cols == v.histCols { // only the latest ask
			v.hist = msg.d
			colorByStatus(v.hist)
		}
	case resizedMsg:
		if tooCoarse(v.histCols, max(20, v.w-8)) {
			return v, v.histogram()
		}
	case logsTickMsg:
		if msg.gen == v.gen && v.live {
			return v, tea.Batch(v.poll(), v.liveTick())
		}
	case logsLiveMsg:
		if msg.gen == v.gen {
			v.polling = false
		}
		if msg.gen != v.gen || !v.live {
			return v, nil
		}
		if msg.err != nil {
			v.live = false
			v.err = msg.err
			return v, toast(v.ctx.label("Live tail paused: ", "Directo en pausa · ")+msg.err.Error(), toastErr)
		}
		if len(msg.logs) == 0 {
			return v, nil
		}
		seen := map[string]bool{}
		for _, l := range v.logs {
			seen[l.ID] = true
		}
		var fresh []datadog.LogData
		for _, l := range msg.logs {
			if !seen[l.ID] {
				seen[l.ID] = true
				fresh = append(fresh, l)
			}
		}
		if len(fresh) == 0 {
			return v, nil
		}
		v.logs = append(fresh, v.logs...)
		if v.cur > 0 || v.detail {
			v.cur += len(fresh) // keep the selected log selected
		}
		if len(v.logs) > 2000 {
			v.logs = v.logs[:2000]
			v.cur = min(v.cur, len(v.logs)-1)
		}
	case rangeChangedMsg:
		return v, v.run()
	case investigatedMsg:
		return v, investigatedToast(msg)
	case tea.MouseMsg:
		if idx, ok := v.hit.index(msg); ok && idx < len(v.logs) {
			if idx == v.cur {
				v.detail = !v.detail
			}
			v.cur, v.dscroll = idx, 0
			return v, nil
		}
		if k, ok := scrollKey(msg); ok && !v.editing {
			return v.key(k)
		}
	case tea.KeyMsg:
		return v.key(msg)
	}
	return v, nil
}

func (v *logsView) key(k tea.KeyMsg) (screen, tea.Cmd) {
	if v.editing {
		switch k.String() {
		case "esc":
			v.editing = false
		case "enter":
			v.editing = false
			v.query = strings.TrimSpace(v.draft)
			if v.query == "" {
				v.query = "*"
			}
			return v, v.run()
		case "backspace":
			if r := []rune(v.draft); len(r) > 0 {
				v.draft = string(r[:len(r)-1])
			}
		case "ctrl+u":
			v.draft = ""
		case "ctrl+w":
			d := strings.TrimRight(v.draft, " ")
			if i := strings.LastIndexByte(d, ' '); i >= 0 {
				v.draft = d[:i+1]
			} else {
				v.draft = ""
			}
		default:
			if k.Type == tea.KeyRunes || k.String() == " " {
				v.draft += string(k.Runes)
				if k.String() == " " && len(k.Runes) == 0 {
					v.draft += " "
				}
			}
		}
		return v, nil
	}
	switch k.String() {
	case "/", "e":
		v.editing, v.draft = true, v.query
	case "down", "j":
		if v.detail {
			v.dscroll++
			return v, nil
		}
		v.cur = max(0, min(len(v.logs)-1, v.cur+1))
		if v.cur >= len(v.logs)-10 {
			return v, v.loadMore()
		}
	case "up", "k":
		if v.detail {
			v.dscroll = max(0, v.dscroll-1)
			return v, nil
		}
		v.cur = max(0, v.cur-1)
	case "J", "n":
		if v.detail {
			v.cur, v.dscroll = max(0, min(len(v.logs)-1, v.cur+1)), 0
			return v, nil
		}
		return v, v.loadMore()
	case "K", "p":
		if v.detail {
			v.cur, v.dscroll = max(0, v.cur-1), 0
		}
	case "g", "home":
		v.cur = 0
	case "G", "end":
		v.cur = max(0, len(v.logs)-1)
		return v, v.loadMore()
	case "enter", "l":
		v.detail, v.dscroll = !v.detail, 0
	case "esc":
		if v.detail {
			v.detail = false
		}
	case "L":
		v.live = !v.live
		v.gen++
		v.polling = false
		v.loading = false
		v.more = false
		v.err = nil
		if v.live {
			return v, tea.Batch(v.poll(), v.liveTick(), toast(v.ctx.label("Live tail on — new logs every 3 s", "En directo · Nuevos registros cada 3 s"), toastInfo))
		}
		return v, toast(v.ctx.label("Live tail paused", "Directo en pausa"), toastInfo)
	case "s":
		if l := v.selected(); l != nil && l.Attributes.Service != "" {
			v.query = addFilter(v.query, "service:"+l.Attributes.Service)
			return v, v.run()
		}
	case "S":
		if l := v.selected(); l != nil && l.Attributes.Status != "" {
			v.query = addFilter(v.query, "status:"+l.Attributes.Status)
			return v, v.run()
		}
	case "r":
		return v, v.run()
	case "o":
		from, to := v.ctx.tr.bounds()
		return v, openURL(v.ctx.api.BrowseURL("/logs?query=" + url.QueryEscape(v.query) +
			"&from_ts=" + strconv.FormatInt(from, 10) + "&to_ts=" + strconv.FormatInt(to, 10) + "&live=false"))
	case "C":
		if l := v.selected(); l != nil {
			a := l.Attributes
			when := a.Timestamp
			if t, err := time.Parse(time.RFC3339Nano, a.Timestamp); err == nil {
				when = t.Local().Format("2006-01-02 15:04:05")
			}
			var attrs []string
			for _, kv := range flattenAttrs(a.Attributes) {
				if len(attrs) == 12 {
					break
				}
				attrs = append(attrs, kv[0]+"="+kv[1])
			}
			return v, cmdInvestigate(v.ctx, logInvestigation(v.ctx.site, a.Service, a.Status, when, a.Message, attrs))
		}
	}
	return v, nil
}

// addFilter adds a term to a query unless it's already there.
func addFilter(q, term string) string {
	if strings.Contains(" "+q+" ", " "+term+" ") {
		return q
	}
	if q == "" || q == "*" {
		return term
	}
	return q + " " + term
}

func (v *logsView) selected() *datadog.LogData {
	if v.cur >= 0 && v.cur < len(v.logs) {
		return &v.logs[v.cur]
	}
	return nil
}

// colorByStatus paints histogram layers with the status colors.
func colorByStatus(d *widgetData) {
	if d == nil {
		return
	}
	order := map[string]int{"error": 0, "critical": 0, "emergency": 0, "alert": 0, "warn": 1, "warning": 1, "notice": 2, "info": 3, "ok": 4, "debug": 5}
	for i := range d.series {
		st := strings.TrimPrefix(d.series[i].Name, "status:")
		d.series[i].Name = st
		d.series[i].Color = logStatusColor(st)
	}
	sort.SliceStable(d.series, func(i, j int) bool { return order[d.series[i].Name] < order[d.series[j].Name] })
}

func (v *logsView) View() string {
	c, d := v.ctx, layoutDesk(v.w, v.h)
	count := fmt.Sprint(len(v.logs))
	if v.after != "" {
		count += "+"
	}
	status := secondary(c.label("Paused", "En pausa"))
	if v.live {
		status = fg(th.green).Render("● " + c.label("live", "en directo"))
	}
	if v.loading || v.more {
		status = secondary(spinnerFrames[c.spin%len(spinnerFrames)] + " " + c.label("searching", "buscando"))
	}
	if v.err != nil {
		status = fg(th.red).Render(c.label("△ Unavailable", "△ Sin conexión"))
	}
	rail := d.list(&v.hit, c.label("Records", "Registros"), len(v.logs), v.cur, 2, func(i int) navEntry {
		a := v.logs[i].Attributes
		ts := a.Timestamp
		if t, e := time.Parse(time.RFC3339Nano, ts); e == nil {
			ts = t.Local().Format("15:04:05")
		}
		svc := orDash(a.Service)
		if d.rail < 26 {
			ts = strings.TrimSuffix(ts, ".000")
			if len(ts) >= 5 {
				ts = ts[:5]
			}
		}
		w := max(4, d.rail-6-sw(ts))
		return navEntry{fg(logStatusColor(a.Status)).Render("● ") + fit(plainLine(svc), w) + " " + secondary(ts), plainLine(recordMessage(a))}
	}, sectionTitle(c.label("Stream", "Flujo")), status)
	q := v.query
	if v.editing {
		q = v.draft + accentText("▏")
	}
	q = truncLeft(q, max(4, d.main-16))
	out := blank(d.first())
	out = append(out, spread(accentText("› ")+q, secondary(count+" logs"), d.main), rule(d.main))
	if !v.detail {
		rows := max(4, min(8, d.height/4))
		switch {
		case v.hist == nil:
			out = append(out, secondary(c.label("Loading volume…", "Cargando volumen…")))
		case v.hist.err != nil:
			out = append(out, fg(th.yellow).Render("△ "+plainLine(v.hist.err.Error())))
		default:
			from, to := v.ctx.tr.bounds()
			graph := viz.Chart{Width: d.main, Height: rows, Series: v.hist.series, Kind: viz.Bars, From: from, To: to, Cursor: -1, Axis: th.muted}
			out = append(out, graph.Render()...)
		}
		out = append(out, "")
	}
	if v.err != nil {
		out = append(out, fg(th.red).Render("△ "+plainLine(v.err.Error())), secondary(c.label("Press r to retry or / to edit the query.", "Pulsa r para reintentar o / para editar la consulta.")))
	}
	if v.selected() == nil {
		if !v.loading && v.err == nil {
			out = append(out, secondary(c.label("No logs in this window. Change the range with t.", "Sin registros en este periodo. Cambia el intervalo con t.")))
		}
		return d.body(rail, out)
	}
	current := v.selected().Attributes
	state := fg(logStatusColor(current.Status)).Bold(true).Render(strings.ToUpper(orDash(current.Status)))
	out = append(out, spread(state+"  "+headline(current.Service), secondary(fmt.Sprintf("%d / %s", v.cur+1, count)), d.main))
	out = append(out, rule(d.main))
	if v.detail {
		out = append(out, v.detailLines(max(0, d.height-len(out)), d.main)...)
	} else {
		ts := current.Timestamp
		if t, e := time.Parse(time.RFC3339Nano, ts); e == nil {
			ts = t.Local().Format("02 Jan 15:04:05.000 MST")
		}
		out = append(out, secondary(ts)+"  "+fg(th.cyan).Render(plainLine(current.Host)), "")
		lines := wrapPlain(plainLine(recordMessage(current)), d.main)
		out = append(out, lines[:min(len(lines), max(2, d.height/6))]...)
		attrs := flattenAttrs(current.Attributes)
		if len(attrs) > 0 && d.height-len(out) > 3 {
			out = append(out, "", accentText(c.label("Attributes", "Atributos")), rule(d.main))
			for _, pair := range attrs {
				if len(out) >= d.height-1 {
					break
				}
				out = append(out, secondary(fit(pair[0], min(22, d.main/3)))+"  "+plainLine(pair[1]))
			}
		}
		if len(out) < d.height {
			for len(out) < d.height-1 {
				out = append(out, "")
			}
			out = append(out, accentText("⏎ ")+secondary(c.label("Full record", "Registro completo"))+"    "+accentText("L ")+secondary(c.label("live tail", "directo")))
		}
	}
	return d.body(rail, out)
}

func blank(n int) []string { return make([]string, max(0, n)) }

func recordMessage(a datadog.LogAttributes) string {
	if strings.TrimSpace(a.Message) != "" {
		return a.Message
	}
	msg, _ := a.Attributes["message"].(string)
	return msg
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func (v *logsView) detailLines(h, width int) []string {
	l := v.selected()
	if l == nil || h <= 0 {
		return nil
	}
	a := l.Attributes
	var out []string
	ts := a.Timestamp
	if t, err := time.Parse(time.RFC3339Nano, a.Timestamp); err == nil {
		ts = t.Local().Format("02 Jan 15:04:05.000 MST")
	}
	out = append(out, secondary(ts)+"  "+fg(th.cyan).Render(plainLine(a.Host)), "", accentText(v.ctx.label("Message", "Mensaje")), rule(width))
	for _, line := range wrapPlain(recordMessage(a), width-4) {
		out = append(out, "  "+line)
	}
	if len(a.Tags) > 0 {
		out = append(out, "", accentText(v.ctx.label("Tags", "Etiquetas")), rule(width))
		out = append(out, wrapPlain(plainLine(strings.Join(a.Tags, "  ")), width)...)
	}
	kvs := flattenAttrs(a.Attributes)
	if len(kvs) > 0 {
		out = append(out, "", accentText(v.ctx.label("Attributes", "Atributos")), rule(width))
		keyW := 0
		for _, kv := range kvs {
			keyW = max(keyW, sw(kv[0]))
		}
		keyW = min(keyW, 36, max(8, width/3))
		pad := strings.Repeat(" ", keyW+2)
		for _, kv := range kvs {
			lines := strings.Split(strings.TrimRight(kv[1], "\n"), "\n")
			if len(lines) > 16 { // stack traces: the top is what matters
				lines = append(lines[:15], sMuted().Render(fmt.Sprintf(v.ctx.label("… %d more lines", "… %d líneas más"), len(lines)-15)))
			}
			for i, l := range lines {
				l = strings.TrimRight(l, " \t")
				if i == 0 {
					out = append(out, secondary(fit(kv[0], keyW))+"  "+trunc(l, width-keyW-2))
				} else {
					out = append(out, pad+trunc(strings.TrimLeft(l, " \t"), width-keyW-6))
				}
			}
		}
	}
	start := min(v.dscroll, max(0, len(out)-h))
	v.dscroll = start
	out = out[start:]
	if len(out) > h {
		out = out[:h]
	}
	return out
}

// flattenAttrs turns nested attributes into sorted "a.b.c: value" pairs.
func flattenAttrs(m map[string]any) [][2]string {
	var out [][2]string
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		switch x := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				p := k
				if prefix != "" {
					p = prefix + "." + k
				}
				walk(p, x[k])
			}
		case []any:
			b, _ := json.Marshal(x)
			out = append(out, [2]string{prefix, string(b)})
		case float64:
			var s string
			switch {
			case x == math.Trunc(x) && math.Abs(x) < 1e15:
				s = strconv.FormatInt(int64(x), 10)
			case math.Abs(x) >= 1e6 && math.Abs(x) < 1e15: // no 1.2e+09
				s = strconv.FormatFloat(x, 'f', 0, 64)
			default:
				s = strconv.FormatFloat(x, 'g', -1, 64)
			}
			// Datadog's standard duration attribute is in nanoseconds.
			if prefix == "duration" || strings.HasSuffix(prefix, ".duration") {
				s += "  (" + viz.Format(x/1e9, viz.Unit{Family: "time"}) + ")"
			}
			out = append(out, [2]string{prefix, s})
		case nil:
			out = append(out, [2]string{prefix, "null"})
		default:
			out = append(out, [2]string{prefix, fmt.Sprint(x)})
		}
	}
	walk("", m)
	return out
}

func (v *logsView) Hints() []hint {
	if v.editing {
		return []hint{{"⏎", "search"}, {"esc", "cancel"}, {"ctrl+u", "clear"}}
	}
	if v.detail {
		return []hint{{"jk", "scroll"}, {"J/K", "next/prev log"}, {"C", "investigate"}, {"esc", "close"}}
	}
	return []hint{{"/", "query"}, {"⏎", "detail"}, {"L", "live"}, {"s", "only this service"}, {"n", "more"}, {"*", "favorite"}, {"H", "history"}, {"C", "investigate"}, {"o", "browser"}}
}
