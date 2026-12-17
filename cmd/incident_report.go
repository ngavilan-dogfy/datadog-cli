package cmd

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/spf13/cobra"
)

type timelineEntry struct {
	At     time.Time `json:"at"`
	Source string    `json:"source"`
	Text   string    `json:"text"`
	URL    string    `json:"url"`
}
type incidentReport struct {
	Title      string          `json:"title"`
	Incident   string          `json:"incident_id,omitempty"`
	Window     finOpsWindow    `json:"window"`
	Impact     string          `json:"impact,omitempty"`
	Recovery   string          `json:"recovery,omitempty"`
	Mitigation string          `json:"mitigation,omitempty"`
	Timeline   []timelineEntry `json:"timeline"`
	Gaps       []string        `json:"could_not_check,omitempty"`
	Next       []string        `json:"follow_up,omitempty"`
}

func incidentHistory(id, service string, from, to time.Time, infer bool) (incidentReport, error) {
	out := incidentReport{Incident: id, Title: "Incident timeline"}
	if id != "" {
		inc, err := client.GetIncident(id)
		if err != nil {
			return out, err
		}
		a := inc.Attributes
		out.Title = a.Title
		out.Impact = a.CustomerImpactScope
		out.Recovery = a.Status
		if out.Impact == "" {
			out.Impact = "Customer impact not documented"
		}
		out.Mitigation = "Confirm mitigations with the incident lead. Timeline proximity alone does not establish cause."
		out.Next = []string{"Confirm root cause from traces or logs", "Record mitigation, owners and deadlines", "Verify SLO recovery and missing detection"}
		start, err := time.Parse(time.RFC3339, a.Detected)
		if err != nil {
			start, err = time.Parse(time.RFC3339, a.Created)
		}
		if infer && err == nil {
			from = start.Add(-15 * time.Minute)
			if a.Resolved != nil {
				if end, e := time.Parse(time.RFC3339, *a.Resolved); e == nil {
					to = minTime(time.Now(), end.Add(15*time.Minute))
				}
			}
		}
		for _, v := range []struct{ name, at string }{{"Detected", a.Detected}, {"Declared", a.Created}, {"Last update", a.Modified}} {
			if t, e := time.Parse(time.RFC3339, v.at); e == nil {
				out.Timeline = append(out.Timeline, timelineEntry{t, "incident", v.name, incidentLink(id)})
			}
		}
		if a.Resolved != nil {
			if t, e := time.Parse(time.RFC3339, *a.Resolved); e == nil {
				out.Timeline = append(out.Timeline, timelineEntry{t, "incident", "Resolved", incidentLink(id)})
			}
		}
	}
	if !from.Before(to) {
		return out, fmt.Errorf("empty incident window")
	}
	out.Window = finOpsWindow{rfc(from), rfc(to)}
	q := "*"
	if service != "" {
		q = "service:" + service
	}
	var events []datadog.EventV2
	var audit []datadog.AuditEvent
	var ee, ae error
	var wg sync.WaitGroup
	wg.Go(func() { events, ee = client.SearchEvents(q, rfc(from), rfc(to), 250) })
	wg.Go(func() { audit, ae = client.SearchAuditEvents(q, rfc(from), rfc(to), 100) })
	wg.Wait()
	if ee != nil {
		out.Gaps = append(out.Gaps, "events: "+ee.Error())
	}
	if ae != nil {
		out.Gaps = append(out.Gaps, "audit: "+ae.Error())
	}
	if ee != nil && ae != nil && id == "" {
		return out, fmt.Errorf("timeline unavailable: %w", ee)
	}
	if len(events) >= 250 || len(audit) >= 100 {
		out.Gaps = append(out.Gaps, "Result limit reached. Narrow the window for full detail.")
	}
	if id != "" && service == "" {
		out.Gaps = append(out.Gaps, "Events and audit are organization-wide context. Pass --service to filter.")
	}
	for _, e := range events {
		kind := e.Category
		if kind == "" {
			kind = e.Source
		}
		if kind == "" {
			kind = "event"
		}
		out.Timeline = append(out.Timeline, timelineEntry{e.Timestamp, kind, oneLine(e.Title, 200), eventsLink(q, from, to)})
	}
	for _, e := range audit {
		t, err := time.Parse(time.RFC3339, e.Attributes.Timestamp)
		if err != nil {
			continue
		}
		out.Timeline = append(out.Timeline, timelineEntry{t, "audit", oneLine(e.Attributes.Message, 200), auditLink(q, from, to)})
	}
	sort.SliceStable(out.Timeline, func(i, j int) bool { return out.Timeline[i].At.Before(out.Timeline[j].At) })
	return out, nil
}
func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func (r incidentReport) markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n%s — %s · UTC\n", oneLine(r.Title, 200), r.Window.From, r.Window.To)
	if r.Incident != "" {
		fmt.Fprintf(&b, "\n## Impact\n%s\n\n## Mitigation\n%s\n\n## Recovery\n%s\n", r.Impact, r.Mitigation, r.Recovery)
	}
	b.WriteString("\n## Timeline · UTC\n")
	for _, row := range r.Timeline {
		fmt.Fprintf(&b, "- %s [%s](%s) · %s\n", rfc(row.At), row.Source, row.URL, row.Text)
	}
	for _, g := range r.Gaps {
		fmt.Fprintf(&b, "\n> %s\n", g)
	}
	if len(r.Next) > 0 {
		b.WriteString("\n## Follow-up\n")
		for _, n := range r.Next {
			fmt.Fprintf(&b, "- [ ] %s\n", n)
		}
	}
	return b.String()
}
func makeTimeline(post bool) *cobra.Command {
	var id, svc string
	var jsonOut, md bool
	var win windowFlags
	name := "timeline"
	if post {
		name = "postmortem"
	}
	c := &cobra.Command{Use: name, Short: "Read incident milestones and related changes without posting", Args: cobra.NoArgs,
		Long: `Order incidents, change events and audit records by UTC time. Events are supporting context, not proof of cause.

Output:
  Markdown draft for postmortem, TSV timeline in pipes, or --json.

Examples:
  datadog incident timeline --service checkout --since 2h
  datadog incident postmortem --id abc-123 --md`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if post && id == "" {
				return fmt.Errorf("--id is required")
			}
			from, to, e := win.resolve()
			if e != nil {
				return e
			}
			r, e := incidentHistory(id, svc, from, to, win.since == "" && win.from == "" && win.to == "" && win.around == "")
			if e != nil {
				return e
			}
			if jsonOut {
				return printJSON(r)
			}
			if post || md || isTTY() {
				fmt.Print(r.markdown())
				return nil
			}
			var rows [][]string
			for _, it := range r.Timeline {
				rows = append(rows, []string{rfc(it.At), it.Source, it.Text, it.URL})
			}
			printTSV([]string{"UTC", "SOURCE", "EVENT", "URL"}, rows)
			return nil
		}}
	win.register(c, 2*time.Hour)
	f := c.Flags()
	f.StringVar(&id, "id", "", "Datadog incident ID")
	f.StringVar(&svc, "service", "", "Scope contextual events to service")
	f.BoolVar(&jsonOut, "json", false, "Structured incident timeline")
	f.BoolVar(&md, "md", false, "Printable draft")
	return c
}
func init() {
	incidentsCmd.Aliases = append(incidentsCmd.Aliases, "incident")
	incidentsCmd.AddCommand(makeTimeline(false), makeTimeline(true))
}
