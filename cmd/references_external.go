package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

type pullRequestRef struct {
	Evidence string `json:"deployment_evidence"`
	EventID  string `json:"event_id,omitempty"`
	URL      string `json:"url"`
	Title    string `json:"title"`
	State    string `json:"state"`
	MergeSHA string `json:"mergeSha,omitempty"`
	Head     string `json:"head,omitempty"`
}
type issueRef struct {
	Key     string `json:"key"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
	URL     string `json:"url"`
}

var jiraTicket, githubPR string
var issuePattern = regexp.MustCompile(`(?i)^[a-z][a-z0-9_]*-[0-9]+$`)
var prPattern = regexp.MustCompile(`^(?:[0-9]+|https://github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/pull/[0-9]+)$`)

// A reference is optional, local CLI lookups are strictly read-only.
func lookupJSON(ctx context.Context, dst any, exe string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, exe, args...).Output()
	if err != nil {
		return fmt.Errorf("%s read failed: %w", exe, err)
	}
	if err = json.Unmarshal(b, dst); err != nil {
		return fmt.Errorf("%s returned invalid JSON: %w", exe, err)
	}
	return nil
}
func readJira(ctx context.Context, key string) (*issueRef, error) {
	if !issuePattern.MatchString(key) {
		return nil, fmt.Errorf("expected a Jira key such as PROJ-123")
	}
	var ref issueRef
	if err := lookupJSON(ctx, &ref, "jira", "show", key, "--fields", "key,status,summary,url", "--compact"); err != nil {
		return nil, err
	}
	if ref.Key == "" {
		return nil, fmt.Errorf("missing Jira key in response")
	}
	return &ref, nil
}
func readPR(ctx context.Context, id string) (*pullRequestRef, error) {
	if !prPattern.MatchString(id) {
		return nil, fmt.Errorf("expected a PR number or GitHub pull request URL")
	}
	var data struct {
		URL, Title, State, HeadRefOid string
		MergeCommit                   struct{ OID string }
	}
	if err := lookupJSON(ctx, &data, "gh", "pr", "view", id, "--json", "url,title,state,headRefOid,mergeCommit"); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(data.URL, "https://github.com/") {
		return nil, fmt.Errorf("missing GitHub PR URL")
	}
	return &pullRequestRef{URL: data.URL, Title: data.Title, State: data.State, MergeSHA: data.MergeCommit.OID, Head: data.HeadRefOid}, nil
}

type serviceDiagnosis struct {
	Service      string        `json:"service"`
	Dependencies []invGroup    `json:"dependencies,omitempty"`
	Versions     []invGroup    `json:"versions,omitempty"`
	Resources    []vitalChange `json:"resources,omitempty"`
	SlowTrace    string        `json:"slow_trace,omitempty"`
	ErrorTrace   string        `json:"error_trace,omitempty"`
}
type vitalChange struct {
	Signal   string   `json:"signal"`
	Unit     string   `json:"unit,omitempty"`
	Current  float64  `json:"current_mean"`
	Baseline *float64 `json:"baseline_mean,omitempty"`
}

func diagnostics(f *invFacts) []serviceDiagnosis {
	var out []serviceDiagnosis
	for _, s := range f.Services {
		d := serviceDiagnosis{Service: s.Name, SlowTrace: s.SlowTrace, ErrorTrace: s.ExampleTrace}
		for _, g := range s.Operations {
			g.P95Series = nil
			d.Dependencies = append(d.Dependencies, g)
		}
		for _, g := range s.Versions {
			g.P95Series = nil
			d.Versions = append(d.Versions, g)
		}
		for _, v := range s.Vitals {
			if len(v.Points) == 0 {
				continue
			}
			c := vitalChange{Signal: v.Name, Unit: v.Unit, Current: meanOf(v.Points)}
			if len(v.Base) > 0 {
				b := meanOf(v.Base)
				c.Baseline = &b
			}
			d.Resources = append(d.Resources, c)
		}
		out = append(out, d)
	}
	return out
}

func (p *pullRequestRef) correlate(service, env string, from, to time.Time) {
	q := "service:" + service + " source:deployment"
	if env != "" {
		q += " env:" + env
	}
	events, err := client.SearchEvents(q, rfc(from), rfc(to), 100)
	if err != nil {
		p.Evidence = "deployment events unavailable: " + err.Error()
		return
	}
	p.Evidence = "no matching commit in sampled deployments"
	for _, e := range events {
		for _, id := range []string{p.MergeSHA, p.Head} {
			if len(id) < 7 {
				continue
			}
			for _, token := range strings.FieldsFunc(strings.ToLower(e.Title+" "+e.Message+" "+strings.Join(e.Tags, " ")), func(r rune) bool { return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') }) {
				if len(token) >= 7 && strings.HasPrefix(strings.ToLower(id), token) {
					p.Evidence = "deployment event references commit " + token
					p.EventID = e.ID
					return
				}
			}
		}
	}
}
