package lsp

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestWorkspaceGraphLuaConvarsIgnoreNonCalls(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	addFiveMTestDocument(t, s, filepath.Join(root, "writer", "fxmanifest.lua"), "server_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "reader", "fxmanifest.lua"), "server_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "writer", "main.lua"), `
SetConvar('real', 'x')
local key = 'const:' .. 'name'
SetConvar(key, 'x')
-- SetConvar('comment', 'x')
local text = "SetConvar('string', 'x')"
local SetConvar = function() end
SetConvar('shadowed', 'x')
`)
	addFiveMTestDocument(t, s, filepath.Join(root, "reader", "main.lua"), `
GetConvar('real', '')
GetConvar('const:name', '')
GetConvar('comment', '')
GetConvar('string', '')
GetConvar('shadowed', '')
`)
	from, to := s.pathToURI(filepath.Join(root, "writer")), s.pathToURI(filepath.Join(root, "reader"))
	graph := s.workspaceResourceGraph(nil)
	if !slices.Contains(graph.Edges, workspaceGraphEdge{from, to, "convar", "real"}) {
		t.Fatal("real convar link missing")
	}
	if !slices.Contains(graph.Edges, workspaceGraphEdge{from, to, "convar", "const:name"}) {
		t.Fatal("statically resolved convar link missing")
	}
	for _, name := range []string{"comment", "string", "shadowed"} {
		if slices.Contains(graph.Edges, workspaceGraphEdge{from, to, "convar", name}) {
			t.Errorf("non-native call produced convar relation %q", name)
		}
	}
}
