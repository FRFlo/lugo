package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestFrenchCloseDocumentResponse(t *testing.T) {
	t.Setenv("LUGO_MCP_LOCALE", "fr")
	s, _ := paritySession(t, map[string]string{"main.lua": "return 1\n"})
	parityCall(t, s, "lugo_open_document", map[string]any{"path": "main.lua", "text": "return 2\n", "version": 1})
	if got := parityCall(t, s, "lugo_close_document", map[string]any{"path": "main.lua"}); got != "document fermé ; contenu du disque restauré" {
		t.Fatalf("close response = %q", got)
	}
}

func TestFrenchMCPJSONTypeError(t *testing.T) {
	t.Setenv("LUGO_MCP_LOCALE", "fr")
	var args openDocumentArgs
	original := json.Unmarshal([]byte(`{"path":123}`), &args)
	localized := localizeJSONTypeError(original)
	var typeError *json.UnmarshalTypeError
	if !errors.As(localized, &typeError) || !strings.Contains(localized.Error(), "valeur nombre incompatible avec le type string du champ path") {
		t.Fatalf("localized error = %v", localized)
	}
	s, _ := paritySession(t, nil)
	_, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "lugo_open_document", Arguments: map[string]any{"path": 123, "text": "", "version": 1}})
	if err == nil || !strings.Contains(err.Error(), "valeur nombre incompatible avec le type string du champ path") {
		t.Fatalf("MCP error = %v", err)
	}
}

func TestMCPJSONErrorFallbackKeepsOriginal(t *testing.T) {
	var args openDocumentArgs
	original := json.Unmarshal([]byte(`{"path":123}`), &args)
	if original == nil {
		t.Fatal("expected JSON type error")
	}
	for _, locale := range []string{"en", "de"} {
		t.Setenv("LUGO_MCP_LOCALE", locale)
		if got := localizeJSONTypeError(original); got != original {
			t.Errorf("%s: error changed: %v", locale, got)
		}
	}
	t.Setenv("LUGO_MCP_LOCALE", "fr")
	other := errors.New("external failure")
	if got := localizeJSONTypeError(other); got != other {
		t.Errorf("non-JSON error changed: %v", got)
	}
	if got := localizeJSONTypeError(nil); got != nil {
		t.Errorf("nil error changed: %v", got)
	}
}

func TestMCPJSONErrorCodeIsLocaleIndependent(t *testing.T) {
	var baseline int64
	for i, locale := range []string{"en", "fr"} {
		t.Setenv("LUGO_MCP_LOCALE", locale)
		s, _ := paritySession(t, nil)
		_, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "lugo_open_document", Arguments: map[string]any{"path": 123, "text": "", "version": 1}})
		var wireError *jsonrpc.Error
		if !errors.As(err, &wireError) {
			t.Fatalf("%s: expected JSON-RPC error, got %v", locale, err)
		}
		if i == 0 {
			baseline = wireError.Code
		} else if wireError.Code != baseline {
			t.Fatalf("%s: code = %d, want %d", locale, wireError.Code, baseline)
		}
	}
}

func TestFrenchMCPConfigurationJSONErrors(t *testing.T) {
	t.Setenv("LUGO_MCP_LOCALE", "fr")
	root := t.TempDir()
	for _, tc := range []struct{ input, want string }{
		{`{`, "fin inattendue du JSON"},
		{`{"libraryPaths":123}`, "valeur nombre incompatible"},
	} {
		_, err := NewWorkspaceWithInitialOptions(root, tc.input)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("options %s: error = %v, want %q", tc.input, err, tc.want)
		}
	}
	s, _ := paritySession(t, nil)
	_, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "lugo_configure", Arguments: map[string]any{"options": map[string]any{"libraryPaths": 123}}})
	if err == nil || !strings.Contains(err.Error(), "valeur nombre incompatible") {
		t.Fatalf("configure error = %v", err)
	}
}

func TestFrenchDocumentAndFileResponses(t *testing.T) {
	t.Setenv("LUGO_MCP_LOCALE", "fr")
	s, _ := paritySession(t, map[string]string{"main.lua": "return 1\n"})
	if got := parityCall(t, s, "lugo_open_document", map[string]any{"path": "main.lua", "text": "return 2\n", "version": 1}); got != "document ouvert" {
		t.Fatalf("open response = %q", got)
	}
	if got := parityCall(t, s, "lugo_create_file", map[string]any{"path": "new.lua", "text": "return 3\n"}); got != "fichier créé" {
		t.Fatalf("create response = %q", got)
	}
	if got := parityCall(t, s, "lugo_delete_file", map[string]any{"path": "new.lua", "sourceHash": sourceHash([]byte("return 3\n"))}); got != "fichier supprimé" {
		t.Fatalf("delete response = %q", got)
	}
}

func TestFrenchRenameFileResponse(t *testing.T) {
	t.Setenv("LUGO_MCP_LOCALE", "fr")
	s, _ := paritySession(t, map[string]string{"main.lua": "return 1\n"})
	result := parityCall(t, s, "lugo_rename_file", map[string]any{"path": "main.lua", "newPath": "renamed.lua", "sourceHash": sourceHash([]byte("return 1\n"))})
	var response struct {
		Message               string `json:"message"`
		ReferenceEditsApplied bool   `json:"referenceEditsApplied"`
	}
	if err := json.Unmarshal([]byte(result), &response); err != nil {
		t.Fatal(err)
	}
	if response.Message != "fichier renommé" || response.ReferenceEditsApplied {
		t.Fatalf("rename response = %s", result)
	}
}

func TestFrenchMCPCatalog(t *testing.T) {
	t.Setenv("LUGO_MCP_LOCALE", "fr-CA")
	root := t.TempDir()
	if _, err := NewWorkspaceWithInitialOptions(root, `[]`); err == nil || !strings.Contains(err.Error(), "LUGO_MCP_OPTIONS invalide") {
		t.Fatalf("invalid configuration error = %v", err)
	}
	workspace, err := newTestWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{workspace: workspace, root: root}
	if _, err := s.lspRequest(context.Background(), advancedRequest("", "shutdown", nil)); err == nil || !strings.Contains(err.Error(), "seules les méthodes en lecture seule sont autorisées") {
		t.Fatalf("unsafe advanced request error = %v", err)
	}
	if _, err := s.documentPath("../outside.lua"); err == nil || err.Error() != "le chemin sort de la racine de l’espace de travail" {
		t.Fatalf("unsafe path error = %v", err)
	}
	if _, err := s.fileMutationPath("../outside.lua", nil, true); err == nil || err.Error() != "le chemin sort de la racine de l’espace de travail" {
		t.Fatalf("unsafe mutation path error = %v", err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "link")); err == nil {
		if _, err := s.fileMutationPath("link/file.lua", nil, true); err == nil || err.Error() != "le chemin à modifier ne doit pas contenir de liens symboliques" {
			t.Fatalf("symlink mutation path error = %v", err)
		}
	}
	_, err = s.applyWorkspaceEdit(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Arguments: json.RawMessage(`{"edits":[{"path":"main.lua","edits":[]}]}`)}})
	if err == nil || err.Error() != "main.lua : sourceHash est requis" {
		t.Fatalf("edit validation error = %v", err)
	}
	file := filepath.Join(root, "main.lua")
	if err := os.WriteFile(file, []byte("return 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.applyWorkspaceEdit(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Arguments: json.RawMessage(`{"edits":[{"path":"main.lua","sourceHash":"stale","edits":[]}]}`)}})
	if err == nil || !strings.Contains(err.Error(), "la source n’est plus à jour") {
		t.Fatalf("stale source error = %v", err)
	}
	content, err := os.ReadFile(file)
	if err != nil || string(content) != "return 1\n" {
		t.Fatalf("stale edit changed file: %q, %v", content, err)
	}
	_, err = s.deleteFile(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Arguments: json.RawMessage(`{"path":"main.lua"}`)}})
	if err == nil || err.Error() != "sourceHash est requis" {
		t.Fatalf("delete validation error = %v", err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("file removed without sourceHash: %v", err)
	}
	preview, err := s.validateEdits(context.Background(), highLevelRequest(t, map[string]any{
		"edits": []any{map[string]any{"path": "main.lua", "sourceHash": "stale", "edits": []any{}}},
	}))
	if err != nil || !strings.Contains(string(preview.StructuredContent.(json.RawMessage)), "la source n’est plus à jour") {
		t.Fatalf("preview = %#v, error = %v", preview, err)
	}
	sentinel := errors.New("write failed")
	partial := applyMixedEditFailure([]string{"a.lua"}, "b.lua", sentinel)
	if !errors.Is(partial, sentinel) || !strings.Contains(partial.Error(), "fichiers modifiés : a.lua") || !strings.Contains(partial.Error(), "ne sont pas atomiques") {
		t.Fatalf("partial edit error = %v", partial)
	}
	impl := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	s.registerTools(impl)
	s.registerResources(impl)
	s.registerPrompts(impl)
	ctx := context.Background()
	t1, t2 := mcp.NewInMemoryTransports()
	if _, err := impl.Connect(ctx, t1, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
	session, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	found := false
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tool.Name == "lugo_hover" {
			found = true
			if tool.Description != "Obtient la documentation au survol et le type inféré à une position Lua." {
				t.Fatalf("description = %q", tool.Description)
			}
		}
	}
	if !found {
		t.Fatal("lugo_hover was not registered")
	}
	result, callErr := session.CallTool(ctx, &mcp.CallToolParams{Name: "lugo_open_document", Arguments: map[string]any{"path": "../outside.lua", "text": "", "version": 1}})
	var failure string
	if callErr != nil {
		failure = callErr.Error()
	} else if result != nil && result.IsError && len(result.Content) > 0 {
		if content, ok := result.Content[0].(*mcp.TextContent); ok {
			failure = content.Text
		}
	}
	if !strings.Contains(failure, "le chemin sort de la racine de l’espace de travail") {
		t.Fatalf("MCP path error = %q", failure)
	}
	resources, err := session.ListResources(ctx, nil)
	if err != nil || len(resources.Resources) != 1 || resources.Resources[0].Name != "Workspace summary" || resources.Resources[0].Title != "Résumé de l’espace de travail" {
		t.Fatalf("resources = %#v, error = %v", resources, err)
	}
	templates, err := session.ListResourceTemplates(ctx, nil)
	if err != nil || len(templates.ResourceTemplates) != 2 {
		t.Fatalf("templates = %#v, error = %v", templates, err)
	}
	wantTitles := map[string]string{"Workspace document": "Document de l’espace de travail", "FiveM resource metadata": "Métadonnées de ressource FiveM"}
	for _, template := range templates.ResourceTemplates {
		if wantTitles[template.Name] != template.Title {
			t.Errorf("template = %#v", template)
		}
	}
	prompt, err := session.GetPrompt(ctx, &mcp.GetPromptParams{Name: "lugo_fivem_review", Arguments: map[string]string{"path": "main.lua"}})
	if err != nil {
		t.Fatal(err)
	}
	text := prompt.Messages[0].Content.(*mcp.TextContent).Text
	if !strings.Contains(text, "Examinez main.lua") || !strings.Contains(text, "lugo_diagnostics") {
		t.Fatalf("prompt = %q", text)
	}
}

func TestFrenchVSCodeApplyErrors(t *testing.T) {
	t.Setenv("LUGO_MCP_LOCALE", "fr")
	cause := errors.New("connection lost")
	result, err := indeterminateVSCodeApply("abc", cause)
	if result.State != "indeterminate" || !errors.Is(err, cause) || !strings.Contains(err.Error(), "réconciliez son état avant de réessayer") {
		t.Fatalf("result = %#v, error = %v", result, err)
	}
	s := &server{}
	_, err = s.vscodeApplyOperationStatus(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Arguments: json.RawMessage(`{"operationId":"../status"}`)}})
	if err == nil || !strings.Contains(err.Error(), "32 caractères hexadécimaux") {
		t.Fatalf("invalid operation ID error = %v", err)
	}
}
