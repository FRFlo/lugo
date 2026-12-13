package agent

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

const token = "0123456789abcdef0123456789abcdef"

type shot struct{ Width int }

func (shot) ImagePNG() ([]byte, error) { return []byte("\x89PNG-data"), nil }

func newEnv(client *live.ClientConfig) *live.Env {
	timeline := live.NewTimeline()
	config := &live.Config{}
	if client != nil {
		config.Clients = []live.ClientConfig{*client}
	}
	return &live.Env{Config: config, Registry: live.NewRegistry(live.LimitsConfig{MaxActions: 50, MaxRestarts: 5, MaxMinutes: 5, ActionTimeoutSec: 5}, timeline), Timeline: timeline, Context: context.Background()}
}

var objectSchema = json.RawMessage(`{"type":"object"}`)

func agentEnv() *live.Env {
	env := newEnv(&live.ClientConfig{Name: "tester", Identifier: "license:1"})
	env.Registry.Add(
		live.Action{Name: "game.capture", Local: true, Input: objectSchema, Run: func(_ context.Context, args json.RawMessage) (any, error) {
			if strings.Contains(string(args), "client") {
				return nil, live.Errorf(live.CodeInvalid, "client leaked to the agent: %s", args)
			}
			return shot{Width: 640}, nil
		}},
		live.Action{Name: "game.wait", Local: true, Input: objectSchema, Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}},
		live.Action{Name: "game.fail", Local: true, Input: objectSchema, Run: func(context.Context, json.RawMessage) (any, error) {
			return nil, live.Errorf(live.CodeNotFound, "no window").WithHint("start the game")
		}},
		live.Action{Name: "server.restart", Input: objectSchema, Run: func(context.Context, json.RawMessage) (any, error) { return "no", nil }},
	)
	return env
}

func mainEnv(t *testing.T, url string) *live.Env {
	env := newEnv(&live.ClientConfig{Name: "tester", Identifier: "license:1", Agent: &live.RemoteAgentConfig{URL: url, Token: live.Secret{Env: "LUGO_TEST_AGENT_TOKEN"}}})
	env.Context = t.Context()
	for _, name := range []string{"game.capture", "game.wait", "game.fail"} {
		env.Registry.Add(live.Action{Name: name, Local: true, Input: objectSchema, Run: func(context.Context, json.RawMessage) (any, error) {
			return nil, live.Errorf(live.CodeFailed, "ran locally")
		}})
	}
	return env
}

func TestForwardingRoundTrip(t *testing.T) {
	t.Setenv("LUGO_TEST_AGENT_TOKEN", token)
	remoteEnv := agentEnv()
	server := httptest.NewServer(Handler(remoteEnv, token))
	t.Cleanup(server.Close)
	env := mainEnv(t, server.URL)
	Install(env)

	result, err := env.Registry.Call(context.Background(), "game.capture", json.RawMessage(`{"client":"tester","label":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	image, ok := result.(interface{ ImagePNG() ([]byte, error) })
	if !ok {
		t.Fatalf("result %T has no image", result)
	}
	if png, _ := image.ImagePNG(); string(png) != "\x89PNG-data" {
		t.Fatalf("png = %q", png)
	}
	if encoded, _ := json.Marshal(result); string(encoded) != `{"Width":640}` {
		t.Fatalf("result = %s", encoded)
	}
	_, err = env.Registry.Call(context.Background(), "game.fail", nil)
	if e := live.AsError(err); e.Code != live.CodeNotFound || e.Hint != "start the game" {
		t.Fatalf("mapped error = %+v", e)
	}
}

func TestForwardingFailures(t *testing.T) {
	t.Setenv("LUGO_TEST_AGENT_TOKEN", token)
	server := httptest.NewServer(Handler(agentEnv(), strings.Repeat("z", 40)))
	env := mainEnv(t, server.URL)
	Install(env)
	if _, err := env.Registry.Call(context.Background(), "game.fail", nil); live.AsError(err).Code != live.CodeNotAllowed {
		t.Fatalf("wrong token: %v", err)
	}
	server.Close()
	_, err := env.Registry.Call(context.Background(), "game.fail", nil)
	if e := live.AsError(err); e.Code != live.CodeUnavailable || strings.Contains(e.Message, token) {
		t.Fatalf("unreachable: %+v", e)
	}
	t.Setenv("LUGO_TEST_AGENT_TOKEN", "")
	env = mainEnv(t, server.URL)
	Install(env)
	if _, err := env.Registry.Call(context.Background(), "game.fail", nil); live.AsError(err).Code != live.CodeNotConfigured {
		t.Fatalf("missing secret: %v", err)
	}
}

func TestAgentServesOnlyLocalActionsWithAuth(t *testing.T) {
	server := httptest.NewServer(Handler(agentEnv(), token))
	t.Cleanup(server.Close)
	post := func(auth, body string) (int, string) {
		request, _ := http.NewRequest(http.MethodPost, server.URL+"/v1/call", strings.NewReader(body))
		if auth != "" {
			request.Header.Set("Authorization", auth)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, _ := io.ReadAll(response.Body)
		return response.StatusCode, string(data)
	}
	if status, _ := post("", `{}`); status != http.StatusUnauthorized {
		t.Fatalf("no auth: %d", status)
	}
	if status, _ := post("Bearer "+token+"x", `{}`); status != http.StatusUnauthorized {
		t.Fatalf("bad token: %d", status)
	}
	if status, body := post("Bearer "+token, `{"action":"server.restart"}`); status != 200 || !strings.Contains(body, "not_allowed") {
		t.Fatalf("non local: %d %s", status, body)
	}
	if status, _ := post("Bearer "+token, `{"action":`); status != http.StatusBadRequest {
		t.Fatalf("malformed: %d", status)
	}
	if status, _ := post("Bearer "+token, `{"action":"game.capture","args":{},"pad":"`+strings.Repeat("x", 2<<20)+`"}`); status != http.StatusBadRequest {
		t.Fatalf("oversized: %d", status)
	}
}

func TestCancellationReachesTheAgent(t *testing.T) {
	t.Setenv("LUGO_TEST_AGENT_TOKEN", token)
	remoteEnv := agentEnv()
	server := httptest.NewServer(Handler(remoteEnv, token))
	t.Cleanup(server.Close)
	env := mainEnv(t, server.URL)
	Install(env)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := env.Registry.Call(ctx, "game.wait", nil); done <- err }()
	waitFor(t, func() bool { return remoteEnv.Registry.Usage().Actions == 1 })
	cancel()
	if err := <-done; live.AsError(err).Code != live.CodeStopped {
		t.Fatalf("cancelled call: %v", err)
	}
}

func TestStopIsForwardedAndAgentStopReachesMain(t *testing.T) {
	t.Setenv("LUGO_TEST_AGENT_TOKEN", token)
	remoteEnv := agentEnv()
	server := httptest.NewServer(Handler(remoteEnv, token))
	t.Cleanup(server.Close)
	env := mainEnv(t, server.URL)
	Install(env)
	// Contact the agent so that the follower is attached and the task resumed.
	if _, err := env.Registry.Call(context.Background(), "game.fail", nil); live.AsError(err).Code != live.CodeNotFound {
		t.Fatal(err)
	}
	env.Registry.Stop("enough")
	if remoteEnv.Registry.Usage().Stopped == "" {
		t.Fatal("stop was not forwarded")
	}

	// Another process: the user presses the stop key on the agent computer.
	remoteEnv = agentEnv()
	server2 := httptest.NewServer(Handler(remoteEnv, token))
	t.Cleanup(server2.Close)
	env = mainEnv(t, server2.URL)
	Install(env)
	// Entries written before the follower attached are not replayed: repeat.
	merged := func() []live.Entry {
		found, _, _ := env.Timeline.Since(0, func(e live.Entry) bool { return e.Text == "hello" }, 0)
		return found
	}
	waitFor(t, func() bool {
		remoteEnv.Timeline.Append(live.Entry{Source: live.SourceClient, Kind: live.KindLog, Text: "hello"})
		remoteEnv.Timeline.Append(live.Entry{Source: live.SourceAgent, Kind: live.KindAction, Name: "game.key"})
		time.Sleep(5 * time.Millisecond)
		return len(merged()) > 0
	})
	remoteEnv.Registry.Stop("key pressed")
	waitFor(t, func() bool { return env.Registry.Usage().Stopped != "" })
	// Pressing the key again on the agent computer resumes both sides.
	remoteEnv.Registry.Resume()
	remoteEnv.Timeline.Append(live.Entry{Source: live.SourceAgent, Kind: live.KindState, Name: "game.emergency", Text: "resumed"})
	waitFor(t, func() bool { return env.Registry.Usage().Stopped == "" })
	if entries := merged(); entries[0].Client != "tester" {
		t.Fatalf("merged entries = %+v", entries)
	}
	if actions, _, _ := env.Timeline.Since(0, func(e live.Entry) bool { return e.Kind == live.KindAction }, 0); len(actions) != 0 {
		t.Fatalf("agent actions were merged: %+v", actions)
	}
}

func TestListenRules(t *testing.T) {
	for name, tc := range map[string]struct {
		options Options
		want    string
	}{
		"short token":    {Options{Addr: "127.0.0.1:1", Token: "short"}, "at least"},
		"all interfaces": {Options{Addr: ":7000", Token: token}, "without TLS"},
		"lan":            {Options{Addr: "192.168.1.5:7000", Token: token}, "without TLS"},
		"half tls":       {Options{Addr: "127.0.0.1:1", Token: token, CertFile: "c.pem"}, "together"},
		"not an address": {Options{Addr: "nope", Token: token}, "invalid listen"},
		"hostname":       {Options{Addr: "example.test:7000", Token: token}, "without TLS"},
	} {
		if err := tc.options.Check(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0", "localhost:0"} {
		if err := (Options{Addr: addr, Token: token}).Check(); err != nil {
			t.Errorf("%s: %v", addr, err)
		}
	}
	if err := (Options{Addr: "0.0.0.0:7000", Token: token, CertFile: "c", KeyFile: "k"}).Check(); err != nil {
		t.Errorf("tls on all interfaces: %v", err)
	}
}

func TestRunServesAndStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	addr := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, agentEnv(), Options{Addr: "127.0.0.1:0", Token: token}, func(a net.Addr) { addr <- a })
	}()
	bound := <-addr
	request, _ := http.NewRequest(http.MethodGet, "http://"+bound.String()+"/v1/events", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil || response.StatusCode != 200 {
		t.Fatalf("events: %v %v", response, err)
	}
	response.Body.Close()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(2 * time.Millisecond)
	}
}
