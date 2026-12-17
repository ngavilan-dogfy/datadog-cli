package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"

	tea "github.com/charmbracelet/bubbletea"
)

// dashList lists the organization's dashboards with a filter-as-you-type.
type dashList struct {
	parsed     *dashboard
	hit        hitRows
	cancel     context.CancelFunc
	gen        int
	previewID  string
	preview    map[string]any
	previewErr error
	ctx        *appCtx
	all        []datadog.DashboardSummary
	shown      []datadog.DashboardSummary
	err        error
	loading    bool
	cur        int
	filter     string
	editing    bool
	w, h       int
}

type dashListMsg struct {
	items []datadog.DashboardSummary
	err   error
}

func newDashList(ctx *appCtx) *dashList { return &dashList{ctx: ctx, loading: true} }

func (l *dashList) Title() string    { return "Dashboards" }
func (l *dashList) Typing() bool     { return l.editing }
func (l *dashList) SetSize(w, h int) { l.w, l.h = w, h }

func (l *dashList) Init() tea.Cmd {
	api := l.ctx.api
	return func() tea.Msg {
		items, err := api.ListDashboards()
		return dashListMsg{items, err}
	}
}

func (l *dashList) apply() {
	terms := queryTerms(l.filter)
	l.shown = l.shown[:0]
	for _, d := range l.all {
		hay := fold(d.Title + " " + d.ID + " " + d.AuthorHandle + " " + d.Description)
		ok := true
		for _, t := range terms {
			if !strings.Contains(hay, t) {
				ok = false
				break
			}
		}
		if ok {
			l.shown = append(l.shown, d)
		}
	}
	l.cur = max(0, min(l.cur, len(l.shown)-1))
}

func (l *dashList) Update(msg tea.Msg) (screen, tea.Cmd) {
	switch msg := msg.(type) {
	case dashListMsg:
		l.loading, l.err = false, msg.err
		l.all = msg.items
		l.ctx.dashboards = msg.items
		sort.SliceStable(l.all, func(i, j int) bool { return l.all[i].ModifiedAt > l.all[j].ModifiedAt })
		l.apply()
		l.previewID = ""
		return l, l.selectPreview()
	case rangeChangedMsg:
		return l, l.selectPreview()
	case previewDue:
		if msg.gen != l.gen || msg.id != l.selectedID() || l.ctx.active != 1 {
			return l, nil
		}
		api := scopedAPI(l.ctx.api, &l.cancel)
		return l, func() tea.Msg { doc, e := api.GetDashboard(msg.id); return previewReady{msg.id, msg.gen, doc, e} }
	case previewReady:
		if msg.gen == l.gen && msg.id == l.selectedID() {
			l.preview, l.previewErr = msg.doc, msg.err
			if msg.doc != nil {
				l.parsed = parseDashboard(msg.doc)
			}
		}
	case tea.MouseMsg:
		if i, ok := l.hit.index(msg); ok && i < len(l.shown) {
			if l.cur == i && !l.editing {
				return l, l.open()
			}
			l.cur = i
			return l, l.selectPreview()
		}
		if k, ok := scrollKey(msg); ok {
			return l.Update(k)
		}
	case tea.KeyMsg:
		if l.editing {
			switch msg.String() {
			case "esc":
				l.editing, l.filter = false, ""
				l.apply()
			case "enter":
				l.editing = false
			case "backspace":
				if r := []rune(l.filter); len(r) > 0 {
					l.filter = string(r[:len(r)-1])
					l.apply()
				}
			case "down", "ctrl+n":
				l.cur = max(0, min(len(l.shown)-1, l.cur+1))
			case "up", "ctrl+p":
				l.cur = max(0, l.cur-1)
			default:
				if isPrintable(msg.String()) || msg.String() == " " {
					l.filter += msg.String()
					l.apply()
				}
			}
			return l, l.selectPreview()
		}
		switch msg.String() {
		case "/":
			l.editing = true
		case "down", "j":
			l.cur = max(0, min(len(l.shown)-1, l.cur+1))
		case "up", "k":
			l.cur = max(0, l.cur-1)
		case "g", "home":
			l.cur = 0
		case "G", "end":
			l.cur = max(0, len(l.shown)-1)
		case "enter", "l", "right":
			return l, l.open()
		case "o":
			if l.cur < len(l.shown) {
				return l, openURL(l.ctx.api.DashboardURL(l.shown[l.cur].ID))
			}
		case "r":
			l.loading = true
			return l, l.Init()
		}
		return l, l.selectPreview()
	}
	return l, nil
}

// Load only the definition of the highlighted dashboard. Widget data is
// fetched on Enter, using the same definition. Ignore stale selections.
type previewReady struct {
	id  string
	gen int
	doc map[string]any
	err error
}
type previewDue struct {
	id  string
	gen int
}

func (l *dashList) selectedID() string {
	if l.cur >= 0 && l.cur < len(l.shown) {
		return l.shown[l.cur].ID
	}
	return ""
}
func (l *dashList) selectPreview() tea.Cmd {
	id := l.selectedID()
	if id == l.previewID || l.ctx.active != 1 {
		return nil
	}
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	l.gen++
	gen := l.gen
	l.previewID = id
	l.preview = nil
	l.parsed = nil
	l.previewErr = nil
	if id == "" {
		return nil
	}
	return tickFn(180*time.Millisecond, func(time.Time) tea.Msg { return previewDue{id, gen} })
}
func (l *dashList) open() tea.Cmd {
	id := l.selectedID()
	if id == "" {
		return nil
	}
	d := l.shown[l.cur]
	v := newDashView(l.ctx, id, d.Title)
	if l.previewID == id && l.preview != nil {
		v.preloaded = parseDashboard(l.preview)
	}
	l.gen++
	if l.cancel != nil {
		l.cancel()
		l.cancel = nil
	}
	return push(v)
}
func (l *dashList) View() string {
	c, d := l.ctx, layoutDesk(l.w, l.h)
	if d.rail > 0 {
		d.resize(min(45, max(d.rail, l.w*34/100)))
	}
	step := 3
	if d.height < 19 {
		step = 2
	}
	terms := queryTerms(l.filter)
	rail := d.list(&l.hit, c.label("Dashboards", "Paneles"), len(l.shown), l.cur, step, func(i int) navEntry {
		dash := l.shown[i]
		author, _, _ := strings.Cut(dash.AuthorHandle, "@")
		if author == "" {
			author = dash.ID
		}
		when := ""
		if tm, e := time.Parse(time.RFC3339Nano, dash.ModifiedAt); e == nil {
			when = " · " + c.ago(tm)
		}
		return navEntry{highlight(plainLine(dash.Title), terms, sBold(), fg(th.cyan).Bold(true)), author + when}
	}, sectionTitle(c.label("Library", "Biblioteca")), secondary(fmt.Sprintf("%d %s", len(l.all), c.label("dashboards", "paneles"))))
	out := blank(d.first())
	out = append(out, deskSearch(c, l.filter, l.editing), rule(d.main))
	switch {
	case l.loading:
		out = append(out, secondary(c.label("Loading dashboards…", "Cargando paneles…")))
	case l.err != nil:
		out = append(out, fg(th.red).Render(plainLine(l.err.Error())))
	case l.selectedID() == "":
		out = append(out, secondary(c.label("No dashboards match.", "Ningún panel coincide con el filtro.")))
	default:
		item := l.shown[l.cur]
		out = append(out, "", d.headline(plainLine(item.Title), item.ID))
		author := item.AuthorHandle
		if author == "" {
			author = "—"
		}
		out = append(out, secondary(c.label("Author", "Autor")+"  ")+author)
		if desc := plainLine(item.Description); desc != "" {
			lines := wrapPlain(desc, d.main)
			for _, line := range lines[:min(2, len(lines))] {
				out = append(out, secondary(line))
			}
		}
		if l.previewErr != nil {
			out = append(out, "", fg(th.yellow).Render("△ "+plainLine(l.previewErr.Error())))
		} else if l.preview == nil {
			out = append(out, "", secondary(c.label("Reading layout…", "Leyendo estructura…")))
		} else {
			def := l.parsed
			widgets := flatten(def.Widgets)
			groups := 0
			for _, w := range widgets {
				if w.Type == "group" {
					groups++
				}
			}
			out = append(out, "")
			out = append(out, deskSummary(d.main, navEntry{"Widgets", accentText(fmt.Sprint(len(widgets) - groups))}, navEntry{c.label("Groups", "Grupos"), fg(th.cyan).Bold(true).Render(fmt.Sprint(groups))}, navEntry{"Variables", headline(fmt.Sprint(len(def.TVars)))})...)
			if len(def.TVars) != 0 {
				var vars []string
				for _, variable := range def.TVars {
					vars = append(vars, "$"+variable.Name+" "+variable.Value)
				}
				out = append(out, secondary(strings.Join(vars, "   ")))
			}
			out = append(out, "", accentText(c.label("Contents", "Contenido")), rule(d.main))
			for _, w := range widgets {
				if len(out) >= d.height-2 {
					break
				}
				label := widgetName(w, c)
				kind := widgetKind(w, c)
				if w.Type == "group" {
					out = append(out, accentText("▼ "+label))
				} else {
					out = append(out, spread("  "+trunc(label, max(3, d.main-sw(kind)-4)), secondary(kind), d.main))
				}
			}
			if len(widgets) == 0 {
				out = append(out, secondary(c.label("No widgets.", "Sin widgets.")))
			}
		}
		for len(out) < d.height-2 {
			out = append(out, "")
		}
		actions := accentText("⏎ ") + secondary(c.label("Open dashboard", "Abrir panel"))
		if !c.demo {
			actions += "    " + accentText("o ") + secondary(c.label("Browser", "Navegador"))
		}
		out = append(out, rule(d.main), actions)
	}
	return d.body(rail, out)
}
func widgetName(w *widget, c *appCtx) string {
	if t := plainLine(w.Title); t != "" {
		return t
	}
	if content := strings.NewReplacer("**", "", "*", "", "`", "").Replace(plainLine(str(w.Def["content"]))); content != "" {
		return content
	}
	return widgetKind(w, c)
}
func widgetKind(w *widget, c *appCtx) string {
	if c.es {
		if s, ok := map[string]string{"timeseries": "Serie temporal", "query_value": "Valor", "toplist": "Ranking", "note": "Nota", "group": "Grupo", "image": "Imagen", "log_stream": "Logs", "change": "Cambio", "query_table": "Tabla", "monitor_summary": "Monitores", "hostmap": "Hosts"}[w.Type]; ok {
			return s
		}
	}
	return strings.ReplaceAll(w.Type, "_", " ")
}

func (l *dashList) Hints() []hint {
	return []hint{{"⏎", "open"}, {"/", "filter"}, {"o", "browser"}, {"r", "reload"}, {"q", "quit"}}
}
