package cmd

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/spf13/cobra"
)

type depEdge struct {
	From   string  `json:"from"`
	To     string  `json:"to"`
	Depth  int     `json:"depth"`
	Calls  int     `json:"sampled_calls"`
	Errors int     `json:"sampled_errors"`
	P95    float64 `json:"p95_ms"`
	Kind   string  `json:"kind"`
	values []float64
}
type depReport struct {
	Service string       `json:"service"`
	Window  finOpsWindow `json:"window"`
	Links   []string     `json:"sample_traces"`
	Edges   []depEdge    `json:"edges"`
	Notes   []string     `json:"notes"`
}

func dependencyGraph(root string, depth int, samples [][]datadog.SpanData) []depEdge {
	pairs := map[[2]string]*depEdge{}
	for _, sample := range samples {
		byID := map[string]*traceSpan{}
		for _, raw := range sample {
			s := spanFrom(raw.Attributes)
			if s.SpanID != "" {
				byID[s.SpanID] = s
			}
		}
		for _, s := range byID {
			from, to, kind := "", s.Service, "service"
			if parent := byID[s.ParentID]; parent != nil {
				from = parent.Service
			}
			if (from == "" || from == to) && s.Peer != "" {
				from, to, kind = s.Service, s.Peer, "peer"
			}
			if from == "" || to == "" || from == to {
				continue
			}
			key := [2]string{from, to}
			e := pairs[key]
			if e == nil {
				e = &depEdge{From: from, To: to, Kind: kind}
				pairs[key] = e
			}
			if kind == "service" {
				e.Kind = kind
			}
			e.Calls++
			if s.Error {
				e.Errors++
			}
			if s.Duration >= 0 {
				e.values = append(e.values, s.Duration)
			}
		}
	}
	dist := map[string]int{root: 0}
	var out []depEdge
	for level := 1; level <= depth; level++ {
		for _, e := range pairs {
			if d, ok := dist[e.From]; !ok || d != level-1 {
				continue
			}
			if _, ok := dist[e.To]; !ok {
				dist[e.To] = level
			}
			e.Depth = level
			if n := len(e.values); n > 0 {
				sort.Float64s(e.values)
				e.P95 = round2(e.values[int(math.Ceil(.95*float64(n)))-1])
			}
			out = append(out, *e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Depth != b.Depth {
			return a.Depth < b.Depth
		}
		if a.P95 != b.P95 {
			return a.P95 > b.P95
		}
		if a.From != b.From {
			return a.From < b.From
		}
		return a.To < b.To
	})
	return out
}

var depWindow windowFlags
var depDepth, depSamples int
var depEnv string
var depJSON bool
var dependenciesCmd = &cobra.Command{
	Use: "dependencies <service>", Short: "Map sampled downstream calls, peers, errors and latency",
	Long: `Build a directed graph from indexed trace parents and peer names. Counts describe the sample only. Incomplete traces can omit dependencies.

Output:
  TSV in depth and latency order or --json for trace links and notes.

Examples:
  datadog dependencies checkout --depth 3 --since 1h --json`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		svc := args[0]
		if !validScope.MatchString(svc) || depEnv != "" && !validScope.MatchString(depEnv) || depDepth < 1 || depDepth > 10 || depSamples < 1 || depSamples > 4 {
			return fmt.Errorf("provide a service, --depth 1..10 and --samples 1..4")
		}
		from, to, err := depWindow.resolve()
		if err != nil {
			return err
		}
		q := "service:" + svc
		if depEnv != "" {
			q += " env:" + depEnv
		}
		seed, err := client.SearchSpans(q, rfc(from), rfc(to), 100)
		if err != nil {
			return err
		}
		rep := depReport{Service: svc, Window: finOpsWindow{rfc(from), rfc(to)}, Notes: []string{"Indexed sample only. Missing parents and sampling can hide edges. Peer distances may include network time."}}
		var samples [][]datadog.SpanData
		seen := map[string]bool{}
		for _, row := range seed.Data {
			id := row.Attributes.TraceID()
			if seen[id] || id == "" {
				continue
			}
			seen[id] = true
			if _, err := traceIDFromArg(id); err != nil {
				continue
			}
			page, e := client.SearchSpansPage("trace_id:"+id, rfc(from), rfc(to), 1000, "timestamp", "")
			if e != nil {
				rep.Notes = append(rep.Notes, e.Error())
				break
			}
			if page.Meta.Page.After != "" {
				rep.Notes = append(rep.Notes, "Truncated trace "+id)
			}
			if len(page.Data) > 0 {
				samples = append(samples, page.Data)
				rep.Links = append(rep.Links, traceLink(id))
			}
			if len(seen) >= depSamples {
				break
			}
		}
		if len(samples) == 0 {
			return fmt.Errorf("no complete sample available for %s: %s", svc, strings.Join(rep.Notes, " "))
		}
		rep.Edges = dependencyGraph(svc, depDepth, samples)
		if depJSON {
			return printJSON(rep)
		}
		var rows [][]string
		for _, e := range rep.Edges {
			rows = append(rows, []string{fmt.Sprint(e.Depth), e.From, e.To, e.Kind, fmt.Sprint(e.Calls), fmt.Sprint(e.Errors), fmt.Sprint(e.P95)})
		}
		if isTTY() {
			fmt.Printf("  %s · %d sampled traces · %s\n", svc, len(samples), strings.Join(rep.Notes, " "))
		}
		printTSV([]string{"DEPTH", "FROM", "TO", "KIND", "SAMPLED_CALLS", "ERRORS", "P95_MS"}, rows)
		return nil
	},
}

func init() {
	depWindow.register(dependenciesCmd, time.Hour)
	f := dependenciesCmd.Flags()
	f.IntVar(&depDepth, "depth", 3, "Maximum downstream hops")
	f.IntVar(&depSamples, "samples", 3, "Trace samples (1..4)")
	f.StringVar(&depEnv, "env", "", "Filter sampled service by environment")
	f.BoolVar(&depJSON, "json", false, "Structured graph")
	rootCmd.AddCommand(dependenciesCmd)
}
