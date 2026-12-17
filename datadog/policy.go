package datadog

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Policy is fixed before the first request. All derived contexts share the
// budget and endpoint backoff, even during concurrent investigations.
type Policy struct {
	ReadOnly, Refresh bool
	CacheDir, Profile string
	CacheTTL          time.Duration
	MaxRequests       int
}
type Stats struct {
	Requests int   `json:"requests"`
	Retries  int   `json:"retries"`
	Hits     int   `json:"cache_hits"`
	Shared   int   `json:"shared_reads"`
	Limited  int   `json:"rate_limits"`
	Bytes    int64 `json:"response_bytes"`
}
type endpoint struct {
	live, limit, ok int
	until           time.Time
}
type pending struct {
	done chan struct{}
	data []byte
	err  error
}
type requestState struct {
	sync.Mutex
	Stats
	Policy
	active    int
	wake      chan struct{}
	endpoints map[string]*endpoint
	flights   map[string]*pending
}

func newState(p Policy) *requestState {
	return &requestState{Policy: p, endpoints: make(map[string]*endpoint), flights: make(map[string]*pending)}
}
func (c *Client) Configure(p Policy)       { c.state = newState(p) }
func (c *Client) Stats() Stats             { s := c.state; s.Lock(); defer s.Unlock(); return s.Stats }
func (c *Client) Context() context.Context { return c.ctxOrBg() }
func (s *requestState) acquire(ctx context.Context, path string, attempt int) (*endpoint, error) {
	route, _, _ := strings.Cut(path, "?")
	// Group IDs, pages and query strings under the same product budget.
	parts := strings.Split(strings.Trim(route, "/"), "/")
	if len(parts) > 3 {
		route = strings.Join(parts[:3], "/")
	} else {
		route = strings.Join(parts, "/")
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s.Lock()
		ep := s.endpoints[route]
		if ep == nil {
			ep = &endpoint{limit: 6}
			s.endpoints[route] = ep
		}
		if s.MaxRequests > 0 && s.Requests >= s.MaxRequests {
			s.Unlock()
			return nil, fmt.Errorf("request budget exhausted (%d)", s.MaxRequests)
		}
		if d := time.Until(ep.until); d > 0 {
			s.Unlock()
			if d > 30*time.Second {
				return nil, &APIError{429, fmt.Sprintf("rate limited (429), retry in %s", d.Round(time.Second))}
			}
			if err := sleepContext(ctx, d); err != nil {
				return nil, err
			}
			continue
		}
		if s.active < 8 && ep.live < ep.limit {
			ep.live++
			s.active++
			s.Requests++
			if attempt > 0 {
				s.Retries++
			}
			s.Unlock()
			return ep, nil
		}
		if s.wake == nil {
			s.wake = make(chan struct{})
		}
		wait := s.wake
		s.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-wait:
		}
	}
}
func (s *requestState) release(ep *endpoint, resp *http.Response, attempt, n int) {
	s.Lock()
	defer s.Unlock()
	ep.live--
	s.active--
	s.Bytes += int64(n)
	if resp != nil {
		if resp.StatusCode == 429 {
			s.Limited++
			ep.ok = 0
			ep.limit = max(1, ep.limit/2)
			if t := time.Now().Add(retryAfter(resp, attempt)); t.After(ep.until) {
				ep.until = t
			}
		} else if resp.StatusCode < 300 && ep.limit < 6 && time.Now().After(ep.until) {
			ep.ok++
			if ep.ok >= 2*ep.limit {
				ep.limit++
				ep.ok = 0
			}
		}
	}
	if s.wake != nil {
		close(s.wake)
		s.wake = nil
	}
}

type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return e.Message }

// Only metadata is eligible for persistent caching. No logs, monitor states,
// traces, incidents, API credentials or raw API calls go into this cache.
func cacheable(method, path string) bool {
	if method != "GET" {
		return false
	}
	p, _, _ := strings.Cut(path, "?")
	return p == "/api/v1/search" || strings.HasPrefix(p, "/api/v1/metrics/") || p == "/api/v2/services/definitions" || p == "/api/v1/dashboard" || strings.HasPrefix(p, "/api/v2/metrics/") && strings.HasSuffix(p, "/all-tags")
}
func storeCached(path string, data []byte, ttl time.Duration) {
	if !json.Valid(data) || len(data) > 8<<20 {
		return
	}
	root := filepath.Dir(path)
	if os.MkdirAll(root, 0700) != nil {
		return
	}
	entries, _ := os.ReadDir(root)
	for _, f := range entries {
		if !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		if fi, e := f.Info(); e == nil && fi.Mode().IsRegular() && time.Since(fi.ModTime()) > max(ttl, 24*time.Hour) {
			_ = os.Remove(filepath.Join(root, f.Name()))
		}
	}
	f, err := os.CreateTemp(root, ".dd-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, werr := f.Write(data)
	if err := f.Close(); err == nil && werr == nil {
		_ = os.Rename(f.Name(), path)
	}
}
func (c *Client) do(method, path string, body any) ([]byte, error) {
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = b
	}
	if !ReadOnlyRequest(method, path) {
		return c.request(method, path, payload)
	}
	s := c.state
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join([]string{s.Profile, c.apiURL, c.apiKey, c.appKey, method, path, string(payload)}, "\x00"))))
	file := ""
	if s.CacheDir != "" && s.CacheTTL > 0 && cacheable(method, path) {
		file = filepath.Join(s.CacheDir, key+".json")
		if !s.Refresh {
			if info, err := os.Lstat(file); err == nil && info.Mode().IsRegular() && info.Size() <= 8<<20 && time.Since(info.ModTime()) >= 0 && time.Since(info.ModTime()) < s.CacheTTL {
				if b, e := os.ReadFile(file); e == nil && json.Valid(b) {
					s.Lock()
					s.Hits++
					s.Unlock()
					return b, nil
				}
			}
		}
	}
	// Do not share in-flight calls across different cancellation scopes.
	flight := fmt.Sprintf("%s:%p", key, c.ctxOrBg().Done())
	s.Lock()
	if f := s.flights[flight]; f != nil {
		s.Shared++
		s.Unlock()
		select {
		case <-c.ctxOrBg().Done():
			return nil, c.ctxOrBg().Err()
		case <-f.done:
			return f.data, f.err
		}
	}
	f := &pending{done: make(chan struct{})}
	s.flights[flight] = f
	s.Unlock()
	defer func() { s.Lock(); delete(s.flights, flight); close(f.done); s.Unlock() }()
	f.data, f.err = c.request(method, path, payload)
	if file != "" {
		if f.err == nil {
			storeCached(file, f.data, s.CacheTTL)
		} else if s.Refresh {
			_ = os.Remove(file)
		}
	}
	return f.data, f.err
}
func (c *Client) request(method, path string, body []byte) ([]byte, error) {
	resp, err := c.Raw(method, path, nil, body)
	if err != nil {
		return nil, err
	}
	code := resp.Status
	if code < 400 {
		return resp.Body, nil
	}
	msg := apiErrorMessage(resp.Body)
	switch code {
	case 401:
		msg = "unauthorized (401) — run 'datadog setup'"
	case 403:
		msg = "forbidden (403) — check permissions with 'datadog doctor': " + truncate(msg, 260)
	case 429:
		msg = "rate limited (429)" + rateLimitName(&http.Response{Header: resp.Header}) + ": " + msg
	default:
		msg = fmt.Sprintf("API error %d: %s", code, msg)
	}
	return nil, &APIError{code, msg}
}
