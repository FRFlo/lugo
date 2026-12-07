package lsp

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestWorkspaceGraphNUIAjax(t *testing.T) {
	source := `
$.ajax({type: 'POST', url: 'https://receiver/save', data: '{}'});
jQuery.ajax({"url": 'https://' + GetParentResourceName() + '/close'});
$.ajax({data: {url: 'https://fake/nested'}});
$.ajax({url: 'https://example.com/api'});
$.ajax({url: 'https://receiver/' + action});
other.ajax({url: 'https://fake/unrelated'});
$.ajax({url: 'https://fake/first', url: 'https://receiver/second'});
$.ajax({url: 'https://fake/spread', ...options});
$.ajax({url: 'https://fake/computed', [key]: value});
$.ajax({url: 'https://fake/shorthand', url});
`
	facts := graphNUIFacts(source)
	for i := range facts {
		facts[i].start, facts[i].end = 0, 0
	}
	want := []graphNUIFact{{resource: "receiver", path: "/save"}, {path: "/close"}}
	if !slices.Equal(facts, want) {
		t.Fatalf("AJAX facts = %#v, want %#v", facts, want)
	}
}

func TestWorkspaceGraphDeclaredNUIAjax(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	ui := filepath.Join(root, "sender")
	if err := os.MkdirAll(ui, 0755); err != nil {
		t.Fatal(err)
	}
	addFiveMTestDocument(t, s, filepath.Join(ui, "fxmanifest.lua"), "ui_page 'index.html'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "receiver", "fxmanifest.lua"), "fx_version 'cerulean'\n")
	path := filepath.Join(ui, "index.html")
	if err := os.WriteFile(path, []byte(`<script>$.ajax({url:'https://receiver/save'});</script>`), 0644); err != nil {
		t.Fatal(err)
	}
	graph := s.workspaceResourceGraph(nil)
	want := workspaceGraphEdge{s.pathToURI(ui), s.pathToURI(filepath.Join(root, "receiver")), "nui", "/save"}
	index := slices.Index(graph.Edges, want)
	if index < 0 || graph.Locations[index].URI != s.pathToURI(path) {
		t.Fatalf("missing AJAX relation or source: %#v", graph.Edges)
	}
}

func TestWorkspaceGraphNUIAjaxRejectsURLAccessor(t *testing.T) {
	for _, source := range []string{
		`$.ajax({url: 'https://fake/old', get url() { return dynamic; }});`,
		`$.ajax({url: 'https://fake/old', set url(value) {}});`,
	} {
		if got := graphNUIFacts(source); len(got) != 0 {
			t.Errorf("accessor can replace URL: %q => %#v", source, got)
		}
	}
}
