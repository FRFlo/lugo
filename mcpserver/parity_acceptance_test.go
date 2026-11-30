package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func paritySession(t *testing.T, files map[string]string) (*mcp.ClientSession, string) {
	t.Helper()
	root := t.TempDir()
	for name, source := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	workspace, err := newTestWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, root)
	if err != nil {
		t.Fatal(err)
	}
	impl := mcp.NewServer(&mcp.Implementation{Name: "parity-test", Version: "1"}, nil)
	s.registerTools(impl)
	a, b := mcp.NewInMemoryTransports()
	if _, err := impl.Connect(context.Background(), a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "parity-client", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session, root
}

func parityCall(t *testing.T, s *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	result, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if result.IsError || len(result.Content) == 0 {
		t.Fatalf("%s: %+v", name, result)
	}
	c, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("%s returned %T", name, result.Content[0])
	}
	return c.Text
}

func TestParityResolveASTCodeAction(t *testing.T) {
	s, root := paritySession(t, map[string]string{"main.lua": "if flag then\n  print('yes')\nend\n"})
	actions := parityCall(t, s, "lugo_code_actions", map[string]any{"path": "main.lua", "line": 0, "character": 3, "endLine": 0, "endCharacter": 3, "context": map[string]any{}})
	var list []map[string]any
	if err := json.Unmarshal([]byte(actions), &list); err != nil {
		t.Fatal(err)
	}
	var action map[string]any
	for _, a := range list {
		if d, ok := a["data"].(map[string]any); ok && d["type"] == "invertCondition" {
			action = a
			break
		}
	}
	if action == nil {
		t.Fatalf("missing invert condition action: %s", actions)
	}
	resolved := parityCall(t, s, "lugo_resolve_code_action", map[string]any{"action": action})
	var got map[string]any
	if err := json.Unmarshal([]byte(resolved), &got); err != nil {
		t.Fatal(err)
	}
	if got["edit"] == nil || !strings.Contains(resolved, "not flag") {
		t.Fatalf("unresolved action: %s", resolved)
	}
	source, err := os.ReadFile(filepath.Join(root, "main.lua"))
	if err != nil {
		t.Fatal(err)
	}
	if string(source) != "if flag then\n  print('yes')\nend\n" {
		t.Fatal("resolution modified disk")
	}
}

func TestParityOverlayUsesUnsavedContentAndRestoresDisk(t *testing.T) {
	s, _ := paritySession(t, map[string]string{"main.lua": "local oldName = 1\nreturn oldName\n"})
	parityCall(t, s, "lugo_open_document", map[string]any{"path": "main.lua", "text": "local newName = 2\nreturn newName\n", "version": 1})
	got := parityCall(t, s, "lugo_document_symbols", map[string]any{"path": "main.lua"})
	if !strings.Contains(got, "newName") || strings.Contains(got, "oldName") {
		t.Fatalf("overlay symbols: %s", got)
	}
	parityCall(t, s, "lugo_close_document", map[string]any{"path": "main.lua"})
	got = parityCall(t, s, "lugo_document_symbols", map[string]any{"path": "main.lua"})
	if !strings.Contains(got, "oldName") || strings.Contains(got, "newName") {
		t.Fatalf("restored symbols: %s", got)
	}
}

func TestParityConfigureKnownGlobals(t *testing.T) {
	s, _ := paritySession(t, map[string]string{"main.lua": "return ProjectGlobal\n"})
	before := parityCall(t, s, "lugo_diagnostics", map[string]any{"path": "main.lua"})
	if !strings.Contains(before, "undefined-global") {
		t.Fatalf("expected undefined global: %s", before)
	}
	parityCall(t, s, "lugo_configure", map[string]any{"options": map[string]any{"knownGlobals": []string{"ProjectGlobal"}}})
	after := parityCall(t, s, "lugo_diagnostics", map[string]any{"path": "main.lua"})
	if strings.Contains(after, "undefined-global") {
		t.Fatalf("configuration ignored: %s", after)
	}
}

func TestParityCallHierarchyIncomingAndOutgoing(t *testing.T) {
	s, _ := paritySession(t, map[string]string{"main.lua": "local function callee()\nend\nlocal function caller()\n  callee()\nend\ncaller()\n"})
	prepared := parityCall(t, s, "lugo_prepare_call_hierarchy", map[string]any{"path": "main.lua", "line": 0, "character": 16})
	var items []map[string]any
	if err := json.Unmarshal([]byte(prepared), &items); err != nil || len(items) == 0 {
		t.Fatalf("prepare: %s (%v)", prepared, err)
	}
	incoming := parityCall(t, s, "lugo_call_hierarchy_incoming", map[string]any{"item": items[0]})
	if !strings.Contains(incoming, "caller") {
		t.Fatalf("incoming calls: %s", incoming)
	}
	prepared = parityCall(t, s, "lugo_prepare_call_hierarchy", map[string]any{"path": "main.lua", "line": 2, "character": 16})
	if err := json.Unmarshal([]byte(prepared), &items); err != nil || len(items) == 0 {
		t.Fatalf("prepare caller: %s (%v)", prepared, err)
	}
	outgoing := parityCall(t, s, "lugo_call_hierarchy_outgoing", map[string]any{"item": items[0]})
	if !strings.Contains(outgoing, "callee") {
		t.Fatalf("outgoing calls: %s", outgoing)
	}
}

func TestParityWorkspaceSafeFixesReturnsEditsWithoutWriting(t *testing.T) {
	s, root := paritySession(t, map[string]string{"a.lua": "local unusedA = 1\nreturn 1\n", "b.lua": "local unusedB = 2\nreturn 2\n"})
	got := parityCall(t, s, "lugo_workspace_safe_fixes", map[string]any{})
	if !strings.Contains(got, "a.lua") || !strings.Contains(got, "b.lua") {
		t.Fatalf("missing multi-file fixes: %s", got)
	}
	for name, want := range map[string]string{"a.lua": "local unusedA = 1\nreturn 1\n", "b.lua": "local unusedB = 2\nreturn 2\n"} {
		source, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || string(source) != want {
			t.Fatalf("%s changed on disk: %q (%v)", name, source, err)
		}
	}
}

func TestParityWorkspaceStatusDetectsFiveMConfigurationChange(t *testing.T) {
	s, root := paritySession(t, map[string]string{"main.lua": "return 1\n", "server.cfg": "ensure resource_a\n"})
	before := parityCall(t, s, "lugo_workspace_status", map[string]any{})
	var initial struct {
		Fresh bool `json:"fresh"`
	}
	if err := json.Unmarshal([]byte(before), &initial); err != nil || !initial.Fresh {
		t.Fatalf("initial status: %s (%v)", before, err)
	}
	if err := os.WriteFile(filepath.Join(root, "server.cfg"), []byte("ensure resource_b\n"), 0600); err != nil {
		t.Fatal(err)
	}
	after := parityCall(t, s, "lugo_workspace_status", map[string]any{})
	var changed struct {
		Fresh bool `json:"fresh"`
	}
	if err := json.Unmarshal([]byte(after), &changed); err != nil || changed.Fresh {
		t.Fatalf("configuration change not detected: %s (%v)", after, err)
	}
}

func TestParityCodeLensResolvePreservesItem(t *testing.T) {
	s, _ := paritySession(t, map[string]string{"main.lua": "local function work()\nend\nwork()\n"})
	lenses := parityCall(t, s, "lugo_code_lens", map[string]any{"path": "main.lua"})
	var items []map[string]any
	if err := json.Unmarshal([]byte(lenses), &items); err != nil || len(items) == 0 {
		t.Fatalf("lenses: %s (%v)", lenses, err)
	}
	resolved := parityCall(t, s, "lugo_code_lens_resolve", map[string]any{"item": items[0]})
	var got map[string]any
	if err := json.Unmarshal([]byte(resolved), &got); err != nil || got["range"] == nil || got["data"] == nil {
		t.Fatalf("resolved lens lost its range or data: %s (%v)", resolved, err)
	}
}

func TestParityRejectsStaleASTCodeAction(t *testing.T) {
	s, root := paritySession(t, map[string]string{"main.lua": "if flag then\n  print('yes')\nend\n"})
	actions := parityCall(t, s, "lugo_code_actions", map[string]any{"path": "main.lua", "line": 0, "character": 3, "endLine": 0, "endCharacter": 3, "context": map[string]any{}})
	var list []map[string]any
	if err := json.Unmarshal([]byte(actions), &list); err != nil {
		t.Fatal(err)
	}
	var action map[string]any
	for _, a := range list {
		if d, ok := a["data"].(map[string]any); ok && d["type"] == "invertCondition" {
			action = a
			break
		}
	}
	if action == nil {
		t.Fatalf("missing action: %s", actions)
	}
	if err := os.WriteFile(filepath.Join(root, "main.lua"), []byte("if changed then\n print('no')\nend\n"), 0600); err != nil {
		t.Fatal(err)
	}
	parityCall(t, s, "lugo_reindex", map[string]any{})
	result, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "lugo_resolve_code_action", Arguments: map[string]any{"action": action}})
	if err == nil && !result.IsError {
		t.Fatalf("stale action accepted: %+v", result)
	}
}

func TestParityPartialConfigurationPreservesOtherDiagnosticDefaults(t *testing.T) {
	s, _ := paritySession(t, map[string]string{"main.lua": "return KnownGlobal, StillUnknown\n"})
	parityCall(t, s, "lugo_configure", map[string]any{"options": map[string]any{"knownGlobals": []string{"KnownGlobal"}}})
	got := parityCall(t, s, "lugo_diagnostics", map[string]any{"path": "main.lua"})
	if strings.Contains(got, "Undefined global `KnownGlobal`") || !strings.Contains(got, "StillUnknown") || !strings.Contains(got, "undefined-global") {
		t.Fatalf("partial configuration changed unrelated defaults: %s", got)
	}
}

func TestParityOverlaySurvivesReindexAndRejectsOldVersion(t *testing.T) {
	s, _ := paritySession(t, map[string]string{"main.lua": "local savedName = 1\nreturn savedName\n"})
	parityCall(t, s, "lugo_open_document", map[string]any{"path": "main.lua", "text": "local unsavedName = 2\nreturn unsavedName\n", "version": 2})
	result, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "lugo_open_document", Arguments: map[string]any{"path": "main.lua", "text": "return 0\n", "version": 1}})
	if err == nil && !result.IsError {
		t.Fatal("accepted an older version")
	}
	parityCall(t, s, "lugo_reindex", map[string]any{})
	got := parityCall(t, s, "lugo_document_symbols", map[string]any{"path": "main.lua"})
	if !strings.Contains(got, `"unsavedName"`) || strings.Contains(got, `"savedName"`) {
		t.Fatalf("reindex discarded overlay: %s", got)
	}
}

func TestProgrammaticASTReplaceAndRejectStaleSnapshot(t *testing.T) {
	s, root := paritySession(t, map[string]string{"main.lua": "local value = 1\nreturn value\n"})
	inspected := parityCall(t, s, "lugo_ast_inspect", map[string]any{"path": "main.lua", "line": 0, "character": 14})
	var snapshot struct {
		SourceHash string `json:"sourceHash"`
		Node       struct {
			ID   uint32 `json:"id"`
			Text string `json:"text"`
		} `json:"node"`
	}
	if err := json.Unmarshal([]byte(inspected), &snapshot); err != nil || snapshot.SourceHash == "" || snapshot.Node.ID == 0 || snapshot.Node.Text != "1" {
		t.Fatalf("inspect: %s (%v)", inspected, err)
	}
	args := map[string]any{"path": "main.lua", "sourceHash": snapshot.SourceHash, "operations": []any{map[string]any{"nodeId": snapshot.Node.ID, "operation": "replace", "text": "42"}}}
	edited := parityCall(t, s, "lugo_ast_edit", args)
	if !strings.Contains(edited, "42") {
		t.Fatalf("missing replacement: %s", edited)
	}
	source, err := os.ReadFile(filepath.Join(root, "main.lua"))
	if err != nil || string(source) != "local value = 1\nreturn value\n" {
		t.Fatalf("edited disk: %q (%v)", source, err)
	}
	if err := os.WriteFile(filepath.Join(root, "main.lua"), []byte("local value = 2\nreturn value\n"), 0600); err != nil {
		t.Fatal(err)
	}
	parityCall(t, s, "lugo_reindex", map[string]any{})
	result, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "lugo_ast_edit", Arguments: args})
	if err == nil && !result.IsError {
		t.Fatalf("stale AST edit accepted: %+v", result)
	}
}

func TestParityApplyWorkspaceEditRequiresFreshSource(t *testing.T) {
	s, root := paritySession(t, map[string]string{"main.lua": "return 1\n"})
	source := []byte("return 1\n")
	args := map[string]any{"edits": []any{map[string]any{"path": "main.lua", "sourceHash": sourceHash(source), "edits": []any{map[string]any{"range": map[string]any{"start": map[string]int{"line": 0, "character": 7}, "end": map[string]int{"line": 0, "character": 8}}, "newText": "2"}}}}}
	parityCall(t, s, "lugo_apply_workspace_edit", args)
	got, err := os.ReadFile(filepath.Join(root, "main.lua"))
	if err != nil || string(got) != "return 2\n" {
		t.Fatalf("edit not applied: %q (%v)", got, err)
	}
	result, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "lugo_apply_workspace_edit", Arguments: args})
	if err == nil && !result.IsError {
		t.Fatal("accepted a stale edit")
	}
	got, err = os.ReadFile(filepath.Join(root, "main.lua"))
	if err != nil || string(got) != "return 2\n" {
		t.Fatalf("stale edit modified file: %q (%v)", got, err)
	}
}

func TestParityWorkspaceFileLifecycle(t *testing.T) {
	s, root := paritySession(t, map[string]string{"main.lua": "return 1\n"})
	parityCall(t, s, "lugo_create_file", map[string]any{"path": "created.lua", "text": "return 42\n"})
	if source, err := os.ReadFile(filepath.Join(root, "created.lua")); err != nil || string(source) != "return 42\n" {
		t.Fatalf("create: %q (%v)", source, err)
	}
	parityCall(t, s, "lugo_rename_file", map[string]any{"path": "created.lua", "newPath": "renamed.lua", "sourceHash": sourceHash([]byte("return 42\n"))})
	if _, err := os.Stat(filepath.Join(root, "created.lua")); !os.IsNotExist(err) {
		t.Fatalf("old file remains: %v", err)
	}
	if source, err := os.ReadFile(filepath.Join(root, "renamed.lua")); err != nil || string(source) != "return 42\n" {
		t.Fatalf("rename: %q (%v)", source, err)
	}
	parityCall(t, s, "lugo_delete_file", map[string]any{"path": "renamed.lua", "sourceHash": sourceHash([]byte("return 42\n"))})
	if _, err := os.Stat(filepath.Join(root, "renamed.lua")); !os.IsNotExist(err) {
		t.Fatalf("delete: %v", err)
	}
}

func TestParityWorkspaceIndexDoesNotExposeExternalSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.lua"), []byte("return 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "external.lua"), []byte("function OutsideSentinel() end\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "external.lua"), filepath.Join(root, "linked.lua")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	workspace, err := newTestWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, root)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.capability("workspace/symbol")(context.Background(), highLevelRequest(t, map[string]any{"query": "OutsideSentinel"}))
	if err != nil {
		t.Fatal(err)
	}
	content := result.Content[0].(*mcp.TextContent).Text
	if strings.Contains(content, "OutsideSentinel") {
		t.Fatalf("external symbol exposed: %s", content)
	}
}

func TestParityPartialConfigurationRetainsInitialWorkspaceOptions(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.lua"), []byte("return InitialGlobal, AnotherGlobal\n"), 0600); err != nil {
		t.Fatal(err)
	}
	workspace, err := NewWorkspaceWithInitialOptions(root, `{"knownGlobals":["InitialGlobal"],"diagShadowing":false}`)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, root)
	if err != nil {
		t.Fatal(err)
	}
	impl := mcp.NewServer(&mcp.Implementation{Name: "configuration-parity", Version: "1"}, nil)
	s.registerTools(impl)
	a, b := mcp.NewInMemoryTransports()
	if _, err := impl.Connect(context.Background(), a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	parityCall(t, session, "lugo_configure", map[string]any{"options": map[string]any{"diagUnusedLocal": false}})
	got := parityCall(t, session, "lugo_diagnostics", map[string]any{"path": "main.lua"})
	if strings.Contains(got, "InitialGlobal") || !strings.Contains(got, "AnotherGlobal") {
		t.Fatalf("initial settings lost: %s", got)
	}
}

func TestParityDebugExportAST(t *testing.T) {
	s, _ := paritySession(t, map[string]string{"main.lua": "local value = 42\nreturn value\n"})
	got := parityCall(t, s, "lugo_debug_export", map[string]any{"categories": []string{"ast"}})
	if !strings.Contains(strings.ToLower(got), "ast") || !strings.Contains(got, "main.lua") {
		t.Fatalf("missing AST debug export: %s", got)
	}
}

func TestParityResolveInlayAndDocumentLink(t *testing.T) {
	s, _ := paritySession(t, map[string]string{"main.lua": "return 1\n"})
	for _, name := range []string{"lugo_inlay_hint_resolve", "lugo_document_link_resolve"} {
		got := parityCall(t, s, name, map[string]any{"item": map[string]any{"range": map[string]any{"start": map[string]int{"line": 0, "character": 0}, "end": map[string]int{"line": 0, "character": 1}}, "position": map[string]int{"line": 0, "character": 0}, "label": "hint"}})
		if !strings.Contains(got, "0") {
			t.Fatalf("%s: %s", name, got)
		}
	}
}

func TestParityExplicitExternalLibraryIsIndexedReadOnly(t *testing.T) {
	root := t.TempDir()
	library := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.lua"), []byte("return ExternalLibraryGlobal\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(library, "lib.lua"), []byte("ExternalLibraryGlobal = 42\n"), 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"libraryPaths": []string{library}})
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := NewWorkspaceWithInitialOptions(root, string(raw))
	if err != nil {
		t.Fatalf("explicit library rejected: %v", err)
	}
	s, err := newServer(workspace, root)
	if err != nil {
		t.Fatal(err)
	}
	diagnostics, err := s.diagnostics(context.Background(), highLevelRequest(t, map[string]any{"path": "main.lua"}))
	if err != nil {
		t.Fatal(err)
	}
	if text := diagnostics.Content[0].(*mcp.TextContent).Text; strings.Contains(text, "ExternalLibraryGlobal") {
		t.Fatalf("configured library not indexed: %s", text)
	}
	if _, err := s.safePath(filepath.Join(library, "lib.lua")); err == nil {
		t.Fatal("external library is writable as a workspace path")
	}
}

func TestParityApplyWorkspaceEditToUnsavedBuffer(t *testing.T) {
	s, root := paritySession(t, map[string]string{"main.lua": "local saved = 1\nreturn saved\n"})
	overlay := "local unsaved = 1\nreturn unsaved\n"
	parityCall(t, s, "lugo_open_document", map[string]any{"path": "main.lua", "text": overlay, "version": 1})
	args := map[string]any{"edits": []any{map[string]any{"path": "main.lua", "sourceHash": sourceHash([]byte(overlay)), "version": 1, "edits": []any{map[string]any{"range": map[string]any{"start": map[string]int{"line": 0, "character": 6}, "end": map[string]int{"line": 0, "character": 13}}, "newText": "changed"}}}}}
	parityCall(t, s, "lugo_apply_workspace_edit", args)
	symbols := parityCall(t, s, "lugo_document_symbols", map[string]any{"path": "main.lua"})
	if !strings.Contains(symbols, "changed") {
		t.Fatalf("buffer edit missing: %s", symbols)
	}
	disk, err := os.ReadFile(filepath.Join(root, "main.lua"))
	if err != nil || string(disk) != "local saved = 1\nreturn saved\n" {
		t.Fatalf("unsaved buffer edit changed disk: %q (%v)", disk, err)
	}
	result, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "lugo_apply_workspace_edit", Arguments: args})
	if err == nil && !result.IsError {
		t.Fatal("accepted stale buffer version")
	}
}

func TestParityNewUnsavedDocument(t *testing.T) {
	s, root := paritySession(t, map[string]string{"main.lua": "return 1\n"})
	parityCall(t, s, "lugo_open_document", map[string]any{"path": "new.lua", "text": "local NewUnsavedName = 1\nreturn NewUnsavedName\n", "version": 1})
	symbols := parityCall(t, s, "lugo_document_symbols", map[string]any{"path": "new.lua"})
	if !strings.Contains(symbols, "NewUnsavedName") {
		t.Fatalf("new buffer not indexed: %s", symbols)
	}
	if _, err := os.Stat(filepath.Join(root, "new.lua")); !os.IsNotExist(err) {
		t.Fatalf("new buffer unexpectedly written to disk: %v", err)
	}
}

func TestParityReadExplicitLibraryDocumentOnly(t *testing.T) {
	root := t.TempDir()
	library := t.TempDir()
	other := t.TempDir()
	for name, source := range map[string]string{filepath.Join(root, "main.lua"): "return ExternalLibraryGlobal\n", filepath.Join(library, "lib.lua"): "ExternalLibraryGlobal = 42\n", filepath.Join(other, "private.lua"): "SecretValue = 2\n"} {
		if err := os.WriteFile(name, []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(map[string]any{"libraryPaths": []string{library}})
	workspace, err := NewWorkspaceWithInitialOptions(root, string(raw))
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, root)
	if err != nil {
		t.Fatal(err)
	}
	impl := mcp.NewServer(&mcp.Implementation{Name: "library-parity", Version: "1"}, nil)
	s.registerTools(impl)
	a, b := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := impl.Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, nil)
	session, err := client.Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	got := parityCall(t, session, "lugo_read_library_document", map[string]any{"path": filepath.Join(library, "lib.lua")})
	if !strings.Contains(got, "ExternalLibraryGlobal") {
		t.Fatalf("missing library content: %s", got)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "lugo_read_library_document", Arguments: map[string]any{"path": filepath.Join(other, "private.lua")}})
	if err == nil && !result.IsError {
		t.Fatal("unconfigured external document was readable")
	}
}

func TestParityImportsVSCodeUnsavedSnapshot(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LUGO_MCP_SYNC_DIR", dir)
	s, root := paritySession(t, map[string]string{"main.lua": "local saved = 1\nreturn saved\n"})
	snapshot := map[string]any{"format": "lugo-vscode-sync-v1", "root": root, "revision": 1, "files": map[string]any{"main.lua": map[string]any{"version": 1, "text": "local editorUnsaved = 1\nreturn editorUnsaved\n"}}}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "snapshot.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	got := parityCall(t, s, "lugo_document_symbols", map[string]any{"path": "main.lua"})
	if !strings.Contains(got, "editorUnsaved") {
		t.Fatalf("VS Code buffer not imported: %s", got)
	}
}

func TestParityLibraryReadRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	library := t.TempDir()
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.lua"), []byte("return 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "secret.lua"), []byte("return 'private'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(other, "secret.lua"), filepath.Join(library, "escape.lua")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	raw, _ := json.Marshal(map[string]any{"libraryPaths": []string{library}})
	workspace, err := NewWorkspaceWithInitialOptions(root, string(raw))
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, root)
	if err != nil {
		t.Fatal(err)
	}
	impl := mcp.NewServer(&mcp.Implementation{Name: "library-safety", Version: "1"}, nil)
	s.registerLibraryTools(impl)
	ctx := context.Background()
	a, b := mcp.NewInMemoryTransports()
	if _, err := impl.Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, nil)
	session, err := client.Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "lugo_read_library_document", Arguments: map[string]any{"path": filepath.Join(library, "escape.lua")}})
	if err == nil && !result.IsError {
		t.Fatal("library symlink escape was readable")
	}
}

func TestParityImportsVSCodeSnapshotForSymlinkRoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LUGO_MCP_SYNC_DIR", dir)
	s, root := paritySession(t, map[string]string{"main.lua": "return 1\n"})
	alias := filepath.Join(t.TempDir(), "project-link")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	snapshot := map[string]any{"format": "lugo-vscode-sync-v1", "root": alias, "revision": 1, "files": map[string]any{"main.lua": map[string]any{"version": 1, "text": "local linkedRoot = 1\nreturn linkedRoot\n"}}}
	raw, _ := json.Marshal(snapshot)
	if err := os.WriteFile(filepath.Join(dir, "snapshot.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	got := parityCall(t, s, "lugo_document_symbols", map[string]any{"path": "main.lua"})
	if !strings.Contains(got, "linkedRoot") {
		t.Fatalf("symlink root not synchronized: %s", got)
	}
}

func TestParityFileMutationRejectsSymlinkAlias(t *testing.T) {
	s, root := paritySession(t, map[string]string{"original.lua": "return 42\n"})
	alias := filepath.Join(root, "alias.lua")
	if err := os.Symlink(filepath.Join(root, "original.lua"), alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	hash := sourceHash([]byte("return 42\n"))
	ctx := context.Background()
	for _, call := range []struct {
		name string
		args map[string]any
	}{{"lugo_delete_file", map[string]any{"path": "alias.lua", "sourceHash": hash}}, {"lugo_rename_file", map[string]any{"path": "alias.lua", "newPath": "moved.lua", "sourceHash": hash}}} {
		result, err := s.CallTool(ctx, &mcp.CallToolParams{Name: call.name, Arguments: call.args})
		if err == nil && !result.IsError {
			t.Fatalf("%s accepted symlink", call.name)
		}
		if data, err := os.ReadFile(filepath.Join(root, "original.lua")); err != nil || string(data) != "return 42\n" {
			t.Fatalf("%s damaged target: %q (%v)", call.name, data, err)
		}
		if info, err := os.Lstat(alias); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s damaged symlink: %v", call.name, err)
		}
	}
}

func TestParityApplyWorkspaceEditRejectsSymlinkAlias(t *testing.T) {
	s, root := paritySession(t, map[string]string{"original.lua": "return 1\n"})
	if err := os.Symlink(filepath.Join(root, "original.lua"), filepath.Join(root, "alias.lua")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	args := map[string]any{"edits": []any{map[string]any{"path": "alias.lua", "sourceHash": sourceHash([]byte("return 1\n")), "edits": []any{map[string]any{"range": map[string]any{"start": map[string]int{"line": 0, "character": 7}, "end": map[string]int{"line": 0, "character": 8}}, "newText": "2"}}}}}
	result, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "lugo_apply_workspace_edit", Arguments: args})
	if err == nil && !result.IsError {
		t.Fatal("accepted symlink alias for edit")
	}
	data, err := os.ReadFile(filepath.Join(root, "original.lua"))
	if err != nil || string(data) != "return 1\n" {
		t.Fatalf("target modified: %q (%v)", data, err)
	}
}

func TestParityMultiRootDefinition(t *testing.T) {
	rootA := t.TempDir()
	rootB := t.TempDir()
	if err := os.WriteFile(filepath.Join(rootA, "provider.lua"), []byte("function CrossRootFunction() return 1 end\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootB, "main.lua"), []byte("return CrossRootFunction()\n"), 0600); err != nil {
		t.Fatal(err)
	}
	folders, _ := json.Marshal([]string{rootA, rootB})
	t.Setenv("LUGO_MCP_WORKSPACE_FOLDERS", string(folders))
	workspace, err := NewWorkspaceWithInitialOptions(rootB, "{}")
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, rootB)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.capability("textDocument/definition")(context.Background(), highLevelRequest(t, map[string]any{"path": "main.lua", "line": 0, "character": 12}))
	if err != nil {
		t.Fatal(err)
	}
	got := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(got, "provider.lua") {
		t.Fatalf("cross-root definition missing: %s", got)
	}
}

func TestParityMultiRootWorkspaceStatus(t *testing.T) {
	a := t.TempDir()
	b := t.TempDir()
	if err := os.WriteFile(filepath.Join(a, "other.lua"), []byte("return 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b, "main.lua"), []byte("return 2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	folders, _ := json.Marshal([]string{a, b})
	t.Setenv("LUGO_MCP_WORKSPACE_FOLDERS", string(folders))
	workspace, err := NewWorkspaceWithInitialOptions(b, "{}")
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, b)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.workspaceStatus(context.Background(), highLevelRequest(t, map[string]any{}))
	if err != nil {
		t.Fatalf("multi-root status: %v", err)
	}
	if result == nil || len(result.Content) == 0 {
		t.Fatal("missing status")
	}
}

func TestParityMultiRootStatusPathsAreUniqueAndReadable(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "primary")
	a := filepath.Join(base, "a", "duplicate")
	b := filepath.Join(base, "b", "duplicate")
	for dir, source := range map[string]string{root: "local primaryValue = 1\n", a: "local firstValue = 1\n", b: "local secondValue = 2\n"} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "main.lua"), []byte(source), 0600); err != nil {
			t.Fatal(err)
		}
	}
	folders, _ := json.Marshal([]string{root, a, b})
	t.Setenv("LUGO_MCP_WORKSPACE_FOLDERS", string(folders))
	workspace, err := NewWorkspaceWithInitialOptions(root, "{}")
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, root)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.workspaceStatus(context.Background(), highLevelRequest(t, map[string]any{}))
	if err != nil {
		t.Fatal(err)
	}
	var status struct {
		Documents []string `json:"documents"`
	}
	raw, _ := json.Marshal(result.StructuredContent)
	if err := json.Unmarshal(raw, &status); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, name := range status.Documents {
		if strings.HasSuffix(name, "main.lua") {
			if seen[name] {
				t.Fatalf("duplicate status path: %s", name)
			}
			seen[name] = true
			got, err := s.capability("textDocument/documentSymbol")(context.Background(), highLevelRequest(t, map[string]any{"path": name}))
			if err != nil {
				t.Fatalf("status path %q is not readable: %v", name, err)
			}
			if len(got.Content) == 0 {
				t.Fatalf("empty result for %s", name)
			}
		}
	}
	if len(seen) != 3 {
		t.Fatalf("expected 3 documents, got %v", seen)
	}
}

func TestParityApplyEditInDeclaredSecondaryRoot(t *testing.T) {
	base := t.TempDir()
	primary := filepath.Join(base, "primary")
	secondary := filepath.Join(base, "other")
	for _, dir := range []string{primary, secondary} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "main.lua"), []byte("return 1\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	folders, _ := json.Marshal([]string{primary, secondary})
	t.Setenv("LUGO_MCP_WORKSPACE_FOLDERS", string(folders))
	workspace, err := NewWorkspaceWithInitialOptions(primary, "{}")
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, primary)
	if err != nil {
		t.Fatal(err)
	}
	impl := mcp.NewServer(&mcp.Implementation{Name: "multiroot-edit", Version: "1"}, nil)
	s.registerTools(impl)
	ctx := context.Background()
	a, b := mcp.NewInMemoryTransports()
	if _, err := impl.Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, nil)
	session, err := client.Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	parityCall(t, session, "lugo_apply_workspace_edit", map[string]any{"edits": []any{map[string]any{"path": "@other/main.lua", "sourceHash": sourceHash([]byte("return 1\n")), "edits": []any{map[string]any{"range": map[string]any{"start": map[string]int{"line": 0, "character": 7}, "end": map[string]int{"line": 0, "character": 8}}, "newText": "2"}}}}})
	data, err := os.ReadFile(filepath.Join(secondary, "main.lua"))
	if err != nil || string(data) != "return 2\n" {
		t.Fatalf("secondary edit: %q (%v)", data, err)
	}
}

func TestParitySecondaryRootFileLifecycle(t *testing.T) {
	base := t.TempDir()
	primary := filepath.Join(base, "primary")
	other := filepath.Join(base, "other")
	for _, p := range []string{primary, other} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	folders, _ := json.Marshal([]string{primary, other})
	t.Setenv("LUGO_MCP_WORKSPACE_FOLDERS", string(folders))
	workspace, err := NewWorkspaceWithInitialOptions(primary, "{}")
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, primary)
	if err != nil {
		t.Fatal(err)
	}
	impl := mcp.NewServer(&mcp.Implementation{Name: "multiroot-files", Version: "1"}, nil)
	s.registerTools(impl)
	ctx := context.Background()
	a, b := mcp.NewInMemoryTransports()
	if _, err := impl.Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, nil)
	session, err := client.Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	parityCall(t, session, "lugo_create_file", map[string]any{"path": "@other/new.lua", "text": "return 1\n"})
	parityCall(t, session, "lugo_rename_file", map[string]any{"path": "@other/new.lua", "newPath": "@other/renamed.lua", "sourceHash": sourceHash([]byte("return 1\n"))})
	parityCall(t, session, "lugo_delete_file", map[string]any{"path": "@other/renamed.lua", "sourceHash": sourceHash([]byte("return 1\n"))})
	if _, err := os.Stat(filepath.Join(other, "renamed.lua")); !os.IsNotExist(err) {
		t.Fatalf("file not deleted: %v", err)
	}
}

func TestParityApplyMixedOpenAndSavedDocuments(t *testing.T) {
	s, root := paritySession(t, map[string]string{"open.lua": "return 1\n", "saved.lua": "return 2\n"})
	parityCall(t, s, "lugo_open_document", map[string]any{"path": "open.lua", "text": "return 1\n", "version": 1})
	edits := []any{}
	for _, f := range []struct {
		path, old, new string
		open           bool
	}{{"open.lua", "1", "3", true}, {"saved.lua", "2", "4", false}} {
		file := map[string]any{"path": f.path, "sourceHash": sourceHash([]byte("return " + f.old + "\n")), "edits": []any{map[string]any{"range": map[string]any{"start": map[string]int{"line": 0, "character": 7}, "end": map[string]int{"line": 0, "character": 8}}, "newText": f.new}}}
		if f.open {
			file["version"] = 1
		}
		edits = append(edits, file)
	}
	parityCall(t, s, "lugo_apply_workspace_edit", map[string]any{"edits": edits})
	saved, err := os.ReadFile(filepath.Join(root, "saved.lua"))
	if err != nil || string(saved) != "return 4\n" {
		t.Fatalf("saved document not updated: %q (%v)", saved, err)
	}
	disk, err := os.ReadFile(filepath.Join(root, "open.lua"))
	if err != nil || string(disk) != "return 1\n" {
		t.Fatalf("open document written to disk: %q (%v)", disk, err)
	}
}

func TestParityApplyMixedPrevalidationFailureAndRecovery(t *testing.T) {
	s, root := paritySession(t, map[string]string{"open.lua": "return 1\n", "saved.lua": "return 2\n"})
	parityCall(t, s, "lugo_open_document", map[string]any{"path": "open.lua", "text": "return 1\n", "version": 1})
	edit := func(path, old, replacement string, version *int) map[string]any {
		file := map[string]any{"path": path, "sourceHash": sourceHash([]byte("return " + old + "\n")), "edits": []any{map[string]any{"range": map[string]any{"start": map[string]int{"line": 0, "character": 7}, "end": map[string]int{"line": 0, "character": 8}}, "newText": replacement}}}
		if version != nil {
			file["version"] = *version
		}
		return file
	}
	version := 1
	args := map[string]any{"edits": []any{edit("open.lua", "1", "3", &version), edit("saved.lua", "2", "4", nil)}}
	stale := args["edits"].([]any)[1].(map[string]any)
	stale["sourceHash"] = "stale"
	if _, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "lugo_apply_workspace_edit", Arguments: args}); err == nil {
		t.Fatal("stale mixed edit unexpectedly applied")
	}
	disk, err := os.ReadFile(filepath.Join(root, "saved.lua"))
	if err != nil || string(disk) != "return 2\n" {
		t.Fatalf("prevalidation changed saved file: %q (%v)", disk, err)
	}
	parityCall(t, s, "lugo_apply_workspace_edit", map[string]any{"edits": []any{edit("open.lua", "1", "3", &version), edit("saved.lua", "2", "4", nil)}})
}

func TestApplyMixedEditFailureReportsChangedAndIndeterminateFiles(t *testing.T) {
	err := applyMixedEditFailure([]string{"open.lua", "saved-a.lua"}, "saved-b.lua", fmt.Errorf("outcome indeterminate: write timed out"))
	for _, want := range []string{"saved-b.lua", "outcome indeterminate", "files changed: open.lua, saved-a.lua", "multi-file edits are not atomic"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not report %q", err, want)
		}
	}
}

func TestParityMultiRootImportsSecondaryUnsavedBuffer(t *testing.T) {
	base := t.TempDir()
	primary := filepath.Join(base, "primary")
	other := filepath.Join(base, "other")
	for _, p := range []string{primary, other} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "main.lua"), []byte("local saved = 1\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dirs := map[string]string{}
	for _, root := range []string{primary, other} {
		dir := filepath.Join(base, "sync-"+filepath.Base(root))
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		dirs[root] = dir
		snapshot := map[string]any{"format": "lugo-vscode-sync-v1", "root": root, "revision": 1, "files": map[string]any{"main.lua": map[string]any{"version": 1, "text": "local unsaved_" + filepath.Base(root) + " = 1\n"}}}
		raw, _ := json.Marshal(snapshot)
		if err := os.WriteFile(filepath.Join(dir, "snapshot.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	folders, _ := json.Marshal([]string{primary, other})
	t.Setenv("LUGO_MCP_WORKSPACE_FOLDERS", string(folders))
	syncDirs, _ := json.Marshal(dirs)
	t.Setenv("LUGO_MCP_SYNC_DIRS", string(syncDirs))
	t.Setenv("LUGO_MCP_SYNC_DIR", dirs[primary])
	workspace, err := NewWorkspaceWithInitialOptions(primary, "{}")
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, primary)
	if err != nil {
		t.Fatal(err)
	}
	impl := mcp.NewServer(&mcp.Implementation{Name: "multiroot-snapshot", Version: "1"}, nil)
	s.registerTools(impl)
	ctx := context.Background()
	a, b := mcp.NewInMemoryTransports()
	if _, err := impl.Connect(ctx, a, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, nil)
	session, err := client.Connect(ctx, b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	got := parityCall(t, session, "lugo_document_symbols", map[string]any{"path": "@other/main.lua"})
	if !strings.Contains(got, "unsaved_other") {
		t.Fatalf("secondary unsaved buffer not synchronized: %s", got)
	}
}

func TestParityEditNewUnsavedDocument(t *testing.T) {
	s, root := paritySession(t, map[string]string{"main.lua": "return 1\n"})
	source := "local fresh = 1\nreturn fresh\n"
	parityCall(t, s, "lugo_open_document", map[string]any{"path": "new.lua", "text": source, "version": 1})
	parityCall(t, s, "lugo_apply_workspace_edit", map[string]any{"edits": []any{map[string]any{"path": "new.lua", "sourceHash": sourceHash([]byte(source)), "version": 1, "edits": []any{map[string]any{"range": map[string]any{"start": map[string]int{"line": 0, "character": 6}, "end": map[string]int{"line": 0, "character": 11}}, "newText": "changed"}}}}})
	got := parityCall(t, s, "lugo_document_symbols", map[string]any{"path": "new.lua"})
	if !strings.Contains(got, "changed") {
		t.Fatalf("overlay not edited: %s", got)
	}
	if _, err := os.Stat(filepath.Join(root, "new.lua")); !os.IsNotExist(err) {
		t.Fatalf("unsaved buffer written to disk: %v", err)
	}
}

func TestParityASTEditOperations(t *testing.T) {
	for _, tc := range []struct{ operation, text, want string }{{"replace", "2", "return 2\n"}, {"delete", "", "return \n"}, {"insertBefore", "-", "return -1\n"}, {"insertAfter", " + 2", "return 1 + 2\n"}} {
		t.Run(tc.operation, func(t *testing.T) {
			s, _ := paritySession(t, map[string]string{"main.lua": "return 1\n"})
			inspected := parityCall(t, s, "lugo_ast_inspect", map[string]any{"path": "main.lua", "line": 0, "character": 7})
			var snapshot struct {
				SourceHash string `json:"sourceHash"`
				Node       struct {
					ID uint32 `json:"id"`
				} `json:"node"`
			}
			if err := json.Unmarshal([]byte(inspected), &snapshot); err != nil || snapshot.Node.ID == 0 {
				t.Fatalf("snapshot: %s (%v)", inspected, err)
			}
			result := parityCall(t, s, "lugo_ast_edit", map[string]any{"path": "main.lua", "sourceHash": snapshot.SourceHash, "operations": []any{map[string]any{"nodeId": snapshot.Node.ID, "operation": tc.operation, "text": tc.text}}})
			var got struct {
				Files []struct {
					Preview string `json:"preview"`
				} `json:"files"`
			}
			if err := json.Unmarshal([]byte(result), &got); err != nil || len(got.Files) != 1 || got.Files[0].Preview != tc.want {
				t.Fatalf("preview: %s (%v), want %q", result, err, tc.want)
			}
		})
	}
}

func TestParityUntitledDocumentProgrammaticEditing(t *testing.T) {
	s, _ := paritySession(t, map[string]string{"main.lua": "return 1\n"})
	uri := "untitled:Untitled-1"
	source := "local tempName = 1\nreturn tempName\n"
	parityCall(t, s, "lugo_open_document", map[string]any{"path": uri, "text": source, "version": 1})
	got := parityCall(t, s, "lugo_document_symbols", map[string]any{"path": uri})
	if !strings.Contains(got, "tempName") {
		t.Fatalf("untitled symbols: %s", got)
	}
	parityCall(t, s, "lugo_apply_workspace_edit", map[string]any{"edits": []any{map[string]any{"path": uri, "sourceHash": sourceHash([]byte(source)), "version": 1, "edits": []any{map[string]any{"range": map[string]any{"start": map[string]int{"line": 0, "character": 6}, "end": map[string]int{"line": 0, "character": 14}}, "newText": "newName"}}}}})
	got = parityCall(t, s, "lugo_document_symbols", map[string]any{"path": uri})
	if !strings.Contains(got, "newName") {
		t.Fatalf("untitled edit: %s", got)
	}
	parityCall(t, s, "lugo_close_document", map[string]any{"path": uri})
}
