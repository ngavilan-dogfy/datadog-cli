package tui

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ngavilan-dogfy/datadog-cli/datadog"
)

type catalogAPI interface {
	ListServices() ([]datadog.ServiceCatalogEntry, error)
}
type spanAPI interface {
	SearchSpans(string, string, string, int) (*datadog.SpansResponse, error)
}
type serviceRow struct{ name, team, state string }
type incidentView struct {
	ctx                                   *appCtx
	w, h, cur, page, compare, gen, scroll int
	traceID                               string
	services                              []serviceRow
	detail                                *evidence
	cancel                                context.CancelFunc
	loading                               bool
	rosterErr                             string
}
type serviceResult struct {
	gen  int
	rows []serviceRow
	note string
}
type evidence struct {
	gen                      int
	at                       time.Time
	name                     string
	current, base            [3]string
	plot                     string
	changes, logs, waterfall []string
	warnings                 []string
	lastDeploy               string
}
type incidentTick struct{}
type selectService struct{ gen int }

var comparisons = []string{"yesterday", "last week", "prior window", "pre-deploy"}
var sections = []string{"Changes", "Logs", "Traces", "Split"}

func newIncident(c *appCtx, id string, traces bool) screen {
	v := &incidentView{ctx: c, traceID: id}
	if traces || id != "" {
		v.page = 2
	}
	return v
}
func (v *incidentView) Title() string    { return "Incident" }
func (v *incidentView) SetSize(w, h int) { v.w, v.h = w, h }
func (v *incidentView) Hints() []hint {
	return []hint{{"↑↓", "service"}, {"←→", "view"}, {"b", "compare"}, {"F", "scope"}, {"r", "reload"}, {"J/K", "scroll"}, {"T", "trace ID"}, {"s", "split"}}
}
func (v *incidentView) tick() tea.Cmd {
	d := time.Minute
	if v.ctx.onCall {
		d = 20 * time.Second
	}
	return tickFn(d, func(time.Time) tea.Msg { return incidentTick{} })
}
func (v *incidentView) Init() tea.Cmd { return tea.Batch(v.roster(), v.tick()) }
func (v *incidentView) roster() tea.Cmd {
	v.gen++
	v.loading = true
	v.detail = nil
	v.scroll = 0
	api, gen, filter := scopedAPI(v.ctx.api, &v.cancel), v.gen, v.ctx.scope
	return func() tea.Msg {
		r := serviceResult{gen: gen}
		var mons []datadog.Monitor
		var catalog []datadog.ServiceCatalogEntry
		var e1, e2 error
		var wg sync.WaitGroup
		wg.Go(func() { mons, e1 = api.ListMonitors("", 0) })
		if a, ok := api.(catalogAPI); ok {
			wg.Go(func() { catalog, e2 = a.ListServices() })
		}
		wg.Wait()
		rows := map[string]serviceRow{}
		for _, item := range catalog {
			s := item.Attributes.Schema
			if s.DDService != "" && (filter.Team == "" || s.Team == filter.Team) && (filter.Service == "" || filter.Service == s.DDService) {
				rows[s.DDService] = serviceRow{s.DDService, s.Team, "unmonitored"}
			}
		}
		for _, m := range mons {
			name := tagValue(m.Tags, "service")
			if name == "" || !filter.matches(m.Tags) {
				continue
			}
			s := rows[name]
			s.name = name
			if s.team == "" {
				s.team = tagValue(m.Tags, "team")
			}
			if s.state == "" || s.state == "unmonitored" || stateRank(m.OverallState) < stateRank(s.state) {
				s.state = m.OverallState
			}
			rows[name] = s
		}
		if filter.Service != "" && rows[filter.Service].name == "" {
			rows[filter.Service] = serviceRow{filter.Service, filter.Team, "unknown"}
		}
		for _, s := range rows {
			r.rows = append(r.rows, s)
		}
		sort.Slice(r.rows, func(i, j int) bool {
			a, b := r.rows[i], r.rows[j]
			if stateRank(a.state) != stateRank(b.state) {
				return stateRank(a.state) < stateRank(b.state)
			}
			return a.name < b.name
		})
		if e1 != nil {
			r.note = "monitors unavailable"
		}
		if e2 != nil {
			r.note += " · catalog unavailable"
		}
		return r
	}
}
func (v *incidentView) load() tea.Cmd {
	if len(v.services) == 0 && v.traceID == "" {
		v.loading = false
		return nil
	}
	v.gen++
	v.loading = true
	v.scroll = 0
	var svc string
	if len(v.services) > 0 {
		v.cur = min(v.cur, len(v.services)-1)
		svc = v.services[v.cur].name
	}
	api, gen, filter, tr, comp, id, trace, demo := scopedAPI(v.ctx.api, &v.cancel), v.gen, v.ctx.scope, v.ctx.tr, v.compare, v.traceID, v.page == 2, v.ctx.demo
	filter.Service = svc
	return func() tea.Msg {
		d := &evidence{gen: gen, at: now(), name: svc}
		f, t := tr.bounds()
		from, to := time.UnixMilli(f), time.UnixMilli(t)
		var events []datadog.Event
		var logs *datadog.LogsResponse
		var errEv, errLog, errMetrics, errBase, errTrace error
		var wg sync.WaitGroup
		if svc != "" {
			wg.Go(func() { events, errEv = api.ListEvents(from.Unix(), to.Unix(), "") })
			wg.Go(func() {
				logs, errLog = api.SearchLogs(filter.logs("status:error"), from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339), 25)
			})
			if comp != 3 {
				wg.Go(func() { d.current, d.plot, errMetrics = incidentMetrics(api, filter, from, to, demo) })
				offset := []time.Duration{24 * time.Hour, 7 * 24 * time.Hour, to.Sub(from)}[comp]
				wg.Go(func() { d.base, _, errBase = incidentMetrics(api, filter, from.Add(-offset), to.Add(-offset), demo) })
			}
		}
		if trace {
			wg.Go(func() { d.waterfall, errTrace = traceRows(api, filter, id, from, to, demo) })
		}
		wg.Wait()
		var deployment time.Time
		for _, e := range events {
			named := tagValue(e.Tags, "service")
			if named != "" && named != svc || named == "" && !strings.Contains(strings.ToLower(e.Title), strings.ToLower(svc)) {
				continue
			}
			if filter.Env != "" && tagValue(e.Tags, "env") != "" && tagValue(e.Tags, "env") != filter.Env {
				continue
			}
			at := time.Unix(e.DateHappened, 0)
			text := at.Local().Format("15:04") + "  " + strings.Join(strings.Fields(e.Title), " ")
			d.changes = append(d.changes, text)
			if deploymentEvent(e) && at.After(deployment) {
				deployment = at
				d.lastDeploy = text
			}
		}
		if comp == 3 {
			if deployment.IsZero() {
				errBase = fmt.Errorf("no deploy found in window")
				d.current, d.plot, errMetrics = incidentMetrics(api, filter, from, to, demo)
			} else {
				duration := to.Sub(deployment)
				if duration < time.Minute {
					errBase = fmt.Errorf("need one minute after deploy")
				} else {
					d.current, d.plot, errMetrics = incidentMetrics(api, filter, deployment, to, demo)
					d.base, _, errBase = incidentMetrics(api, filter, deployment.Add(-duration), deployment, demo)
				}
			}
		}
		if logs != nil {
			for _, l := range logs.Data {
				a := l.Attributes
				tm, _ := time.Parse(time.RFC3339Nano, a.Timestamp)
				d.logs = append(d.logs, tm.Local().Format("15:04:05")+"  "+strings.Join(strings.Fields(a.Message), " "))
			}
		}
		for _, src := range []struct {
			name string
			err  error
		}{{"metrics", errMetrics}, {"baseline", errBase}, {"logs", errLog}, {"events", errEv}, {"traces", errTrace}} {
			if src.err != nil {
				d.warnings = append(d.warnings, src.name+": "+src.err.Error())
			}
		}
		return d
	}
}
func deploymentEvent(e datadog.Event) bool {
	switch strings.ToLower(e.Source) {
	case "deployment", "deploy", "deploys", "deployments":
		return true
	}
	return strings.EqualFold(tagValue(e.Tags, "source"), "deployment") || strings.EqualFold(tagValue(e.Tags, "category"), "deployment") || strings.HasPrefix(strings.ToLower(e.Title), "deployed ")
}
func incidentMetrics(api API, s Scope, from, to time.Time, demo bool) ([3]string, string, error) {
	scope := strings.ReplaceAll(s.query(), " ", ",")
	qs := []string{"sum:trace.http.request.hits{" + scope + "}.as_count()", "sum:trace.http.request.errors{" + scope + "}.as_count()", "p95:trace.http.request{" + scope + "}"}
	var series []datadog.MetricsSeries
	if demo {
		qs[2] = "p95:trace.http.request.duration{" + scope + "}"
		for i, q := range qs {
			r, e := api.QueryMetrics(q, from.Unix(), to.Unix())
			if e != nil {
				return [3]string{}, "", e
			}
			for _, x := range r.Series {
				x.QueryIndex = i
				series = append(series, x)
			}
		}
	} else {
		r, e := api.QueryMetrics(strings.Join(qs, ","), from.Unix(), to.Unix())
		if e != nil {
			return [3]string{}, "", e
		}
		series = r.Series
	}
	var sum [3]float64
	var n [3]int
	var lat []float64
	var peak float64
	for _, sr := range series {
		k := sr.QueryIndex
		if k < 0 || k > 2 {
			continue
		}
		for _, p := range sr.Pointlist {
			if len(p) < 2 || math.IsNaN(p[1]) {
				continue
			}
			sum[k] += p[1]
			n[k]++
			if k == 2 {
				lat = append(lat, p[1])
				peak = max(peak, p[1])
			}
		}
	}
	out := [3]string{"—", "—", "—"}
	if n[0] > 0 {
		out[0] = fmt.Sprintf("%.1f/s", sum[0]/max(1, to.Sub(from).Seconds()))
	}
	if n[1] > 0 && sum[0] > 0 {
		out[1] = fmt.Sprintf("%.2f%%", sum[1]*100/sum[0])
	}
	if n[2] > 0 {
		out[2] = fmt.Sprintf("%.0fms", 1000*sum[2]/float64(n[2]))
	}
	var plot strings.Builder
	for i := 0; i < min(40, len(lat)); i++ {
		plot.WriteRune([]rune("▁▂▃▄▅▆▇█")[max(0, min(7, int(7*lat[i*len(lat)/min(40, len(lat))]/max(.000001, peak))))])
	}
	if n[0] == 0 && n[2] == 0 {
		return out, "", fmt.Errorf("no HTTP trace metrics")
	}
	return out, plot.String(), nil
}
func traceRows(api API, filter Scope, id string, from, to time.Time, demo bool) ([]string, error) {
	if demo {
		if filter.Service != "checkout" {
			return []string{"DEMO · sampled trace", "████████████████  520ms  " + filter.Service, "   █████████      308ms  └ upstream", "            ███    94ms  └ storage"}, nil
		}
		return []string{"DEMO · sampled trace", "████████████████  1460ms  checkout", "  ████████████    1102ms  └ payments", "   ██████████      972ms    └ provider", "              ██   135ms  └ storage"}, nil
	}
	a, ok := api.(spanAPI)
	if !ok {
		return nil, fmt.Errorf("indexed traces unavailable")
	}
	f, t := from.UTC().Format(time.RFC3339), to.UTC().Format(time.RFC3339)
	if id == "" {
		r, e := a.SearchSpans(filter.query(), f, t, 10)
		if e != nil {
			return nil, e
		}
		for _, s := range r.Data {
			if id = s.Attributes.TraceID(); id != "" {
				break
			}
		}
	}
	if id == "" || !traceKey.MatchString(id) {
		return nil, fmt.Errorf("no indexed trace, press T to enter an ID")
	}
	r, e := a.SearchSpans("trace_id:"+id, f, t, 1000)
	if e != nil {
		return nil, e
	}
	return waterfall(id, r), nil
}
func waterfall(id string, r *datadog.SpansResponse) []string {
	type span struct {
		a          datadog.SpanAttributes
		start, end time.Time
	}
	var xs []span
	var first, last time.Time
	parents := map[string]string{}
	for _, row := range r.Data {
		a := row.Attributes
		s, e := time.Parse(time.RFC3339Nano, a.StartTimestamp)
		if e != nil {
			continue
		}
		end, e := time.Parse(time.RFC3339Nano, a.EndTimestamp)
		if e != nil || end.Before(s) {
			end = s.Add(time.Duration(max(int64(0), a.DurationNS())))
		}
		if first.IsZero() || first.After(s) {
			first = s
		}
		if last.Before(end) {
			last = end
		}
		parents[a.SpanID] = a.ParentID
		xs = append(xs, span{a, s, end})
	}
	sort.SliceStable(xs, func(i, j int) bool { return xs[i].start.Before(xs[j].start) })
	out := []string{fmt.Sprintf("Trace %s · %d indexed spans", id, len(xs))}
	if r.Meta.Page.After != "" {
		out = append(out, "Partial · further spans available")
	}
	width := 20
	d := max(float64(last.Sub(first)), 1)
	for _, x := range xs {
		left := min(width-1, int(float64(x.start.Sub(first))*float64(width)/d))
		length := max(1, min(width-left, int(float64(x.end.Sub(x.start))*float64(width)/d)))
		bar := strings.Repeat(" ", left) + strings.Repeat("█", length)
		depth := 0
		for p := x.a.ParentID; p != "" && p != "0" && depth < 6; p = parents[p] {
			if _, ok := parents[p]; !ok {
				break
			}
			depth++
		}
		text := fmt.Sprintf("%-20s %7.1fms %s%s · %s", bar, float64(x.end.Sub(x.start))/1e6, strings.Repeat("  ", depth), x.a.Service, x.a.ResourceName)
		if x.a.Status == "error" {
			text = fg(th.red).Render(text)
		}
		out = append(out, text)
	}
	return out
}
func (v *incidentView) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch m := msg.(type) {
	case serviceResult:
		if m.gen != v.gen {
			return v, nil
		}
		selected := ""
		if len(v.services) > v.cur {
			selected = v.services[v.cur].name
		}
		v.services = m.rows
		v.rosterErr = m.note
		v.cur = 0
		for i, s := range m.rows {
			if s.name == selected {
				v.cur = i
			}
		}
		return v, v.load()
	case *evidence:
		if m.gen == v.gen {
			v.detail = m
			v.loading = false
		}
	case selectService:
		if m.gen == v.gen {
			return v, v.load()
		}
	case incidentTick:
		if v.ctx.active == 5 && !v.loading {
			return v, tea.Batch(v.roster(), v.tick())
		}
		return v, v.tick()
	case rangeChangedMsg:
		return v, v.roster()
	case traceIDMsg:
		v.traceID = m.id
		v.page = 2
		return v, v.load()
	case tea.KeyMsg:
		switch m.String() {
		case "j", "down", "k", "up":
			if len(v.services) == 0 {
				return v, nil
			}
			delta := 1
			if m.String() == "k" || m.String() == "up" {
				delta = -1
			}
			v.cur = max(0, min(len(v.services)-1, v.cur+delta))
			v.traceID = ""
			if v.cancel != nil {
				v.cancel()
			}
			v.gen++
			g := v.gen
			v.loading = true
			v.detail = nil
			return v, tickFn(200*time.Millisecond, func(time.Time) tea.Msg { return selectService{g} })
		case "J":
			v.scroll++
		case "K":
			v.scroll = max(0, v.scroll-1)
		case "left", "h", "right", "l", "s":
			if m.String() == "s" {
				v.page = 3
			} else if m.String() == "left" || m.String() == "h" {
				v.page = (v.page + 3) % 4
			} else {
				v.page = (v.page + 1) % 4
			}
			v.scroll = 0
			if v.page == 2 && (v.detail == nil || len(v.detail.waterfall) == 0) {
				return v, v.load()
			}
		case "b":
			v.compare = (v.compare + 1) % len(comparisons)
			return v, v.load()
		case "enter", "r":
			return v, v.roster()
		case "T":
			return v, openModal(newPickList("Trace ID", nil, true, func(s string) tea.Cmd {
				if !traceKey.MatchString(s) {
					return toast("Use a decimal or hex trace ID", toastErr)
				}
				return func() tea.Msg { return traceIDMsg{s} }
			}))
		}
	}
	return v, nil
}

type traceIDMsg struct{ id string }

func (v *incidentView) View() string {
	var lines []string
	if v.loading {
		lines = append(lines, " "+sAccent().Render("Loading evidence…"))
	}
	if v.rosterErr != "" {
		lines = append(lines, " "+fg(th.yellow).Render("PARTIAL · "+v.rosterErr))
	}
	if len(v.services) == 0 && !v.loading && v.traceID == "" {
		lines = append(lines, " No matching service. Press F to choose a service or clear the scope.")
	}
	if len(v.services) > 0 {
		s := v.services[v.cur]
		lines = append(lines, spread(" "+sBold().Render(s.name)+" · team "+s.team+" · "+stateIcon(s.state)+" "+s.state, fmt.Sprintf(" %d/%d ", v.cur+1, len(v.services)), v.w))
		var nav []string
		for i := max(0, v.cur-2); i < min(len(v.services), v.cur+4); i++ {
			label := v.services[i].name
			if i == v.cur {
				label = sAccent().Render("▸" + label)
			}
			nav = append(nav, label)
		}
		lines = append(lines, " "+strings.Join(nav, "  "))
	}
	d := v.detail
	if d == nil {
		return frame(strings.Join(lines, "\n"), v.w, v.h)
	}
	freshness := "updated " + age(d.at)
	if now().Sub(d.at) > 2*time.Minute {
		freshness = "STALE · " + age(d.at)
	}
	lines = append(lines, spread(" Compare · "+comparisons[v.compare], freshness+" ", v.w))
	if d.lastDeploy != "" {
		lines = append(lines, " Deploy · "+d.lastDeploy)
	}
	for _, note := range d.warnings {
		lines = append(lines, " "+fg(th.yellow).Render("△ "+note))
	}
	var tabs []string
	for i, x := range sections {
		if i == v.page {
			x = sAccent().Render("[" + x + "]")
		}
		tabs = append(tabs, x)
	}
	lines = append(lines, " "+strings.Join(tabs, "   "), sFaint().Render(strings.Repeat(gRule, max(1, v.w))))
	var signals []string
	for i, n := range []string{"Traffic", "Errors", "Mean p95"} {
		a, b := d.current[i], d.base[i]
		if a == "" {
			a = "—"
		}
		if b == "" {
			b = "—"
		}
		signals = append(signals, fmt.Sprintf(" %-9s %9s  vs %9s", n, a, b))
	}
	signals = append(signals, " "+fg(th.cyan).Render(d.plot))
	detail := [][]string{d.changes, d.logs, d.waterfall, d.logs}[v.page]
	if len(detail) == 0 {
		detail = []string{"No matching " + strings.ToLower(sections[[]int{0, 1, 2, 1}[v.page]]) + " in this window"}
	}
	v.scroll = min(v.scroll, max(0, len(detail)-1))
	detail = detail[v.scroll:]
	if v.page == 3 && v.w >= 78 {
		width := min(46, v.w/2)
		for i := 0; i < min(v.h, max(len(detail), len(signals))); i++ {
			a, b := "", ""
			if i < len(signals) {
				a = signals[i]
			}
			if i < len(detail) {
				b = detail[i]
			}
			lines = append(lines, fit(a, width)+sFaint().Render("│")+" "+b)
		}
	} else {
		lines = append(lines, signals...)
		lines = append(lines, "")
		for _, s := range detail[:min(len(detail), max(v.h, 0))] {
			lines = append(lines, " "+s)
		}
	}
	return frame(strings.Join(lines, "\n"), v.w, v.h)
}
