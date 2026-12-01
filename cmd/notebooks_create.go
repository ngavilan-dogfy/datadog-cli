package cmd

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ngavilan-dogfy/datadog-cli/ui"

	"github.com/spf13/cobra"
)

var (
	nbCreateName   string
	nbCreateFromMD string
	nbCreateDryRun bool
	nbCreateJSON   bool
)

var notebooksCreateCmd = &cobra.Command{
	Use:   "create --name <title> --from-md <file|->",
	Short: "Create a Datadog Notebook from a Markdown file or stdin",
	Long: `Publish a Markdown report (for example, the output of 'datadog investigate --md'
or 'datadog finops --md') directly as a shareable Datadog Notebook. Sections
separated by '## ' headings become individual notebook cells.

Examples:
  datadog investigate checkout --md | datadog notebooks create --name "Checkout incident" --from-md -
  datadog finops --md | datadog nb create --name "Weekly FinOps review" --from-md -
  datadog nb create --name "Postmortem" --from-md report.md --dry-run`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if strings.TrimSpace(nbCreateName) == "" {
			return fmt.Errorf("--name is required")
		}
		if nbCreateFromMD == "" {
			return fmt.Errorf("--from-md is required (file path or '-' for stdin)")
		}

		var raw []byte
		var err error
		if nbCreateFromMD == "-" {
			raw, err = io.ReadAll(os.Stdin)
		} else {
			raw, err = os.ReadFile(nbCreateFromMD)
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", nbCreateFromMD, err)
		}
		md := strings.TrimSpace(string(raw))
		if md == "" {
			return fmt.Errorf("markdown content cannot be empty")
		}

		if nbCreateDryRun {
			return printJSON(map[string]any{
				"dry_run": true,
				"name":    nbCreateName,
				"bytes":   len(md),
			})
		}

		created, err := client.CreateNotebook(nbCreateName, md)
		if err != nil {
			return err
		}
		if nbCreateJSON {
			return printJSON(created)
		}
		if !isTTY() {
			fmt.Println(created.URL)
			return nil
		}
		fmt.Println(ui.SuccessStyle.Render(fmt.Sprintf("  OK  Created notebook #%d: %s", created.ID, created.Name)))
		fmt.Println(ui.Dimmed.Render("  " + created.URL))
		return nil
	},
}

func init() {
	notebooksCreateCmd.Flags().StringVar(&nbCreateName, "name", "", "Notebook title")
	notebooksCreateCmd.Flags().StringVar(&nbCreateFromMD, "from-md", "", "Markdown file path (or '-' for stdin)")
	notebooksCreateCmd.Flags().BoolVar(&nbCreateDryRun, "dry-run", false, "Preview without creating the notebook")
	notebooksCreateCmd.Flags().BoolVar(&nbCreateJSON, "json", false, "Output as JSON")
	notebooksCmd.AddCommand(notebooksCreateCmd)
}
