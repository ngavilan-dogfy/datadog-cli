package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/viz"

	tea "github.com/charmbracelet/bubbletea"
)

// Dialogs have the same title bar, canvas and selection colours as the tabs.
func box(title string, lines []string, width int) string {
	width = max(8, width)
	edge := sFaint().Render("│")
	top := sFaint().Render("╭") + rule(width) + sFaint().Render("╮")
	bottom := sFaint().Render("╰") + rule(width) + sFaint().Render("╯")
	out := []string{surface(top, width+2, th.bg), edge + surface(" "+accentText("❯ "+title), width, th.surface) + edge}
	for _, line := range lines {
		out = append(out, edge+surface(" "+fit(line, width-2), width, th.bg)+edge)
	}
	out = append(out, surface(bottom, width+2, th.bg))
	return strings.Join(out, "\n")
}

// ─── pick list (shared by the pickers) ───────────────────────────

type pickItem struct {
	label, right string
	value        string
}

type pickList struct {
	ctx                                  *appCtx
	rowX, rowY, first, count, clickWidth int
	title                                string
	items                                []pickItem
	shown                                []pickItem
	cur                                  int
	query                                string
	typed                                bool // allow a free-text value (Enter on the query itself)
	onPick                               func(value string) tea.Cmd
	width                                int
	maxRows                              int
}

func (p *pickList) filter() {
	terms := queryTerms(p.query)
	p.shown = p.shown[:0]
	for _, it := range p.items {
		hay := fold(it.label + " " + it.right + " " + it.value)
		ok := true
		for _, t := range terms {
			if !strings.Contains(hay, t) {
				ok = false
				break
			}
		}
		if ok {
			p.shown = append(p.shown, it)
		}
	}
	p.cur = max(0, min(p.cur, len(p.shown)-1))
}

func (p *pickList) Update(msg tea.Msg) (modal, tea.Cmd) {
	if m, ok := msg.(tea.MouseMsg); ok {
		if k, ok := scrollKey(m); ok {
			return p.Update(k)
		}
		if m.Action == tea.MouseActionPress && m.Button == tea.MouseButtonLeft && m.X >= p.rowX && m.X < p.rowX+p.clickWidth && m.Y >= p.rowY && m.Y < p.rowY+p.count {
			p.cur = p.first + (m.Y - p.rowY)
		}
		// Clicks only select. Explicit confirmation is required for actions.
		return p, nil
	}
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return p, nil
	}
	switch k.String() {
	case "esc":
		return nil, closeModal
	case "down", "ctrl+n", "ctrl+j":
		p.cur = max(0, min(len(p.shown)-1, p.cur+1))
	case "up", "ctrl+p", "ctrl+k":
		p.cur = max(0, p.cur-1)
	case "enter":
		value := ""
		switch {
		case p.cur < len(p.shown):
			value = p.shown[p.cur].value
		case p.typed && p.query != "":
			value = strings.TrimSpace(p.query)
		default:
			return p, nil
		}
		return nil, p.onPick(value)
	case "backspace":
		if r := []rune(p.query); len(r) > 0 {
			p.query = string(r[:len(r)-1])
			p.filter()
		}
	default:
		if isPrintable(k.String()) || k.String() == " " {
			p.query += k.String()
			p.filter()
		}
	}
	return p, nil
}

func (p *pickList) View(w, h int) string {
	width := max(8, min(p.width, w-4))
	rows := max(1, min(p.maxRows, h-7))
	place := p.ctx.label("Search…", "Buscar…")
	if p.typed {
		place = p.ctx.label("Type a value…", "Escribe un valor…")
	}
	q := truncLeft(p.query, max(4, width-10)) + accentText("▏")
	if p.query == "" {
		q = accentText("▏") + secondary(place)
	}
	lines := []string{spread(q, secondary(fmt.Sprintf("%d", len(p.shown))), width-2), rule(width - 2)}
	start := min(max(0, p.cur-rows+1), max(0, len(p.shown)-rows))
	for i := start; i < min(start+rows, len(p.shown)); i++ {
		item := p.shown[i]
		content := spread(item.label, item.right, width-4)
		lines = append(lines, navLine(content, width-2, i == p.cur))
	}
	if len(p.shown) == 0 {
		msg := p.ctx.label("Nothing matches", "Sin coincidencias")
		if p.typed && p.query != "" {
			msg = "⏎ " + p.ctx.label("Use ", "Usar ") + p.query
		}
		lines = append(lines, secondary(msg))
	}
	lines = append(lines, rule(width-2), accentText("↑↓ ")+secondary(p.ctx.label("choose", "elegir"))+"   "+accentText("⏎ ")+secondary(p.ctx.label("confirm", "confirmar"))+"   "+accentText("Esc ")+secondary(p.ctx.label("back", "volver")))
	fullHeight := len(lines) + 3
	p.rowY = bodyTop + max(0, (h-fullHeight)/3) + 4
	p.rowX = max(0, (w-width-2)/2) + 1
	p.clickWidth = width
	p.first = start
	p.count = min(rows, len(p.shown)-start)
	return box(p.title, lines, width)
}

func newPickList(title string, items []pickItem, typed bool, onPick func(string) tea.Cmd) *pickList {
	p := &pickList{title: title, items: items, typed: typed, onPick: onPick, width: 64, maxRows: 14}
	p.filter()
	return p
}

// ─── time range ──────────────────────────────────────────────────

func newRangePicker(ctx *appCtx) modal {
	var items []pickItem
	for _, r := range ranges {
		label := ctx.label("Past ", "Últimos ") + viz.FormatSpan(r)
		right := ""
		if r == ctx.tr.span && ctx.tr.end.IsZero() {
			right = accentText(ctx.label("current", "actual"))
		}
		items = append(items, pickItem{label: label, right: right, value: r.String()})
	}
	p := newPickList(ctx.label("Time range", "Periodo"), items, true, func(v string) tea.Cmd {
		d, err := time.ParseDuration(v)
		if err != nil {
			d, err = parseSpan(v)
		}
		if err != nil || d <= 0 {
			return toast("Use a duration like 90m, 6h or 3d", toastErr)
		}
		ctx.tr = timeRange{span: d}
		return func() tea.Msg { return rangeChangedMsg{} }
	})
	for i, r := range ranges {
		if r == ctx.tr.span {
			p.cur = i
		}
	}
	return p
}

// parseSpan accepts 90m, 6h, 3d, 2w.
func parseSpan(s string) (time.Duration, error) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.ToLower(s), "past "))
	if strings.HasSuffix(s, "d") || strings.HasSuffix(s, "w") {
		n := 0
		unit := s[len(s)-1]
		if _, err := fmtSscan(s[:len(s)-1], &n); err != nil {
			return 0, err
		}
		if unit == 'w' {
			return time.Duration(n) * 7 * 24 * time.Hour, nil
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	return time.ParseDuration(s)
}

// ─── template variables ──────────────────────────────────────────

func newTVarPicker(ctx *appCtx, d *dashboard) modal {
	var items []pickItem
	for _, t := range d.TVars {
		items = append(items, pickItem{label: "$" + t.Name, right: fg(th.cyan).Render(t.Value), value: t.Name})
	}
	return newPickList(ctx.label("Template variables", "Variables de plantilla"), items, false, func(name string) tea.Cmd {
		for i := range d.TVars {
			if d.TVars[i].Name == name {
				return openModal(newTVarValuePicker(ctx, d, i))
			}
		}
		return nil
	})
}

func newTVarValuePicker(ctx *appCtx, d *dashboard, i int) modal {
	t := d.TVars[i]
	items := []pickItem{{label: "*", right: secondary(ctx.label("all", "todos")), value: "*"}}
	seen := map[string]bool{"*": true}
	for _, v := range append([]string{t.Value}, t.Available...) {
		if v != "" && !seen[v] {
			seen[v] = true
			items = append(items, pickItem{label: v, value: v})
		}
	}
	return newPickList("$"+t.Name+ctx.label(" · pick or type a value", " · elige o escribe un valor"), items, true, func(v string) tea.Cmd {
		d.TVars[i].Value = v
		return func() tea.Msg { return tvarsChangedMsg{} }
	})
}

// ─── help ────────────────────────────────────────────────────────

type helpModal struct {
	lines  []string
	ctx    *appCtx
	offset int
}

func newHelp(c *appCtx, screenHints []hint) modal {
	lines := []string{"", sectionTitle(c.label("This view", "En esta vista"))}
	add := func(key, desc string) { lines = append(lines, accentText(fit(key, 12))+" "+desc) }
	for _, h := range screenHints {
		add(h.key, c.localHint(h.label))
	}
	lines = append(lines, "", sectionTitle(c.label("Workspace", "Espacio de trabajo")))
	add("Tab", c.label("Now · Dashboards · Monitors · Logs · Metrics · Incident", "Ahora · Paneles · Monitores · Logs · Métricas · Incidente"))
	add("F / W", c.label("Filters by service, environment or team / on-call", "Filtros de servicio, entorno o equipo / guardia"))
	add("* / H", c.label("Toggle favorite / view history", "Guardar favorito / consultar historial"))
	add("t", c.label("Change time range", "Cambiar periodo"))
	add(": Ctrl+K", c.label("Jump to a dashboard, monitor or view", "Ir a un panel, monitor o vista"))
	add("B", c.label("Switch between braille and blocks", "Cambiar entre braille y bloques"))
	if !c.demo {
		add("C", c.label("Investigate with the configured agent", "Investigar con el agente configurado"))
	}
	add("q / Esc", c.label("Quit / back", "Salir / volver"))
	return &helpModal{ctx: c, lines: lines}
}
func (h *helpModal) Update(msg tea.Msg) (modal, tea.Cmd) {
	if m, ok := msg.(tea.MouseMsg); ok {
		if k, ok := scrollKey(m); ok {
			return h.Update(k)
		}
	}
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "down", "j":
			h.offset++
		case "up", "k":
			h.offset = max(0, h.offset-1)
		default:
			return nil, closeModal
		}
	}
	return h, nil
}
func (h *helpModal) View(w, height int) string {
	width := max(8, min(76, w-4))
	rows := max(1, height-4)
	h.offset = min(h.offset, max(0, len(h.lines)-rows))
	part := h.lines[h.offset:min(len(h.lines), h.offset+rows)]
	name := h.ctx.label("Keyboard shortcuts", "Atajos de teclado")
	if len(h.lines) > rows {
		name += fmt.Sprintf("  ·  %d–%d / %d", h.offset+1, h.offset+len(part), len(h.lines))
	}
	return box(name, part, width)
}

// ─── command palette ─────────────────────────────────────────────

func newPalette(ctx *appCtx) modal {
	var items []pickItem
	for i := 0; i < 6; i++ {
		items = append(items, pickItem{label: ctx.tabName(i), right: secondary(ctx.label("tab ", "vista ") + fmt.Sprint(i+1)), value: fmt.Sprintf("tab:%d", i)})
	}
	for _, r := range ranges {
		items = append(items, pickItem{label: ctx.label("Past ", "Últimos ") + viz.FormatSpan(r), right: secondary(ctx.label("range", "periodo")), value: "range:" + r.String()})
	}
	for _, d := range ctx.dashboards {
		items = append(items, pickItem{label: d.Title, right: secondary(ctx.label("dashboard", "panel")), value: "dash:" + d.ID + ":" + d.Title})
	}
	for _, m := range ctx.monitors {
		items = append(items, pickItem{label: stateIcon(m.OverallState) + " " + m.Name, right: sMuted().Render("monitor"), value: "mon:" + fmtInt(m.ID)})
	}
	p := newPickList(ctx.label("Jump to", "Ir a"), items, false, func(v string) tea.Cmd {
		kind, rest, _ := strings.Cut(v, ":")
		switch kind {
		case "tab":
			return switchTab(int(rest[0] - '0'))
		case "range":
			d, _ := time.ParseDuration(rest)
			ctx.tr = timeRange{span: d}
			return func() tea.Msg { return rangeChangedMsg{} }
		case "dash":
			id, title, _ := strings.Cut(rest, ":")
			return tea.Sequence(switchTab(1), push(newDashView(ctx, id, title)))
		case "mon":
			return tea.Sequence(switchTab(2), push(newMonitorView(ctx, parseInt64(rest))))
		}
		return nil
	})
	p.width = 76
	return p
}
