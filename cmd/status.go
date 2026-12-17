package cmd

import (
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/ngavilan-dogfy/datadog-cli/ui"

	"github.com/spf13/cobra"
)

var (
	statusOwner string
	statusTeam  string
	statusJSON  bool
	statusPlain bool
)

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Current org health: triggered monitors, open incidents, SLOs at risk",
	Long: `One-look snapshot of the state of monitored systems right now.

Sections:
  • Triggered monitors (Alert + Warn)
  • Open incidents (active or stable, not resolved)
  • SLOs in WARNING or BREACHED status

Filters:
  --owner   Filter monitors/SLOs by creator handle (use 'me' for yourself)
  --team    Filter by team tag (uses 'team:<name>' tag on monitors and SLOs)

Examples:
  datadog status                    # whole org
  datadog status --owner me         # only your monitors
  datadog status --team platform    # only the platform team`,
	RunE: func(cmd *cobra.Command, args []string) error {
		owner := strings.TrimSpace(statusOwner)
		if strings.EqualFold(owner, "me") {
			me, err := client.CurrentUser()
			if err != nil {
				return fmt.Errorf("resolve --owner me: %w", err)
			}
			owner = me.Email
			if owner == "" {
				owner = me.Handle
			}
			if owner == "" {
				return fmt.Errorf("the application key has no owner handle or email")
			}
		}
		matches := func(email, handle string) bool {
			return owner == "" || strings.EqualFold(owner, email) || strings.EqualFold(owner, handle)
		}
		var wg sync.WaitGroup
		var monitors []datadog.MonitorSearchHit
		var openIncidents, incs []datadog.IncidentData
		var slos []datadog.SLO
		var me, ie, se error
		wg.Go(func() {
			if owner != "" {
				all, err := client.ListMonitors("", 0)
				me = err
				for _, m := range all {
					if (m.OverallState == "Alert" || m.OverallState == "Warn") && matches(m.Creator.Email, m.Creator.Handle) && (statusTeam == "" || hasTag(m.Tags, "team:"+statusTeam)) {
						monitors = append(monitors, datadog.MonitorSearchHit{ID: m.ID, Name: m.Name, Type: m.Type, Status: m.OverallState, Tags: m.Tags})
					}
				}
				return
			}
			q := "status:(Alert OR Warn)"
			if statusTeam != "" {
				q += fmt.Sprintf(" tag:%q", "team:"+statusTeam)
			}
			res, err := client.SearchMonitorsRich(q, 100)
			me = err
			if err == nil {
				monitors = res.Monitors
			}
		})
		wg.Go(func() { incs, ie = client.ListIncidents() })
		wg.Go(func() { slos, se = client.ListSLOs("") })
		wg.Wait()
		failed := map[string]string{}
		for section, e := range map[string]error{"monitors": me, "incidents": ie, "slos": se} {
			if e != nil {
				failed[section] = e.Error()
			}
		}
		if len(failed) == 3 {
			return fmt.Errorf("all status sources failed: monitors: %w, incidents: %v, SLOs: %v", me, ie, se)
		}
		for _, inc := range incs {
			if strings.EqualFold(inc.Attributes.Status, "resolved") {
				continue
			}
			if owner != "" {
				if inc.Attributes.CommanderUser == nil ||
					!matches(inc.Attributes.CommanderUser.Email, inc.Attributes.CommanderUser.Handle) {
					continue
				}
			}
			openIncidents = append(openIncidents, inc)
		}

		// SLOs at risk — list all, filter by status
		var atRisk []datadog.SLO
		for _, slo := range slos {
			if !matches(slo.Creator.Email, slo.Creator.Handle) {
				continue
			}
			st := strings.ToLower(strings.TrimSpace(sloOverallStatus(slo)))
			if st == "warning" || st == "breached" {
				if statusTeam != "" && !hasTag(slo.Tags, "team:"+statusTeam) {
					continue
				}
				atRisk = append(atRisk, slo)
			}
		}

		if statusJSON {
			out := map[string]any{"monitors": monitors, "incidents": openIncidents, "slos": atRisk}
			if len(failed) > 0 {
				out["errors"] = failed
				out["partial"] = true
			}
			return printJSON(out)
		}
		for k, msg := range failed {
			fmt.Fprintf(os.Stderr, "Warning: %s unavailable: %s\n", k, msg)
		}
		if !isTTY() || statusPlain {
			return printStatusTSV(monitors, openIncidents, atRisk)
		}
		printStatusTTY(monitors, openIncidents, atRisk, failed)
		return nil
	},
}

// sloOverallStatus returns a best-effort current status string for an SLO.
func sloOverallStatus(slo datadog.SLO) string {
	if len(slo.OverallStatus) > 0 {
		return slo.OverallStatus[0].Status
	}
	return ""
}

func hasTag(tags []string, want string) bool {
	for _, t := range tags {
		if t == want {
			return true
		}
	}
	return false
}

func printStatusTTY(monitors []datadog.MonitorSearchHit, incs []datadog.IncidentData, slos []datadog.SLO, failed map[string]string) {
	fmt.Println(ui.Title.Render(" org status"))

	fmt.Println(ui.SectionHeader.Render(fmt.Sprintf("  Monitors triggered (%d)", len(monitors))))
	if failed["monitors"] != "" {
		fmt.Println("    unavailable")
	} else if len(monitors) == 0 {
		fmt.Println(ui.Dimmed.Render("    (all clear)"))
	} else {
		for _, m := range monitors {
			fmt.Printf("  %s  %s  %s\n      %s\n",
				ui.MonitorStateBadge(m.Status),
				ui.MonitorTypeIcon(m.Type),
				m.Name,
				ui.Dimmed.Render(fmt.Sprintf("id=%d", m.ID)))
		}
	}

	fmt.Println(ui.SectionHeader.Render(fmt.Sprintf("  Open incidents (%d)", len(incs))))
	if failed["incidents"] != "" {
		fmt.Println("    unavailable")
	} else if len(incs) == 0 {
		fmt.Println(ui.Dimmed.Render("    (none)"))
	} else {
		for _, inc := range incs {
			cmder := "—"
			if inc.Attributes.CommanderUser != nil {
				cmder = inc.Attributes.CommanderUser.Handle
			}
			fmt.Printf("  %s  %s\n      %s\n",
				ui.SeverityBadge(inc.Attributes.Severity),
				inc.Attributes.Title,
				ui.Dimmed.Render(fmt.Sprintf("status=%s commander=%s id=%s",
					inc.Attributes.Status, cmder, inc.ID)))
		}
	}

	fmt.Println(ui.SectionHeader.Render(fmt.Sprintf("  SLOs at risk (%d)", len(slos))))
	if failed["slos"] != "" {
		fmt.Println("    unavailable")
	} else if len(slos) == 0 {
		fmt.Println(ui.Dimmed.Render("    (none)"))
	} else {
		for _, s := range slos {
			st := sloOverallStatus(s)
			fmt.Printf("  %s  %s\n      %s\n",
				ui.SuccessStyle.Foreground(ui.SLOStatusColor(st)).Render(st),
				s.Name,
				ui.Dimmed.Render(fmt.Sprintf("id=%s type=%s", s.ID, s.Type)))
		}
	}
}

func printStatusTSV(monitors []datadog.MonitorSearchHit, incs []datadog.IncidentData, slos []datadog.SLO) error {
	fmt.Println("KIND\tID\tSTATE\tNAME")
	for _, m := range monitors {
		fmt.Printf("monitor\t%d\t%s\t%s\n", m.ID, m.Status, m.Name)
	}
	for _, inc := range incs {
		fmt.Printf("incident\t%s\t%s\t%s\n", inc.ID, inc.Attributes.Status, inc.Attributes.Title)
	}
	for _, s := range slos {
		fmt.Printf("slo\t%s\t%s\t%s\n", s.ID, sloOverallStatus(s), s.Name)
	}
	return nil
}

func init() {
	statusCmd.Flags().StringVar(&statusOwner, "owner", "", "Filter by owner handle/email (or 'me')")
	statusCmd.Flags().StringVar(&statusTeam, "team", "", "Filter by team tag (e.g. platform)")
	statusCmd.Flags().BoolVar(&statusJSON, "json", false, "Output as JSON")
	statusCmd.Flags().BoolVar(&statusPlain, "plain", false, "Force TSV output")
	rootCmd.AddCommand(statusCmd)
}
