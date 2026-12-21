package server

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
)

// gracePeriod is how long a `quit` may take before the process tree is killed.
var gracePeriod = 20 * time.Second

// processProvider runs a local FXServer without a shell and talks to it
// through its standard streams.
type processProvider struct {
	config *live.ProcessConfig

	mu      sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	done    chan struct{} // closed when cmd has exited
	started time.Time
	exited  string // how the last process ended
	sink    sink
}

func newProcess(config *live.ProcessConfig) *processProvider {
	return &processProvider{config: config}
}

func (p *processProvider) name() string { return "process" }

func (p *processProvider) running() bool {
	if p.done == nil {
		return false
	}
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

func (p *processProvider) info(context.Context) (info, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running() {
		return info{State: stateOffline, Exited: p.exited}, nil
	}
	return info{State: stateRunning, Uptime: time.Since(p.started)}, nil
}

func (p *processProvider) power(ctx context.Context, signal string) error {
	switch signal {
	case "start":
		return p.start()
	case "stop":
		return p.stop(ctx)
	case "kill":
		return p.kill(ctx)
	}
	if err := p.stop(ctx); err != nil {
		return err
	}
	return p.start()
}

func (p *processProvider) start() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running() {
		return live.Errorf(live.CodeFailed, "the server process is already running")
	}
	cmd := exec.Command(p.config.Command, p.config.Args...)
	cmd.Dir = p.config.Dir
	prepare(cmd)
	// Both streams share one writer so that exec copies them in order.
	out := &lineWriter{emit: p.emit}
	cmd.Stdout, cmd.Stderr = out, out
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return live.Errorf(live.CodeFailed, "cannot start the server process: %v", err).
			WithHint("Check server.process.command and server.process.dir in the live configuration.")
	}
	done := make(chan struct{})
	p.cmd, p.stdin, p.done, p.started, p.exited = cmd, stdin, done, time.Now(), ""
	go func() {
		err := cmd.Wait()
		out.close()
		p.mu.Lock()
		p.stdin, p.exited = nil, exitText(err)
		sink := p.sink
		p.mu.Unlock()
		close(done)
		if sink.state != nil {
			sink.state("exited: " + exitText(err))
		}
	}()
	if p.sink.state != nil {
		p.sink.state("started")
	}
	return nil
}

func exitText(err error) string {
	var exit *exec.ExitError
	switch {
	case err == nil:
		return "exit status 0"
	case errors.As(err, &exit):
		return exit.Error()
	}
	return err.Error()
}

func (p *processProvider) emit(text string) {
	p.mu.Lock()
	sink := p.sink
	p.mu.Unlock()
	if sink.line != nil {
		sink.line(text)
	}
}

func (p *processProvider) command(_ context.Context, line string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.running() || p.stdin == nil {
		return live.Errorf(live.CodeUnavailable, "the server process is not running").WithHint("Call server.start first.")
	}
	if _, err := io.WriteString(p.stdin, line+"\n"); err != nil {
		return live.Errorf(live.CodeUnavailable, "cannot write to the server console: %v", err)
	}
	return nil
}

// stop asks the server to quit and kills its process tree after gracePeriod.
func (p *processProvider) stop(ctx context.Context) error {
	p.mu.Lock()
	if !p.running() {
		p.mu.Unlock()
		return nil
	}
	cmd, done := p.cmd, p.done
	if p.stdin != nil {
		_, _ = io.WriteString(p.stdin, "quit\n")
	}
	p.mu.Unlock()
	timer := time.NewTimer(gracePeriod)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
	case <-ctx.Done():
		return ctx.Err()
	}
	return p.killTree(ctx, cmd, done)
}

func (p *processProvider) kill(ctx context.Context) error {
	p.mu.Lock()
	cmd, done := p.cmd, p.done
	running := p.running()
	p.mu.Unlock()
	if !running {
		return nil
	}
	return p.killTree(ctx, cmd, done)
}

func (p *processProvider) killTree(ctx context.Context, cmd *exec.Cmd, done chan struct{}) error {
	if err := killTree(cmd); err != nil {
		return live.Errorf(live.CodeFailed, "cannot kill the server process: %v", err)
	}
	select {
	case <-done:
		return nil
	case <-time.After(10 * time.Second):
		return live.Errorf(live.CodeFailed, "the server process did not exit after being killed")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// stream only keeps the sink: the output exists while the process runs. The
// process does not outlive the MCP server.
func (p *processProvider) stream(ctx context.Context, sink sink) {
	p.mu.Lock()
	p.sink = sink
	p.mu.Unlock()
	<-ctx.Done()
	stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := p.stop(stopCtx); err != nil {
		_ = p.kill(context.Background())
	}
}

// lineWriter forwards written text to emit under a lock.
type lineWriter struct {
	mu     sync.Mutex
	emit   func(string)
	closed bool
}

func (w *lineWriter) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.closed {
		w.emit(strings.ToValidUTF8(string(data), "?"))
	}
	return len(data), nil
}

func (w *lineWriter) close() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
}
