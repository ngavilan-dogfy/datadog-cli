package cmd

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

var (
	gzipOutput                                                          bool
	compressor                                                          *gzip.Writer
	compact, redact, summaryOnly, dedup, explain, noCache, forceRefresh bool
	selectedFields                                                      []string
	maxBytes, maxRequests, outputBytes                                  int
	requestTimeout, cacheTTL                                            time.Duration
	cmdCancel                                                           context.CancelFunc
	errPlan                                                             = errors.New("preview completed")
)

func registerRuntimeFlags() {
	f := rootCmd.PersistentFlags()
	f.DurationVar(&requestTimeout, "timeout", 0, "Overall command deadline, e.g. 20s (zero uses per-request limits)")
	f.IntVar(&maxRequests, "max-requests", 0, "Maximum Datadog HTTP attempts including retries, zero for unlimited")
	f.DurationVar(&cacheTTL, "cache-ttl", 5*time.Minute, "Metadata cache lifetime, zero to disable")
	f.BoolVar(&noCache, "no-cache", false, "Skip all disk cache reads and writes")
	f.BoolVar(&forceRefresh, "refresh", false, "Refresh cached metadata")
	f.BoolVar(&explain, "explain", false, "Preview the command and its data sources without network requests")
	rootCmd.MarkFlagsMutuallyExclusive("no-cache", "refresh")
	var visit func(*cobra.Command)
	visit = func(c *cobra.Command) {
		flags := c.Flags()
		if mutates(c) || c == apiCmd {
			if flags.Lookup("dry-run") == nil && c.InheritedFlags().Lookup("dry-run") == nil {
				flags.Bool("dry-run", false, "Preview the operation and targets without executing it")
				if c.Annotations == nil {
					c.Annotations = map[string]string{}
				}
				c.Annotations["plan"] = "true"
			}
		}
		if (flags.Lookup("json") != nil && !mutates(c) && c != apiCmd) || c == schemaCmd {
			flags.BoolVar(&gzipOutput, "gzip", false, "Compress JSON/JSONL to stdout (pipe or redirect)")
			flags.BoolVar(&compact, "compact", false, "Emit compact JSON")
			flags.StringSliceVar(&selectedFields, "fields", nil, "Select top-level JSON fields (comma-separated, per item for lists)")
			flags.BoolVar(&redact, "redact", false, "Mask common secrets and personal identifiers in JSON")
			flags.IntVar(&maxBytes, "max-bytes", 0, "Refuse output above this byte budget (JSON, including newlines)")
		}
		for _, sub := range c.Commands() {
			visit(sub)
		}
	}
	for _, c := range rootCmd.Commands() {
		visit(c)
	}
	for _, c := range []*cobra.Command{investigateCmd, triageCmd, traceCmd, finopsCmd} {
		c.Flags().BoolVar(&summaryOnly, "summary-only", false, "JSON summary with evidence gaps and links")
	}
	logsCmd.Flags().BoolVar(&dedup, "deduplicate", false, "Keep the newest record per service, status and message")
}

func isPreview(c *cobra.Command) bool {
	f := c.Flags().Lookup("dry-run")
	return f != nil && f.Value.String() == "true"
}

func plan(c *cobra.Command, args []string) error {
	options := map[string]string{}
	c.Flags().Visit(func(f *pflag.Flag) {
		if f.Name != "dry-run" && f.Name != "explain" && f.Name != "profile" {
			if secretKey.MatchString(f.Name) || strings.Contains(f.Name, "key") {
				options[f.Name] = "[redacted]"
			} else {
				options[f.Name] = scrub(f.Value.String())
			}
		}
	})
	description := c.Short
	switch c.Name() {
	case "triage":
		description = "monitors, incidents, SLOs, events, error logs, audit, CI, security, hosts and downtimes"
	case "investigate":
		description = "resolve service, compare APM windows, logs, deploys, audit, monitors, SLOs and dependencies"
	case "status":
		description = "concurrent alert, incident and SLO reads"
	case "verify":
		description = "service monitors and error-log, error-rate and p95 comparisons"
	}
	args = append([]string{}, args...)
	for i, a := range args {
		args[i] = scrub(a)
	}
	if c.CommandPath() == "datadog config set" && len(args) > 1 {
		args[1] = "[redacted]"
	}
	out := map[string]any{"command": c.CommandPath(), "arguments": args, "options": options, "operation": description, "mutates": mutates(c) || c == apiCmd, "dry_run": true, "sent": false}
	if err := printJSON(out); err != nil {
		return err
	}
	return errPlan
}
func prepareRuntime(c *cobra.Command, args []string) error {
	if maxRequests < 0 || requestTimeout < 0 || cacheTTL < 0 || maxBytes < 0 {
		return fmt.Errorf("timeouts, budgets and cache TTL must be non-negative")
	}
	if c.Flags().Lookup("limit") != nil && c.Flags().Changed("limit") {
		if n, e := c.Flags().GetInt("limit"); e == nil && n <= 0 {
			return fmt.Errorf("--limit must be positive")
		}
	}
	if explain || isPreview(c) && c.Annotations["plan"] == "true" {
		return plan(c, args)
	}
	if gzipOutput && isTTY() {
		return fmt.Errorf("redirect --gzip output to a file or pipe")
	}
	if compact || redact || summaryOnly || len(selectedFields) > 0 || maxBytes > 0 || gzipOutput {
		if c.Flags().Changed("md") || c.Flags().Changed("plain") || c.Flags().Changed("watch") {
			return fmt.Errorf("JSON selection cannot be mixed with --md, --plain or --watch")
		}
		if c.Flags().Lookup("json") != nil {
			if err := c.Flags().Set("json", "true"); err != nil {
				return err
			}
		}
	}
	if requestTimeout > 0 {
		ctx, cancel := context.WithTimeout(c.Context(), requestTimeout)
		cmdCancel = cancel
		c.SetContext(ctx)
	}
	return nil
}
func configureRuntime(c *cobra.Command) {
	p := datadog.Policy{Profile: cfg.Name, ReadOnly: cfg.ReadOnly || isPreview(c), Refresh: forceRefresh, CacheTTL: cacheTTL, MaxRequests: maxRequests}
	if !noCache && !mutates(c) && c.Name() != "doctor" {
		if dir, e := os.UserCacheDir(); e == nil {
			p.CacheDir = filepath.Join(dir, "datadog-cli", "metadata-v1")
		}
	}
	client.Configure(p)
	client.SetContext(c.Context())
}

var secretKey = regexp.MustCompile(`(?i)(authorization|password|passwd|secret|api[-_]?key|app[-_]?key|cookie|token|email|session[-_]?id|client[-_]?ip|ip_address|^ip$)`)
var secretPair = regexp.MustCompile(`(?i)(bearer\s+|(?:authorization|token|password|api[-_]?key|app[-_]?key|secret|cookie)\s*[:=]\s*)(?:bearer\s+)?[^\s,;&"]+`)
var privateText = regexp.MustCompile(`(?i)([a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}|\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b|\b[a-f0-9]{32,64}\b)`)

func scrub(s string) string {
	if cfg != nil {
		for _, k := range []string{cfg.APIKey, cfg.AppKey} {
			if len(k) > 5 {
				s = strings.ReplaceAll(s, k, "[redacted]")
			}
		}
	}
	return privateText.ReplaceAllString(secretPair.ReplaceAllString(s, "${1}[redacted]"), "[redacted]")
}
func cleanValue(v any) any {
	switch x := v.(type) {
	case string:
		return scrub(x)
	case []any:
		for i, a := range x {
			x[i] = cleanValue(a)
		}
	case map[string]any:
		for k, a := range x {
			if secretKey.MatchString(k) {
				x[k] = "[redacted]"
			} else {
				x[k] = cleanValue(a)
			}
		}
	}
	return v
}
func shapeJSON(v any) (any, error) {
	raw, e := json.Marshal(v)
	if e != nil {
		return nil, e
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value any
	if e = d.Decode(&value); e != nil {
		return nil, e
	}
	if redact {
		value = cleanValue(value)
	}
	selectRow := func(row any) (any, error) {
		obj, ok := row.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("--fields requires JSON objects")
		}
		names := selectedFields
		if len(names) == 0 && summaryOnly {
			names = []string{"status", "healthy", "summary", "service", "scope", "from", "to", "window", "filters", "errors", "could_not_check", "next_steps", "references", "trace_id", "duration_ms", "partial", "truncated", "cost", "findings", "jira", "github_pr"}
		}
		out := map[string]any{}
		for _, f := range names {
			k := strings.TrimSpace(f)
			if k == "" {
				return nil, fmt.Errorf("empty field name")
			}
			if a, ok := obj[k]; ok {
				out[k] = a
			} else if len(selectedFields) > 0 {
				out[k] = nil
			}
		}
		return out, nil
	}
	if len(selectedFields) > 0 || summaryOnly {
		if rows, ok := value.([]any); ok {
			for i, row := range rows {
				x, err := selectRow(row)
				if err != nil {
					return nil, err
				}
				rows[i] = x
			}
		} else {
			return selectRow(value)
		}
	}
	return value, nil
}
func emitJSON(v any, line bool) error {
	var e error
	if redact || len(selectedFields) > 0 || summaryOnly {
		v, e = shapeJSON(v)
		if e != nil {
			return e
		}
	}
	var data []byte
	if compact || line || summaryOnly {
		data, e = json.Marshal(v)
	} else {
		data, e = json.MarshalIndent(v, "", "  ")
	}
	if e != nil {
		return e
	}
	if maxBytes > 0 && len(data)+1 > maxBytes-outputBytes {
		return fmt.Errorf("output exceeds --max-bytes=%d, select fewer fields or results", maxBytes)
	}
	var writer io.Writer = os.Stdout
	if gzipOutput {
		if compressor == nil {
			compressor = gzip.NewWriter(os.Stdout)
		}
		writer = compressor
	}
	n, err := writer.Write(append(data, '\n'))
	if line && compressor != nil && err == nil {
		err = compressor.Flush()
	}
	outputBytes += n
	return err
}
func emitError(err error) {
	message := err.Error()
	if redact {
		message = scrub(message)
	}
	out := map[string]any{"error": message, "code": "command_failed"}
	var api *datadog.APIError
	switch {
	case errors.As(err, &api):
		out["code"] = "api"
		out["http_status"] = api.Status
	case errors.Is(err, context.DeadlineExceeded):
		out["code"] = "timeout"
	case errors.Is(err, context.Canceled):
		out["code"] = "canceled"
	}
	_ = json.NewEncoder(os.Stderr).Encode(out)
}
