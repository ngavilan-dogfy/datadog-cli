package cmd

import (
	"fmt"
	"strings"

	"github.com/ngavilan-dogfy/datadog-cli/internal/demo"
	"github.com/ngavilan-dogfy/datadog-cli/internal/selfupdate"
	"github.com/ngavilan-dogfy/datadog-cli/internal/uiprefs"
	"github.com/ngavilan-dogfy/datadog-cli/tui"

	"github.com/spf13/cobra"
)

var (
	uiLang                  string
	uiScope                 tui.Scope
	uiAgent, uiTrace        string
	uiOnCall, uiSaveHistory bool
	uiTab                   string
	uiDemo                  bool
	uiFile                  string
)

var _ tui.API = (*demo.API)(nil)

var uiCmd = &cobra.Command{
	Use:   "ui [dashboard-id | dashboard link]",
	Short: "Incident workspace, dashboards, monitors, logs and metrics in your terminal",
	Long: `An interactive Datadog in your terminal.

Tabs (1-6): Now · Dashboards · Monitors · Logs · Metrics · Incident

Dashboards render like in Datadog — time series, query values, top lists,
notes, groups, log streams, monitor summaries — with template variables and
a shared time range. Move between widgets with the arrows (or hjkl), zoom
one with enter to read exact values under a cursor, and fold groups.

Charts are drawn with braille dots (finer, needs a font with braille) or
blocks (works everywhere): press B to switch; the choice is remembered.

Keys (press ? for help, Ctrl+K or click the title to jump between views):
  Tab cycles screens · t time · F scope · W on call · * favorite · H history
  Incident: ↑↓ services · 1 changes · 2 logs · 3 traces · Esc back to Now
  ←→ views · b compare · s split · T trace ID · click a service or view
  v template variables · ⏎ open/zoom · o browser
  r refresh · B chart style · q back/quit

Examples:
  datadog ui                           # open the incident workspace
  datadog ui --tab now                 # organization overview
  datadog ui abc-def-ghi               # open a dashboard right away
  datadog ui https://app.datadoghq.eu/dashboard/abc-def-ghi/on-call
  datadog ui --tab monitors
  datadog ui --demo --lang es          # explore all six tabs in Spanish
  datadog ui --tab incident --service checkout --env prod --agent codex
  datadog ui --on-call --team platform
  datadog ui --tab traces --trace 8202096045573558039
  datadog ui --file new-dashboard.json # preview a dashboard you're writing; reloads on save
  datadog ui --demo                    # try it with a made-up org, no keys needed`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		lang := uiLang
		if lang == "" {
			lang = uiprefs.UILanguage()
		}
		if lang != "" && lang != "es" && lang != "en" {
			return fmt.Errorf("--lang must be es or en")
		}
		if uiAgent != "claude" && uiAgent != "codex" {
			return fmt.Errorf("--agent must be codex or claude")
		}
		for _, value := range []string{uiScope.Service, uiScope.Env, uiScope.Team} {
			if value != "" && !validScope.MatchString(value) {
				return fmt.Errorf("invalid tag %q", value)
			}
		}
		if uiTrace != "" {
			if _, err := traceIDFromArg(uiTrace); err != nil {
				return err
			}
			uiTrace, _ = traceIDFromArg(uiTrace)
			uiTab = "traces"
		}
		if uiFile != "" {
			if _, err := readDashboardFile(uiFile); err != nil {
				return err
			}
		}
		if uiDemo {
			opts := tui.Options{Language: lang, Scope: uiScope, Agent: uiAgent, TraceID: uiTrace, OnCall: uiOnCall, KeepHistory: uiSaveHistory, Site: "demo · acme shop", Profile: "demo", Tab: strings.ToLower(uiTab), Demo: true,
				DashboardFile: uiFile, LoadFile: readDashboardFile}
			if len(args) == 1 {
				opts.Dashboard = dashboardID(args[0])
			}
			return tui.Run(tui.New(demo.New(), opts))
		}
		if client == nil || cfg == nil {
			return fmt.Errorf("not connected — run 'datadog setup' to get started")
		}
		opts := tui.Options{Language: lang, Scope: uiScope, Agent: uiAgent, TraceID: uiTrace, OnCall: uiOnCall, KeepHistory: uiSaveHistory, Site: cfg.Site, Profile: cfg.Name, Tab: strings.ToLower(uiTab),
			UpdateNotes: selfupdate.KnownNewer(updateTool(), cacheDir()), DashboardFile: uiFile, LoadFile: readDashboardFile,
			ReadOnly: cfg.ReadOnly}
		if len(args) == 1 {
			opts.Dashboard = dashboardID(args[0])
		}
		return tui.Run(tui.New(client, opts))
	},
}

// dashboardID accepts an id (abc-123-xyz) or a dashboard link.
func dashboardID(s string) string {
	if i := strings.Index(s, "/dashboard/"); i >= 0 {
		s = s[i+len("/dashboard/"):]
		if j := strings.IndexAny(s, "/?#"); j >= 0 {
			s = s[:j]
		}
	}
	return strings.TrimSpace(s)
}

func init() {
	uiCmd.Flags().StringVar(&uiTab, "tab", "incident", "Tab to start on: now, dashboards, monitors, logs, metrics, incident, services, traces")
	uiCmd.Flags().StringVarP(&uiFile, "file", "f", "", "Preview a dashboard JSON/YAML file, reloading it when it changes")
	uiCmd.Flags().BoolVar(&uiDemo, "demo", false, "Explore a made-up Datadog org (no keys needed, nothing leaves your machine)")
	f := uiCmd.Flags()
	f.StringVar(&uiLang, "lang", "", "TUI language (es or en, defaults to your terminal locale)")
	f.StringVar(&uiAgent, "agent", "claude", "Investigation hand-off (claude or codex)")
	f.StringVar(&uiTrace, "trace", "", "Open a trace by ID")
	f.StringVar(&uiScope.Service, "service", "", "Initial service scope")
	f.StringVar(&uiScope.Env, "env", "", "Initial environment scope")
	f.StringVar(&uiScope.Team, "team", "", "Initial team scope")
	f.BoolVar(&uiOnCall, "on-call", false, "Adaptive priority refresh on Now and Incident tabs")
	f.BoolVar(&uiSaveHistory, "save-history", false, "Remember recent queries on disk (off by default)")
	rootCmd.AddCommand(uiCmd)
}
