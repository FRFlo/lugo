package lsp

import (
	"encoding/json"
	"testing"
)

func TestHoverContentNegotiatesClientFormat(t *testing.T) {
	tests := []struct {
		name       string
		capability string
		wantKind   string
		wantValue  string
	}{
		{name: "minimal client defaults to plaintext", capability: `{}`, wantKind: "plaintext", wantValue: "function foo()\n"},
		{name: "markdown supported", capability: `{"textDocument":{"hover":{"contentFormat":["markdown","plaintext"]}}}`, wantKind: "markdown", wantValue: "```lua\nfunction foo()\n```"},
		{name: "plaintext only", capability: `{"textDocument":{"hover":{"contentFormat":["plaintext"]}}}`, wantKind: "plaintext", wantValue: "function foo()\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var caps ClientCapabilities
			if err := json.Unmarshal([]byte(tt.capability), &caps); err != nil {
				t.Fatal(err)
			}
			s := NewServer("test")
			s.applyClientCapabilities(&caps)
			got := s.hoverContent("```lua\nfunction foo()\n```")
			if got.Kind != tt.wantKind || got.Value != tt.wantValue {
				t.Fatalf("hoverContent() = %#v, want kind %q and value %q", got, tt.wantKind, tt.wantValue)
			}
		})
	}
}

func TestCompletionDocumentationHonorsClientFormat(t *testing.T) {
	var caps ClientCapabilities
	if err := json.Unmarshal([]byte(`{"textDocument":{"completion":{"completionItem":{"documentationFormat":["plaintext"]}}}}`), &caps); err != nil {
		t.Fatal(err)
	}
	s := NewServer("test")
	s.applyClientCapabilities(&caps)
	got := s.completionContent("**API**: `foo`")
	if got.Kind != "plaintext" || got.Value != "API: foo" {
		t.Fatalf("completionContent() = %#v, want plaintext API: foo", got)
	}
}
