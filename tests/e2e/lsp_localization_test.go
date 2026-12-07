package e2e

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLSPProcessFrenchDiagnostics(t *testing.T) {
	binary := binaryEnv(t, "LUGO_BIN")
	for _, tc := range []struct{ locale, want string }{
		{"fr-CA", "'end' attendu"},
		{"de", "expected 'end'"},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			root := t.TempDir()
			p := startProcess(t, binary)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			p.send(t, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
				"processId": nil, "rootUri": fileURI(root), "locale": tc.locale, "capabilities": map[string]any{},
			}})
			if response := p.response(t, ctx, 1); response["error"] != nil {
				t.Fatalf("initialize: %v", response["error"])
			}
			p.send(t, map[string]any{"jsonrpc": "2.0", "method": "initialized", "params": map[string]any{}})
			uri := fileURI(filepath.Join(root, "main.lua"))
			p.send(t, map[string]any{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": map[string]any{
				"textDocument": map[string]any{"uri": uri, "languageId": "lua", "version": 1, "text": "if true then\n"},
			}})
			diagnostics := p.notification(t, ctx, "textDocument/publishDiagnostics", uri)
			if !strings.Contains(string(mustJSON(diagnostics["params"])), tc.want) {
				t.Fatalf("diagnostic missing %q: %v", tc.want, diagnostics)
			}
		})
	}
}
