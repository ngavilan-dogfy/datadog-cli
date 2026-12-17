package tui

import (
	"errors"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/ngavilan-dogfy/datadog-cli/datadog"
	"strings"
	"testing"
	"time"
)

func TestAuditEmptyHome(t *testing.T) {
	h := newHarness(t, 80, 24)
	h.dispatch(homeMsg{&homeData{at: time.Now()}})
	h.screen()
	h.keys("j")
	h.screen()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("empty list crashed on j + Enter: %v", r)
		}
	}()
	h.keys("<enter>")
	h.screen()
}

type auditBrokenStream struct{ *fakeDD }

func (b auditBrokenStream) SearchLogs(q, f, to string, n int) (*datadog.LogsResponse, error) {
	return nil, errors.New("mock stream 429")
}

func TestAuditLiveFailureVisible(t *testing.T) {
	h := newHarnessWith(t, auditBrokenStream{newFakeDD()}, Options{}, 120, 35)
	h.keys("4L")
	view := h.app.top().(*logsView)
	if view.live && view.err == nil && !strings.Contains(h.screen(), "429") {
		t.Error("live polling failed without any visible warning")
	}
}

func TestAuditLiveRefreshTimer(t *testing.T) {
	h := newHarness(t, 120, 35)
	h.keys("4L")
	view := h.app.top().(*logsView)
	oldTick := tickFn
	defer func() { tickFn = oldTick }()
	ticks := 0
	tickFn = func(d time.Duration, fn func(time.Time) tea.Msg) tea.Cmd {
		if d == 3*time.Second {
			ticks++
		}
		return oldTick(d, fn)
	}
	oldGen := view.gen
	h.keys("r")
	view = h.app.top().(*logsView)
	h.dispatch(logsTickMsg{gen: oldGen})
	if view.live && ticks == 0 {
		t.Error("refresh kept the LIVE badge but left no next poll")
	}
}
