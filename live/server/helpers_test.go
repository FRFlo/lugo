package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/live/server/console"
)

func init() {
	pollInterval = 5 * time.Millisecond
	flushQuiet = 10 * time.Millisecond
	settleQuiet = 30 * time.Millisecond
	settleMax = 200 * time.Millisecond
	watchInterval = 10 * time.Millisecond
	backoffStart = 5 * time.Millisecond
	backoffLimit = 20 * time.Millisecond
}

type workspace struct{}

func (workspace) Root() string               { return "/ws" }
func (workspace) Resources() []live.Resource { return nil }
func (workspace) Symbols() []live.Symbol     { return nil }
func (workspace) ResourceOf(string) string   { return "" }
func (workspace) Resolve(path string) string { return "resolved:" + strings.TrimPrefix(path, "@") }

func newEnv(t *testing.T, config live.ServerConfig) *live.Env {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	timeline := live.NewTimeline()
	limits := live.LimitsConfig{MaxActions: 1000, MaxRestarts: 100, MaxMinutes: 60, ActionTimeoutSec: 30}
	return &live.Env{
		Config:    &live.Config{Server: config, Limits: limits},
		Registry:  live.NewRegistry(limits, timeline),
		Timeline:  timeline,
		Workspace: workspace{},
		Context:   ctx,
	}
}

// gameEndpoint fakes the FXServer HTTP port.
type gameEndpoint struct {
	*httptest.Server
	up atomic.Bool
}

func newGame(t *testing.T) *gameEndpoint {
	g := &gameEndpoint{}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.up.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/info.json":
			_, _ = w.Write([]byte(`{"server":"FXServer"}`))
		case "/dynamic.json":
			_, _ = w.Write([]byte(`{"clients":2,"hostname":"dev","sv_maxclients":"48"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(g.Close)
	return g
}

func (g *gameEndpoint) address() string { return strings.TrimPrefix(g.URL, "http://") }

// fakeProvider is a controllable provider.
type fakeProvider struct {
	mu       sync.Mutex
	state    info
	signals  []string
	commands []string
	onPower  func(signal string)
	powerErr error
	sink     sink
}

func (f *fakeProvider) name() string { return "fake" }
func (f *fakeProvider) info(context.Context) (info, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state, nil
}
func (f *fakeProvider) set(state string, uptime time.Duration) {
	f.mu.Lock()
	f.state = info{State: state, Uptime: uptime}
	f.mu.Unlock()
}
func (f *fakeProvider) power(_ context.Context, signal string) error {
	f.mu.Lock()
	f.signals = append(f.signals, signal)
	hook, err := f.onPower, f.powerErr
	f.mu.Unlock()
	if hook != nil {
		hook(signal)
	}
	return err
}
func (f *fakeProvider) command(_ context.Context, line string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commands = append(f.commands, line)
	return nil
}
func (f *fakeProvider) stream(ctx context.Context, s sink) {
	f.mu.Lock()
	f.sink = s
	f.mu.Unlock()
	<-ctx.Done()
}

func newService(t *testing.T, g *gameEndpoint, p provider) *service {
	t.Helper()
	address := ""
	if g != nil {
		address = g.address()
	}
	env := newEnv(t, live.ServerConfig{Address: address})
	s := &service{env: env, p: p, probeURL: "http://" + address}
	s.parser = console.NewParser(env.Workspace.Resolve)
	return s
}

func call(t *testing.T, s *service, action string, args string, out any) error {
	t.Helper()
	var run func(context.Context, json.RawMessage) (any, error)
	for _, a := range s.actions() {
		if a.Name == action {
			run = a.Run
		}
	}
	if run == nil {
		t.Fatalf("unknown action %s", action)
	}
	result, err := run(context.Background(), json.RawMessage(args))
	if err == nil && out != nil {
		data, _ := json.Marshal(result)
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatal(err)
		}
	}
	return err
}

func code(err error) string {
	if err == nil {
		return ""
	}
	return live.AsError(err).Code
}

func jsonNumber(n uint64) string { b, _ := json.Marshal(n); return string(b) }

func liveServerConfig() live.ServerConfig { return live.ServerConfig{} }
