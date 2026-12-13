package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

// txAdmin's login limiter blocks an address for 15 minutes after ten requests
// to /auth/password, successful or not, and it also counts the admin's own
// browser. Lugo therefore spends at most a few logins per window.
const (
	loginBudget = 4
	loginWindow = 15 * time.Minute
)

type txAdmin struct {
	config *live.TxAdminConfig
	base   *url.URL
	client *http.Client

	mu        sync.Mutex // guards the session
	csrf      string
	perms     []string
	master    bool
	gen       int // changes at each login
	logins    []time.Time
	refused   error // a bad password stays bad: never retried
	sessionOK bool

	sockMu sync.Mutex // guards the console socket
	conn   *sioConn
	status *txStatus
	change chan struct{} // closed and replaced when conn or status changes
}

type txStatus struct {
	Runner struct {
		IsIdle       bool `json:"isIdle"`
		IsChildAlive bool `json:"isChildAlive"`
	} `json:"runner"`
	Server struct {
		Uptime       int64  `json:"uptime"`
		Health       string `json:"health"`
		HealthReason string `json:"healthReason"`
	} `json:"server"`
}

func newTxAdmin(config *live.TxAdminConfig) *txAdmin {
	jar, _ := cookiejar.New(nil)
	base, _ := url.Parse(strings.TrimRight(config.URL, "/"))
	return &txAdmin{config: config, base: base, client: &http.Client{Timeout: 60 * time.Second, Jar: jar}, change: make(chan struct{})}
}

func (t *txAdmin) name() string { return "txadmin" }

// toast is the shape of every txAdmin API answer.
type toast struct {
	Type     string   `json:"type"`
	Msg      string   `json:"msg"`
	Error    string   `json:"error"`
	Logout   bool     `json:"logout"`
	CSRF     string   `json:"csrfToken"`
	Perms    []string `json:"permissions"`
	IsMaster bool     `json:"isMaster"`
}

func (t *txAdmin) send(ctx context.Context, path string, body any, csrf string) (*toast, int, error) {
	data, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(t.base.String(), "/")+path, bytes.NewReader(data))
	if err != nil {
		return nil, 0, live.Errorf(live.CodeInvalid, "invalid txAdmin URL")
	}
	req.Header.Set("Content-Type", "application/json")
	if csrf != "" {
		req.Header.Set("x-txadmin-csrftoken", csrf)
	}
	resp, err := t.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, live.Errorf(live.CodeUnavailable, "txAdmin is not reachable: %v", urlError(err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, httpFailure("txAdmin", resp.StatusCode, "")
	}
	var answer toast
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, resp.StatusCode, live.Errorf(live.CodeFailed, "txAdmin answered something that is not JSON")
	}
	return &answer, resp.StatusCode, nil
}

// login opens a session, unless that would risk txAdmin's lockout. Callers hold t.mu.
func (t *txAdmin) login(ctx context.Context) error {
	if t.refused != nil {
		return t.refused
	}
	now := time.Now()
	t.logins = slices.DeleteFunc(t.logins, func(at time.Time) bool { return now.Sub(at) > loginWindow })
	if len(t.logins) >= loginBudget {
		return live.Errorf(live.CodeUnavailable, "txAdmin keeps ending the session; Lugo stopped logging in to avoid txAdmin's login lockout").
			WithHint("Wait about 15 minutes, or check whether someone else logs in as this admin.")
	}
	password, err := t.config.Password.Resolve()
	if err != nil {
		return live.Errorf(live.CodeNotConfigured, "server.txadmin.password: %v", err)
	}
	t.logins = append(t.logins, now)
	answer, status, err := t.send(ctx, "/auth/password", map[string]string{"username": t.config.Username, "password": password}, "")
	if status == http.StatusTooManyRequests {
		for len(t.logins) < loginBudget {
			t.logins = append(t.logins, now)
		}
		return live.Errorf(live.CodeUnavailable, "txAdmin's login limiter is blocking this address").WithHint("Wait 15 minutes.")
	}
	if err != nil {
		return err
	}
	if answer.Error != "" || answer.CSRF == "" {
		msg := answer.Error
		if msg == "" {
			msg = "no session token in the answer"
		}
		t.refused = live.Errorf(live.CodeNotAllowed, "txAdmin refused the login: %s", msg).
			WithHint("Fix the username and password in the live configuration and restart Lugo. Lugo does not retry: txAdmin locks the address after repeated failures.")
		return t.refused
	}
	t.csrf, t.perms, t.master, t.sessionOK = answer.CSRF, answer.Perms, answer.IsMaster, true
	t.gen++
	return nil
}

// session returns the current session, logging in when there is none.
func (t *txAdmin) session(ctx context.Context) (csrf string, gen int, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.sessionOK {
		if err := t.login(ctx); err != nil {
			return "", 0, err
		}
	}
	return t.csrf, t.gen, nil
}

// expire drops the session seen at generation gen, unless another caller
// already replaced it.
func (t *txAdmin) expire(gen int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.gen == gen {
		t.sessionOK = false
	}
}

func (t *txAdmin) allowed(perm string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.master || slices.Contains(t.perms, "all_permissions") || slices.Contains(t.perms, perm)
}

// expired tells an invalid session or CSRF token from a regular answer.
func (a *toast) expired() bool {
	return a.Logout || strings.HasPrefix(a.Msg, "Error: Invalid CSRF token") || strings.HasPrefix(a.Msg, "Error: Missing HTTP header")
}

// post calls an authenticated route. A session that ended is replaced once.
func (t *txAdmin) post(ctx context.Context, path string, body any) (*toast, error) {
	for attempt := 0; ; attempt++ {
		csrf, gen, err := t.session(ctx)
		if err != nil {
			return nil, err
		}
		answer, _, err := t.send(ctx, path, body, csrf)
		if err != nil {
			return nil, err
		}
		if answer.expired() {
			t.expire(gen)
			if attempt == 0 {
				continue
			}
			return nil, live.Errorf(live.CodeUnavailable, "txAdmin ended the session again right after login")
		}
		// txAdmin reports failures as toasts with HTTP 200.
		switch {
		case answer.Type == "error" || (answer.Type == "" && answer.Error != ""):
			return nil, live.Errorf(live.CodeFailed, "txAdmin: %s", strings.TrimSpace(answer.Msg+" "+answer.Error))
		case answer.Type == "":
			return nil, live.Errorf(live.CodeFailed, "txAdmin gave an answer Lugo does not understand")
		}
		return answer, nil
	}
}

func (t *txAdmin) power(ctx context.Context, signal string) error {
	// txAdmin has no separate kill: its stop ends the process itself.
	action := map[string]string{"kill": "stop"}[signal]
	if action == "" {
		action = signal
	}
	_, err := t.post(ctx, "/fxserver/controls", map[string]string{"action": action})
	return err
}

func (t *txAdmin) command(ctx context.Context, line string) error {
	if _, _, err := t.session(ctx); err != nil {
		return err
	}
	if !t.allowed("console.write") {
		return live.Errorf(live.CodeNotAllowed, "the txAdmin account has no console.write permission").WithHint("Give the account the Console Write permission in txAdmin.")
	}
	conn, err := t.waitConn(ctx)
	if err != nil {
		return err
	}
	// txAdmin sends no acknowledgement for console commands.
	if err := conn.emit(ctx, "consoleCommand", line); err != nil {
		return live.Errorf(live.CodeUnavailable, "the txAdmin console socket dropped: %v", err)
	}
	return nil
}

func (t *txAdmin) notify() {
	close(t.change)
	t.change = make(chan struct{})
}

// waitConn waits briefly for the console socket, which reconnects by itself.
func (t *txAdmin) waitConn(ctx context.Context) (*sioConn, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		t.sockMu.Lock()
		conn, change := t.conn, t.change
		t.sockMu.Unlock()
		if conn != nil {
			return conn, nil
		}
		select {
		case <-change:
		case <-ctx.Done():
			return nil, live.Errorf(live.CodeUnavailable, "the txAdmin console socket is not connected")
		}
	}
}

func (t *txAdmin) info(ctx context.Context) (info, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		t.mu.Lock()
		refused := t.refused
		t.mu.Unlock()
		if refused != nil {
			return info{}, refused
		}
		t.sockMu.Lock()
		status, change := t.status, t.change
		t.sockMu.Unlock()
		if status != nil {
			return status.info(), nil
		}
		select {
		case <-change:
		case <-ctx.Done():
			return info{}, live.Errorf(live.CodeUnavailable, "txAdmin is not reachable or its status socket is not connected")
		}
	}
}

func (s *txStatus) info() info {
	i := info{Uptime: time.Duration(s.Server.Uptime) * time.Millisecond}
	switch {
	case s.Runner.IsIdle:
		i.State, i.Uptime = stateOffline, 0
	case !s.Runner.IsChildAlive:
		i.State = stateStarting
	case s.Server.Health == "OFFLINE":
		i.State, i.Detail = stateStarting, cut(s.Server.HealthReason, 300)
	default:
		i.State = stateRunning
	}
	return i
}

func (t *txAdmin) stream(ctx context.Context, sink sink) {
	backoff := newBackoff()
	for ctx.Err() == nil {
		connected, _ := t.connect(ctx, sink)
		t.mu.Lock()
		refused := t.refused
		t.mu.Unlock()
		if refused != nil {
			sink.state("txAdmin login refused: " + live.AsError(refused).Message)
			return
		}
		if connected {
			backoff.reset()
		}
		if sleep(ctx, backoff.next()) != nil {
			return
		}
	}
}

// connect holds one console socket until it fails.
func (t *txAdmin) connect(ctx context.Context, sink sink) (connected bool, err error) {
	_, gen, err := t.session(ctx)
	if err != nil {
		return false, err
	}
	rooms := "status"
	history := t.allowed("console.view")
	if history {
		rooms += ",liveconsole"
	}
	header := http.Header{}
	for _, c := range t.client.Jar.Cookies(t.base) {
		header.Add("Cookie", c.String())
	}
	conn, err := dialSocketIO(ctx, t.base, url.Values{"rooms": {rooms}}, header)
	if err != nil {
		return false, err
	}
	defer conn.close()
	t.sockMu.Lock()
	t.conn = conn
	t.notify()
	t.sockMu.Unlock()
	defer func() {
		t.sockMu.Lock()
		t.conn, t.status = nil, nil
		t.notify()
		t.sockMu.Unlock()
	}()
	// The first console event is the recent buffer, which was already read
	// by an earlier connection or predates Lugo.
	skip := history
	for {
		event, err := conn.next(ctx)
		if err != nil {
			return connected, err
		}
		connected = true
		var arg json.RawMessage
		if len(event.args) > 0 {
			arg = event.args[0]
		}
		switch event.name {
		case "logout":
			t.expire(gen)
			return connected, live.Errorf(live.CodeUnavailable, "txAdmin ended the session")
		case "consoleData":
			var text string
			if json.Unmarshal(arg, &text) != nil {
				continue
			}
			if skip {
				skip = false
				continue
			}
			sink.line(text)
		case "status":
			var status txStatus
			if json.Unmarshal(arg, &status) == nil {
				t.sockMu.Lock()
				t.status = &status
				t.notify()
				t.sockMu.Unlock()
			}
		}
	}
}
