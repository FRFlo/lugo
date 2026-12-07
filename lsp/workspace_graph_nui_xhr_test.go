package lsp

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWorkspaceGraphNUIXHR(t *testing.T) {
	source := `
const request = new XMLHttpRequest();
request.open('POST', 'https://receiver/save', true);
request.setRequestHeader('Content-Type', 'application/json'); request.send('{}');
const parent = new XMLHttpRequest(); parent.open('POST', 'https://' + GetParentResourceName() + '/close'); parent.send();
const dynamic = new XMLHttpRequest(); dynamic.open('POST', url); dynamic.send();
const replaced = new XMLHttpRequest(); replaced = factory(); replaced.open('POST', 'https://fake/reassigned');
const overridden = new XMLHttpRequest(); overridden.open = fake; overridden.open('POST', 'https://fake/overridden');
other.open('POST', 'https://fake/other');
`
	facts := graphNUIFacts(source)
	for i := range facts {
		facts[i].start, facts[i].end = 0, 0
	}
	want := []graphNUIFact{{resource: "receiver", path: "/save"}, {path: "/close"}}
	if !slices.Equal(facts, want) {
		t.Fatalf("XHR facts = %#v, want %#v", facts, want)
	}
}

func TestWorkspaceGraphDeclaredNUIXHR(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	ui := filepath.Join(root, "sender")
	if err := os.MkdirAll(ui, 0755); err != nil {
		t.Fatal(err)
	}
	addFiveMTestDocument(t, s, filepath.Join(ui, "fxmanifest.lua"), "ui_page 'index.html'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "receiver", "fxmanifest.lua"), "fx_version 'cerulean'\n")
	path := filepath.Join(ui, "index.html")
	if err := os.WriteFile(path, []byte(`<script>const req = new XMLHttpRequest(); req.open('POST', 'https://receiver/save'); req.send();</script>`), 0644); err != nil {
		t.Fatal(err)
	}
	graph := s.workspaceResourceGraph(nil)
	want := workspaceGraphEdge{s.pathToURI(ui), s.pathToURI(filepath.Join(root, "receiver")), "nui", "/save"}
	index := slices.Index(graph.Edges, want)
	if index < 0 || graph.Locations[index].URI != s.pathToURI(path) {
		t.Fatalf("missing XHR relation or source: %#v", graph.Edges)
	}
}

func TestWorkspaceGraphNUIXHRRejectsShadowingAndAliases(t *testing.T) {
	cases := []string{
		`const XMLHttpRequest = Fake; const req = new XMLHttpRequest(); req.open('POST', 'https://fake/constructor');`,
		`const req = new XMLHttpRequest(); const alias = req; req.open('POST', 'https://fake/alias');`,
		`const req = new XMLHttpRequest(); function f(req) { req.open('POST', 'https://fake/shadow'); }`,
	}
	for _, source := range cases {
		if got := graphNUIFacts(source); len(got) != 0 {
			t.Errorf("unexpected XHR fact for %q: %#v", source, got)
		}
	}
}
