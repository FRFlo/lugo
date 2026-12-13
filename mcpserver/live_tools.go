package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/live/features"
	"github.com/FRFlo/lugo/lsp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// maxLiveText bounds the text of a result: a log or a page can be huge.
	maxLiveText  = 256 << 10
	maxLiveImage = 8 << 20
)

// registerLiveTools exposes live control. It does nothing, and starts no
// goroutine, unless LUGO_LIVE_CONFIG is set. A broken configuration must not
// take the static tools down: it leaves one tool that explains the problem.
func (s *server) registerLiveTools(m *mcp.Server) {
	config, err := live.LoadConfig()
	if config == nil && err == nil {
		return
	}
	if err == nil {
		ctx, cancel := context.WithCancel(context.Background())
		var env *live.Env
		if env, err = features.Start(ctx, config, newLiveWorkspace(s)); err == nil {
			s.liveStop = cancel
			s.registerLiveActions(m, env)
			s.registerLivePrompt(m)
			return
		}
		cancel()
	}
	log.Printf("live control disabled: %v", err)
	s.registerLiveError(m, err)
}

// stopLive ends the background work of live control.
func (s *server) stopLive() {
	if s.liveStop != nil {
		s.liveStop()
	}
}

func (s *server) registerLiveError(m *mcp.Server, cause error) {
	failure := live.Errorf(live.CodeNotConfigured, s.message("live.invalid.message"), cause).WithHint(s.message("live.invalid.hint"))
	s.liveTool(m, &mcp.Tool{
		Name: features.ToolName("live.status"), Description: s.message("live.invalid.description"),
		InputSchema: schema(`{"type":"object","additionalProperties":false,"properties":{}}`),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)},
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return liveFailure(failure), nil
	})
}

func (s *server) registerLiveActions(m *mcp.Server, env *live.Env) {
	for _, action := range env.Registry.Actions() {
		if !env.Config.Exposes(action.Name) {
			continue
		}
		s.liveTool(m, &mcp.Tool{
			Name: features.ToolName(action.Name), Description: s.message("live.action." + action.Name),
			InputSchema: action.Input,
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: action.ReadOnly, DestructiveHint: ptr(destructive(action)), OpenWorldHint: ptr(true)},
		}, s.liveHandler(env, action.Name, s.message))
	}
}

// destructive marks what loses development state: restarts and data resets.
func destructive(action live.Action) bool {
	return !action.ReadOnly && (action.Restart || strings.HasPrefix(action.Name, "fixture.") || strings.HasPrefix(action.Name, "db."))
}

func ptr[T any](value T) *T { return &value }

// liveTool is s.tool without the VS Code snapshot lock. That lock is held for
// the whole handler, and a live action can run for minutes: it would freeze
// every static tool, and live_stop itself.
func (s *server) liveTool(m *mcp.Server, tool *mcp.Tool, handler mcp.ToolHandler) {
	m.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (result *mcp.CallToolResult, err error) {
		ctx, _ = s.trace(ctx)
		s.logBoundary(ctx, "tool", tool.Name, "start", nil)
		defer func() {
			if recovered := recover(); recovered != nil {
				err = fmt.Errorf(s.message("mcp.wrapper.tool-panic"), tool.Name)
				lsp.CapturePanicContext(ctx, recovered, "lugo-mcp.tool."+tool.Name)
			}
			status := "ok"
			if err != nil {
				status = "error"
			}
			s.logBoundary(ctx, "tool", tool.Name, status, err)
		}()
		return handler(ctx, req)
	})
}

func (s *server) liveHandler(env *live.Env, name string, translate func(string) string) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		stopProgress := relayProgress(ctx, env, req, translate)
		// Client cancellation ends ctx, and with it the action.
		result, err := env.Registry.Call(ctx, name, req.Params.Arguments)
		stopProgress()
		if err != nil {
			return liveFailure(live.AsError(err)), nil
		}
		return liveSuccess(result, translate)
	}
}

// relayProgress turns the action entries recorded during a call into MCP
// progress notifications, when the client asked for them. The returned
// function sends what is still pending and waits for the relay, so nothing is
// sent after the response.
func relayProgress(ctx context.Context, env *live.Env, req *mcp.CallToolRequest, translate func(string) string) func() {
	token := req.Params.GetProgressToken()
	if token == nil || req.Session == nil {
		return func() {}
	}
	isAction := func(e live.Entry) bool { return e.Kind == live.KindAction }
	cursor, progress := env.Timeline.Cursor(), 0.0
	send := func(ctx context.Context, entry live.Entry) {
		progress++
		var outcome struct {
			Duration int64  `json:"durationMs"`
			OK       bool   `json:"ok"`
			Error    string `json:"error"`
		}
		_ = json.Unmarshal(entry.Data, &outcome)
		message := fmt.Sprintf(translate("live.progress.finished"), entry.Name, outcome.Duration)
		if !outcome.OK {
			message = fmt.Sprintf(translate("live.progress.failed"), entry.Name, outcome.Error)
		}
		// A failed send leaves the entry pending: the final flush retries it.
		if req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: token, Progress: progress, Message: message}) == nil {
			cursor = entry.Seq
		}
	}
	relay, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			entry, err := env.Timeline.Wait(relay, cursor, isAction)
			if err != nil {
				return
			}
			// Stop on a failed send: retrying would spin.
			if send(relay, entry); cursor != entry.Seq {
				return
			}
		}
	}()
	return func() {
		cancel()
		<-done
		pending, _, _ := env.Timeline.Since(cursor, isAction, 0)
		for _, entry := range pending {
			send(ctx, entry)
		}
	}
}

func liveFailure(failure *live.Error) *mcp.CallToolResult {
	data, _ := json.Marshal(failure)
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}, StructuredContent: json.RawMessage(data)}
}

func liveSuccess(result any, translate func(string) string) (*mcp.CallToolResult, error) {
	data, err := json.Marshal(result)
	if err != nil {
		return liveFailure(live.Errorf(live.CodeFailed, "the result cannot be encoded")), nil
	}
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		data = []byte("{}")
	}
	out := &mcp.CallToolResult{}
	switch {
	case len(data) > maxLiveText:
		text := strings.ToValidUTF8(string(data[:maxLiveText]), "")
		out.Content = []mcp.Content{&mcp.TextContent{Text: text + "\n" + fmt.Sprintf(translate("live.result.truncated"), len(text), len(data))}}
		out.StructuredContent = map[string]any{"truncated": true, "bytes": len(data), "shown": len(text)}
	case data[0] == '{':
		out.Content = []mcp.Content{&mcp.TextContent{Text: string(data)}}
		out.StructuredContent = json.RawMessage(data)
	default:
		out.Content = []mcp.Content{&mcp.TextContent{Text: string(data)}}
		out.StructuredContent = map[string]json.RawMessage{"result": data}
	}
	if image, ok := result.(interface{ ImagePNG() ([]byte, error) }); ok {
		png, err := image.ImagePNG()
		if err != nil {
			return liveFailure(live.AsError(err)), nil
		}
		if len(png) > maxLiveImage {
			return liveFailure(live.Errorf(live.CodeFailed, translate("live.result.image_too_large"), maxLiveImage>>20)), nil
		}
		out.Content = append(out.Content, &mcp.ImageContent{Data: png, MIMEType: "image/png"})
	}
	return out, nil
}

func (s *server) registerLivePrompt(m *mcp.Server) {
	m.AddPrompt(&mcp.Prompt{
		Name: "lugo_fivem_autopilot", Description: s.message("live.prompt.description"),
		Arguments: []*mcp.PromptArgument{{Name: "task", Description: s.message("live.prompt.task"), Required: true}},
	}, func(ctx context.Context, req *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		ctx, _ = s.trace(ctx)
		s.logBoundary(ctx, "prompt", "lugo_fivem_autopilot", "ok", nil)
		text := fmt.Sprintf(s.message("live.prompt.autopilot"), strings.ToValidUTF8(req.Params.Arguments["task"], ""))
		return &mcp.GetPromptResult{Description: s.message("live.prompt.title"), Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: text}}}}, nil
	})
}
