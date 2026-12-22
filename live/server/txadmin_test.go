package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/FRFlo/lugo/live"
)

type fakeTxAdmin struct {
	*httptest.Server
	mu       sync.Mutex
	logins   int
	session  string // valid session cookie, "" when none
	password string
	perms    []string
	toast    string // answer of /fxserver/controls
	actions  []string
	commands []string
	sockets  int
	pushed   chan string // lines to push on the console, as raw consoleData chunks
	limited  bool
}

func newFakeTxAdmin(t *testing.T) *fakeTxAdmin {
	f := &fakeTxAdmin{password: "pw", perms: []string{"all_permissions"}, toast: `{"type":"success","msg":"ok"}`, pushed: make(chan string, 10)}
	mux := http.NewServeMux()
	authed := func(r *http.Request) bool {
		c, err := r.Cookie("txAdmin-session")
		f.mu.Lock()
		defer f.mu.Unlock()
		return err == nil && f.session != "" && c.Value == f.session
	}
	mux.HandleFunc("/auth/password", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Username, Password string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.logins++
		limited, ok := f.limited, body.Username == "admin" && body.Password == f.password
		if ok {
			f.session = "sess" + string(rune('0'+f.logins))
		}
		session, perms := f.session, f.perms
		f.mu.Unlock()
		switch {
		case limited:
			http.Error(w, `{"error":"Too many attempts."}`, http.StatusTooManyRequests)
		case !ok:
			_, _ = w.Write([]byte(`{"error":"Wrong username or password!"}`))
		default:
			http.SetCookie(w, &http.Cookie{Name: "txAdmin-session", Value: session, Path: "/", HttpOnly: true})
			permissions, _ := json.Marshal(perms)
			_, _ = w.Write([]byte(`{"name":"admin","isMaster":false,"permissions":` + string(permissions) + `,"csrfToken":"csrf-` + session + `"}`))
		}
	})
	mux.HandleFunc("/fxserver/controls", func(w http.ResponseWriter, r *http.Request) {
		if !authed(r) {
			_, _ = w.Write([]byte(`{"logout":true,"reason":"no session"}`))
			return
		}
		f.mu.Lock()
		session := f.session
		f.mu.Unlock()
		if r.Header.Get("x-txadmin-csrftoken") != "csrf-"+session {
			_, _ = w.Write([]byte(`{"type":"error","msg":"Error: Invalid CSRF token, please refresh the page or try to login again.","error":"x"}`))
			return
		}
		var body struct{ Action string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.actions = append(f.actions, body.Action)
		answer := f.toast
		f.mu.Unlock()
		_, _ = w.Write([]byte(answer))
	})
	mux.HandleFunc("/socket.io/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("EIO") != "4" || r.URL.Query().Get("transport") != "websocket" {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		write := func(s string) { _ = conn.Write(ctx, websocket.MessageText, []byte(s)) }
		read := func() string { _, data, _ := conn.Read(ctx); return string(data) }
		write(`0{"sid":"abc","upgrades":[],"pingInterval":25000,"pingTimeout":20000,"maxPayload":1000000}`)
		if read() != "40" {
			return
		}
		write(`40{"sid":"def"}`)
		f.mu.Lock()
		f.sockets++
		f.mu.Unlock()
		if !authed(r) {
			write(`42["logout","invalid session"]`)
			return
		}
		rooms := strings.Split(r.URL.Query().Get("rooms"), ",")
		write(`42["status",{"runner":{"isIdle":false,"isChildAlive":true},"server":{"uptime":5000,"health":"ONLINE","healthReason":""}}]`)
		if len(rooms) == 2 {
			write(`42["consoleData","old history line\n"]`)
		}
		go func() {
			for {
				select {
				case line := <-f.pushed:
					data, _ := json.Marshal([]string{"consoleData", line})
					write("42" + string(data))
				case <-ctx.Done():
					return
				}
			}
		}()
		write("2")
		for {
			packet := read()
			switch {
			case packet == "":
				return
			case strings.HasPrefix(packet, `42["consoleCommand",`):
				var parts []string
				_ = json.Unmarshal([]byte(packet[2:]), &parts)
				f.mu.Lock()
				f.commands = append(f.commands, parts[1])
				f.mu.Unlock()
			}
		}
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeTxAdmin) provider(t *testing.T) *txAdmin {
	t.Setenv("LUGO_TEST_TX_PW", "pw")
	return newTxAdmin(&live.TxAdminConfig{URL: f.URL, Username: "admin", Password: live.Secret{Env: "LUGO_TEST_TX_PW"}})
}

func (f *fakeTxAdmin) loginCount() int { f.mu.Lock(); defer f.mu.Unlock(); return f.logins }

func TestTxAdminControls(t *testing.T) {
	f := newFakeTxAdmin(t)
	p := f.provider(t)
	for _, signal := range []string{"start", "stop", "restart", "kill"} {
		if err := p.power(context.Background(), signal); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(f.actions, ",") != "start,stop,restart,stop" || f.loginCount() != 1 {
		t.Fatalf("actions=%v logins=%d", f.actions, f.loginCount())
	}
}

func TestTxAdminToastErrorsAreFailures(t *testing.T) {
	f := newFakeTxAdmin(t)
	p := f.provider(t)
	f.toast = `{"type":"error","md":true,"msg":"The server is already running."}`
	err := p.power(context.Background(), "start")
	if live.AsError(err).Code != live.CodeFailed || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("err = %v", err)
	}
	f.toast = `{"type":"warning","msg":"The server is will restart with delay of 20s."}`
	if err := p.power(context.Background(), "restart"); err != nil {
		t.Fatalf("warning must pass: %v", err)
	}
	f.toast = `<html>proxy error</html>`
	if err := p.power(context.Background(), "restart"); live.AsError(err).Code != live.CodeFailed {
		t.Fatalf("garbage: %v", err)
	}
}

func TestTxAdminReloginHappensOncePerRequest(t *testing.T) {
	f := newFakeTxAdmin(t)
	p := f.provider(t)
	if err := p.power(context.Background(), "start"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.session = "" // txAdmin restarted: sessions are gone
	f.mu.Unlock()
	if err := p.power(context.Background(), "restart"); err != nil || f.loginCount() != 2 {
		t.Fatalf("err=%v logins=%d", err, f.loginCount())
	}
	// A session that dies again right after login must not loop.
	f.mu.Lock()
	f.session = ""
	f.mu.Unlock()
	f.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/password" {
			f.mu.Lock()
			f.logins++
			f.mu.Unlock()
			http.SetCookie(w, &http.Cookie{Name: "txAdmin-session", Value: "never-valid"})
			_, _ = w.Write([]byte(`{"csrfToken":"x","permissions":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"logout":true,"reason":"nope"}`))
	})
	before := f.loginCount()
	err := p.power(context.Background(), "start")
	if live.AsError(err).Code != live.CodeUnavailable || f.loginCount()-before != 1 {
		t.Fatalf("err=%v extra logins=%d", err, f.loginCount()-before)
	}
}

func TestTxAdminBadPasswordIsNeverRetried(t *testing.T) {
	f := newFakeTxAdmin(t)
	f.password = "other"
	p := f.provider(t)
	for i := 0; i < 5; i++ {
		err := p.power(context.Background(), "start")
		if live.AsError(err).Code != live.CodeNotAllowed || strings.Contains(err.Error(), "pw") && strings.Contains(err.Error(), "password pw") {
			t.Fatalf("err = %v", err)
		}
	}
	if f.loginCount() != 1 {
		t.Fatalf("logins = %d, want 1", f.loginCount())
	}
	if _, err := p.info(context.Background()); live.AsError(err).Code != live.CodeNotAllowed {
		t.Fatalf("info: %v", err)
	}
}

func TestTxAdminRateLimitedLoginStopsLogins(t *testing.T) {
	f := newFakeTxAdmin(t)
	f.limited = true
	p := f.provider(t)
	for i := 0; i < 3; i++ {
		if err := p.power(context.Background(), "start"); live.AsError(err).Code != live.CodeUnavailable {
			t.Fatalf("err = %v", err)
		}
	}
	if f.loginCount() != 1 {
		t.Fatalf("logins = %d", f.loginCount())
	}
}

func TestTxAdminLoginBudget(t *testing.T) {
	f := newFakeTxAdmin(t)
	p := f.provider(t)
	for i := 0; i < 10; i++ {
		f.mu.Lock()
		f.session = ""
		f.mu.Unlock()
		_ = p.power(context.Background(), "start")
	}
	if f.loginCount() > loginBudget {
		t.Fatalf("logins = %d, budget %d", f.loginCount(), loginBudget)
	}
}

func TestTxAdminConsoleStatusAndCommands(t *testing.T) {
	f := newFakeTxAdmin(t)
	p := f.provider(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	var lines []string
	go p.stream(ctx, sink{line: func(text string) { mu.Lock(); lines = append(lines, text); mu.Unlock() }, state: func(string) {}})

	i, err := p.info(ctx)
	if err != nil || i.State != stateRunning || i.Uptime != 5*time.Second {
		t.Fatalf("info = %+v %v", i, err)
	}
	if err := p.command(ctx, "ensure garage"); err != nil {
		t.Fatal(err)
	}
	f.pushed <- "Started res"
	f.pushed <- "ource garage\n"
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(lines) == 2 })
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(lines, "") != "Started resource garage\n" {
		t.Fatalf("lines = %q (the recent buffer must be skipped)", lines)
	}
	waitFor(t, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.commands) == 1 })
	if f.commands[0] != "ensure garage" {
		t.Fatalf("commands = %v", f.commands)
	}
}

func TestTxAdminCommandNeedsPermission(t *testing.T) {
	f := newFakeTxAdmin(t)
	f.perms = []string{"console.view"}
	p := f.provider(t)
	if err := p.command(context.Background(), "x"); live.AsError(err).Code != live.CodeNotAllowed {
		t.Fatalf("err = %v", err)
	}
}

func TestTxAdminSocketReconnectsAfterLogout(t *testing.T) {
	f := newFakeTxAdmin(t)
	p := f.provider(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go p.stream(ctx, sink{line: func(string) {}, state: func(string) {}})
	if _, err := p.info(ctx); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.session = "" // the next socket gets "logout"
	f.mu.Unlock()
	// Force a reconnection by closing connections server side.
	p.sockMu.Lock()
	p.conn.close()
	p.sockMu.Unlock()
	waitFor(t, func() bool { return f.loginCount() == 2 })
	waitFor(t, func() bool {
		p.sockMu.Lock()
		defer p.sockMu.Unlock()
		return p.status != nil
	})
}

func TestTxAdminDownIsQuietAndUnavailable(t *testing.T) {
	f := newFakeTxAdmin(t)
	p := f.provider(t)
	f.Close()
	if err := p.power(context.Background(), "start"); live.AsError(err).Code != live.CodeUnavailable {
		t.Fatalf("err = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	called := false
	p.stream(ctx, sink{line: func(string) { called = true }, state: func(string) { called = true }})
	if called {
		t.Fatal("sink used while txAdmin is down")
	}
}

func TestSocketIOHandshakeFailures(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(`0{"pingInterval":25000,"pingTimeout":20000}`))
		_, _, _ = conn.Read(r.Context())
		_ = conn.Write(r.Context(), websocket.MessageText, []byte(`44{"message":"Invalid namespace"}`))
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	if _, err := dialSocketIO(context.Background(), u, nil, nil); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("err = %v", err)
	}
	if _, err := dialSocketIO(context.Background(), &url.URL{Scheme: "http", Host: "127.0.0.1:1"}, nil, nil); err == nil {
		t.Fatal("dial of a closed port succeeded")
	}
}
