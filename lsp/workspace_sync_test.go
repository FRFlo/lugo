package lsp

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestDidChangeUsesLastFullSyncContentChange(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	s := h.server
	s.IsIndexing = false
	uri := s.pathToURI(filepath.Join(h.root, "file.lua"))
	s.OpenFiles[uri] = true
	s.documentVersions[uri] = 1
	s.updateDocument(uri, []byte("local original = 1\n"))

	params, err := json.Marshal(DidChangeTextDocumentParams{
		TextDocument: VersionedTextDocumentIdentifier{URI: uri, Version: 2},
		ContentChanges: []TextDocumentContentChangeEvent{
			{Text: "local intermediate = 2\n"},
			{Text: "local final = 3\n"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.handleDidChange(Request{Params: params})

	got := string(s.Documents[uri].Tree.Source)
	if want := "local final = 3\n"; got != want {
		t.Fatalf("document source = %q, want %q", got, want)
	}
}
