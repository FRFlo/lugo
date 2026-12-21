package mcpserver

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The reader of the server console resolves paths: FXServer freezes while its
// output is not read.
func TestResolvingAPathNeverWaitsForTheIndex(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{"fxmanifest.lua": "fx_version 'cerulean'\ngame 'gta5'\nserver_script 's.lua'\n", "s.lua": "RegisterNetEvent('a')\n"} {
		file := filepath.Join(root, "garage", name)
		_ = os.MkdirAll(filepath.Dir(file), 0o755)
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	workspace, err := NewWorkspaceWithInitialOptions(root, "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(workspace, root)
	if err != nil {
		t.Fatal(err)
	}
	w := newLiveWorkspace(s)
	if got := w.Resolve("@garage/s.lua:3"); got != "garage/s.lua" {
		t.Fatalf("resolved %q", got)
	}
	if len(w.Symbols()) == 0 || w.ResourceOf("garage/s.lua") != "garage" {
		t.Fatalf("symbols %v", w.Symbols())
	}
	w.paths = viewAge{} // stale
	s.workspaceMu.Lock()
	defer s.workspaceMu.Unlock()
	w.symbolsMu.Lock() // contracts are being read
	defer w.symbolsMu.Unlock()
	done := make(chan string, 1)
	go func() { done <- w.Resolve("@garage/s.lua") }()
	select {
	case got := <-done:
		if got != "garage/s.lua" {
			t.Fatalf("resolved %q from the previous view", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("blocked by the index")
	}
}
