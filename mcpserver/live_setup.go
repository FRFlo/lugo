package mcpserver

import (
	"context"
	"sync"
	"time"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/live/features"
	"github.com/FRFlo/lugo/live/setup"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// liveControl is the running live environment. The guided setup replaces it
// while the MCP server runs.
type liveControl struct {
	mu     sync.Mutex
	env    *live.Env
	cancel context.CancelFunc
	tools  []string
}

// closeTimeout bounds how long the previous environment may take to end: it
// may have to stop a server process that Lugo started.
const closeTimeout = 30 * time.Second

// startLive replaces the live environment and its tools. Clients are told that
// the tool list changed.
func (s *server) startLive(m *mcp.Server, config *live.Config) error {
	s.live.mu.Lock()
	defer s.live.mu.Unlock()
	stopped := ""
	if s.live.env != nil {
		stopped = s.live.env.Registry.Usage().Stopped
	}
	s.closeLive()
	ctx, cancel := context.WithCancel(context.Background())
	env, err := features.Start(ctx, config, newLiveWorkspace(s))
	if err != nil {
		cancel()
		return err
	}
	// Reconfiguring must not be a way around an emergency stop.
	if stopped != "" {
		env.Registry.Stop(stopped)
	}
	previous := s.live.tools
	s.live.env, s.live.cancel = env, cancel
	s.live.tools = s.registerLiveActions(m, env)
	current := map[string]bool{}
	for _, name := range s.live.tools {
		current[name] = true
	}
	var gone []string
	for _, name := range previous {
		if !current[name] {
			gone = append(gone, name)
		}
	}
	m.RemoveTools(gone...)
	s.registerLivePrompt(m)
	return nil
}

// stopLive ends the background work of live control.
func (s *server) stopLive() {
	s.live.mu.Lock()
	defer s.live.mu.Unlock()
	s.closeLive()
}

// closeLive needs s.live.mu.
func (s *server) closeLive() {
	if s.live.env == nil {
		return
	}
	env := s.live.env
	s.live.cancel()
	s.live.env, s.live.cancel = nil, nil
	done := make(chan struct{})
	go func() { env.Closing.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(closeTimeout):
	}
}

// registerLiveSetup exposes the guided setup. It is present even when live
// control is off, since it is how an agent installs it. The agent decides to
// apply, as for any tool that changes files: clients that ask before a
// destructive tool runs ask here too.
func (s *server) registerLiveSetup(m *mcp.Server) {
	if path, _ := live.ConfigPath(); path == "" {
		return
	}
	empty := schema(`{"type":"object","additionalProperties":false,"properties":{}}`)
	s.liveTool(m, &mcp.Tool{
		Name: "lugo_setup_detect", Description: s.message("live.setup.detect"), InputSchema: empty,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return liveSuccess(setup.Detect(ctx, s.root), s.message)
	})
	s.liveTool(m, &mcp.Tool{
		Name: "lugo_setup_apply", Description: s.message("live.setup.apply"), InputSchema: setup.Schema,
		Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), OpenWorldHint: ptr(true)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		outcome, err := s.setupApply(ctx, m, req)
		if err != nil {
			return liveFailure(live.AsError(err)), nil
		}
		return liveSuccess(outcome, s.message)
	})
	m.AddPrompt(&mcp.Prompt{Name: "lugo_fivem_setup", Title: s.message("live.setup.prompt.title"), Description: s.message("live.setup.prompt.description")},
		func(ctx context.Context, _ *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			ctx, _ = s.trace(ctx)
			s.logBoundary(ctx, "prompt", "lugo_fivem_setup", "ok", nil)
			return &mcp.GetPromptResult{Description: s.message("live.setup.prompt.title"), Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: s.message("live.setup.prompt.text")}}}}, nil
		})
}

// applyTimeout bounds an installation, which may go through a panel. It does
// not end with the request: stopping halfway would leave half an installation.
const applyTimeout = 3 * time.Minute

// setupApply writes the configuration, server.cfg and the companion, then
// starts live control with the new configuration.
func (s *server) setupApply(ctx context.Context, m *mcp.Server, req *mcp.CallToolRequest) (*setup.Outcome, error) {
	var args setup.Args
	if err := live.Decode(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	plan, err := setup.Prepare(args, s.root)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), applyTimeout)
	defer cancel()
	outcome, err := plan.Execute(ctx)
	if err != nil {
		return nil, err
	}
	return outcome, s.startLive(m, outcome.Config)
}
