package tui

import (
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	colorful "github.com/lucasb-eyer/go-colorful"
	"github.com/muesli/termenv"
)

// Shared by every TUI screen. Select light or dark from the terminal.
type palette struct {
	dark bool

	bg      lipgloss.TerminalColor // content background
	surface lipgloss.TerminalColor // header/footer bars, widget titles
	sel     lipgloss.TerminalColor // selected row, focused widget
	faint   lipgloss.TerminalColor // rules, borders
	muted   lipgloss.TerminalColor // secondary text
	text    lipgloss.TerminalColor // body text

	accent  lipgloss.TerminalColor
	red     lipgloss.TerminalColor
	green   lipgloss.TerminalColor
	yellow  lipgloss.TerminalColor
	blue    lipgloss.TerminalColor
	magenta lipgloss.TerminalColor
	cyan    lipgloss.TerminalColor
}

// th is the active palette. Tests get the deterministic fallback.
var th = fallbackPalette()

// A single set of semantic colours for the shell, screens, charts and dialogs.
type deskColors struct{ bg, bar, ink, muted, rule, accent, hot, mint lipgloss.Color }

func deskTheme() deskColors { return colorsFor(th.dark) }
func colorsFor(dark bool) deskColors {
	if dark {
		return deskColors{"#121420", "#2e254c", "#e9e9fa", "#b1b8d2", "#42455d", "#bda8ff", "#ff977e", "#6ddcc8"}
	}
	return deskColors{"#f8f9ff", "#ece5fc", "#222338", "#525976", "#c7cbe1", "#5834ad", "#a23821", "#006c70"}
}

func fallbackPalette() palette { return paletteFor(true) }
func paletteFor(dark bool) palette {
	p := colorsFor(dark)
	a := palette{dark: dark, bg: p.bg, surface: p.bar, sel: p.bar, faint: p.rule, muted: p.muted, text: p.ink, accent: p.accent, red: p.hot, green: p.mint, cyan: p.mint, magenta: p.accent, blue: lipgloss.Color("#93bfff"), yellow: lipgloss.Color("#ffce78")}
	if !dark {
		a.blue = lipgloss.Color("#215ab4")
		a.yellow = lipgloss.Color("#955705")
	}
	return a
}

func initTheme() {
	if os.Getenv("NO_COLOR") != "" {
		return
	}
	out := termenv.NewOutput(os.Stdout)
	if bg, ok := rgbOf(out.BackgroundColor()); ok {
		_, _, l := bg.Hcl()
		th = paletteFor(l < .5)
	}
}

func rgbOf(c termenv.Color) (colorful.Color, bool) {
	rgb, ok := c.(termenv.RGBColor)
	if !ok {
		return colorful.Color{}, false
	}
	col, err := colorful.Hex(string(rgb))
	if err != nil {
		return colorful.Color{}, false
	}
	return col, true
}

// ─── style shorthands ────────────────────────────────────────────

func fg(c lipgloss.TerminalColor) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

func sMuted() lipgloss.Style  { return fg(th.muted) }
func sFaint() lipgloss.Style  { return fg(th.faint) }
func sAccent() lipgloss.Style { return fg(th.accent) }
func sBold() lipgloss.Style   { return fg(th.text).Bold(true) }

func lipglossStyle() lipgloss.Style { return lipgloss.NewStyle() }

// ─── glyphs ──────────────────────────────────────────────────────
//
// Every glyph below exists in common programming fonts (checked against Fira
// Mono): missing glyphs fall back to other fonts and break the column grid.

const (
	gSel      = "▎"
	gBullet   = "•"
	gDot      = "·"
	gEllipsis = "…"
	gArrow    = "→"
	gUp       = "↑"
	gDown     = "↓"
	gOpen     = "▼"
	gClosed   = "►"
	gRule     = "─"
	gEnter    = "⏎"
	gBar      = "▌"
)

var spinnerFrames = []string{"◐", "◓", "◑", "◒"}

// ─── Datadog semantics ───────────────────────────────────────────

// monitorState normalizes Datadog's overall_state values.
func monitorState(s string) string {
	switch strings.ToLower(s) {
	case "alert":
		return "Alert"
	case "warn":
		return "Warn"
	case "no data":
		return "No Data"
	case "ok":
		return "OK"
	case "skipped":
		return "Skipped"
	case "ignored":
		return "Ignored"
	}
	if s == "" {
		return "Unknown"
	}
	return s
}

// stateRank orders monitor groups: what needs you first.
func stateRank(state string) int {
	switch monitorState(state) {
	case "Alert":
		return 0
	case "Warn":
		return 1
	case "No Data":
		return 2
	case "Unknown", "Skipped", "Ignored":
		return 3
	}
	return 4 // OK
}

func stateColor(state string) lipgloss.TerminalColor {
	switch monitorState(state) {
	case "Alert":
		return th.red
	case "Warn":
		return th.yellow
	case "No Data":
		return th.magenta
	case "OK":
		return th.green
	}
	return th.muted
}

func stateGlyph(state string) string {
	switch monitorState(state) {
	case "Alert":
		return "●"
	case "Warn":
		return "◐"
	case "No Data":
		return "◇"
	case "OK":
		return "○"
	}
	return "·"
}

func stateIcon(state string) string { return fg(stateColor(state)).Render(stateGlyph(state)) }

// logStatusColor colors a log line by its status.
func logStatusColor(status string) lipgloss.TerminalColor {
	switch strings.ToLower(status) {
	case "emergency", "alert", "critical", "error", "err":
		return th.red
	case "warn", "warning":
		return th.yellow
	case "notice", "info":
		return th.blue
	case "debug", "trace":
		return th.muted
	case "ok", "success":
		return th.green
	}
	return th.muted
}
