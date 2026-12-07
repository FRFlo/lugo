package lsp

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWorkspaceGraphForeignConvars(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	for _, resource := range []string{"js", "cs"} {
		if err := os.MkdirAll(filepath.Join(root, resource), 0755); err != nil {
			t.Fatal(err)
		}
	}
	addFiveMTestDocument(t, s, filepath.Join(root, "js", "fxmanifest.lua"), "server_script 'main.js'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "cs", "fxmanifest.lua"), "server_script 'main.cs'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "lua", "fxmanifest.lua"), "server_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "lua", "main.lua"), "GetConvar('js:write', '')\nSetConvar('lua:write', 'x')\nGetConvar('cs:write', '')\n")
	js := `SetConvar('js:write', 'x'); GetConvarInt('lua:write', 0); GetConvar('cs:write', '');
// SetConvar('fake:comment', 'x');
obj.SetConvar('fake:member', 'x'); SetConvar('dynamic:' + suffix, 'x');`
	cs := `API.SetConvarReplicated("cs:write", "x"); API.GetConvarBool("lua:write", false); API.GetConvar("js:write", "");`
	for path, source := range map[string]string{"js/main.js": js, "cs/main.cs": cs} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(path)), []byte(source), 0644); err != nil {
			t.Fatal(err)
		}
	}
	graph := s.workspaceResourceGraph(nil)
	jsRoot, csRoot, luaRoot := s.pathToURI(filepath.Join(root, "js")), s.pathToURI(filepath.Join(root, "cs")), s.pathToURI(filepath.Join(root, "lua"))
	for _, want := range []workspaceGraphEdge{{jsRoot, luaRoot, "convar", "js:write"}, {jsRoot, csRoot, "convar", "js:write"}, {csRoot, luaRoot, "convar", "cs:write"}, {csRoot, jsRoot, "convar", "cs:write"}, {luaRoot, jsRoot, "convar", "lua:write"}, {luaRoot, csRoot, "convar", "lua:write"}} {
		index := slices.Index(graph.Edges, want)
		if index < 0 {
			t.Errorf("missing convar relation %#v", want)
			continue
		}
		if graph.Locations[index].URI == "" {
			t.Errorf("missing source location for %#v", want)
		}
	}
	for _, edge := range graph.Edges {
		if edge.Detail == "fake:comment" || edge.Detail == "fake:member" || edge.Detail == "dynamic:" {
			t.Errorf("unexpected convar relation %#v", edge)
		}
	}
}

func TestWorkspaceGraphForeignConvarFacts(t *testing.T) {
	source := `SetConvar('set', 'x'); API.GetConvarBool('get', false);
obj.SetConvar('member', 'x'); SetConvar('dynamic:' + suffix, 'x');
const text = "GetConvar('string', '')"; // GetConvar('comment', '')`
	facts := graphForeignFacts(source)
	for i := range facts {
		facts[i].start, facts[i].end = 0, 0
	}
	want := []graphForeignFact{{kind: "convarWrite", name: "set"}, {kind: "convarRead", name: "get"}}
	if !slices.Equal(facts, want) {
		t.Fatalf("convar facts = %#v, want %#v", facts, want)
	}
}
