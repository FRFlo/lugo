package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"testing"

	"github.com/coalaura/plain"
)

func TestCodeActionsRespectClientCapabilities(t *testing.T) {
	t.Run("minimal client disables literal provider and returns no literals", func(t *testing.T) {
		s := NewServer("test")
		s.applyClientCapabilities(&ClientCapabilities{})
		if s.codeActionLiteralSupport {
			t.Fatal("code action literal support = true, want false")
		}
		if got := s.codeActionProviderCapability(); got != nil {
			t.Fatalf("codeActionProvider = %#v, want omitted", got)
		}

		var output bytes.Buffer
		s.Writer = &output
		params, _ := json.Marshal(CodeActionParams{Context: CodeActionContext{}})
		s.handleCodeAction(Request{RPC: "2.0", ID: 1, Params: params})
		var response struct {
			Result []json.RawMessage `json:"result"`
		}
		readTestResponse(t, &output, &response)
		if len(response.Result) != 0 {
			t.Fatalf("minimal client received %d code actions, want none", len(response.Result))
		}
	})

	t.Run("initialize advertises lazy resolve only when all required client support exists", func(t *testing.T) {
		minimal := initializeCodeActionCapabilities(t, `{}`)
		if minimal.CodeActionProvider != nil {
			t.Fatalf("minimal codeActionProvider = %#v, want omitted", minimal.CodeActionProvider)
		}

		eager := initializeCodeActionCapabilities(t, `{"textDocument":{"codeAction":{"codeActionLiteralSupport":{"codeActionKind":{"valueSet":["quickfix"]}},"resolveSupport":{"properties":["edit"]}}}}`)
		eagerOptions, ok := eager.CodeActionProvider.(map[string]any)
		if !ok || eagerOptions["resolveProvider"] != false {
			t.Fatalf("eager codeActionProvider = %#v, want resolveProvider false", eager.CodeActionProvider)
		}

		lazy := initializeCodeActionCapabilities(t, `{"textDocument":{"codeAction":{"codeActionLiteralSupport":{"codeActionKind":{"valueSet":["quickfix"]}},"dataSupport":true,"resolveSupport":{"properties":["edit"]}}}}`)
		lazyOptions, ok := lazy.CodeActionProvider.(map[string]any)
		if !ok || lazyOptions["resolveProvider"] != true {
			t.Fatalf("lazy codeActionProvider = %#v, want resolveProvider true", lazy.CodeActionProvider)
		}
	})

	t.Run("rich client resolves lazily when data and edit resolution are supported", func(t *testing.T) {
		s, root := newFiveMProfileTestServer(t)
		applyCodeActionClientCaps(s, `{"codeActionLiteralSupport":{"codeActionKind":{"valueSet":["quickfix","refactor.rewrite"]}},"dataSupport":true,"resolveSupport":{"properties":["edit"]},"isPreferredSupport":true}`)
		doc := addFiveMTestDocument(t, s, root+"/main.lua", "if ready then print('ok') end\n")
		actions := requestCodeActions(t, s, doc.URI)
		action := findRewriteAction(t, actions)
		if action.Data == nil || action.Edit != nil {
			t.Fatalf("lazy action = %#v, want data without edit", action)
		}
		if resolved := s.resolveCodeAction(action); resolved.Edit == nil {
			t.Fatalf("resolved action = %#v, want edit", resolved)
		}
	})

	t.Run("literal client without resolve support receives eager edits", func(t *testing.T) {
		s, root := newFiveMProfileTestServer(t)
		applyCodeActionClientCaps(s, `{"codeActionLiteralSupport":{"codeActionKind":{"valueSet":["refactor"]}}}`)
		doc := addFiveMTestDocument(t, s, root+"/main.lua", "if ready then print('ok') end\n")
		actions := requestCodeActions(t, s, doc.URI)
		action := findRewriteAction(t, actions)
		if action.Data != nil || action.Edit == nil {
			t.Fatalf("parent kind eager action = %#v, want edit without data", action)
		}

		applyCodeActionClientCaps(s, `{"codeActionLiteralSupport":{"codeActionKind":{"valueSet":["refactor.rewrite"]}}}`)
		actions = requestCodeActions(t, s, doc.URI)
		action = findRewriteAction(t, actions)
		if action.Data != nil || action.Edit == nil {
			t.Fatalf("eager action = %#v, want edit without data", action)
		}
	})
}

func initializeCodeActionCapabilities(t *testing.T, clientCapabilities string) ServerCapabilities {
	t.Helper()
	s := NewServer("test")
	var output bytes.Buffer
	s.Writer = &output
	s.Log = plain.New(plain.WithTarget(io.Discard))
	s.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"capabilities":` + clientCapabilities + `}`)})
	message, err := ReadMessage(bufio.NewReader(&output))
	if err != nil {
		t.Fatalf("read initialize response: %v", err)
	}
	var response struct {
		Result InitializeResult `json:"result"`
	}
	if err := json.Unmarshal(message, &response); err != nil {
		t.Fatalf("decode initialize response: %v", err)
	}
	return response.Result.Capabilities
}

func applyCodeActionClientCaps(s *Server, raw string) {
	var codeAction CodeActionClientCapabilities
	_ = json.Unmarshal([]byte(raw), &codeAction)
	s.applyClientCapabilities(&ClientCapabilities{TextDocument: &TextDocumentClientCapabilities{CodeAction: &codeAction}})
}

func requestCodeActions(t *testing.T, s *Server, uri string) []CodeAction {
	t.Helper()
	var output bytes.Buffer
	s.Writer = &output
	params, err := json.Marshal(CodeActionParams{
		TextDocument: TextDocumentIdentifier{URI: uri},
		Context:      CodeActionContext{Only: []string{"refactor.rewrite"}},
		Range:        Range{Start: Position{Line: 0, Character: 4}, End: Position{Line: 0, Character: 9}},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.handleCodeAction(Request{RPC: "2.0", ID: 1, Params: params})
	var response struct {
		Result json.RawMessage `json:"result"`
	}
	readTestResponse(t, &output, &response)
	var actions []CodeAction
	if err := json.Unmarshal(response.Result, &actions); err != nil {
		t.Fatalf("decode code actions: %v", err)
	}
	return actions
}

func findRewriteAction(t *testing.T, actions []CodeAction) CodeAction {
	t.Helper()
	for _, action := range actions {
		if action.Kind == "refactor.rewrite" {
			return action
		}
	}
	t.Fatalf("no refactor.rewrite action in %#v", actions)
	return CodeAction{}
}

func readTestResponse(t *testing.T, output *bytes.Buffer, target any) {
	t.Helper()
	message, err := ReadMessage(bufio.NewReader(output))
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	if err := json.Unmarshal(message, target); err != nil {
		t.Fatalf("decode response: %v", err)
	}
}
