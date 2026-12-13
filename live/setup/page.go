package setup

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

//go:embed page.html
var pageHTML string

var page = template.Must(template.New("page").Parse(pageHTML))

// States of an approval.
const (
	StateWaiting  = "waiting_for_user"
	StateRunning  = "running"
	StateDone     = "done"
	StateDeclined = "declined"
	StateExpired  = "expired"
)

var approvalTTL = 15 * time.Minute

// Approval is one plan waiting for the user on a local page. The page is the
// boundary between the agent and the user: what is approved is what is shown,
// and what is typed there never reaches the agent.
type Approval struct {
	ID      string
	plan    *Plan
	message func(string) string
	execute func(context.Context, map[string]string) (*Outcome, error)
	server  *http.Server
	url     string

	mu      sync.Mutex
	state   string
	failure *live.Error // of the last attempt; the user can try again
	outcome *Outcome
	changed chan struct{} // closed and replaced on every change
}

// Status is what the agent reads.
type Status struct {
	State   string      `json:"state"`
	Error   *live.Error `json:"error,omitempty"`
	Outcome *Outcome    `json:"outcome,omitempty"`
}

// Open serves the page on the loopback. execute runs once the user approves,
// and again when they retry after a failure. message localizes the page.
func Open(plan *Plan, message func(string) string, execute func(context.Context, map[string]string) (*Outcome, error)) (*Approval, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, live.Errorf(live.CodeFailed, "the approval page cannot be served: %v", err)
	}
	secret := make([]byte, 24)
	_, _ = rand.Read(secret) // never fails
	a := &Approval{ID: hex.EncodeToString(secret[:8]), plan: plan, message: message, execute: execute, state: StateWaiting, changed: make(chan struct{})}
	path := "/" + hex.EncodeToString(secret[8:])
	a.url = "http://" + listener.Addr().String() + path
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+path, a.show)
	mux.HandleFunc("POST "+path, a.submit)
	a.server = &http.Server{Handler: guard(mux), ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 32 << 10}
	go func() { _ = a.server.Serve(listener) }()
	time.AfterFunc(approvalTTL, a.expire)
	return a, nil
}

// URL is the address to show to the user.
func (a *Approval) URL() string { return a.url }

// guard refuses other sites: a page open in the same browser can send requests
// to the loopback, directly or by rebinding its own name. The port is not
// compared, because an editor may forward it from a remote computer.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := (&url.URL{Host: r.Host}).Hostname()
		origin := r.Header.Get("Origin")
		if !live.IsLoopback(host) || origin != "" && origin != "http://"+r.Host && origin != "https://"+r.Host {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "same-origin") // "no-referrer" would send "Origin: null"
		h.Set("X-Content-Type-Options", "nosniff")
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		next.ServeHTTP(w, r)
	})
}

func (a *Approval) show(w http.ResponseWriter, _ *http.Request) { a.render(w) }

func (a *Approval) submit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	a.mu.Lock()
	if a.state != StateWaiting {
		a.mu.Unlock()
		a.render(w)
		return
	}
	if r.PostForm.Get("choice") != "approve" {
		a.set(StateDeclined, nil, nil)
		a.mu.Unlock()
		a.render(w)
		a.closeSoon()
		return
	}
	if r.PostForm.Get("development") != "yes" {
		a.mu.Unlock()
		a.render(w)
		return
	}
	a.set(StateRunning, nil, nil)
	a.mu.Unlock()
	secrets := map[string]string{}
	for _, field := range a.plan.Secrets {
		secrets[field.ID] = r.PostForm.Get(field.ID)
	}
	// Closing the tab must not leave half an installation.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Minute)
	defer cancel()
	outcome, err := a.execute(ctx, secrets)
	a.mu.Lock()
	if err != nil {
		a.set(StateWaiting, live.AsError(err), nil)
	} else {
		a.set(StateDone, nil, outcome)
	}
	a.mu.Unlock()
	a.render(w)
	if err == nil && outcome.Manual == nil {
		a.closeSoon()
	}
}

// set needs a.mu.
func (a *Approval) set(state string, failure *live.Error, outcome *Outcome) {
	a.state, a.failure, a.outcome = state, failure, outcome
	close(a.changed)
	a.changed = make(chan struct{})
}

func (a *Approval) expire() {
	a.mu.Lock()
	if a.state == StateWaiting {
		a.set(StateExpired, a.failure, nil)
	}
	a.mu.Unlock()
	a.closeSoon()
}

// Decline ends an approval that was refused elsewhere or replaced.
func (a *Approval) Decline() {
	a.mu.Lock()
	if a.state == StateWaiting {
		a.set(StateDeclined, nil, nil)
	}
	a.mu.Unlock()
	a.closeSoon()
}

// closeSoon lets the answer of the current request leave first.
func (a *Approval) closeSoon() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = a.server.Shutdown(ctx)
		_ = a.server.Close()
	}()
}

// Wait returns the status once it is final or failed, or the current one when
// ctx ends.
func (a *Approval) Wait(ctx context.Context) Status {
	for {
		a.mu.Lock()
		status, changed := Status{State: a.state, Error: a.failure, Outcome: a.outcome}, a.changed
		a.mu.Unlock()
		if status.State != StateRunning && (status.State != StateWaiting || status.Error != nil) {
			return status
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return status
		}
	}
}

func (a *Approval) render(w http.ResponseWriter) {
	a.mu.Lock()
	state, failure, outcome := a.state, a.failure, a.outcome
	a.mu.Unlock()
	type item struct{ Label, Value string }
	type field struct {
		ID, Label string
		Known     bool
	}
	data := struct {
		T       func(string) string
		State   string
		Lines   []item
		Fields  []field
		Failure *live.Error
		Manual  []string
	}{T: func(key string) string { return a.message("live.setup.page." + key) }, State: state, Failure: failure}
	for _, line := range a.plan.Summary() {
		data.Lines = append(data.Lines, item{data.T("line." + line.Key), line.Value})
	}
	for _, secret := range a.plan.Secrets {
		data.Fields = append(data.Fields, field{secret.ID, data.T("secret." + secret.ID), secret.Known})
	}
	if outcome != nil {
		data.Manual = outcome.Manual
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, data)
}
