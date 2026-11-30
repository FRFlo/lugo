package lsp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMCPSetWorkspaceFoldersIndexesOnlyDeclaredRootsAndCanRemoveThem(t *testing.T) {
	primary := t.TempDir()
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(primary, "main.lua"), []byte("local main = true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "shared.lua"), []byte("local shared = true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	server, err := NewMCPWorkspace(primary)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := server.Documents[server.pathToURI(filepath.Join(other, "shared.lua"))]; ok {
		t.Fatal("undeclared folder was indexed")
	}
	if err := server.MCPSetWorkspaceFolders([]string{other, other}); err != nil {
		t.Fatal(err)
	}
	if _, ok := server.Documents[server.pathToURI(filepath.Join(other, "shared.lua"))]; !ok {
		t.Fatal("declared folder was not indexed")
	}
	if len(server.WorkspaceFolders) != 2 {
		t.Fatalf("workspace folders = %v, want primary plus one deduplicated root", server.WorkspaceFolders)
	}
	if err := server.MCPSetWorkspaceFolders(nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := server.Documents[server.pathToURI(filepath.Join(other, "shared.lua"))]; ok {
		t.Fatal("removed folder remained indexed")
	}
	if len(server.WorkspaceFolders) != 1 {
		t.Fatalf("workspace folders after removal = %v, want primary only", server.WorkspaceFolders)
	}
}

func TestMCPSetWorkspaceFoldersRejectsMissingAndNonDirectoryRoots(t *testing.T) {
	primary := t.TempDir()
	server, err := NewMCPWorkspace(primary)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "file.lua")
	if err := os.WriteFile(file, []byte("return true"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{filepath.Join(t.TempDir(), "missing"), file} {
		if err := server.MCPSetWorkspaceFolders([]string{candidate}); err == nil {
			t.Fatalf("MCPSetWorkspaceFolders(%q) succeeded", candidate)
		}
		if len(server.WorkspaceFolders) != 1 {
			t.Fatalf("invalid update changed workspace folders: %v", server.WorkspaceFolders)
		}
	}
}
