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

	approvalMu sync.Mutex
	approval   *setup.Approval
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
	s.live.approvalMu.Lock()
	if s.live.approval != nil {
		s.live.approval.Decline()
	}
	s.live.approvalMu.Unlock()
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
// control is off, since it is how an agent installs it; approving stays with
// the user.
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
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		result, err := s.setupApply(m, req)
		if err != nil {
			return liveFailure(live.AsError(err)), nil
		}
		return result, nil
	})
	s.liveTool(m, &mcp.Tool{
		Name: "lugo_setup_status", Description: s.message("live.setup.status"),
		InputSchema: schema(`{"type":"object","additionalProperties":false,"properties":{"waitSec":{"type":"integer","minimum":0,"maximum":50,"description":"Wait at most this long for a decision. Default 25."}}}`),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		in := struct {
			WaitSec int `json:"waitSec"`
		}{25}
		if err := live.Decode(req.Params.Arguments, &in); err != nil {
			return liveFailure(live.AsError(err)), nil
		}
		s.live.approvalMu.Lock()
		approval := s.live.approval
		s.live.approvalMu.Unlock()
		if approval == nil {
			return liveFailure(live.Errorf(live.CodeNotFound, "no installation is in progress: call lugo_setup_apply first")), nil
		}
		ctx, cancel := context.WithTimeout(ctx, time.Duration(min(max(in.WaitSec, 0), 50))*time.Second)
		defer cancel()
		return liveSuccess(approval.Wait(ctx), s.message)
	})
	m.AddPrompt(&mcp.Prompt{Name: "lugo_fivem_setup", Title: s.message("live.setup.prompt.title"), Description: s.message("live.setup.prompt.description")},
		func(ctx context.Context, _ *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			ctx, _ = s.trace(ctx)
			s.logBoundary(ctx, "prompt", "lugo_fivem_setup", "ok", nil)
			return &mcp.GetPromptResult{Description: s.message("live.setup.prompt.title"), Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: s.message("live.setup.prompt.text")}}}}, nil
		})
}

type setupPending struct {
	State string `json:"state"`
	// URL is only given when the client cannot show it to the user itself.
	URL  string `json:"url,omitempty"`
	Next string `json:"next"`
}

// approvalRequest names the page in a multi round-trip tool call.
const approvalRequest = "approval"

// setupApply opens the approval page. A client that can open a page for the
// user is asked to, and calls again with the answer: the agent then never sees
// the address. The agent of any other client gets the link.
func (s *server) setupApply(m *mcp.Server, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	if answer, ok := req.Params.InputResponses[approvalRequest].(*mcp.ElicitResult); ok {
		return s.setupOpened(req.Params.RequestState, answer.Action == "accept")
	}
	var args setup.Args
	if err := live.Decode(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	plan, err := setup.Prepare(args, s.root)
	if err != nil {
		return nil, err
	}
	approval, err := setup.Open(plan, s.message, func(ctx context.Context, secrets map[string]string) (*setup.Outcome, error) {
		outcome, err := plan.Execute(ctx, secrets)
		if err != nil {
			return nil, err
		}
		return outcome, s.startLive(m, outcome.Config)
	})
	if err != nil {
		return nil, err
	}
	s.live.approvalMu.Lock()
	previous := s.live.approval
	s.live.approval = approval
	s.live.approvalMu.Unlock()
	if previous != nil {
		previous.Decline()
	}
	if opensPages(req.Session) {
		return &mcp.CallToolResult{RequestState: approval.ID, InputRequests: mcp.InputRequestMap{approvalRequest: &mcp.ElicitParams{
			Mode: "url", URL: approval.URL(), ElicitationID: approval.ID, Message: s.message("live.setup.elicit"),
		}}}, nil
	}
	return liveSuccess(setupPending{State: setup.StateWaiting, URL: approval.URL(),
		Next: "Give this URL to the user as a link and ask them to open it on this computer. Only the user may approve: never open or submit it yourself. Then call lugo_setup_status."}, s.message)
}

func (s *server) setupOpened(id string, accepted bool) (*mcp.CallToolResult, error) {
	s.live.approvalMu.Lock()
	approval := s.live.approval
	s.live.approvalMu.Unlock()
	if approval == nil || approval.ID != id {
		return nil, live.Errorf(live.CodeNotFound, "this installation was replaced by another one: call lugo_setup_status")
	}
	if !accepted {
		approval.Decline()
		return nil, live.Errorf(live.CodeNotAllowed, "the user did not open the approval page").WithHint("Do not retry: ask the user what they want to change.")
	}
	return liveSuccess(setupPending{State: setup.StateWaiting, Next: "Tell the user that a page waits for their approval, then call lugo_setup_status."}, s.message)
}

// opensPages reports whether the client declared URL elicitation.
func opensPages(session *mcp.ServerSession) bool {
	if session == nil {
		return false
	}
	params := session.InitializeParams()
	return params != nil && params.Capabilities != nil && params.Capabilities.Elicitation != nil && params.Capabilities.Elicitation.URL != nil
}
