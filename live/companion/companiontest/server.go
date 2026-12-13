package companiontest

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// LuaServer runs the Lua companion behind a pipe and serves it as an
// http.Handler, so a Go client and the real Lua core are tested together.
// Virtual time stands still until Advance is called: a long poll answers when
// an entry arrives or when the test advances the clock past its wait.
type LuaServer struct {
	t       *testing.T
	stdin   io.WriteCloser
	stderr  bytes.Buffer
	writeMu sync.Mutex

	mu      sync.Mutex
	next    int
	waiters map[string]chan []string
	acked   int // REQ lines the Lua side has taken
	changed *sync.Cond
}

// NewLuaServer starts the driver and runs setup, a Lua chunk that uses the
// world `w` (see fivem_mock.lua), for example `w:startCompanion{...}`. The
// server is stopped when the test ends.
func NewLuaServer(t *testing.T, setup string) *LuaServer {
	t.Helper()
	lua, ok := FindLua()
	if !ok {
		t.Skip("no Lua 5.4 interpreter found (set LUGO_LUA)")
	}
	dir := t.TempDir()
	setupPath, mainPath := filepath.Join(dir, "setup.lua"), filepath.Join(dir, "main.lua")
	_, testdata := dirs()
	body := prelude(dir) + fmt.Sprintf("dofile(%q)\n", filepath.Join(testdata, "driver.lua"))
	if err := os.WriteFile(setupPath, []byte(setup), 0o600); err != nil {
		t.Fatal(err)
	}
	// The driver reads its setup from arg[1]; the prelude defines the rest.
	if err := os.WriteFile(mainPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &LuaServer{t: t, waiters: map[string]chan []string{}}
	s.changed = sync.NewCond(&s.mu)
	cmd := exec.Command(lua, mainPath, setupPath)
	cmd.Stderr = &s.stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	s.stdin = stdin
	ready := make(chan error, 1)
	go s.read(bufio.NewReader(stdout), ready)
	t.Cleanup(func() {
		_ = stdin.Close()
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	})
	select {
	case err := <-ready:
		if err != nil {
			t.Fatalf("lua driver: %v\n%s", err, s.stderr.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("lua driver did not start\n%s", s.stderr.String())
	}
	return s
}

func (s *LuaServer) read(r *bufio.Reader, ready chan<- error) {
	first := true
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			if first {
				ready <- fmt.Errorf("driver exited before it was ready: %w", err)
			}
			s.mu.Lock()
			for id, waiter := range s.waiters {
				close(waiter)
				delete(s.waiters, id)
			}
			s.mu.Unlock()
			return
		}
		fields := strings.Fields(line)
		if first {
			first = false
			if len(fields) == 1 && fields[0] == "READY" {
				ready <- nil
				continue
			}
			ready <- fmt.Errorf("unexpected driver output %q", line)
			return
		}
		if len(fields) < 2 {
			continue
		}
		s.mu.Lock()
		switch fields[0] {
		case "ACK":
			if strings.HasPrefix(fields[1], "r") {
				s.acked++
				s.changed.Broadcast()
			}
		case "RES", "EVAL":
			if waiter, ok := s.waiters[fields[1]]; ok {
				waiter <- fields[2:]
				delete(s.waiters, fields[1])
			}
		}
		if fields[0] == "ACK" {
			if waiter, ok := s.waiters["ack"+fields[1]]; ok {
				close(waiter)
				delete(s.waiters, "ack"+fields[1])
			}
		}
		s.mu.Unlock()
	}
}

func enc(text string) string { return "h" + hex.EncodeToString([]byte(text)) }

func dec(field string) string {
	data, _ := hex.DecodeString(strings.TrimPrefix(field, "h"))
	return string(data)
}

func (s *LuaServer) send(id string, build func() string, waitAck bool) (resp chan []string, acked chan []string) {
	s.mu.Lock()
	resp = make(chan []string, 1)
	s.waiters[id] = resp
	if waitAck {
		acked = make(chan []string)
		s.waiters["ack"+id] = acked
	}
	s.mu.Unlock()
	s.writeMu.Lock()
	_, err := fmt.Fprintln(s.stdin, build())
	s.writeMu.Unlock()
	if err != nil {
		s.t.Errorf("write to lua driver: %v", err)
	}
	return resp, acked
}

func (s *LuaServer) newID(prefix string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	return prefix + strconv.Itoa(s.next)
}

// ServeHTTP forwards the request, path included, to the Lua world and writes
// the response it eventually produces. It returns without a response when the
// request is cancelled first, as a real poll would.
func (s *LuaServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var headers []string
	for key, values := range r.Header {
		headers = append(headers, key+": "+strings.Join(values, ","))
	}
	id := s.newID("r")
	address := r.RemoteAddr
	if i := strings.LastIndex(address, ":"); i > 0 {
		address = address[:i]
	}
	resp, _ := s.send(id, func() string {
		return strings.Join([]string{"REQ", id, enc(r.Method), enc(r.URL.RequestURI()), enc(address), enc(strings.Join(headers, "\n")), enc(string(body))}, " ")
	}, false)
	select {
	case fields, ok := <-resp:
		if !ok || len(fields) < 3 {
			http.Error(w, "lua driver stopped", http.StatusBadGateway)
			return
		}
		status, _ := strconv.Atoi(fields[0])
		for _, line := range strings.Split(dec(fields[1]), "\n") {
			if key, value, ok := strings.Cut(line, ": "); ok {
				w.Header().Set(key, value)
			}
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, dec(fields[2]))
	case <-r.Context().Done():
		s.mu.Lock()
		delete(s.waiters, id)
		s.mu.Unlock()
	}
}

// WaitRequests blocks until the Lua side has taken n requests, which makes
// "a poll is pending" deterministic.
func (s *LuaServer) WaitRequests(n int) {
	s.t.Helper()
	deadline := time.AfterFunc(10*time.Second, func() { s.mu.Lock(); s.changed.Broadcast(); s.mu.Unlock() })
	defer deadline.Stop()
	start := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.acked < n {
		if time.Since(start) > 10*time.Second {
			s.t.Fatalf("lua driver took only %d of %d requests", s.acked, n)
		}
		s.changed.Wait()
	}
}

// Advance moves the virtual clock and runs everything due.
func (s *LuaServer) Advance(d time.Duration) {
	s.t.Helper()
	id := s.newID("a")
	_, acked := s.send(id, func() string { return fmt.Sprintf("ADV %s %d", id, d.Milliseconds()) }, true)
	s.waitAck(acked)
}

// Eval runs Lua in the world (the variable w) and returns the string it
// returns.
func (s *LuaServer) Eval(code string) string {
	s.t.Helper()
	id := s.newID("e")
	resp, _ := s.send(id, func() string { return fmt.Sprintf("EVAL %s %s", id, enc(code)) }, false)
	select {
	case fields, ok := <-resp:
		if !ok || len(fields) < 1 {
			s.t.Fatalf("lua driver stopped\n%s", s.stderr.String())
		}
		result := dec(fields[0])
		if strings.HasPrefix(result, "error: ") {
			s.t.Fatalf("lua eval failed: %s", result)
		}
		return result
	case <-time.After(20 * time.Second):
		s.t.Fatalf("lua eval timed out\n%s", s.stderr.String())
	}
	return ""
}

func (s *LuaServer) waitAck(acked chan []string) {
	s.t.Helper()
	select {
	case <-acked:
	case <-time.After(30 * time.Second):
		s.t.Fatalf("lua driver did not answer\n%s", s.stderr.String())
	}
}
