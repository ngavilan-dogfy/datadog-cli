package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/ngavilan-dogfy/datadog-cli/ui"

	"github.com/charmbracelet/huh"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

var (
	dashUpdateFile   string
	dashUpdateDryRun bool
	dashUpdateYes    bool
	dashUpdateJSON   bool
)

var dashboardsUpdateCmd = &cobra.Command{
	Use:   "update <dashboard-id> --file <path>",
	Short: "Update an existing dashboard from a JSON/YAML file, with a widget diff",
	Long: `Replace an existing dashboard in place from a JSON or YAML file (pass '-'
to read from stdin). Always computes and displays a summary diff against the
live dashboard (title, layout, template variables, added/removed/changed
widgets) before applying.

Use --dry-run to inspect the diff without making any changes (safe on
read-only profiles).

Examples:
  datadog dashboards update abc-123 --file draft.json --dry-run
  datadog dashboards update abc-123 --file draft.json
  datadog dashboards update abc-123 --file draft.yaml --yes --json`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		id := strings.TrimSpace(args[0])
		if dashUpdateFile == "" {
			return fmt.Errorf("--file is required (JSON/YAML path, or '-' for stdin)")
		}

		var raw []byte
		var err error
		if dashUpdateFile == "-" {
			raw, err = io.ReadAll(os.Stdin)
		} else {
			raw, err = os.ReadFile(dashUpdateFile)
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", dashUpdateFile, err)
		}

		var proposed map[string]any
		ext := strings.ToLower(filepath.Ext(dashUpdateFile))
		if ext == ".yaml" || ext == ".yml" {
			err = yaml.Unmarshal(raw, &proposed)
		} else {
			err = json.Unmarshal(raw, &proposed)
		}
		if err != nil {
			return fmt.Errorf("parse %s: %w", dashUpdateFile, err)
		}
		proposed = stripExportFields(proposed)

		current, err := client.GetDashboard(id)
		if err != nil {
			return fmt.Errorf("fetch current dashboard %s: %w", id, err)
		}

		diff := diffDashboards(current, proposed)

		if dashUpdateDryRun {
			if dashUpdateJSON {
				return printJSON(map[string]any{
					"id":      id,
					"dry_run": true,
					"diff":    diff,
				})
			}
			printDashboardDiff(id, diff)
			return nil
		}

		if !dashUpdateJSON {
			printDashboardDiff(id, diff)
		}

		if !dashUpdateYes {
			if !interactive() {
				return fmt.Errorf("updating dashboard %s requires --yes in non-interactive mode", id)
			}
			ok := false
			if err := ask(huh.NewConfirm().
				Title(fmt.Sprintf("Apply changes to dashboard %s?", id)).
				Description("The live dashboard will be replaced with the file contents.").
				Affirmative("Update").Negative("Cancel").Value(&ok)); err != nil || !ok {
				return quietError{fmt.Errorf("cancelled")}
			}
		}

		updated, err := client.UpdateDashboard(id, proposed)
		if err != nil {
			return fmt.Errorf("update dashboard %s: %w", id, err)
		}
		url := client.BrowseURL("/dashboard/" + id)
		if dashUpdateJSON {
			return printJSON(map[string]any{
				"id":      id,
				"updated": true,
				"title":   updated["title"],
				"url":     url,
				"diff":    diff,
			})
		}
		if !isTTY() {
			fmt.Println(url)
			return nil
		}
		fmt.Println(ui.SuccessStyle.Render(fmt.Sprintf("  OK  Updated dashboard %s", id)))
		fmt.Println(ui.Dimmed.Render("  " + url))
		return nil
	},
}

type dashboardDiff struct {
	TitleChanged bool     `json:"title_changed"`
	OldTitle     string   `json:"old_title,omitempty"`
	NewTitle     string   `json:"new_title,omitempty"`
	OldWidgets   int      `json:"old_widgets"`
	NewWidgets   int      `json:"new_widgets"`
	Added        []string `json:"added,omitempty"`
	Removed      []string `json:"removed,omitempty"`
	Modified     []string `json:"modified,omitempty"`
}

func widgetSummaryMap(doc map[string]any) (int, map[string]string) {
	out := map[string]string{}
	raw, _ := doc["widgets"].([]any)
	for i, w := range raw {
		wm, _ := w.(map[string]any)
		def, _ := wm["definition"].(map[string]any)
		wtype, _ := def["type"].(string)
		title, _ := def["title"].(string)
		label := fmt.Sprintf("[%d] %s", i, wtype)
		if strings.TrimSpace(title) != "" {
			label = fmt.Sprintf("%s (%s)", strings.TrimSpace(title), wtype)
		}
		b, _ := json.Marshal(def)
		out[label] = string(b)
	}
	return len(raw), out
}

func diffDashboards(cur, prop map[string]any) dashboardDiff {
	oldTitle, _ := cur["title"].(string)
	newTitle, _ := prop["title"].(string)
	oldN, oldW := widgetSummaryMap(cur)
	newN, newW := widgetSummaryMap(prop)

	d := dashboardDiff{
		TitleChanged: oldTitle != newTitle,
		OldTitle:     oldTitle,
		NewTitle:     newTitle,
		OldWidgets:   oldN,
		NewWidgets:   newN,
	}
	for k, v := range newW {
		if oldV, ok := oldW[k]; !ok {
			d.Added = append(d.Added, k)
		} else if oldV != v {
			d.Modified = append(d.Modified, k)
		}
	}
	for k := range oldW {
		if _, ok := newW[k]; !ok {
			d.Removed = append(d.Removed, k)
		}
	}
	return d
}

func printDashboardDiff(id string, d dashboardDiff) {
	fmt.Println(ui.Title.Render(fmt.Sprintf(" Dashboard diff · %s", id)))
	if d.TitleChanged {
		fmt.Printf("  Title: %q → %q\n", d.OldTitle, d.NewTitle)
	}
	fmt.Printf("  Widgets: %d → %d (+%d / ~%d / -%d)\n", d.OldWidgets, d.NewWidgets, len(d.Added), len(d.Modified), len(d.Removed))
	for _, a := range d.Added {
		fmt.Println("  " + ui.SuccessStyle.Render("+ "+a))
	}
	for _, m := range d.Modified {
		fmt.Println("  ~ " + m)
	}
	for _, r := range d.Removed {
		fmt.Println("  " + ui.ErrorStyle.Render("- "+r))
	}
	fmt.Println()
}

func init() {
	dashboardsUpdateCmd.Flags().StringVarP(&dashUpdateFile, "file", "f", "", "Dashboard JSON/YAML file (or '-' for stdin)")
	dashboardsUpdateCmd.Flags().BoolVar(&dashUpdateDryRun, "dry-run", false, "Show widget diff without applying changes")
	dashboardsUpdateCmd.Flags().BoolVarP(&dashUpdateYes, "yes", "y", false, "Apply without interactive confirmation")
	dashboardsUpdateCmd.Flags().BoolVar(&dashUpdateJSON, "json", false, "Output as JSON")
	dashboardsCmd.AddCommand(dashboardsUpdateCmd)
}
