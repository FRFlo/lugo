package companion

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

// fake is a companion that answers /v1/call with canned results.
func fake(t *testing.T, handle func(r callRequest) (any, *live.Error)) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+testToken {
			w.Header().Set("X-Lugo-Companion", "1")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req callRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		result, failure := handle(req)
		w.Header().Set("X-Lugo-Companion", "1")
		answer := map[string]any{"id": req.ID, "ok": failure == nil}
		if failure != nil {
			answer["error"] = failure
		} else {
			answer["result"] = result
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(server.Close)
	return server, &hits
}

func TestClientCalls(t *testing.T) {
	var seen callRequest
	server, _ := fake(t, func(r callRequest) (any, *live.Error) {
		seen = r
		switch r.Method {
		case "empty":
			return json.RawMessage(`[]`), nil // Lua writes an empty object as []
		case "fail":
			return nil, live.Errorf(live.CodeNotFound, "no such thing")
		}
		return map[string]any{"n": 1}, nil
	})
	env := newEnv(t, server.URL)
	c := env.Companion.(*Client)
	var out struct{ N int }
	if err := c.Client(context.Background(), "alice", "x.y", map[string]any{"a": 1}, &out); err != nil || out.N != 1 {
		t.Fatalf("got %v %v", out, err)
	}
	if seen.Client != "license:abc" || seen.Method != "x.y" || seen.TimeoutMs <= 0 {
		t.Fatalf("request %+v", seen)
	}
	if err := c.Server(context.Background(), "x.y", nil, &out); err != nil || seen.Client != "" {
		t.Fatalf("server call %v %+v", err, seen)
	}
	var empty struct{ A int }
	if err := c.Server(context.Background(), "empty", nil, &empty); err != nil {
		t.Fatalf("empty result: %v", err)
	}
	var generic map[string]any
	if err := c.Server(context.Background(), "empty", nil, &generic); err != nil || generic == nil {
		t.Fatalf("empty into map: %v", err)
	}
	e := wantCode(t, c.Server(context.Background(), "fail", nil, nil), live.CodeNotFound)
	if e.Message != "no such thing" {
		t.Fatal(e)
	}
	wantCode(t, c.Client(context.Background(), "bob", "x.y", nil, nil), live.CodeNotAllowed)
}

// FXServer itself answers 429 above 10 requests per second, before the
// resource sees the request.
func TestClientRepeatsThrottledRequests(t *testing.T) {
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) < 3 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Header().Set("X-Lugo-Companion", "1")
		_, _ = w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	t.Cleanup(s.Close)
	if err := newEnv(t, s.URL).Companion.Server(context.Background(), "x.y", map[string]any{"a": 1}, nil); err != nil || hits.Load() != 3 {
		t.Fatalf("err %v after %d requests", err, hits.Load())
	}
}

func TestClientErrorMapping(t *testing.T) {
	status := func(code int, marker bool, header http.Header) *httptest.Server {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for k, v := range header {
				w.Header()[k] = v
			}
			if marker {
				w.Header().Set("X-Lugo-Companion", "1")
			}
			w.WriteHeader(code)
		}))
		t.Cleanup(s.Close)
		return s
	}
	cases := []struct {
		name   string
		server *httptest.Server
		code   string
		hint   string
	}{
		{"unauthorized", status(401, true, nil), live.CodeNotAllowed, "lugo_token"},
		{"not configured", status(503, true, nil), live.CodeNotConfigured, "32"},
		{"rate limited", status(429, true, nil), live.CodeUnavailable, "Wait"},
		{"resource missing", status(404, false, nil), live.CodeNotFound, "companion.install"},
		{"redirect", status(302, false, http.Header{"Location": {"http://127.0.0.1:1/steal"}}), live.CodeUnavailable, ""},
		{"garbage", status(500, false, nil), live.CodeFailed, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t, tc.server.URL)
			e := wantCode(t, env.Companion.Server(context.Background(), "x.y", nil, nil), tc.code)
			if !strings.Contains(e.Hint+e.Message, tc.hint) {
				t.Fatalf("no useful hint: %+v", e)
			}
			if strings.Contains(e.Error()+e.Hint, testToken) {
				t.Fatal("the token leaked into an error")
			}
		})
	}
	t.Run("refused", func(t *testing.T) {
		dead := httptest.NewServer(http.NotFoundHandler())
		url := dead.URL
		dead.Close()
		env := newEnv(t, url)
		e := wantCode(t, env.Companion.Server(context.Background(), "x.y", nil, nil), live.CodeUnavailable)
		if e.Hint == "" || strings.Contains(e.Message, url) {
			t.Fatalf("unhelpful or leaky: %+v", e)
		}
	})
	t.Run("redirect is never followed", func(t *testing.T) {
		var leaked atomic.Bool
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Store(true) }))
		defer target.Close()
		redirect := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusTemporaryRedirect))
		defer redirect.Close()
		env := newEnv(t, redirect.URL)
		_ = env.Companion.Server(context.Background(), "x.y", nil, nil)
		if leaked.Load() {
			t.Fatal("the redirect was followed")
		}
	})
	t.Run("missing token secret", func(t *testing.T) {
		env := newEnv(t, "http://127.0.0.1:1")
		t.Setenv("LUGO_TEST_TOKEN", "")
		wantCode(t, env.Companion.Server(context.Background(), "x.y", nil, nil), live.CodeNotConfigured)
	})
	t.Run("deadline", func(t *testing.T) {
		slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.Copy(io.Discard, r.Body); <-r.Context().Done() }))
		defer slow.Close()
		env := newEnv(t, slow.URL)
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		if err := env.Companion.Server(ctx, "x.y", nil, nil); live.AsError(err).Code != live.CodeTimeout {
			t.Fatalf("got %v", err)
		}
	})
}

func TestStatusReportsInsteadOfFailing(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	url := dead.URL
	dead.Close()
	env := newEnv(t, url)
	if err := Register(env); err != nil {
		t.Fatal(err)
	}
	out := mustCall(t, env, "companion.status", map[string]any{})
	if out["reachable"] != false || out["error"] == nil {
		t.Fatalf("%v", out)
	}
}

func TestStatusNamesClients(t *testing.T) {
	server, _ := fake(t, func(r callRequest) (any, *live.Error) {
		return map[string]any{"version": "0", "boot": "b", "clients": []any{map[string]any{"identifier": "license:abc", "connected": true}}}, nil
	})
	env := newEnv(t, server.URL)
	if err := Register(env); err != nil {
		t.Fatal(err)
	}
	out := mustCall(t, env, "companion.status", map[string]any{})
	if out["reachable"] != true || out["outdated"] != true {
		t.Fatalf("%v", out)
	}
	clients := out["clients"].([]any)
	if clients[0].(map[string]any)["name"] != "alice" {
		t.Fatalf("%v", clients)
	}
}

type http404 struct{}

func (http404) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	http.Error(w, "Not found.", http.StatusNotFound)
}

// FXServer accepts a request at once but runs it on its main thread.
func TestBusyServerIsExplained(t *testing.T) {
	release := make(chan struct{})
	server, _ := fake(t, func(callRequest) (any, *live.Error) { <-release; return nil, nil })
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	e := live.AsError(newEnv(t, server.URL).Companion.Server(ctx, "resource.list", nil, nil))
	if e.Code != live.CodeTimeout || !strings.Contains(e.Message, "gave no answer") || !strings.Contains(e.Hint, "main thread") {
		t.Fatalf("%+v", e)
	}
}
