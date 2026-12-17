package tui

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// All screens reserve the same four chrome rows. The remaining coordinates
// are shared between the drawing code and the pointer hit tests.
const chromeRows = 4
const bodyTop = 3

func (c *appCtx) label(en, es string) string {
	if c != nil && c.es {
		return es
	}
	return en
}
func (c *appCtx) tabName(i int) string {
	en := []string{"Now", "Dashboards", "Monitors", "Logs", "Metrics", "Incident"}
	es := []string{"Ahora", "Paneles", "Monitores", "Logs", "Métricas", "Incidente"}
	return c.label(en[i], es[i])
}
func (c *appCtx) ago(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	a := age(t)
	if c.es && a == "now" {
		return "ahora"
	}
	return a
}
func (c *appCtx) state(s string) string { return stateLabel(s, c.es) }
func stateLabel(s string, es bool) string {
	if !es {
		return monitorState(s)
	}
	switch monitorState(s) {
	case "Alert":
		return "Alerta"
	case "Warn":
		return "Aviso"
	case "No Data":
		return "Sin datos"
	case "Unknown":
		return "Desconocido"
	case "Ignored":
		return "Ignorado"
	case "Skipped":
		return "Omitido"
	}
	return s
}
func headline(s string) string   { return fg(th.text).Bold(true).Render(s) }
func secondary(s string) string  { return sMuted().Render(s) }
func accentText(s string) string { return sAccent().Bold(true).Render(s) }
func rule(n int) string          { return sFaint().Render(strings.Repeat(gRule, max(0, n))) }
func plainLine(s string) string  { return strings.Join(strings.Fields(ansi.Strip(s)), " ") }
func stateMark(s string) string {
	mark := stateGlyph(s)
	if monitorState(s) == "Alert" {
		mark = "◆"
	} else if monitorState(s) == "Warn" {
		mark = "◇"
	}
	return fg(stateColor(s)).Render(mark)
}
func uiSeries() []lipglossColor {
	return []lipglossColor{th.cyan, th.accent, th.red, th.blue, th.yellow, th.green, th.magenta}
}

// The frame supplies an opaque canvas, including spaces after the content.
// Restore the outer surface after nested ANSI spans without losing selections.
func surface(s string, w int, bg lipglossColor) string {
	return paintBg(fit(s, w), bg)
}
func (m *Model) header() string {
	p := deskTheme()
	name := m.ctx.tabName(m.active)
	switch s := m.top().(type) {
	case *monitorView:
		name += "  /  #" + fmtInt(s.id)
	case *dashView:
		if s.zoomed != nil {
			name += "  /  " + m.ctx.label("Zoom", "Ampliado")
		}
	case *logsView:
		if s.detail {
			name += "  /  " + m.ctx.label("Detail", "Detalle")
		}
	}
	left := "  " + fg(p.accent).Bold(true).Render("❯_ datadog  /  "+name)
	if m.ctx.onCall {
		left += "   " + fg(p.hot).Render(m.ctx.label("ON CALL", "GUARDIA"))
	}
	right := m.ctx.site
	if m.ctx.demo {
		right = "DEMO · " + m.ctx.label("simulated data", "datos simulados")
		if m.w < 62 {
			right = "DEMO"
		}
	}
	if sw(left)+sw(right)+21 <= m.w {
		left += "  " + secondary("▾  Ctrl K")
	}
	return surface(spread(left, fg(p.muted).Render(right)+"  ", m.w), m.w, p.bar)
}
func (m *Model) scopeBar() string {
	p := deskTheme()
	if v, ok := m.top().(*incidentView); ok {
		var row serviceRow
		if v.cur >= 0 && v.cur < len(v.services) {
			row = v.services[v.cur]
		}
		d := v.detail
		if d == nil {
			d = &evidence{}
		}
		return v.scopeLine(d, row, p)
	}
	scope := m.ctx.scope.query()
	if scope == "" {
		scope = m.ctx.label("All services", "Todos los servicios")
	}
	if m.ctx.demo && m.ctx.scope.query() == "" {
		scope = "acme shop"
	}
	if v, ok := m.top().(*dashView); ok {
		scope = v.title
	}
	if v, ok := m.top().(*monitorView); ok && v.mon != nil {
		if n := serviceOf(*v.mon); n != "" {
			scope = n
		}
	}
	from, to := m.ctx.tr.bounds()
	format := "15:04"
	if m.ctx.tr.span >= 24*time.Hour {
		format = "02 Jan 15:04"
	}
	period := time.UnixMilli(from).Format(format) + "–" + time.UnixMilli(to).Format(format+" MST")
	if m.active == 0 {
		period = m.ctx.label("Current status", "Estado actual")
	}
	state := m.ctx.label("connected", "conectado")
	if m.ctx.demo || m.ctx.readOnly {
		state = m.ctx.label("read only", "solo lectura")
	}
	right := fg(p.mint).Render("◉ "+state) + "  "
	if m.w < 52 {
		right = ""
	}
	space := max(8, m.w-sw(right)-sw(period)-7)
	left := "  " + accentText(trunc(plainLine(scope), space)) + "  " + fg(p.ink).Render(period)
	return surface(spread(left, right, m.w), m.w, p.bg)
}

func (c *appCtx) localHint(s string) string {
	if !c.es {
		return s
	}
	if v, ok := hintES[s]; ok {
		return v
	}
	return s
}

var hintES = map[string]string{
	"open": "abrir", "browser": "navegador", "refresh": "actualizar", "reload": "recargar", "back": "volver", "quit": "salir",
	"select": "seleccionar", "choose": "elegir", "cancel": "cancelar", "confirm": "confirmar", "scroll": "desplazar", "search": "buscar",
	"filter": "filtrar", "filters": "filtros", "scope": "ámbito", "time": "periodo", "jump": "ir a", "help": "ayuda", "tabs": "vistas",
	"mute": "silenciar", "unmute": "reactivar", "investigate": "investigar", "error logs": "errores", "details": "detalles", "detail": "detalle",
	"close": "cerrar", "query": "consulta", "live": "directo", "only this service": "solo este servicio", "more": "más", "next/prev log": "otro registro",
	"clear": "limpiar", "complete": "completar", "run": "ejecutar", "aggregation": "agregación", "group by": "agrupar", "series": "series",
	"move": "mover", "zoom": "ampliar", "variables": "variables", "fold all": "plegar", "size": "tamaño", "dashboard": "panel",
	"favorite": "favorito", "history": "historial", "service": "servicio", "view": "vista", "compare": "comparar", "trace ID": "ID de traza",
	"changes, logs, traces": "cambios, logs, trazas", "return to Now": "volver a Ahora", "split": "dividir", "widget": "widget", "logs": "logs",
}

func (m *Model) viewHints() []hint {
	hints := m.top().Hints()
	if !m.ctx.readOnly && !m.ctx.demo {
		return hints
	}
	visible := make([]hint, 0, len(hints))
	for _, h := range hints {
		if m.ctx.readOnly && (h.label == "mute" || h.label == "unmute") {
			continue
		}
		if m.ctx.demo && (h.key == "o" || h.key == "C") {
			continue
		}
		visible = append(visible, h)
	}
	return visible
}

func (m *Model) footer() string {
	p := deskTheme()
	hints := m.viewHints()
	if _, ok := m.top().(*incidentView); ok {
		hints = []hint{{"↑↓", "service"}, {"1–3", "view"}, {"Esc", "back"}, {"b", "compare"}, {"s", "split"}, {"F", "filters"}, {"?", "help"}, {"T", "trace ID"}, {"r", "refresh"}, {"q", "quit"}}
	} else if !m.typing() {
		if _, dashboard := m.top().(*dashView); dashboard {
			hints = append([]hint{{"^K", "tabs"}}, hints...)
		} else {
			hints = append([]hint{{"Tab", "tabs"}}, hints...)
		}
		hints = append(hints, hint{"t", "time"}, hint{"F", "filters"}, hint{":", "jump"}, hint{"?", "help"})
	}
	if m.modal != nil {
		hints = []hint{{"↑↓", "choose"}, {"⏎", "confirm"}, {"Esc", "cancel"}}
		if _, ok := m.modal.(*helpModal); ok {
			hints = []hint{{"↑↓", "scroll"}, {"Esc", "close"}}
		}
	}
	var line string
	for _, h := range hints {
		next := "  " + accentText(h.key) + " " + secondary(m.ctx.localHint(h.label))
		if sw(line)+sw(next) <= m.w-1 {
			line += next
		}
	}
	if m.toast != nil {
		color := p.accent
		if m.toast.kind == toastErr {
			color = p.hot
		} else if m.toast.kind == toastOK {
			color = p.mint
		}
		line = "  " + fg(color).Render(plainLine(m.toast.text))
	} else if m.ctx.update != "" {
		line = spread(line, fg(p.mint).Render(m.ctx.update+" · datadog update  "), m.w)
	}
	return surface(line, m.w, p.bar)
}

type desk struct{ width, height, rail, pad, main int }

func layoutDesk(w, h int) desk {
	d := desk{width: w, height: h, pad: 1}
	if w >= 56 {
		d.rail = min(40, max(18, w*29/100))
	}
	if w >= 100 {
		d.pad = 2
	}
	d.resize(d.rail)
	return d
}
func (d *desk) resize(w int) {
	d.rail = max(0, w)
	d.main = max(1, d.width-d.rail-boolInt(d.rail > 0)-2*d.pad)
}
func (d desk) body(left, right []string) string {
	lines := make([]string, 0, max(0, d.height))
	border := surface(sFaint().Render("│"), 1, th.bg)
	for y := 0; y < d.height; y++ {
		var l, r string
		if y < len(left) {
			l = left[y]
		}
		if y < len(right) {
			r = right[y]
		}
		line := ""
		if d.rail > 0 {
			line = surface(l, d.rail, th.bg) + border
		}
		line += surface(strings.Repeat(" ", d.pad)+fit(r, d.main), d.width-sw(line), th.bg)
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
func (d desk) first() int {
	if d.height >= 26 {
		return 1
	}
	return 0
}
func (d desk) headline(a, b string) string {
	if b == "" || sw(b) > d.main/2 {
		return headline(trunc(a, d.main))
	}
	return spread(headline(trunc(a, d.main-sw(b)-2)), secondary(b), d.main)
}
func sectionTitle(title string) string { return sMuted().Bold(true).Render(strings.ToUpper(title)) }
func navLine(text string, width int, selected bool) string {
	if selected {
		return paintBg(fit(accentText(gSel)+" "+text, width), th.sel)
	}
	return fit("  "+text, width)
}

type hitRows struct {
	width   int
	indices []int
}

func (h *hitRows) index(m tea.MouseMsg) (int, bool) {
	y := m.Y - bodyTop
	if m.Action != tea.MouseActionPress || m.Button != tea.MouseButtonLeft || m.X < 0 || m.X >= h.width || y < 0 || y >= len(h.indices) {
		return 0, false
	}
	return h.indices[y], h.indices[y] >= 0
}

type navEntry struct{ title, sub string }

func (d desk) list(hit *hitRows, label string, n, selected, step int, entry func(int) navEntry, bottom ...string) []string {
	top := d.first()
	lines := make([]string, max(0, d.height))
	if hit != nil {
		hit.width = d.rail
		hit.indices = make([]int, len(lines))
		for i := range hit.indices {
			hit.indices[i] = -1
		}
	}
	if d.rail == 0 || len(lines) <= top {
		return lines
	}
	w := max(1, d.rail-3)
	if len(bottom)+6 >= d.height {
		bottom = nil
	}
	end := len(lines)
	if len(bottom) > 0 {
		end -= len(bottom) + 1
		lines[end] = "  " + rule(max(1, w-1))
		for i, s := range bottom {
			lines[end+1+i] = "  " + trunc(s, w)
		}
	}
	title := sectionTitle(label)
	if n > 0 {
		count := fmt.Sprintf("%d/%d", selected+1, n)
		if selected < 0 {
			count = fmt.Sprint(n)
		}
		if sw(title)+sw(count)+1 <= w {
			title = spread(title, secondary(count), w)
		}
	}
	lines[top] = "  " + title
	top += 2
	if n == 0 || end <= top {
		return lines
	}
	step = max(1, min(step, end-top))
	count := max(1, (end-top)/step)
	start := max(0, min(selected-count/2, n-count))
	for i := start; i < min(start+count, n); i++ {
		item := entry(i)
		y := top + (i-start)*step
		lines[y] = navLine(item.title, d.rail, i == selected)
		if step > 1 {
			lines[y+1] = navLine(secondary(item.sub), d.rail, i == selected)
		}
		if hit != nil {
			hit.indices[y] = i
			if step > 1 {
				hit.indices[y+1] = i
			}
		}
	}
	return lines
}
func scrollKey(msg tea.MouseMsg) (tea.KeyMsg, bool) {
	if msg.Action == tea.MouseActionPress {
		if msg.Button == tea.MouseButtonWheelDown {
			return tea.KeyMsg{Type: tea.KeyDown}, true
		}
		if msg.Button == tea.MouseButtonWheelUp {
			return tea.KeyMsg{Type: tea.KeyUp}, true
		}
	}
	return tea.KeyMsg{}, false
}
func deskSummary(width int, items ...navEntry) []string {
	if len(items) == 0 {
		return nil
	}
	lines := []string{"", ""}
	for i, it := range items {
		w := (i+1)*width/len(items) - i*width/len(items)
		lines[0] += fit(secondary(it.title), w)
		lines[1] += fit(it.sub, w)
	}
	return lines
}
func deskSearch(c *appCtx, value string, editing bool) string {
	if editing {
		return accentText("/ ") + value + accentText("▏")
	}
	if value != "" {
		return accentText("/ ") + value
	}
	return secondary("/ " + c.label("filter", "filtrar"))
}
func noData(d desk, message string) string { return d.body(nil, []string{"", secondary(message)}) }
