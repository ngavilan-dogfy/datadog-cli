package cmd

import (
	"fmt"
	"strings"

	"github.com/ngavilan-dogfy/datadog-cli/ui"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/lipgloss/table"
	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/cobra"
)

var (
	containersFilter string
	containersLimit  int
	containersJSON   bool
	containersPlain  bool
)

var containersCmd = &cobra.Command{
	Use:     "containers",
	Aliases: []string{"pods"},
	Short:   "List running containers and pods",
	Long: `List containers tracked by Datadog (Kubernetes pods, Docker, Cloud Run,
ECS) with their image, tag, state and host.

Examples:
  datadog containers
  datadog containers --filter "service:api,env:prod"
  datadog pods --json`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		items, err := client.ListContainers(containersFilter, containersLimit)
		if err != nil {
			return err
		}
		if containersJSON {
			return printJSON(items)
		}
		if len(items) == 0 {
			if isTTY() && !containersPlain {
				fmt.Println(ui.Dimmed.Render("  No containers found."))
			}
			return nil
		}
		if !isTTY() || containersPlain {
			headers := []string{"NAME", "STATE", "IMAGE", "HOST"}
			var rows [][]string
			for _, c := range items {
				img := c.ImageName
				if c.ImageTag != "" {
					img += ":" + c.ImageTag
				}
				rows = append(rows, []string{c.Name, c.State, img, c.Host})
			}
			printTSV(headers, rows)
			return nil
		}

		fmt.Println(ui.Title.Render(fmt.Sprintf(" Containers (%d)", len(items))))
		var rows [][]string
		for _, c := range items {
			img := c.ImageName
			if c.ImageTag != "" {
				img += ":" + c.ImageTag
			}
			rows = append(rows, []string{
				ansi.Truncate(c.Name, 30, "…"),
				c.State,
				ansi.Truncate(img, 36, "…"),
				ansi.Truncate(c.Host, 24, "…"),
			})
		}
		t := table.New().
			Headers("NAME", "STATE", "IMAGE", "HOST").
			Rows(rows...).
			Border(lipgloss.RoundedBorder()).
			BorderStyle(lipgloss.NewStyle().Foreground(ui.Subtle)).
			StyleFunc(func(row, col int) lipgloss.Style {
				if row == table.HeaderRow {
					return lipgloss.NewStyle().Bold(true).Foreground(ui.Secondary).Padding(0, 1)
				}
				s := lipgloss.NewStyle().Padding(0, 1)
				if col == 1 && row >= 0 && row < len(items) {
					if strings.EqualFold(items[row].State, "running") {
						return s.Foreground(ui.Success).Bold(true)
					}
					return s.Foreground(ui.Warning).Bold(true)
				}
				return s.Foreground(ui.Text)
			})
		fmt.Println(t)
		return nil
	},
}

func init() {
	containersCmd.Flags().StringVar(&containersFilter, "filter", "", "Filter by tags (e.g. 'service:api,env:prod')")
	containersCmd.Flags().IntVarP(&containersLimit, "limit", "n", 50, "Maximum number of containers")
	containersCmd.Flags().BoolVar(&containersJSON, "json", false, "Output as JSON")
	containersCmd.Flags().BoolVar(&containersPlain, "plain", false, "Force TSV output")
	rootCmd.AddCommand(containersCmd)
}
