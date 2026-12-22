package nui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

const (
	listTimeout   = 3 * time.Second
	syncFresh     = time.Second
	maxTargetList = 4 << 20
)

var targetID = regexp.MustCompile(`^[A-Za-z0-9-]{1,128}$`)

// manager owns the DevTools connections of one declared client.
type manager struct {
	env    *live.Env
	client string
	base   *url.URL
	http   *http.Client

	console *ring
	traffic *ring

	syncMu   sync.Mutex
	mu       sync.Mutex
	pages    map[string]*page
	lastSync time.Time
	last     string
	up       bool
}

func newManager(env *live.Env, client *live.ClientConfig) (*manager, error) {
	base, err := url.Parse(client.DevToolsURL)
	if err != nil || base.Host == "" {
		return nil, fmt.Errorf("client %s: invalid devToolsUrl", client.Name)
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &manager{env: env, client: client.Name, base: base, http: &http.Client{Transport: transport},
		console: newRing(4000), traffic: newRing(4000), pages: map[string]*page{}}, nil
}

type listedTarget struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

func (m *manager) unavailable(err error) error {
	return live.Errorf(live.CodeUnavailable, "the game's DevTools endpoint %s is not reachable: %v", m.base.Host, err).
		WithHint("Start the game and join the server. Check clients[].devToolsUrl, and that the server does not set the replicated convar nui_enableDevtools to false.")
}

// targets lists the pages. Only the configured host is ever contacted: the
// WebSocket address is built from it and the target id, never taken from the
// answer, so a hostile or misconfigured endpoint cannot redirect the agent.
func (m *manager) targets(ctx context.Context) ([]listedTarget, error) {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.base.JoinPath("json", "list").String(), nil)
	if err != nil {
		return nil, err
	}
	res, err := m.http.Do(req)
	if err != nil {
		return nil, m.unavailable(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, m.unavailable(fmt.Errorf("HTTP %d", res.StatusCode))
	}
	var list []listedTarget
	if err := json.NewDecoder(io.LimitReader(res.Body, maxTargetList)).Decode(&list); err != nil {
		return nil, m.unavailable(fmt.Errorf("unexpected answer: %w", err))
	}
	return list, nil
}

func (m *manager) socketURL(id string) string {
	scheme := "ws"
	if m.base.Scheme == "https" {
		scheme = "wss"
	}
	return (&url.URL{Scheme: scheme, Host: m.base.Host, Path: "/devtools/page/" + id}).String()
}

// sync connects to new pages and forgets closed ones. It returns unavailable
// when the endpoint does not answer.
func (m *manager) sync(ctx context.Context, force bool) error {
	m.syncMu.Lock()
	defer m.syncMu.Unlock()
	m.mu.Lock()
	fresh := !force && time.Since(m.lastSync) < syncFresh && m.up
	m.mu.Unlock()
	if fresh {
		return nil
	}
	list, err := m.targets(ctx)
	if err != nil {
		m.setUp(false)
		return err
	}
	wanted := map[string]bool{}
	var firstErr error
	for _, t := range list {
		if t.Type != "page" || !targetID.MatchString(t.ID) || strings.HasPrefix(t.URL, "devtools:") || strings.HasPrefix(t.URL, "chrome-devtools:") {
			continue
		}
		wanted[t.ID] = true
		m.mu.Lock()
		existing := m.pages[t.ID]
		m.mu.Unlock()
		if existing != nil && !existing.c.closed() {
			continue
		}
		dialCtx, cancel := context.WithTimeout(ctx, listTimeout)
		p, err := newPage(dialCtx, m.env.Context, m, t.ID, m.socketURL(t.ID))
		cancel()
		if err != nil {
			firstErr = err
			continue
		}
		m.mu.Lock()
		m.pages[t.ID] = p
		m.mu.Unlock()
	}
	m.mu.Lock()
	for id, p := range m.pages {
		if !wanted[id] || p.c.closed() {
			p.c.close()
			delete(m.pages, id)
		}
	}
	connected := len(m.pages) > 0
	m.lastSync = time.Now()
	m.mu.Unlock()
	m.setUp(connected)
	if !connected && firstErr != nil {
		return m.unavailable(firstErr)
	}
	return nil
}

func (m *manager) setUp(up bool) {
	m.mu.Lock()
	changed := m.up != up
	m.up = up
	m.mu.Unlock()
	if !changed {
		return
	}
	text := "DevTools of the game is not reachable"
	if up {
		text = "connected to the DevTools of the game"
	}
	m.env.Timeline.Append(live.Entry{Source: live.SourceNUI, Kind: live.KindState, Client: m.client, Name: "devtools", Text: text})
}

// run keeps the connection alive for the recorder. It stays silent while the
// game is down and backs off up to 15 seconds.
func (m *manager) run(ctx context.Context) {
	wait := time.Second
	for {
		if err := m.sync(ctx, true); err != nil {
			wait = min(wait*2, 15*time.Second)
		} else {
			wait = 2 * time.Second
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
	}
}

func (m *manager) pageList() []*page {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := make([]*page, 0, len(m.pages))
	for _, p := range m.pages {
		list = append(list, p)
	}
	slices.SortFunc(list, func(a, b *page) int { return strings.Compare(a.target, b.target) })
	return list
}

// canonical restores the spelling of a resource name, which the browser
// lowers in host names.
func (m *manager) canonical(name string) string {
	if m.env.Workspace != nil {
		for _, r := range m.env.Workspace.Resources() {
			if strings.EqualFold(r.Name, name) {
				return r.Name
			}
		}
	}
	return name
}

// located is a frame with the page it lives in.
type located struct {
	p        *page
	f        frame
	resource string
}

func (m *manager) frames() []located {
	var all []located
	for _, p := range m.pageList() {
		p.mu.Lock()
		for _, f := range p.frames {
			if f.URL != "" && f.URL != "about:blank" {
				all = append(all, located{p: p, f: *f, resource: p.m.canonical(f.resource())})
			}
		}
		p.mu.Unlock()
	}
	slices.SortFunc(all, func(a, b located) int {
		if c := a.p.depth(a.f) - b.p.depth(b.f); c != 0 {
			return c
		}
		return strings.Compare(a.f.ID, b.f.ID)
	})
	return all
}

func isRoot(f frame) bool { return strings.HasPrefix(f.URL, "nui://game/ui/root.html") }

// resolve selects the frame of a resource. Without a name it takes the last
// one used, or the only resource page there is.
func (m *manager) resolve(ctx context.Context, name string) (located, error) {
	if err := m.sync(ctx, false); err != nil {
		return located{}, err
	}
	name = strings.TrimSpace(name)
	all := m.frames()
	if name == "" {
		m.mu.Lock()
		name = m.last
		m.mu.Unlock()
		if i := slices.IndexFunc(all, func(l located) bool { return strings.EqualFold(l.resource, name) }); name == "" || i < 0 {
			name = ""
			var only []located
			for _, l := range all {
				if !isRoot(l.f) && l.resource != "" && !slices.ContainsFunc(only, func(o located) bool { return o.resource == l.resource }) {
					only = append(only, l)
				}
			}
			if len(only) != 1 {
				return located{}, m.pick(all, "name the resource with the resource argument")
			}
			name = only[0].resource
		}
	}
	for _, l := range all {
		if strings.EqualFold(l.resource, name) {
			m.mu.Lock()
			m.last = l.resource
			m.mu.Unlock()
			return l, nil
		}
	}
	return located{}, m.pick(all, fmt.Sprintf("no frame belongs to resource %q", name))
}

func (m *manager) pick(all []located, why string) error {
	var names []string
	for _, l := range all {
		if l.resource != "" && !slices.Contains(names, l.resource) {
			names = append(names, l.resource)
		}
	}
	if len(names) == 0 {
		return live.Errorf(live.CodeNotFound, "no NUI page is loaded").WithHint("Join the server first; NUI pages exist only while resources with a ui_page run.")
	}
	return live.Errorf(live.CodeInvalid, "%s; available: %s", why, strings.Join(names, ", "))
}

// rootPage returns the page showing the NUI layer.
func (m *manager) rootPage(ctx context.Context) (*page, error) {
	if err := m.sync(ctx, false); err != nil {
		return nil, err
	}
	for _, l := range m.frames() {
		if isRoot(l.f) {
			return l.p, nil
		}
	}
	if pages := m.pageList(); len(pages) > 0 {
		return pages[0], nil
	}
	return nil, m.pick(nil, "")
}

func (m *manager) recordConsole(p *page, rec record, rawURL string) {
	rec.Time = time.Now()
	rec.File = p.locate(rec.Resource, rawURL)
	m.console.add(rec)
	if rec.Level != "error" {
		return
	}
	name := "console.error"
	if rec.Type == typeException {
		name = "exception"
	}
	m.env.Timeline.Append(live.Entry{Source: live.SourceNUI, Kind: live.KindError, Client: m.client, Resource: rec.Resource, Name: name,
		Text: rec.Text, File: rec.File, Line: rec.Line, Data: rec.Data})
}

func (m *manager) recordTraffic(rec record) {
	rec.Time = time.Now()
	m.traffic.add(rec)
	name := rec.Text
	if rec.Type == typeMessage {
		name = "message"
	}
	data := rec.Data
	if len(data) > 2048 {
		data, _ = json.Marshal(map[string]any{"truncated": true})
	}
	text := rec.Text
	if rec.Type == typeCallback {
		text = fmt.Sprintf("%s %s -> %d (%dms)", rec.Method, rec.Text, rec.Status, rec.Duration)
		if rec.Error != "" {
			text = fmt.Sprintf("%s %s failed: %s", rec.Method, rec.Text, rec.Error)
		}
	}
	m.env.Timeline.Append(live.Entry{Source: live.SourceNUI, Kind: live.KindEvent, Client: m.client, Resource: rec.Resource, Name: name, Text: text, Data: data})
}

func (m *manager) recordRequest(rec record) {
	rec.Time = time.Now()
	m.traffic.add(rec)
	if rec.Error == "" && rec.Status < 400 {
		return
	}
	text := fmt.Sprintf("%s %s: %s", rec.Method, rec.URL, rec.Error)
	if rec.Error == "" {
		text = fmt.Sprintf("%s %s: HTTP %d", rec.Method, rec.URL, rec.Status)
	}
	m.env.Timeline.Append(live.Entry{Source: live.SourceNUI, Kind: live.KindNetwork, Client: m.client, Resource: rec.Resource, Name: "request_failed", Text: text})
}
