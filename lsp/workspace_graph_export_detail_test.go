package lsp

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWorkspaceGraphExportMembers(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	addFiveMTestDocument(t, s, filepath.Join(root, "provider", "fxmanifest.lua"), "server_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "lua", "fxmanifest.lua"), "server_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "lua", "main.lua"), "exports.provider:ping()\nexports['provider']['other']()\nexports.provider[dynamic]()\n")
	jsDir := filepath.Join(root, "js")
	if err := os.MkdirAll(jsDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jsDir, "main.js"), []byte("exports.provider.first(); exports['provider']['second']();\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jsDir, "main.cs"), []byte("Exports[\"provider\"][\"third\"].Invoke();\n"), 0644); err != nil {
		t.Fatal(err)
	}
	addFiveMTestDocument(t, s, filepath.Join(jsDir, "fxmanifest.lua"), "server_script 'main.js'\nserver_script 'main.cs'\n")
	graph := s.workspaceResourceGraph(nil)
	provider := s.pathToURI(filepath.Join(root, "provider"))
	for _, test := range []struct{ resource, member string }{{"lua", "ping"}, {"lua", "other"}, {"js", "first"}, {"js", "second"}, {"js", "third"}} {
		edge := workspaceGraphEdge{s.pathToURI(filepath.Join(root, test.resource)), provider, "export", "provider:" + test.member}
		index := slices.Index(graph.Edges, edge)
		if index < 0 {
			t.Errorf("missing export member %#v", edge)
		} else if graph.Locations[index].URI == "" {
			t.Errorf("missing source for %#v", edge)
		}
	}
	if slices.Contains(graph.Edges, workspaceGraphEdge{s.pathToURI(filepath.Join(root, "lua")), provider, "export", "provider:dynamic"}) {
		t.Error("dynamic member name was treated as a literal")
	}
}
