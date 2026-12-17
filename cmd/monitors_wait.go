package cmd

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/ngavilan-dogfy/datadog-cli/ui"

	"github.com/spf13/cobra"
)

var (
	monitorWaitStates  []string
	monitorWaitTimeout time.Duration
	monitorWaitPoll    time.Duration
	monitorWaitJSON    bool
)

var monitorsWaitCmd = &cobra.Command{
	Use:   "wait <monitor-id>",
	Short: "Block until a monitor reaches a target state (default: OK)",
	Long: `Poll a monitor until its overall_state matches --state (default: OK) or
--timeout elapses. Useful after a rollback, deploy or mitigation to confirm
recovery in scripts and CI.

Exit codes:
  0  target state reached
  1  API/auth/argument error or cancelled
  2  timeout (state not reached in time)

Examples:
  datadog monitors wait 12345
  datadog monitors wait 12345 --state OK --timeout 15m --poll 15s
  datadog monitors wait 12345 --state "OK,Warn" --json`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		id, err := strconv.ParseInt(strings.TrimSpace(args[0]), 10, 64)
		if err != nil {
			return fmt.Errorf("invalid monitor ID %q", args[0])
		}
		targets := normalizeWaitTargets(monitorWaitStates)
		if monitorWaitPoll <= 0 {
			monitorWaitPoll = 10 * time.Second
		}

		started := time.Now()
		deadline := started.Add(monitorWaitTimeout)
		parent := cmd.Context()
		ctx, cancel := context.WithDeadline(parent, deadline)
		defer cancel()
		polling := client.WithContext(ctx)

		if isTTY() && !monitorWaitJSON {
			fmt.Println(ui.Dimmed.Render(fmt.Sprintf("  waiting %s for monitor #%d to reach: %s", monitorWaitTimeout, id, strings.Join(targets, ", "))))
		}

		var lastState, name string
		for {
			var m *datadog.Monitor
			var err error
			if time.Now().Before(deadline) {
				m, err = polling.GetMonitor(id)
			}
			if parent.Err() != nil {
				return parent.Err()
			}
			if err != nil && time.Now().Before(deadline) {
				return err
			}
			if m != nil && err == nil && time.Now().Before(deadline) {
				lastState, name = m.OverallState, m.Name
			}
			if time.Now().Before(deadline) && matchesWaitState(lastState, targets) {
				elapsed := time.Since(started).Round(time.Millisecond)
				if monitorWaitJSON {
					return printJSON(map[string]any{
						"id":      id,
						"name":    name,
						"matched": true,
						"state":   lastState,
						"elapsed": elapsed.String(),
					})
				}
				if !isTTY() {
					fmt.Printf("%d\t%s\n", id, lastState)
					return nil
				}
				fmt.Println(ui.SuccessStyle.Render(fmt.Sprintf("  OK  Monitor #%d (%s) reached %q in %s", id, m.Name, lastState, elapsed)))
				return nil
			}
			if time.Now().After(deadline) {
				elapsed := time.Since(started).Round(time.Millisecond)
				if monitorWaitJSON {
					_ = printJSON(map[string]any{
						"id":      id,
						"name":    name,
						"matched": false,
						"state":   lastState,
						"elapsed": elapsed.String(),
						"error":   "timeout",
					})
				} else if isTTY() {
					fmt.Println(ui.ErrorStyle.Render(fmt.Sprintf("  TIMEOUT  Monitor #%d is %q after %s", id, lastState, elapsed)))
				} else {
					fmt.Fprintf(cmd.ErrOrStderr(), "timeout waiting for monitor #%d to reach %v (last state: %s)\n", id, targets, lastState)
				}
				return errExitCode2
			}
			timer := time.NewTimer(monitorWaitPoll)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				if parent.Err() != nil {
					return parent.Err()
				}
				continue
			}
		}
	},
}

func normalizeWaitTargets(raw []string) []string {
	var out []string
	for _, s := range raw {
		for _, p := range strings.Split(s, ",") {
			p = strings.TrimSpace(p)
			if p != "" {
				out = append(out, p)
			}
		}
	}
	if len(out) == 0 {
		return []string{"OK"}
	}
	return out
}

func matchesWaitState(state string, targets []string) bool {
	norm := func(s string) string {
		return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
	}
	cur := norm(state)
	for _, t := range targets {
		if cur == norm(t) {
			return true
		}
	}
	return false
}

func init() {
	monitorsWaitCmd.Flags().StringSliceVar(&monitorWaitStates, "state", []string{"OK"}, "Target state(s), comma-separated or repeatable (e.g. OK, Warn)")
	monitorsWaitCmd.Flags().DurationVar(&monitorWaitTimeout, "timeout", 10*time.Minute, "Maximum time to wait")
	monitorsWaitCmd.Flags().DurationVar(&monitorWaitPoll, "poll", 10*time.Second, "Poll interval")
	monitorsWaitCmd.Flags().BoolVar(&monitorWaitJSON, "json", false, "Output as JSON")
	monitorsCmd.AddCommand(monitorsWaitCmd)
}
