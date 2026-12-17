package tui

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/ngavilan-dogfy/datadog-cli/datadog"
)

type Scope struct{ Service, Env, Team string }

func (s Scope) query() string {
	var a []string
	if s.Service != "" {
		a = append(a, "service:"+s.Service)
	}
	if s.Env != "" {
		a = append(a, "env:"+s.Env)
	}
	if s.Team != "" {
		a = append(a, "team:"+s.Team)
	}
	return strings.Join(a, " ")
}
func (s Scope) logs(q string) string {
	for _, tag := range strings.Fields(s.query()) {
		q = addFilter(q, tag)
	}
	return q
}
func (s Scope) metric(q string) string {
	if s.query() == "" {
		return q
	}
	done := false
	return metricFilter.ReplaceAllStringFunc(q, func(v string) string {
		if done {
			return v
		}
		done = true
		inner := strings.Trim(v, "{}")
		if inner == "*" {
			inner = ""
		}
		for _, tag := range strings.Fields(s.query()) {
			if inner == tag || strings.Contains(","+inner+",", ","+tag+",") {
				continue
			}
			if inner != "" {
				inner += ","
			}
			inner += tag
		}
		return "{" + inner + "}"
	})
}

var metricFilter = regexp.MustCompile(`\{[^{}]*\}`)
var traceKey = regexp.MustCompile(`^(?:[0-9]{1,39}|[a-fA-F0-9]{16}|[a-fA-F0-9]{32})$`)
var scopeValue = regexp.MustCompile(`^[a-zA-Z0-9._/@-]+$`)

func (s Scope) matches(tags []string) bool {
	for _, tag := range strings.Fields(s.query()) {
		k, v, _ := strings.Cut(tag, ":")
		if tagValue(tags, k) != v {
			return false
		}
	}
	return true
}
func (s Scope) bind(d *dashboard) {
	if d == nil {
		return
	}
	for i, t := range d.TVars {
		for _, tag := range strings.Fields(s.query()) {
			key, value, _ := strings.Cut(tag, ":")
			if t.Name == key {
				d.TVars[i].Value = value
			}
		}
	}
}

type scopeMsg struct{ filter Scope }
type recallMsg struct{ item savedQuery }
type savedQuery struct{ Kind, Query string }
type savedQueries struct{ Favorites, Recent []savedQuery }

func (c *appCtx) file() string {
	home, err := os.UserConfigDir()
	if err != nil || c.demo {
		return ""
	}
	return filepath.Join(home, "datadog-cli", "history", fmt.Sprintf("%x.json", sha256.Sum256([]byte(c.site+"\x00"+c.profile))))
}
func (c *appCtx) readSaved() {
	if path := c.file(); path != "" {
		if b, e := os.ReadFile(path); e == nil {
			_ = json.Unmarshal(b, &c.saved)
			if !c.keepHistory {
				c.saved.Recent = nil
			}
		}
	}
}
func (c *appCtx) save() {
	if path := c.file(); path != "" {
		if os.MkdirAll(filepath.Dir(path), 0700) != nil {
			return
		}
		// Only intentional favorites are persisted by default.
		data := c.saved
		if !c.keepHistory {
			data.Recent = nil
		}
		b, e := json.Marshal(data)
		if e != nil {
			return
		}
		f, e := os.CreateTemp(filepath.Dir(path), ".saved-*")
		if e != nil {
			return
		}
		defer os.Remove(f.Name())
		_, e = f.Write(b)
		if f.Close() == nil && e == nil {
			_ = os.Rename(f.Name(), path)
		}
	}
}
func (c *appCtx) remember(kind, q string, fav bool) string {
	it := savedQuery{kind, q}
	if q == "" {
		return c.label("Run a query first", "Ejecuta una consulta primero")
	}
	list := &c.saved.Recent
	if fav {
		list = &c.saved.Favorites
	}
	for i, x := range *list {
		if x == it {
			*list = append((*list)[:i], (*list)[i+1:]...)
			if fav {
				c.save()
				return c.label("Favorite removed", "Favorito eliminado")
			}
			break
		}
	}
	*list = append([]savedQuery{it}, *list...)
	if len(*list) > 50 {
		*list = (*list)[:50]
	}
	if fav || c.keepHistory {
		c.save()
	}
	return c.label("Favorite saved", "Favorito guardado")
}
func (m *Model) queryPicker() modal {
	var items []pickItem
	var list []savedQuery
	for _, xs := range []struct {
		tag string
		v   []savedQuery
	}{{"★", m.ctx.saved.Favorites}, {m.ctx.label("recent", "reciente"), m.ctx.saved.Recent}} {
		for _, q := range xs.v {
			items = append(items, pickItem{label: q.Query, right: xs.tag + " · " + q.Kind, value: fmt.Sprint(len(list))})
			list = append(list, q)
		}
	}
	return newPickList(m.ctx.label("Favorites & recent queries", "Favoritos y consultas recientes"), items, false, func(k string) tea.Cmd {
		n := int(parseInt64(k))
		if n < 0 || n >= len(list) {
			return nil
		}
		return func() tea.Msg { return recallMsg{list[n]} }
	})
}
func (m *Model) filterPicker() modal {
	items := []pickItem{{label: m.ctx.label("Clear scope", "Quitar filtros"), value: "*"}}
	seen := map[string]bool{}
	monitors := m.ctx.monitors
	if len(monitors) == 0 {
		monitors = m.ctx.scopeMonitors
	}
	for _, mon := range monitors {
		for _, tag := range mon.Tags {
			k, v, _ := strings.Cut(tag, ":")
			if (k == "team" || k == "service" || k == "env") && scopeValue.MatchString(v) && !seen[tag] {
				items = append(items, pickItem{label: tag, value: tag})
				seen[tag] = true
			}
		}
	}
	return newPickList(m.ctx.label("Scope", "Filtros")+" · service:api env:prod team:web", items, true, func(s string) tea.Cmd {
		filter := m.ctx.scope
		if s == "*" {
			filter = Scope{}
		} else {
			for _, kv := range strings.Fields(s) {
				k, v, _ := strings.Cut(kv, ":")
				if v == "*" {
					v = ""
				} else if !scopeValue.MatchString(v) {
					return toast("Use service:name env:name team:name", toastErr)
				}
				switch k {
				case "service":
					filter.Service = v
				case "env":
					filter.Env = v
				case "team":
					filter.Team = v
				default:
					return toast("Unknown scope "+k, toastErr)
				}
			}
		}
		return func() tea.Msg { return scopeMsg{filter} }
	})
}

func scopedAPI(api API, previous *context.CancelFunc) API {
	if *previous != nil {
		(*previous)()
	}
	if c, ok := api.(*datadog.Client); ok {
		ctx, cancel := context.WithCancel(c.Context())
		*previous = cancel
		return c.WithContext(ctx)
	}
	return api
}
func (m *Model) activate(i int) tea.Cmd {
	if i < 0 || i >= len(m.tabs) {
		return nil
	}
	if m.active != i {
		switch v := m.top().(type) {
		case *dashList:
			if v.cancel != nil {
				v.cancel()
				v.cancel = nil
			}
			if v.preview == nil {
				v.gen++
				v.previewID = ""
			}
		case *metricsView:
			if v.suggestCancel != nil {
				v.suggestCancel()
				v.suggGen++
			}
			if v.cancel != nil && v.loading {
				v.cancel()
				v.gen++
				m.tabs[m.active].dirty = true
			}
		case *logsView:
			if v.cancel != nil {
				v.cancel()
				m.tabs[m.active].dirty = true
			}
			if v.live {
				v.live = false
				v.gen++
				m.tabs[m.active].dirty = true
			}
		case *incidentView:
			if v.cancel != nil {
				v.cancel()
			}
			v.gen++
			m.tabs[m.active].dirty = true
		}
	}
	m.active = i
	m.ctx.active = i
	t := m.tabs[i]
	if !t.started {
		t.started = true
		t.dirty = false
		var cmds []tea.Cmd
		for _, s := range t.stack {
			cmds = append(cmds, s.Init())
		}
		return tea.Batch(cmds...)
	}
	if t.dirty {
		t.dirty = false
		var cmds []tea.Cmd
		for _, s := range t.stack {
			_, cmd := s.Update(rangeChangedMsg{})
			cmds = append(cmds, cmd)
		}
		return tea.Batch(cmds...)
	}
	switch v := m.top().(type) {
	case *dashList:
		return v.selectPreview()
	case *home:
		if v.data == nil || now().Sub(v.data.at) > time.Minute {
			return v.load()
		}
	case *monitorList:
		if now().Sub(v.at) > time.Minute {
			return fetchMonitors(m.ctx.api)
		}
	}
	return nil
}
