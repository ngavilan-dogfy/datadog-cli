package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ngavilan-dogfy/datadog-cli/datadog"
)

// Run these probes only against local fixtures. All credentials are fictitious.
func auditServer(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	previous := client
	client = datadog.NewClient(srv.URL, "https://demo.invalid", "fake", "fake")
	t.Cleanup(func() { client = previous; srv.Close() })
}

func auditOutput(t *testing.T, run func() error) (string, error) {
	t.Helper()
	f, e := os.CreateTemp(t.TempDir(), "stdout-*")
	if e != nil {
		t.Fatal(e)
	}
	old := os.Stdout
	os.Stdout = f
	defer func() { os.Stdout = old; f.Close() }()
	err := run()
	data, e := os.ReadFile(f.Name())
	if e != nil {
		t.Fatal(e)
	}
	return string(data), err
}

func TestAuditDefaultWindows(t *testing.T) {
	var calls atomic.Int32
	auditServer(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(403) })
	for _, row := range []struct {
		name string
		run  func() error
	}{
		{"deploy", func() error { return deployVerifyCmd.RunE(deployVerifyCmd, []string{"demo-svc"}) }},
		{"errors", func() error { return errorsCmd.RunE(errorsCmd, nil) }},
		{"finops", func() error { return finopsCmd.RunE(finopsCmd, nil) }},
	} {
		t.Run(row.name, func(t *testing.T) {
			calls.Store(0)
			_, err := auditOutput(t, row.run)
			if calls.Load() == 0 || (err != nil && strings.Contains(err.Error(), "invalid --since")) {
				t.Errorf("documented default rejected before reaching local server: %v", err)
			}
		})
	}
}

func TestAuditDeployUnknownIsNotHealthy(t *testing.T) {
	var calls atomic.Int32
	auditServer(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(403) })
	oldSince, oldJSON := verifySince, verifyJSON
	defer func() { verifySince, verifyJSON = oldSince, oldJSON }()
	verifySince, verifyJSON = "15m ago", true
	output, err := auditOutput(t, func() error { return deployVerifyCmd.RunE(deployVerifyCmd, []string{"demo-svc"}) })
	var res struct {
		Healthy bool `json:"healthy"`
	}
	if output != "" {
		if e := json.Unmarshal([]byte(output), &res); e != nil {
			t.Fatal(e)
		}
	}
	if err == nil || res.Healthy || calls.Load() == 0 {
		t.Errorf("%d denied calls, healthy=%v, err=%v", calls.Load(), res.Healthy, err)
	}
}

func TestAuditStatusTotalFailure(t *testing.T) {
	auditServer(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) })
	old := statusJSON
	defer func() { statusJSON = old }()
	statusJSON = true
	out, e := auditOutput(t, func() error { return statusCmd.RunE(statusCmd, nil) })
	if e == nil {
		t.Errorf("all sections denied, reported success: %s", out)
	}
}

func TestAuditWaitDeadline(t *testing.T) {
	var n atomic.Int32
	auditServer(t, func(w http.ResponseWriter, r *http.Request) {
		state := "Alert"
		if n.Add(1) > 1 {
			state = "OK"
		}
		fmt.Fprintf(w, `{"id":7,"name":"demo","overall_state":"%s"}`, state)
	})
	prev, timeout, poll, mode := monitorsWaitCmd.Context(), monitorWaitTimeout, monitorWaitPoll, monitorWaitJSON
	defer func() {
		monitorsWaitCmd.SetContext(prev)
		monitorWaitTimeout, monitorWaitPoll, monitorWaitJSON = timeout, poll, mode
	}()
	monitorsWaitCmd.SetContext(context.Background())
	monitorWaitTimeout, monitorWaitPoll, monitorWaitJSON = 100*time.Millisecond, 500*time.Millisecond, true
	start := time.Now()
	_, e := auditOutput(t, func() error { return monitorsWaitCmd.RunE(monitorsWaitCmd, []string{"7"}) })
	if !errors.Is(e, errExitCode2) || n.Load() > 1 {
		t.Errorf("accepted a late recovery after %v, reads=%d err=%v", time.Since(start), n.Load(), e)
	}
}

func TestAuditMonitorLimit(t *testing.T) {
	auditServer(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"id":1,"name":"one","overall_state":"OK"},{"id":2,"name":"two","overall_state":"Alert"},{"id":3,"name":"three","overall_state":"Alert"}]`)
	})
	n, s, j := monitorsLimit, monitorsState, monitorsJSON
	defer func() { monitorsLimit, monitorsState, monitorsJSON = n, s, j }()
	monitorsLimit, monitorsState, monitorsJSON = 1, "Alert", true
	out, e := auditOutput(t, func() error { return monitorsCmd.RunE(monitorsCmd, nil) })
	if e != nil {
		t.Fatal(e)
	}
	var got []monitorJSONOut
	if e = json.Unmarshal([]byte(out), &got); e != nil {
		t.Fatal(e)
	}
	if len(got) != 1 || got[0].State != "Alert" {
		t.Errorf("wanted 1 matching result, got %d", len(got))
	}
}

func TestAuditTSV(t *testing.T) {
	out, e := auditOutput(t, func() error {
		return printMonitorsTSV([]datadog.Monitor{{ID: 7, Name: "Queue service", OverallState: "No Data"}})
	})
	if e != nil {
		t.Fatal(e)
	}
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if n := len(strings.Split(line, "\t")); n != 5 {
			t.Errorf("expected 5 TSV columns, got %d", n)
		}
	}
}

func TestAuditNoPartialBatch(t *testing.T) {
	d, j := batchDryRun, batchJSON
	defer func() { batchDryRun, batchJSON = d, j }()
	batchDryRun, batchJSON = true, true
	input := "1\n2\t" + strings.Repeat("x", 70000) + "\n3\n"
	var attempts atomic.Int32
	out, e := auditOutput(t, func() error {
		return runMonitorBatch(strings.NewReader(input), "mute", func(int64) error { attempts.Add(1); return nil })
	})
	if attempts.Load() != 0 {
		t.Fatal("dry-run attempted a change")
	}
	if e != nil {
		return
	} // Rejecting the input before execution is safe too.
	var res struct {
		Total int `json:"total"`
	}
	if e = json.Unmarshal([]byte(out), &res); e != nil {
		t.Fatal(e)
	}
	if res.Total != 3 {
		t.Errorf("silent partial input: %d of 3", res.Total)
	}
}
