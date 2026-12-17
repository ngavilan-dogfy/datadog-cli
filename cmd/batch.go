package cmd

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/ui"

	"github.com/spf13/cobra"
)

var (
	batchDuration    string
	batchDryRun      bool
	batchJSON        bool
	batchConcurrency int
)

var batchCmd = &cobra.Command{
	Use:   "batch",
	Short: "Batch operations on monitors",
	Long: `Run batch operations on multiple monitors.

Reads monitor IDs from stdin (one per line; blank lines, '#' comments and
TSV header rows like 'ID' are skipped, and only the first column is read so
you can pipe directly from 'datadog monitors --plain').

Output:
  • TTY    → styled per-monitor status + summary
  • Piped  → plain "OK <id>" on stdout, "ERR <id>: <reason>" on stderr
  • --json → {"action":"mute","total":2,"ok":2,"failed":0,"results":[...]}

Examples:
  printf '12345\n67890\n' | datadog batch mute -d 1h
  datadog monitors --state Alert --plain | datadog batch mute -d 1h --dry-run
  datadog monitors --state Alert --plain | datadog batch mute -d 1h
  datadog monitors --plain | datadog batch unmute -j 6`,
}

type batchItemResult struct {
	ID     int64  `json:"id,omitempty"`
	Raw    string `json:"raw,omitempty"`
	OK     bool   `json:"ok"`
	DryRun bool   `json:"dry_run,omitempty"`
	Error  string `json:"error,omitempty"`
}

var batchMuteCmd = &cobra.Command{
	Use:   "mute",
	Short: "Mute monitors from stdin",
	Long: `Read monitor IDs from stdin and mute each one.

Examples:
  echo "12345" | datadog batch mute -d 1h
  datadog monitors --state Alert --plain | datadog batch mute -d 1h --dry-run`,
	RunE: func(cmd *cobra.Command, args []string) error {
		var end int64
		if batchDuration != "" {
			d, err := parseDuration(batchDuration)
			if err != nil {
				return err
			}
			end = time.Now().Add(d).Unix()
		}
		return runMonitorBatch(cmd.InOrStdin(), "mute", func(id int64) error {
			return client.MuteMonitor(id, end)
		})
	},
}

var batchUnmuteCmd = &cobra.Command{
	Use:   "unmute",
	Short: "Unmute monitors from stdin",
	Long: `Read monitor IDs from stdin and unmute each one.

Examples:
  echo "12345" | datadog batch unmute
  datadog monitors --plain | datadog batch unmute --dry-run`,
	RunE: func(cmd *cobra.Command, args []string) error {
		return runMonitorBatch(cmd.InOrStdin(), "unmute", func(id int64) error {
			return client.UnmuteMonitor(id)
		})
	},
}

func runMonitorBatch(r io.Reader, action string, fn func(id int64) error) error {
	rawIDs, err := parseBatchMonitorLines(r)
	if err != nil {
		return fmt.Errorf("batch input incomplete: %w", err)
	}
	if len(rawIDs) == 0 {
		return fmt.Errorf("no monitor IDs on stdin")
	}

	results := make([]batchItemResult, len(rawIDs))
	validIdx := make([]int, 0, len(rawIDs))

	for i, raw := range rawIDs {
		id, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			results[i] = batchItemResult{Raw: raw, OK: false, Error: "invalid monitor ID"}
			continue
		}
		results[i] = batchItemResult{ID: id}
		validIdx = append(validIdx, i)
	}

	if batchDryRun {
		for _, i := range validIdx {
			results[i].OK = true
			results[i].DryRun = true
		}
	} else if len(validIdx) > 0 {
		workers := batchConcurrency
		if workers < 1 {
			workers = 1
		}
		if workers > len(validIdx) {
			workers = len(validIdx)
		}
		jobs := make(chan int, len(validIdx))
		for _, i := range validIdx {
			jobs <- i
		}
		close(jobs)

		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range jobs {
					if err := fn(results[i].ID); err != nil {
						results[i].Error = err.Error()
					} else {
						results[i].OK = true
					}
				}
			}()
		}
		wg.Wait()
	}

	okCount, failCount := 0, 0
	for _, res := range results {
		if res.OK {
			okCount++
		} else {
			failCount++
		}
	}

	if batchJSON {
		if err := printJSON(map[string]any{
			"action":  action,
			"dry_run": batchDryRun,
			"total":   len(results),
			"ok":      okCount,
			"failed":  failCount,
			"results": results,
		}); err != nil {
			return err
		}
	} else {
		tty := isTTY()
		verb := action + "d"
		for _, res := range results {
			label := res.Raw
			if res.ID != 0 {
				label = strconv.FormatInt(res.ID, 10)
			}
			switch {
			case !res.OK:
				if tty {
					fmt.Fprintf(os.Stderr, "  %s %s: %s\n", ui.ErrorStyle.Render("FAIL"), label, res.Error)
				} else {
					fmt.Fprintf(os.Stderr, "ERR %s: %s\n", label, res.Error)
				}
			case res.DryRun:
				if tty {
					fmt.Printf("  %s %s (%s)\n", ui.Dimmed.Render("dry-run"), label, action)
				} else {
					fmt.Printf("DRY-RUN %s %s\n", action, label)
				}
			default:
				if tty {
					fmt.Printf("  %s %s\n", ui.SuccessStyle.Render(verb), label)
				} else {
					fmt.Printf("OK %s\n", label)
				}
			}
		}
		if tty {
			fmt.Println()
			fmt.Println(ui.Dimmed.Render(fmt.Sprintf("  %d %s, %d failed", okCount, verb, failCount)))
		}
	}

	if failCount > 0 {
		return fmt.Errorf("%d of %d operations failed", failCount, len(results))
	}
	return nil
}

// readStdinLines reads non-empty lines from os.Stdin (used by synthetics too).
func readStdinLines() ([]string, error) {
	var lines []string
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(nil, 1<<20)
	for scanner.Scan() {
		if line := strings.TrimSpace(scanner.Text()); line != "" {
			lines = append(lines, line)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return lines, nil
}

// parseBatchMonitorLines reads monitor ID tokens from r, ignoring blank lines,
// '#' comments and TSV header rows ('ID').
func parseBatchMonitorLines(r io.Reader) ([]string, error) {
	var out []string
	scanner := bufio.NewScanner(r)
	scanner.Buffer(nil, 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.EqualFold(fields[0], "ID") {
			continue
		}
		out = append(out, fields[0])
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func init() {
	batchCmd.PersistentFlags().BoolVar(&batchDryRun, "dry-run", false, "Preview which monitors would be affected without calling the API")
	batchCmd.PersistentFlags().BoolVar(&batchJSON, "json", false, "Output results as JSON")
	batchCmd.PersistentFlags().IntVarP(&batchConcurrency, "concurrency", "j", 4, "Number of concurrent API workers")
	batchMuteCmd.Flags().StringVarP(&batchDuration, "duration", "d", "", "Mute duration (30m, 1h, 2h, 1d)")

	batchCmd.AddCommand(batchMuteCmd)
	batchCmd.AddCommand(batchUnmuteCmd)
	rootCmd.AddCommand(batchCmd)
}
