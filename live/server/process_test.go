package server

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FRFlo/lugo/live"
)

// TestMain lets the test binary play FXServer: Lugo starts it like the real one.
func TestMain(m *testing.M) {
	switch os.Getenv("LUGO_FAKE_FXSERVER") {
	case "":
		os.Exit(m.Run())
	case "sleep":
		time.Sleep(time.Minute)
	default:
		fakeFXServer(os.Getenv("LUGO_FAKE_FXSERVER"))
	}
}

func fakeFXServer(mode string) {
	fmt.Println("^2Server started")
	fmt.Fprintln(os.Stderr, "warning on stderr")
	if mode == "tree" {
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "LUGO_FAKE_FXSERVER=sleep")
		_ = child.Start()
		fmt.Printf("child %d\n", child.Process.Pid)
	}
	if mode == "refused" {
		fmt.Println("Could not authenticate server license key.")
		os.Exit(1)
	}
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		switch line := scanner.Text(); {
		case line == "quit" && mode == "stubborn" || mode == "tree":
			fmt.Println("ignoring quit")
		case line == "quit":
			fmt.Println("bye")
			os.Exit(0)
		default:
			fmt.Println("ran: " + line)
		}
	}
}

type collector struct {
	mu     sync.Mutex
	text   strings.Builder
	states []string
}

func (c *collector) sink() sink {
	return sink{
		line:  func(s string) { c.mu.Lock(); c.text.WriteString(s); c.mu.Unlock() },
		state: func(s string) { c.mu.Lock(); c.states = append(c.states, s); c.mu.Unlock() },
	}
}

func (c *collector) output() string { c.mu.Lock(); defer c.mu.Unlock(); return c.text.String() }

func startProcess(t *testing.T, mode string) (*processProvider, *collector) {
	t.Helper()
	t.Setenv("LUGO_FAKE_FXSERVER", mode)
	p := newProcess(&live.ProcessConfig{Command: os.Args[0], Args: []string{"-test.run=XXX"}})
	c := &collector{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.stream(ctx, c.sink()); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	waitFor(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.sink.line != nil })
	return p, c
}

func TestProcessLifecycle(t *testing.T) {
	p, c := startProcess(t, "normal")
	ctx := context.Background()
	if i, _ := p.info(ctx); i.State != stateOffline {
		t.Fatalf("before start: %+v", i)
	}
	if err := p.command(ctx, "status"); live.AsError(err).Code != live.CodeUnavailable {
		t.Fatalf("command while stopped: %v", err)
	}
	if err := p.power(ctx, "start"); err != nil {
		t.Fatal(err)
	}
	if err := p.power(ctx, "start"); live.AsError(err).Code != live.CodeFailed {
		t.Fatalf("second start: %v", err)
	}
	waitFor(t, func() bool { return strings.Contains(c.output(), "warning on stderr") })
	if err := p.command(ctx, "ensure garage"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Contains(c.output(), "ran: ensure garage") })
	if i, _ := p.info(ctx); i.State != stateRunning {
		t.Fatalf("info = %+v", i)
	}
	if err := p.power(ctx, "stop"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.output(), "bye") {
		t.Fatalf("not stopped by quit: %q", c.output())
	}
	waitFor(t, func() bool { i, _ := p.info(ctx); return i.State == stateOffline })
	if err := p.power(ctx, "restart"); err != nil {
		t.Fatal(err)
	}
	if err := p.power(ctx, "kill"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return len(c.states) > 0 && strings.HasPrefix(c.states[len(c.states)-1], "exited")
	})
}

func TestProcessStopKillsAStubbornServerAfterTheGracePeriod(t *testing.T) {
	old := gracePeriod
	gracePeriod = 100 * time.Millisecond
	defer func() { gracePeriod = old }()
	p, c := startProcess(t, "stubborn")
	if err := p.power(context.Background(), "start"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Contains(c.output(), "Server started") })
	started := time.Now()
	if err := p.power(context.Background(), "stop"); err != nil {
		t.Fatal(err)
	}
	if time.Since(started) < 100*time.Millisecond {
		t.Fatal("killed before the grace period")
	}
	if i, _ := p.info(context.Background()); i.State != stateOffline {
		t.Fatalf("still %v", i)
	}
}

func TestProcessStartFailure(t *testing.T) {
	p := newProcess(&live.ProcessConfig{Command: "/nonexistent/FXServer"})
	err := p.power(context.Background(), "start")
	if live.AsError(err).Code != live.CodeFailed || live.AsError(err).Hint == "" {
		t.Fatalf("err = %v", err)
	}
}

func TestProcessEndsWithTheContext(t *testing.T) {
	t.Setenv("LUGO_FAKE_FXSERVER", "normal")
	p := newProcess(&live.ProcessConfig{Command: os.Args[0], Args: []string{"-test.run=XXX"}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.stream(ctx, (&collector{}).sink()); close(done) }()
	waitFor(t, func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.sink.line != nil })
	if err := p.power(context.Background(), "start"); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not return")
	}
	if i, _ := p.info(context.Background()); i.State != stateOffline {
		t.Fatalf("process survived: %+v", i)
	}
}

func TestStartFailsAsSoonAsTheProcessExits(t *testing.T) {
	p, _ := startProcess(t, "refused")
	s := newService(t, newGame(t), p)
	p.mu.Lock()
	p.sink = sink{line: s.feed, state: s.recordState}
	p.mu.Unlock()
	for _, action := range []string{"server.start", "server.restart", "server.ensure_up"} {
		started := time.Now()
		e := live.AsError(call(t, s, action, `{"timeoutSec":30}`, nil))
		if e == nil || e.Code != live.CodeFailed || !strings.Contains(e.Message, "exit status 1") || !strings.Contains(e.Hint, "license key") {
			t.Fatalf("%s: %+v", action, e)
		}
		if time.Since(started) > 10*time.Second {
			t.Fatalf("%s waited for its whole timeout", action)
		}
	}
	// The next start is not judged by the previous exit.
	t.Setenv("LUGO_FAKE_FXSERVER", "normal")
	if err := p.power(t.Context(), "start"); err != nil {
		t.Fatal(err)
	}
	if i, _ := p.info(t.Context()); i.State != stateRunning || i.Exited != "" {
		t.Fatalf("info = %+v", i)
	}
}
