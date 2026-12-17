package cmd

import (
	"fmt"
	"strings"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/ngavilan-dogfy/datadog-cli/ui"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/lipgloss/table"
	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/cobra"
)

var (
	errorsService string
	errorsEnv     string
	errorsStatus  string
	errorsSince   string
	errorsLimit   int
	errorsJSON    bool
	errorsMD      bool
	errorsPlain   bool
)

var errorsCmd = &cobra.Command{
	Use:   "errors [query]",
	Short: "List grouped APM Error Tracking issues",
	Long: `Search Datadog Error Tracking issues (grouped exceptions with counts,
first/last seen, service and error type). Much cleaner than scanning raw error
logs when triaging exceptions.

Output:
  • TTY    → colored table
  • Piped  → TSV
  • --md   → markdown list for agents / postmortems
  • --json → structured JSON array

Examples:
  datadog errors                                      # top errors in last 24h
  datadog errors --service checkout --since 4h        # errors for one service
  datadog errors --status OPEN --env prod --json
  datadog errors "TimeoutError" --md`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		now := time.Now()
		from, _, err := (windowFlags{since: errorsSince}).resolveAt(now)
		if err != nil {
			return fmt.Errorf("invalid --since %q: %w", errorsSince, err)
		}

		var parts []string
		if len(args) == 1 && strings.TrimSpace(args[0]) != "" {
			parts = append(parts, strings.TrimSpace(args[0]))
		}
		if errorsService != "" {
			parts = append(parts, "service:"+errorsService)
		}
		if errorsEnv != "" {
			parts = append(parts, "env:"+errorsEnv)
		}
		if errorsStatus != "" {
			parts = append(parts, "status:"+strings.ToLower(errorsStatus))
		}
		query := strings.Join(parts, " ")
		if query == "" {
			query = "*"
		}

		issues, err := client.SearchErrorTrackingIssues(query, from.UnixMilli(), now.UnixMilli(), errorsLimit)
		if err != nil {
			return err
		}

		if errorsJSON {
			return printJSON(issues)
		}
		if len(issues) == 0 {
			if isTTY() && !errorsPlain && !errorsMD {
				fmt.Println(ui.Dimmed.Render("  No error tracking issues found."))
			}
			return nil
		}
		if errorsMD {
			var b strings.Builder
			fmt.Fprintf(&b, "# Error Tracking (%d issues)\n\n", len(issues))
			for _, it := range issues {
				msg := strings.ReplaceAll(strings.TrimSpace(it.Message), "\n", " ")
				fmt.Fprintf(&b, "- **%s** (`%s` · %s · %d hits): %s\n", it.ErrorType, it.Service, it.Status, it.Count, ansi.Truncate(msg, 120, "…"))
			}
			fmt.Print(b.String())
			return nil
		}
		if !isTTY() || errorsPlain {
			headers := []string{"ID", "STATUS", "SERVICE", "COUNT", "TYPE", "MESSAGE"}
			var rows [][]string
			for _, it := range issues {
				msg := strings.ReplaceAll(strings.TrimSpace(it.Message), "\n", " ")
				rows = append(rows, []string{it.ID, it.Status, it.Service, fmt.Sprintf("%d", it.Count), it.ErrorType, msg})
			}
			printTSV(headers, rows)
			return nil
		}

		renderErrorsTable(issues)
		return nil
	},
}

func renderErrorsTable(issues []datadog.ErrorTrackingIssue) {
	fmt.Println(ui.Title.Render(fmt.Sprintf(" Error Tracking (%d issues)", len(issues))))
	var rows [][]string
	for _, it := range issues {
		msg := strings.ReplaceAll(strings.TrimSpace(it.Message), "\n", " ")
		rows = append(rows, []string{
			it.Status,
			ansi.Truncate(it.Service, 18, "…"),
			humanCount(int(it.Count)),
			ansi.Truncate(it.ErrorType, 24, "…"),
			ansi.Truncate(msg, 46, "…"),
		})
	}
	t := table.New().
		Headers("STATUS", "SERVICE", "HITS", "TYPE", "MESSAGE").
		Rows(rows...).
		Border(lipgloss.RoundedBorder()).
		BorderStyle(lipgloss.NewStyle().Foreground(ui.Subtle)).
		StyleFunc(func(row, col int) lipgloss.Style {
			if row == table.HeaderRow {
				return lipgloss.NewStyle().Bold(true).Foreground(ui.Secondary).Padding(0, 1)
			}
			s := lipgloss.NewStyle().Padding(0, 1)
			switch col {
			case 0:
				if row >= 0 && row < len(issues) && strings.EqualFold(issues[row].Status, "OPEN") {
					return s.Foreground(ui.Danger).Bold(true)
				}
				return s.Foreground(ui.Muted)
			case 1:
				return s.Foreground(ui.Secondary)
			case 2:
				return s.Bold(true).Foreground(ui.Text)
			default:
				return s.Foreground(ui.Text)
			}
		})
	fmt.Println(t)
}

func init() {
	errorsCmd.Flags().StringVar(&errorsService, "service", "", "Filter by service name")
	errorsCmd.Flags().StringVar(&errorsEnv, "env", "", "Filter by environment (e.g. prod)")
	errorsCmd.Flags().StringVar(&errorsStatus, "status", "", "Filter by issue status (OPEN, RESOLVED, IGNORED)")
	errorsCmd.Flags().StringVar(&errorsSince, "since", "24h", "Start of window (e.g. 1h, 24h, 7d)")
	errorsCmd.Flags().IntVarP(&errorsLimit, "limit", "n", 25, "Maximum number of issues")
	errorsCmd.Flags().BoolVar(&errorsJSON, "json", false, "Output as JSON")
	errorsCmd.Flags().BoolVar(&errorsMD, "md", false, "Output as Markdown")
	errorsCmd.Flags().BoolVar(&errorsPlain, "plain", false, "Force TSV output")
	rootCmd.AddCommand(errorsCmd)
}
