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
type serviceRow struct {
	name, team, state, alert string
	priority                 int
	monitorID                int64
}
type stripSet [3][]float64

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
	monitors []datadog.Monitor
	gen      int
	rows     []serviceRow
	note     string
}
type evidence struct {
	gen                      int
	at                       time.Time
	name                     string
	current, base            [3]string
	plots                    stripSet
	from, to                 time.Time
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
	return []hint{{"1/2/3", "changes, logs, traces"}, {"Esc", "return to Now"}, {"↑↓", "service"}, {"←→", "view"}, {"b", "compare"}, {"F", "scope"}, {"r", "reload"}, {"J/K", "scroll"}, {"T", "trace ID"}, {"s", "split"}}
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
		r.monitors = mons
		rows := map[string]serviceRow{}
		for _, item := range catalog {
			s := item.Attributes.Schema
			if s.DDService != "" && (filter.Team == "" || s.Team == filter.Team) && (filter.Service == "" || filter.Service == s.DDService) {
				rows[s.DDService] = serviceRow{name: s.DDService, team: s.Team, state: "unmonitored"}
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
			priority := 0
			if m.Priority != nil {
				priority = *m.Priority
			}
			if s.state == "" || s.state == "unmonitored" || stateRank(m.OverallState) < stateRank(s.state) ||
				stateRank(m.OverallState) == stateRank(s.state) && priority > 0 && (s.priority == 0 || priority < s.priority) {
				s.state, s.priority, s.alert, s.monitorID = m.OverallState, priority, strings.Join(strings.Fields(m.Name), " "), m.ID
			}
			rows[name] = s
		}
		if filter.Service != "" && rows[filter.Service].name == "" {
			rows[filter.Service] = serviceRow{name: filter.Service, team: filter.Team, state: "unknown"}
		}
		for _, s := range rows {
			r.rows = append(r.rows, s)
		}
		sort.Slice(r.rows, func(i, j int) bool {
			a, b := r.rows[i], r.rows[j]
			if stateRank(a.state) != stateRank(b.state) {
				return stateRank(a.state) < stateRank(b.state)
			}
			if a.priority != b.priority {
				if a.priority == 0 {
					return false
				}
				if b.priority == 0 {
					return true
				}
				return a.priority < b.priority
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
	spanishUI := v.ctx.es
	return func() tea.Msg {
		d := &evidence{gen: gen, at: now(), name: svc}
		f, t := tr.bounds()
		from, to := time.UnixMilli(f), time.UnixMilli(t)
		d.from, d.to = from, to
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
				wg.Go(func() { d.current, d.plots, errMetrics = incidentMetrics(api, filter, from, to, demo) })
				offset := []time.Duration{24 * time.Hour, 7 * 24 * time.Hour, to.Sub(from)}[comp]
				wg.Go(func() { d.base, _, errBase = incidentMetrics(api, filter, from.Add(-offset), to.Add(-offset), demo) })
			}
		}
		if trace {
			wg.Go(func() { d.waterfall, errTrace = traceRows(api, filter, id, from, to, demo) })
		}
		wg.Wait()
		if spanishUI && demo && len(d.waterfall) > 0 {
			d.waterfall[0] = "DEMO · traza de ejemplo"
		}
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
				d.current, d.plots, errMetrics = incidentMetrics(api, filter, from, to, demo)
			} else {
				duration := to.Sub(deployment)
				if duration < time.Minute {
					errBase = fmt.Errorf("need one minute after deploy")
				} else {
					d.from = deployment
					d.current, d.plots, errMetrics = incidentMetrics(api, filter, deployment, to, demo)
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
func incidentMetrics(api API, s Scope, from, to time.Time, demo bool) ([3]string, stripSet, error) {
	scope := strings.ReplaceAll(s.query(), " ", ",")
	qs := []string{"sum:trace.http.request.hits{" + scope + "}.as_count()", "sum:trace.http.request.errors{" + scope + "}.as_count()", "p95:trace.http.request{" + scope + "}"}
	var series []datadog.MetricsSeries
	if demo {
		qs[2] = "p95:trace.http.request.duration{" + scope + "}"
		for i, q := range qs {
			r, e := api.QueryMetrics(q, from.Unix(), to.Unix())
			if e != nil {
				return [3]string{}, stripSet{}, e
			}
			for _, x := range r.Series {
				x.QueryIndex = i
				series = append(series, x)
			}
		}
	} else {
		r, e := api.QueryMetrics(strings.Join(qs, ","), from.Unix(), to.Unix())
		if e != nil {
			return [3]string{}, stripSet{}, e
		}
		series = r.Series
	}
	return signalSeries(series, from, to)
}

// Align all series by timestamp. Missing samples stay empty so an absent
// error count never becomes a measured 0% and gaps are not interpolated.
func signalSeries(series []datadog.MetricsSeries, from, to time.Time) ([3]string, stripSet, error) {
	type bucket struct {
		values [3]float64
		count  [3]int
	}
	byTime := map[int64]*bucket{}
	var times []int64
	var sums [3]float64
	var counts [3]int
	for _, sr := range series {
		k := sr.QueryIndex
		if k < 0 || k >= 3 {
			continue
		}
		for _, pt := range sr.Pointlist {
			if len(pt) < 2 || math.IsNaN(pt[0]) || math.IsInf(pt[0], 0) {
				continue
			}
			t := int64(pt[0])
			b := byTime[t]
			if b == nil {
				b = &bucket{}
				byTime[t] = b
				times = append(times, t)
			}
			if math.IsNaN(pt[1]) || math.IsInf(pt[1], 0) || pt[1] < 0 {
				continue
			}
			b.values[k] += pt[1]
			b.count[k]++
			sums[k] += pt[1]
			counts[k]++
		}
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	var plots stripSet
	var matchedHits, matchedErrors float64
	for _, t := range times {
		b := byTime[t]
		v := [3]float64{math.NaN(), math.NaN(), math.NaN()}
		if b.count[0] > 0 {
			v[0] = b.values[0]
			if b.count[1] > 0 && v[0] > 0 {
				v[1] = 100 * b.values[1] / v[0]
				matchedHits += v[0]
				matchedErrors += b.values[1]
			}
		}
		if b.count[2] > 0 {
			v[2] = b.values[2] * 1000 / float64(b.count[2])
		}
		for k := range v {
			plots[k] = append(plots[k], v[k])
		}
	}
	out := [3]string{"—", "—", "—"}
	if counts[0] > 0 {
		out[0] = fmt.Sprintf("%.1f/s", sums[0]/max(1, to.Sub(from).Seconds()))
	}
	if matchedHits > 0 {
		out[1] = fmt.Sprintf("%.2f%%", 100*matchedErrors/matchedHits)
	}
	if counts[2] > 0 {
		ms := sums[2] * 1000 / float64(counts[2])
		out[2] = fmt.Sprintf("%.0f ms", ms)
		if ms >= 1000 {
			out[2] = fmt.Sprintf("%.2f s", ms/1000)
		}
	}
	if counts[0] == 0 && counts[2] == 0 {
		return out, plots, fmt.Errorf("no HTTP trace metrics")
	}
	return out, plots, nil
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
		v.ctx.scopeMonitors = m.monitors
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
	case tea.MouseMsg:
		return v, v.handlePointer(m)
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
			return v, v.selectRow(v.cur + delta)
		case "1", "2", "3":
			return v, v.selectPage(int(m.Runes[0] - '1'))
		case "J":
			v.scroll++
		case "K":
			v.scroll = max(0, v.scroll-1)
		case "left", "h", "right", "l", "s":
			page := 3
			if m.String() == "left" || m.String() == "h" {
				page = (v.page + 3) % 4
			} else if m.String() != "s" {
				page = (v.page + 1) % 4
			}
			return v, v.selectPage(page)
		case "b":
			v.compare = (v.compare + 1) % len(comparisons)
			return v, v.load()
		case "enter", "r":
			return v, v.roster()
		case "T":
			return v, openModal(newPickList(v.ctx.label("Trace ID", "ID de traza"), nil, true, func(s string) tea.Cmd {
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

func (v *incidentView) selectRow(index int) tea.Cmd {
	if len(v.services) == 0 {
		return nil
	}
	index = max(0, min(len(v.services)-1, index))
	if v.cur == index {
		return nil
	}
	v.cur = index
	v.traceID = ""
	v.scroll = 0
	if v.cancel != nil {
		v.cancel()
	}
	v.gen++
	g := v.gen
	v.loading = true
	v.detail = nil
	return tickFn(180*time.Millisecond, func(time.Time) tea.Msg { return selectService{g} })
}

func (v *incidentView) selectPage(page int) tea.Cmd {
	v.page = page
	v.scroll = 0
	if page == 2 && (v.detail == nil || len(v.detail.waterfall) == 0) {
		return v.load()
	}
	return nil
}
