package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/FRFlo/lugo/live"
)

type fakePanel struct {
	*httptest.Server
	mu       sync.Mutex
	power    []string
	commands []string
	tokens   int
	auths    []string
	origins  []string
	state    string
	status   int // forced HTTP status, 0 for normal
	hold     chan struct{}
}

func newFakePanel(t *testing.T) *fakePanel {
	f := &fakePanel{state: "running", hold: make(chan struct{})}
	mux := http.NewServeMux()
	api := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") != "Bearer secret-key" {
			http.Error(w, `{"errors":[{"detail":"The credentials are wrong."}]}`, http.StatusForbidden)
			return false
		}
		if f.status != 0 {
			http.Error(w, `{"errors":[{"detail":"broken"}]}`, f.status)
			return false
		}
		return true
	}
	mux.HandleFunc("/api/client/servers/abc/resources", func(w http.ResponseWriter, r *http.Request) {
		if api(w, r) {
			fmt.Fprintf(w, `{"object":"stats","attributes":{"current_state":%q,"is_suspended":false,"resources":{"uptime":90000}}}`, f.state)
		}
	})
	mux.HandleFunc("/api/client/servers/abc/power", func(w http.ResponseWriter, r *http.Request) {
		if api(w, r) {
			var body struct{ Signal string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			f.power = append(f.power, body.Signal)
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.HandleFunc("/api/client/servers/abc/command", func(w http.ResponseWriter, r *http.Request) {
		if api(w, r) {
			var body struct{ Command string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			f.commands = append(f.commands, body.Command)
			f.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		}
	})
	mux.HandleFunc("/api/client/servers/abc/websocket", func(w http.ResponseWriter, r *http.Request) {
		if api(w, r) {
			f.mu.Lock()
			f.tokens++
			token := fmt.Sprintf("jwt-%d", f.tokens)
			f.mu.Unlock()
			fmt.Fprintf(w, `{"data":{"token":%q,"socket":"ws://%s/ws"}}`, token, r.Host)
		}
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.origins = append(f.origins, r.Header.Get("Origin"))
		f.mu.Unlock()
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{"*"}})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		read := func() string {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return ""
			}
			var msg struct {
				Event string
				Args  []string
			}
			_ = json.Unmarshal(data, &msg)
			f.mu.Lock()
			defer f.mu.Unlock()
			if msg.Event == "auth" {
				f.auths = append(f.auths, msg.Args[0])
			}
			return msg.Event
		}
		write := func(event string, arg string) {
			data, _ := json.Marshal(map[string]any{"event": event, "args": []string{arg}})
			_ = conn.Write(ctx, websocket.MessageText, data)
		}
		if read() != "auth" {
			return
		}
		write("auth success", "")
		write("console output", "[ script:garage] hello")
		write("status", "running")
		write("stats", `{"cpu_absolute":12.5,"memory_bytes":1048576}`)
		write("token expiring", "")
		if read() != "auth" {
			return
		}
		write("console output", "after renewal")
		select {
		case <-f.hold:
		case <-ctx.Done():
		}
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fakePanel) provider(t *testing.T) *pterodactyl {
	t.Setenv("LUGO_TEST_PTERO_KEY", "secret-key")
	return newPterodactyl(&live.PterodactylConfig{URL: f.URL + "/", ServerID: "abc", APIKey: live.Secret{Env: "LUGO_TEST_PTERO_KEY"}})
}

func TestPterodactylControl(t *testing.T) {
	f := newFakePanel(t)
	p := f.provider(t)
	ctx := context.Background()
	for _, signal := range []string{"start", "stop", "restart", "kill"} {
		if err := p.power(ctx, signal); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.command(ctx, "status"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(f.power, ",") != "start,stop,restart,kill" || f.commands[0] != "status" {
		t.Fatalf("power=%v commands=%v", f.power, f.commands)
	}
	i, err := p.info(ctx)
	if err != nil || i.State != stateRunning || i.Uptime != 90*time.Second {
		t.Fatalf("info = %+v %v", i, err)
	}
}

func TestPterodactylErrorsNeverLeakTheKey(t *testing.T) {
	f := newFakePanel(t)
	t.Setenv("LUGO_TEST_PTERO_KEY", "wrong-key")
	p := newPterodactyl(&live.PterodactylConfig{URL: f.URL, ServerID: "abc", APIKey: live.Secret{Env: "LUGO_TEST_PTERO_KEY"}})
	err := p.power(context.Background(), "start")
	if live.AsError(err).Code != live.CodeNotAllowed || strings.Contains(err.Error(), "wrong-key") || len(f.power) != 0 {
		t.Fatalf("err = %v", err)
	}
	good := f.provider(t)
	f.status = http.StatusConflict
	if err := good.power(context.Background(), "start"); live.AsError(err).Code != live.CodeFailed || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("conflict: %v", err)
	}
	f.status = 0
	f.Close()
	if err := good.power(context.Background(), "start"); live.AsError(err).Code != live.CodeUnavailable {
		t.Fatalf("down: %v", err)
	}
	t.Setenv("LUGO_TEST_PTERO_KEY", "")
	if err := good.power(context.Background(), "start"); live.AsError(err).Code != live.CodeNotConfigured {
		t.Fatalf("no key: %v", err)
	}
}

func TestPterodactylStream(t *testing.T) {
	f := newFakePanel(t)
	p := f.provider(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	var lines, states []string
	done := make(chan struct{})
	go func() {
		p.stream(ctx, sink{
			line:  func(text string) { mu.Lock(); lines = append(lines, text); mu.Unlock() },
			state: func(text string) { mu.Lock(); states = append(states, text); mu.Unlock() },
		})
		close(done)
	}()
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(lines) == 2 })
	mu.Lock()
	if lines[0] != "[ script:garage] hello\n" || lines[1] != "after renewal\n" || states[0] != "running" {
		t.Fatalf("lines=%q states=%q", lines, states)
	}
	mu.Unlock()
	f.mu.Lock()
	if strings.Join(f.auths, ",") != "jwt-1,jwt-2" {
		t.Errorf("auths = %v", f.auths)
	}
	if f.origins[0] != f.URL {
		t.Errorf("origin = %q, want %q", f.origins[0], f.URL)
	}
	f.mu.Unlock()
	if i, _ := p.info(ctx); i.CPU != 12.5 || i.MemoryBytes != 1<<20 {
		t.Errorf("stats = %+v", i)
	}
	// A dropped connection is replaced, with no error surfaced.
	close(f.hold)
	waitFor(t, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.auths) >= 3 })
	cancel()
	<-done
}

func TestPterodactylStreamStaysQuietWhenDown(t *testing.T) {
	f := newFakePanel(t)
	p := f.provider(t)
	f.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	called := false
	p.stream(ctx, sink{line: func(string) { called = true }, state: func(string) { called = true }})
	if called {
		t.Fatal("sink used while the panel is down")
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
