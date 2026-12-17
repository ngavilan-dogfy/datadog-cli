package cmd

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
)

func TestParseBatchMonitorLinesSkipsHeadersAndComments(t *testing.T) {
	in := strings.Join([]string{
		"ID\tSTATE\tNAME",
		"# comment",
		"",
		"12345\tAlert\tHigh CPU",
		"67890",
	}, "\n")
	got, err := parseBatchMonitorLines(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "12345" || got[1] != "67890" {
		t.Fatalf("parseBatchMonitorLines() = %v, want [12345 67890]", got)
	}
}

func TestBatchDryRunAndFailuresReturnError(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if strings.Contains(r.URL.Path, "999") {
			w.WriteHeader(404)
			w.Write([]byte(`{"errors":["not found"]}`))
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	oldClient := client
	oldDry, oldJSON, oldConc, oldDur := batchDryRun, batchJSON, batchConcurrency, batchDuration
	defer func() {
		client = oldClient
		batchDryRun, batchJSON, batchConcurrency, batchDuration = oldDry, oldJSON, oldConc, oldDur
	}()

	client = datadog.NewClient(srv.URL, srv.URL, "api", "app")
	batchJSON = false
	batchConcurrency = 2
	batchDuration = ""

	// Dry-run makes zero HTTP calls.
	batchDryRun = true
	if err := runMonitorBatch(strings.NewReader("ID\tNAME\n100\tfoo\n200\tbar\n"), "mute", func(id int64) error {
		return client.MuteMonitor(id, 0)
	}); err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("dry-run made %d API calls, want 0", calls)
	}

	// Partial failure returns non-zero error.
	batchDryRun = false
	err := runMonitorBatch(strings.NewReader("100\n999\n"), "mute", func(id int64) error {
		return client.MuteMonitor(id, 0)
	})
	if err == nil || !strings.Contains(err.Error(), "1 of 2") {
		t.Fatalf("expected failure summary error, got %v", err)
	}
}
