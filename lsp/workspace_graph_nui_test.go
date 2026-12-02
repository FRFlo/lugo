package lsp

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestGraphNUILiteralCallbacks(t *testing.T) {
	source := `<!-- <script>fetch('https://fake/comment')</script> -->
<script>
fetch('https://receiver/save', {method:'POST'});
$.post('http://other/close', '{}');
fetch('https://' + 'receiver' + '/concat');
const callback = 'https://receiver/constant'; fetch(callback);
fetch('https://receiver/' + action);
fetch('https://example.com/api');
// fetch('https://fake/comment')
</script>`
	want := []graphNUIFact{{resource: "receiver", path: "/save"}, {resource: "other", path: "/close"}, {resource: "receiver", path: "/concat"}, {resource: "receiver", path: "/constant"}}
	got := graphNUIScripts(source, true)
	for i := range got {
		got[i].start = 0
		got[i].end = 0
	}
	if !slices.Equal(got, want) {
		t.Fatalf("NUI calls = %#v, want %#v", got, want)
	}
}

func TestWorkspaceGraphDeclaredNUI(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	for _, name := range []string{"sender/ui", "receiver"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(name)), 0755); err != nil {
			t.Fatal(err)
		}
	}
	addFiveMTestDocument(t, s, filepath.Join(root, "sender", "fxmanifest.lua"), "ui_page 'ui/index.html'\nfiles { 'ui/*.js', 'ui/*.vue', 'ui/*.tsx' }\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "receiver", "fxmanifest.lua"), "fx_version 'cerulean'\n")
	files := map[string]string{"sender/ui/index.html": `<!-- 😀 -->
<script>fetch('https://receiver/save')</script>`, "sender/ui/app.js": `/* 😀 */ $.post('https://receiver/close', '{}')`, "sender/ui/component.vue": `<template>fetch('https://receiver/not-a-script')</template><script setup>fetch('https://receiver/from-vue')</script>`,
		"sender/ui/component.tsx": `fetch('https://receiver/from-tsx')`,
		"sender/ignored.js":       `fetch('https://receiver/not-declared')`}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	from, to := s.pathToURI(filepath.Join(root, "sender")), s.pathToURI(filepath.Join(root, "receiver"))
	got := s.workspaceResourceGraph(nil)
	for _, want := range []workspaceGraphEdge{{from, to, "nui", "/save"}, {from, to, "nui", "/close"}, {from, to, "nui", "/from-vue"}, {from, to, "nui", "/from-tsx"}} {
		if !slices.Contains(got.Edges, want) {
			t.Errorf("missing %#v in %#v", want, got.Edges)
		}
	}
	for i, edge := range got.Edges {
		if edge.From != from || edge.To != to || edge.Kind != "nui" || (edge.Detail != "/save" && edge.Detail != "/close") {
			continue
		}
		wantFile, wantLine, wantColumn := "ui/index.html", uint32(1), uint32(8)
		if edge.Detail == "/close" {
			wantFile, wantLine, wantColumn = "ui/app.js", 0, 11
		}
		loc, ok := got.Locations[i]
		if !ok || loc.URI != s.pathToURI(filepath.Join(root, "sender", filepath.FromSlash(wantFile))) || loc.Range.Start.Line != wantLine || loc.Range.Start.Character != wantColumn {
			t.Errorf("source for %s = %#v", edge.Detail, loc)
		}
	}
	if slices.Contains(got.Edges, workspaceGraphEdge{from, to, "nui", "/not-a-script"}) {
		t.Error("scanned Vue template as executable script")
	}
	if slices.Contains(got.Edges, workspaceGraphEdge{from, to, "nui", "/not-declared"}) {
		t.Error("scanned UI file not declared in manifest")
	}
}

func TestWorkspaceGraphUsesUnsavedNUI(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	if err := os.MkdirAll(filepath.Join(root, "sender"), 0755); err != nil {
		t.Fatal(err)
	}
	addFiveMTestDocument(t, s, filepath.Join(root, "sender", "fxmanifest.lua"), "ui_page 'index.html'\nfiles { '*.js' }\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "receiver", "fxmanifest.lua"), "fx_version 'cerulean'\n")
	path := filepath.Join(root, "sender", "index.html")
	if err := os.WriteFile(path, []byte(`<script>fetch('https://receiver/saved')</script>`), 0644); err != nil {
		t.Fatal(err)
	}
	graph := s.workspaceResourceGraph(map[string]string{path: `<script>fetch('https://receiver/dirty')</script>`, filepath.Join(root, "sender", "new.js"): `fetch('https://receiver/new')`})
	from, to := s.pathToURI(filepath.Join(root, "sender")), s.pathToURI(filepath.Join(root, "receiver"))
	if !slices.Contains(graph.Edges, workspaceGraphEdge{from, to, "nui", "/dirty"}) || !slices.Contains(graph.Edges, workspaceGraphEdge{from, to, "nui", "/new"}) || slices.Contains(graph.Edges, workspaceGraphEdge{from, to, "nui", "/saved"}) {
		t.Fatalf("unsaved UI not reflected: %#v", graph.Edges)
	}
}

func TestGraphNUIParentResourceTemplate(t *testing.T) {
	source := "fetch(`https://${GetParentResourceName()}/save`, {method:'POST'}); $.post('https://' + GetParentResourceName() + '/close', '{}'); fetch(`https://${other}/ignored`)"
	got := graphNUIFacts(source)
	if len(got) != 2 || got[0].resource != "" || got[0].path != "/save" || got[1].resource != "" || got[1].path != "/close" {
		t.Fatalf("parent callback = %#v", got)
	}
	s, root := newFiveMProfileTestServer(t)
	if err := os.MkdirAll(filepath.Join(root, "sender"), 0755); err != nil {
		t.Fatal(err)
	}
	addFiveMTestDocument(t, s, filepath.Join(root, "sender", "fxmanifest.lua"), "ui_page 'index.html'\n")
	path := filepath.Join(root, "sender", "index.html")
	if err := os.WriteFile(path, []byte("<script>"+source+"</script>"), 0644); err != nil {
		t.Fatal(err)
	}
	uri := s.pathToURI(filepath.Join(root, "sender"))
	if graph := s.workspaceResourceGraph(nil); !slices.Contains(graph.Edges, workspaceGraphEdge{uri, uri, "nui", "/save"}) {
		t.Fatalf("parent resource link absent: %#v", graph.Edges)
	}
}
