package lsp

import (
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"testing"

	"github.com/coalaura/plain"
)

func TestWorkspaceResourceGraphRelations(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	addFiveMTestDocument(t, s, filepath.Join(root, "provider", "fxmanifest.lua"), "fx_version 'cerulean'\nprovide 'alias'\nserver_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "consumer", "fxmanifest.lua"), "fx_version 'cerulean'\ndependency 'alias'\nshared_script '@provider/shared.lua'\nserver_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "consumer", "main.lua"), "exports.provider:ping()\nexports[ [[provider]] ]:other()\nGetResourceState('provider')\nlocal resource = 'provider'\nLoadResourceFile(resource, 'file')\nTriggerEvent('hello')\nSetConvar('shared', 'x')\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "provider", "main.lua"), "AddEventHandler('hello', function() end)\nGetConvar('shared', '')\n")
	from, to := s.pathToURI(filepath.Join(root, "consumer")), s.pathToURI(filepath.Join(root, "provider"))
	got := s.workspaceResourceGraph(nil)
	for _, want := range []workspaceGraphEdge{{from, to, "dependency", "alias"}, {from, to, "include", "@provider/shared.lua"}, {from, to, "export", "provider"}, {from, to, "event", "hello"}, {from, to, "convar", "shared"}, {from, to, "resource", "GetResourceState"}, {from, to, "resource", "LoadResourceFile"}} {
		found := false
		for _, edge := range got.Edges {
			if edge == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing %#v in %#v", want, got.Edges)
		}
	}
	for i, edge := range got.Edges {
		if edge.From != from || edge.To != to {
			continue
		}
		wantPath := filepath.Join(root, "consumer", "main.lua")
		if edge.Kind == "dependency" || edge.Kind == "include" {
			wantPath = filepath.Join(root, "consumer", "fxmanifest.lua")
		}
		if loc, ok := got.Locations[i]; !ok || loc.URI != s.pathToURI(wantPath) {
			t.Errorf("source for %#v = %#v, want %s", edge, loc, wantPath)
		}
	}
}

func TestWorkspaceResourceGraphResourceCalls(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	addFiveMTestDocument(t, s, filepath.Join(root, "consumer", "fxmanifest.lua"), "server_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "consumer", "main.lua"), `
exports[ [[bracket-target]] ]:run()
GetResourceState('literal-target')
local name = 'constant-target'
exports[name]:run()
LoadResourceFile(name, 'config.json')
local GetResourceState = function() end
GetResourceState('shadowed-target')
`)
	from := s.pathToURI(filepath.Join(root, "consumer"))
	got := s.workspaceResourceGraph(nil)
	for _, want := range []workspaceGraphEdge{
		{from, "missing:bracket-target", "export", "bracket-target"},
		{from, "missing:literal-target", "resource", "GetResourceState"},
		{from, "missing:constant-target", "resource", "LoadResourceFile"},
		{from, "missing:constant-target", "export", "constant-target"},
	} {
		found := false
		for _, edge := range got.Edges {
			if edge == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing %#v in %#v", want, got.Edges)
		}
	}
	for _, node := range got.Nodes {
		if node.Name == "shadowed-target" {
			t.Error("local function was treated as a FiveM native")
		}
	}
}

func TestWorkspaceResourceGraphResolvedModule(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	addFiveMTestDocument(t, s, filepath.Join(root, "provider", "fxmanifest.lua"), "server_script 'module.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "consumer", "fxmanifest.lua"), "server_script 'main.lua'\n")
	provider := addFiveMTestDocument(t, s, filepath.Join(root, "provider", "module.lua"), "return {}\n")
	provider.ModuleName = "provider.module"
	addFiveMTestDocument(t, s, filepath.Join(root, "consumer", "main.lua"), "require('provider.module')\n")
	from, to := s.pathToURI(filepath.Join(root, "consumer")), s.pathToURI(filepath.Join(root, "provider"))
	for _, edge := range s.workspaceResourceGraph(nil).Edges {
		if edge == (workspaceGraphEdge{from, to, "require", "provider.module"}) {
			return
		}
	}
	t.Fatal("resolved require across resources was not included")
}

func TestWorkspaceResourceGraphRequest(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	s.Log = plain.New(plain.WithTarget(io.Discard))
	addFiveMTestDocument(t, s, filepath.Join(root, "consumer", "fxmanifest.lua"), "dependency 'missing'\n")
	raw, err := s.MCPRequest("lugo/resourceGraph", nil)
	if err != nil {
		t.Fatal(err)
	}
	var got workspaceGraph
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Nodes) != 2 || len(got.Edges) != 1 || got.Edges[0].To != "missing:missing" {
		t.Fatalf("unexpected graph response: %s", raw)
	}
}

func TestWorkspaceResourceGraphRespectsEventEnvironments(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	addFiveMTestDocument(t, s, filepath.Join(root, "source", "fxmanifest.lua"), "client_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "server", "fxmanifest.lua"), "server_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "client", "fxmanifest.lua"), "client_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "source", "main.lua"), "TriggerServerEvent('shared:name')\nRegisterNetEvent('back:name', function() end)\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "server", "main.lua"), "RegisterNetEvent('shared:name', function() end)\nRegisterNetEvent('back:name', function() end)\nTriggerClientEvent('back:name', -1)\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "client", "main.lua"), "RegisterNetEvent('shared:name', function() end)\nRegisterNetEvent('back:name', function() end)\n")
	source, server, client := s.pathToURI(filepath.Join(root, "source")), s.pathToURI(filepath.Join(root, "server")), s.pathToURI(filepath.Join(root, "client"))
	graph := s.workspaceResourceGraph(nil)
	if !slices.Contains(graph.Edges, workspaceGraphEdge{source, server, "event", "shared:name"}) {
		t.Fatal("client-to-server event missing")
	}
	if slices.Contains(graph.Edges, workspaceGraphEdge{source, client, "event", "shared:name"}) {
		t.Fatal("client handler cannot receive a server event")
	}
	if !slices.Contains(graph.Edges, workspaceGraphEdge{server, client, "event", "back:name"}) {
		t.Fatal("server-to-client event missing")
	}
	if slices.Contains(graph.Edges, workspaceGraphEdge{server, server, "event", "back:name"}) {
		t.Fatal("server handler cannot receive a client event")
	}
}

func TestWorkspaceResourceGraphReportsCompiledScripts(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	addFiveMTestDocument(t, s, filepath.Join(root, "compiled", "fxmanifest.lua"), "client_script 'client/App.Client.net.dll'\nserver_script 'server/App.Server.net.dll'\nfile 'asset.dll'\n")
	graph := s.workspaceResourceGraph(nil)
	if len(graph.Nodes) != 1 {
		t.Fatalf("nodes = %#v", graph.Nodes)
	}
	want := []string{"client/App.Client.net.dll", "server/App.Server.net.dll"}
	if !slices.Equal(graph.Nodes[0].Unanalysed, want) {
		t.Fatalf("unanalysed = %#v, want %#v", graph.Nodes[0].Unanalysed, want)
	}
}

func TestWorkspaceResourceGraphIgnoresRuntimeConstraints(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	addFiveMTestDocument(t, s, filepath.Join(root, "resource", "fxmanifest.lua"), "dependencies { '/onesync', '/server:4500', 'other' }\n")
	graph := s.workspaceResourceGraph(nil)
	if len(graph.Nodes) != 2 || len(graph.Edges) != 1 || graph.Edges[0].Detail != "other" {
		t.Fatalf("graph = %#v", graph)
	}
}
