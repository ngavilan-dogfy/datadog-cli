package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Keep colour, keyboard and pointer affordances in the same terminal grid.
// The rest of the app continues to use the user's terminal palette.
type deskColors struct{ bg, bar, ink, muted, rule, accent, hot, mint lipgloss.Color }

func incidentColors() deskColors {
	if th.dark {
		return deskColors{"#121420", "#2e254c", "#e9e9fa", "#b1b8d2", "#42455d", "#bda8ff", "#ff977e", "#6ddcc8"}
	}
	return deskColors{"#f8f9ff", "#ece5fc", "#222338", "#525976", "#c7cbe1", "#5834ad", "#a23821", "#006c70"}
}
func (v *incidentView) tr(en, es string) string {
	if v.ctx.es {
		return es
	}
	return en
}
func (v *incidentView) banner(w int) string {
	p := incidentColors()
	left := "  " + fg(p.accent).Bold(true).Render("❯_ datadog  /  "+v.tr("Incident", "Incidente"))
	if v.ctx.onCall {
		left += "   " + fg(p.hot).Render(v.tr("ON CALL", "GUARDIA"))
	}
	right := v.ctx.site
	if v.ctx.demo {
		right = "DEMO · " + v.tr("simulated data", "datos simulados")
	}
	if w < 62 && v.ctx.demo {
		right = "DEMO"
	}
	return paintBg(spread(left, fg(p.muted).Render(right)+"  ", w), p.bar)
}
func (v *incidentView) shortcuts(w int, msg *toastMsg) string {
	p := incidentColors()
	hints := []hint{{"↑↓", v.tr("service", "servicio")}, {"1–3", v.tr("view", "vista")}, {"Esc", v.tr("Now", "volver")}, {"b", v.tr("compare", "comparar")}, {"s", v.tr("split", "dividir")}, {"F", v.tr("filters", "filtros")}, {"?", v.tr("help", "ayuda")}, {"T", v.tr("trace", "traza")}, {"r", v.tr("refresh", "recargar")}, {"q", v.tr("quit", "salir")}}
	var line string
	for _, h := range hints {
		next := "  " + fg(p.accent).Bold(true).Render(h.key) + " " + fg(p.muted).Render(h.label)
		if sw(line)+sw(next) > w-1 {
			continue
		}
		line += next
	}
	if msg != nil {
		line = "  " + fg(p.accent).Render(msg.text)
	}
	return paintBg(fit(line, w), p.bar)
}

type deskGrid struct{ rail, height, pad, item, first, count, chart, tab, stats int }

func (v *incidentView) grid() deskGrid {
	g := deskGrid{height: max(1, v.h-2), item: 3, chart: 3, pad: 1}
	if v.w >= 56 {
		g.rail = min(40, max(18, v.w*29/100))
	}
	if g.height < 20 {
		g.item = 2
		g.chart = 2
	}
	if g.height < 15 {
		g.chart = 1
	}
	if g.height >= 28 {
		g.pad = 2
		g.item = 4
		g.chart = 4
	}
	g.stats = 5
	if g.height < 16 {
		g.stats = 0
	}
	g.count = min(len(v.services), max(1, (g.height-g.stats-g.pad-1)/g.item))
	g.first = max(0, min(v.cur-g.count/2, len(v.services)-g.count))
	// Headline, spacing, labels, values, bar plots, baselines, spacing.
	g.tab = g.pad + 5 + g.chart
	if g.height < 15 {
		g.tab -= 2
	}
	return g
}
func (v *incidentView) tabLabels(width int) []string {
	a := []string{"1 " + v.tr("Changes", "Cambios"), "2 Logs", "3 " + v.tr("Traces", "Trazas"), "s " + v.tr("Split", "Dividir")}
	if width < 44 {
		a[3] = v.tr("Split", "Doble")

	}
	if width < 39 {
		a[0] = v.tr("Changes", "Cambios")
		a[1] = "Logs"
		a[2] = v.tr("Traces", "Trazas")
	}
	if width < 33 {
		a = []string{"1", "2", "3", v.tr("Split", "Doble")}
	}
	return a
}
func (v *incidentView) handlePointer(m tea.MouseMsg) tea.Cmd {
	if m.Action != tea.MouseActionPress {
		return nil
	}
	g := v.grid()
	if m.Button == tea.MouseButtonWheelUp || m.Button == tea.MouseButtonWheelDown {
		step := 1
		if m.Button == tea.MouseButtonWheelUp {
			step = -1
		}
		if m.X < g.rail {
			return v.selectRow(v.cur + step)
		}
		v.scroll = max(0, v.scroll+step*2)
		return nil
	}
	if m.Button != tea.MouseButtonLeft {
		return nil
	}
	y := m.Y - 3
	if m.X < g.rail {
		offset := y - g.pad - 1
		if offset >= 0 && offset < g.count*g.item {
			return v.selectRow(g.first + offset/g.item)
		}
		if g.stats > 0 && y >= g.height-g.stats && y < g.height-g.stats+3 {
			v.compare = (v.compare + 1) % 4
			return v.load()
		}
	}
	if y == g.tab {
		start := g.pad
		if g.rail > 0 {
			start += g.rail + 1
		}
		for i, label := range v.tabLabels(v.w - start - g.pad) {
			end := start + sw(label) + 2
			if m.X >= start && m.X < end {
				return v.selectPage(i)
			}
			start = end + 1
		}
	}
	return nil
}
func (v *incidentView) comparison(short bool) string {
	if v.ctx.es {
		if short {
			return []string{"Ayer", "Hace 7d", "Anterior", "Predeploy"}[v.compare]
		}
		return []string{"Misma hora de ayer", "Hace una semana", "Periodo anterior", "Antes del deploy"}[v.compare]
	}
	if short {
		return []string{"Yesterday", "7d ago", "Prior", "Pre-deploy"}[v.compare]
	}
	return comparisons[v.compare]
}
func (v *incidentView) headline(s serviceRow) string {
	if v.ctx.es && v.ctx.demo {
		switch s.monitorID {
		case 4101:
			return "El p95 supera el umbral de 800 ms"
		case 4102:
			return "Falla la autorización de pagos"
		case 4105:
			return "Se reinician los pods del carrito"
		case 4106:
			return "Cola de inventario sin datos"
		}
	}
	if s.alert != "" && stateRank(s.state) < 3 {
		return s.alert
	}
	if s.name == "" {
		return v.tr("Service overview", "Resumen de servicio")
	}
	return s.name + "  ·  " + v.rowNote(s)
}
func (v *incidentView) rowNote(s serviceRow) string {
	if v.ctx.demo {
		switch s.monitorID {
		case 4101:
			return v.tr("Elevated latency", "Latencia elevada")
		case 4102:
			return v.tr("Provider errors", "Errores del proveedor")
		case 4105:
			return v.tr("Pod restarts", "Reinicios de pods")
		case 4106:
			return v.tr("No queue data", "Cola sin datos")
		}
	}
	if s.alert != "" && stateRank(s.state) < 3 {
		name := s.alert
		if strings.HasPrefix(strings.ToLower(name), strings.ToLower(s.name)+" ") {
			_, name, _ = strings.Cut(name, " ")
		}
		return name
	}
	if s.state == "unmonitored" || s.state == "unknown" {
		return v.tr("No tagged monitor", "Sin monitor etiquetado")
	}
	if s.team != "" {
		return v.tr("Team ", "Equipo ") + s.team
	}
	return s.state
}
func (v *incidentView) rosterLines(g deskGrid, p deskColors, partial bool) []string {
	out := make([]string, g.height)
	if g.rail == 0 {
		return out
	}
	for i := range out {
		out[i] = paintBg(fit("", g.rail), p.bg)
	}
	put := func(y int, line string, selected bool) {
		if y < 0 || y >= len(out) {
			return
		}
		bg := p.bg
		prefix := " "
		if selected {
			bg = p.bar
			prefix = fg(p.accent).Render(gSel)
		}
		out[y] = paintBg(prefix+fit(" "+line, g.rail-1), bg)
	}
	heading := fmt.Sprintf("%s · %d", v.tr("SERVICES", "SERVICIOS"), len(v.services))
	if g.count < len(v.services) && g.rail >= 23 {
		heading = spread(heading, fmt.Sprintf("%d/%d ", v.cur+1, len(v.services)), g.rail-2)
	}
	put(g.pad-1, fg(p.muted).Bold(true).Render(heading), false)
	for j := 0; j < g.count; j++ {
		i := g.first + j
		s := v.services[i]
		y := g.pad + 1 + j*g.item
		selected := i == v.cur
		clr := p.muted
		mark := "◇"
		switch monitorState(s.state) {
		case "Alert":
			clr = p.hot
			mark = "◆"
		case "Warn":
			clr = p.accent
		case "OK":
			clr = p.mint
			mark = "○"
		}
		if s.priority > 0 && stateRank(s.state) < 3 {
			mark += fmt.Sprintf(" P%d", s.priority)
		} else if s.state == "OK" {
			mark += " OK"
		}
		put(y, fg(clr).Render(mark)+" "+fg(p.ink).Bold(selected).Render(s.name), selected)
		put(y+1, fg(p.muted).Render(v.rowNote(s)), selected)
		if g.item == 4 {
			put(y+2, "", selected)
		}
	}
	if g.stats > 0 {
		y := g.height - g.stats
		put(y, fg(p.rule).Render(strings.Repeat(gRule, max(1, g.rail-4))), false)
		put(y+1, fg(p.muted).Render(v.tr("Comparison", "Comparación")), false)
		put(y+2, fg(p.ink).Render(v.comparison(false)), false)
		note := fg(p.mint).Render(v.tr("● Data available", "● Datos disponibles"))
		if partial {
			note = fg(p.hot).Render(v.tr("△ Partial data", "△ Cobertura parcial"))
		}
		if v.loading {
			note = fg(p.muted).Render(v.tr("Updating…", "Actualizando…"))
		}
		put(y+4, note, false)
	}
	return out
}

// Reduce every time bucket to a column, retaining peaks and visible gaps.
// Each chart has its own zero-based scale. A missing bucket is blank.
func barStrip(values []float64, width, height int) []string {
	if width <= 0 || height <= 0 {
		return nil
	}
	bars := min(len(values), width)
	if width >= 20 {
		bars = min(bars, (width+1)/2)
	}
	if bars == 0 {
		return make([]string, height)
	}
	cols := make([]float64, bars)
	peak := 0.0
	for i := range cols {
		cols[i] = math.NaN()
		for _, x := range values[i*len(values)/bars : (i+1)*len(values)/bars] {
			if math.IsNaN(x) || math.IsInf(x, 0) {
				continue
			}
			if math.IsNaN(cols[i]) || x > cols[i] {
				cols[i] = x
			}
			peak = max(peak, x)
		}
	}
	levels := []rune(" ▁▂▃▄▅▆▇█")
	out := make([]string, height)
	for y := 0; y < height; y++ {
		var b strings.Builder
		for i, x := range cols {
			if i > 0 && width >= 2*bars-1 {
				b.WriteByte(' ')
			}
			value := 0
			if !math.IsNaN(x) {
				value = 1
				if peak > 0 {
					value = max(1, int(math.Round(x/peak*float64(height*8))))
				}
			}
			b.WriteRune(levels[max(0, min(8, value-(height-1-y)*8))])
		}
		out[y] = b.String()
	}
	return out
}
func (v *incidentView) measurements(d *evidence, width, height int, p deskColors) []string {
	out := make([]string, height+3)
	labels := [3]string{v.tr("Traffic", "Peticiones"), v.tr("Errors", "Errores"), v.tr("Mean p95", "Latencia p95")}
	for group, k := range []int{2, 1, 0} {
		size := (group+1)*width/3 - group*width/3
		val, base := d.current[k], d.base[k]
		if val == "" {
			val = "—"
		}
		if base == "" {
			base = "—"
		}
		if v.ctx.es {
			val = strings.ReplaceAll(val, ".", ",")
			base = strings.ReplaceAll(base, ".", ",")
		}
		color := p.hot
		if k == 0 {
			color = p.mint
		}
		if val == "—" {
			color = p.muted
		}
		label := labels[k]
		if sw(label) >= size && k == 2 {
			label = "p95"
		}
		out[0] += fit(fg(p.muted).Render(label), size)
		out[1] += fit(fg(color).Bold(true).Render(val), size)
		for i, line := range barStrip(d.plots[k], max(1, size-2), height) {
			out[2+i] += fit(fg(color).Render(line), size)
		}
		before := v.comparison(true) + " " + base
		if sw(before) >= size {
			before = "vs " + base
		}
		out[height+2] += fit(fg(p.muted).Render(before), size)
	}
	return out
}
func (v *incidentView) scopeLine(d *evidence, svc serviceRow, p deskColors) string {
	name := svc.name
	if name == "" {
		name = v.tr("Services", "Servicios")
	}
	env := v.ctx.scope.Env
	if env == "" {
		env = v.tr("all envs", "todos los entornos")
		if v.ctx.demo {
			env = "prod"
		}
	}
	left := "  " + fg(p.accent).Bold(true).Render(name) + "  " + fg(p.ink).Render(env)
	if !d.to.IsZero() {
		format := "15:04"
		if d.to.Sub(d.from) >= 24*time.Hour {
			format = "02 Jan 15:04"
		}
		period := d.from.Local().Format(format) + "–" + d.to.Local().Format(format+" MST")
		left += "  " + fg(p.ink).Render(period)
	}
	state := v.tr("connected", "conectado")
	if v.ctx.readOnly || v.ctx.demo {
		state = v.tr("read only", "solo lectura")
	}
	if v.w >= 106 && svc.team != "" {
		left += fg(p.muted).Render("  ·  " + v.tr("team ", "equipo ") + svc.team)
	}
	return paintBg(spread(left, fg(p.mint).Render("◉ "+state)+"  ", v.w), p.bg)
}
func (v *incidentView) View() string {
	if v.w < 1 || v.h < 1 {
		return ""
	}
	g, p := v.grid(), incidentColors()
	d := v.detail
	if d == nil {
		d = &evidence{}
	}
	var svc serviceRow
	if v.cur >= 0 && v.cur < len(v.services) {
		svc = v.services[v.cur]
	}
	info := v.rosterErr
	if len(d.warnings) > 0 {
		if info != "" {
			info += " · "
		}
		info += strings.Join(d.warnings, " · ")
	}
	if info == "" && !v.loading && v.detail != nil && svc.name != "" {
		for _, value := range d.current {
			if value == "" || value == "—" {
				info = v.tr("Some HTTP series are missing", "Faltan series HTTP")
				break
			}
		}
	}
	stale := !d.at.IsZero() && now().Sub(d.at) > 2*time.Minute
	if stale {
		info = v.tr("Stale data", "Datos desactualizados") + " · " + age(d.at)
	}
	if svc.name == "" && !v.loading && info == "" {
		info = v.tr("No services · press F to select a scope", "Sin servicios · pulsa F para elegir un filtro")
	}
	rail := v.rosterLines(g, p, info != "")
	border := ""
	if g.rail > 0 {
		border = paintBg(fg(p.rule).Render("│"), p.bg)
	}
	right := v.w - g.rail - sw(border)
	width := max(1, right-2*g.pad)
	pane := make([]string, g.height)
	put := func(i int, line string) {
		if i >= 0 && i < len(pane) {
			pane[i] = line
		}
	}
	title := v.headline(svc)
	if g.rail == 0 && svc.name != "" {
		title = svc.name + " · " + title
	}
	if v.loading && v.detail == nil {
		title = v.tr("Loading evidence…", "Cargando datos…")
	}
	if v.traceID != "" && v.page == 2 {
		title = v.tr("Trace ", "Traza ") + v.traceID
	}
	put(g.pad-1, fg(p.ink).Bold(true).Render(title))
	metrics := v.measurements(d, width, g.chart, p)
	top := g.pad + 1
	if g.height < 15 {
		top--
	}
	for i, line := range metrics {
		put(top+i, line)
	}
	var tabs []string
	for i, label := range v.tabLabels(width) {
		text := fg(p.muted).Render(" " + label + " ")
		if v.page == i {
			text = fg(p.accent).Bold(true).Render("[" + label + "]")
		}
		tabs = append(tabs, text)
	}
	put(g.tab, strings.Join(tabs, " "))
	rule := fg(p.rule).Render(strings.Repeat(gRule, width))
	put(g.tab+1, rule)
	detail := [][]string{d.changes, d.logs, d.waterfall, d.logs}[v.page]
	if len(detail) == 0 {
		msg := v.tr("No matching records", "Sin registros en este intervalo")
		if v.loading {
			msg = v.tr("Loading…", "Cargando…")
		}
		detail = []string{msg}
	}
	// Preserve the last visible page when a refresh returns fewer rows.
	room := max(1, g.height-g.tab-4)
	n := len(detail)
	if v.page == 3 && width >= 48 {
		n = max(n, len(d.changes))
	}
	v.scroll = min(v.scroll, max(0, n-room))
	off := v.scroll
	for i := 0; i < room; i++ {
		j := off + i
		line := ""
		format := func(text string) string {
			if v.page == 2 {
				return text
			}
			stamp, msg, ok := strings.Cut(text, "  ")
			if !ok {
				return fg(p.muted).Render(text)
			}
			return fg(p.muted).Render(stamp) + "  " + fg(p.ink).Render(msg)
		}
		if v.page == 3 && width >= 48 {
			n := width / 2
			if j < len(d.changes) {
				line = format(d.changes[j])
			}
			line = fit(line, n-1) + fg(p.rule).Render("│") + " "
			if j < len(d.logs) {
				line += format(d.logs[j])
			}
		} else if j < len(detail) {
			line = format(detail[j])
		}
		put(g.tab+2+i, line)
	}
	if g.height >= 15 {
		put(g.height-2, rule)
		elapsed := age(d.at)
		if elapsed == "now" && v.ctx.es {
			elapsed = "ahora"
		}
		status := fg(p.muted).Render(v.tr("Updated ", "Actualizado ") + elapsed)
		if v.page == 2 && len(d.waterfall) > 0 {
			status = fg(p.muted).Render(v.tr("Indexed spans · missing parents may hide parts of a trace", "Spans indexados · el muestreo puede ocultar parte de la traza"))
		} else if d.lastDeploy != "" {
			status = fg(p.accent).Render(v.tr("Deploy", "Despliegue")) + "  " + fg(p.muted).Render(d.lastDeploy)
		}
		if v.loading {
			status = fg(p.muted).Render(v.tr("Refreshing…", "Actualizando…"))
		}
		if info != "" {
			status = fg(p.hot).Render("△ " + strings.Join(strings.Fields(info), " "))
		}
		put(g.height-1, status)
	}
	lines := []string{v.scopeLine(d, svc, p), paintBg(fg(p.rule).Render(strings.Repeat(gRule, v.w)), p.bg)}
	for i, line := range pane {
		lines = append(lines, rail[i]+border+paintBg(fit(strings.Repeat(" ", g.pad)+fit(line, width), right), p.bg))
	}
	return frame(strings.Join(lines, "\n"), v.w, v.h)
}
