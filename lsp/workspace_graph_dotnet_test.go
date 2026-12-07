package lsp

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/microsoft/go-winmd/winmd"
)

func TestWorkspaceGraphILInstructionBoundaries(t *testing.T) {
	metadata := &winmd.Metadata{US: []byte{0, 3, 'x', 0, 0}}
	for _, code := range [][]byte{
		{0x20, 0x72, 0x01, 0x00, 0x70, 0x2a}, // ldstr byte inside an integer operand
		{0x72, 0x01, 0x00},                   // truncated token
		{0x45, 0xff, 0xff, 0xff, 0x7f},       // truncated switch table
	} {
		if got := graphILCalls(code, metadata); len(got) != 0 {
			t.Fatalf("invalid instruction stream produced calls: %v", got)
		}
	}
}

func TestWorkspaceGraphDotNetHandlers(t *testing.T) {
	data, err := os.ReadFile("testdata/workspace_graph_dotnet/fixture.dll")
	if err != nil {
		t.Fatal(err)
	}
	if got := graphDotNetHandlers(data); !slices.Equal(got, []string{"fixture:receive"}) {
		t.Fatalf("handlers = %v", got)
	}
	wantCalls := []graphILCall{{name: "fixture:send", kind: FiveMEventTriggerServer}, {name: "fixture:local", kind: FiveMEventTriggerLocal}, {name: "fixture:stringarg", kind: FiveMEventTriggerServer}, {name: "fixture:fields", kind: FiveMEventTriggerServer}, {name: "fixture:resource", resourceOp: "StartResource"}, {name: "fixture:state", resourceOp: "GetResourceState"}, {name: "fixture:files", resourceOp: "LoadResourceFile"}, {name: "fixture:meta", resourceOp: "GetNumResourceMetadata"}, {name: "fixture:metadata", resourceOp: "GetResourceMetadata"}, {name: "fixture:compiled", convarDir: FiveMContractLuaToHost}, {name: "fixture:lua", convarDir: FiveMContractHostToLua}, {name: "fixture:num", convarDir: FiveMContractHostToLua}, {name: "fixture:bool", convarDir: FiveMContractHostToLua}, {name: "fixture:float", convarDir: FiveMContractHostToLua}, {name: "fixture:nested", resourceOp: "StartResource"}}
	if got := graphDotNetCalls(data); !slices.Equal(got, wantCalls) {
		t.Fatalf("compiled calls = %v, want %v", got, wantCalls)
	}
	for _, data := range [][]byte{nil, []byte("not a PE file"), data[:200], make([]byte, (16<<20)+1)} {
		if got := graphDotNetHandlers(data); len(got) != 0 {
			t.Fatalf("invalid assembly produced handlers: %v", got)
		}
		if got := graphDotNetCalls(data); len(got) != 0 {
			t.Fatalf("invalid assembly produced calls: %v", got)
		}
	}
}

func TestWorkspaceGraphDotNetDeclaredHandler(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	data, err := os.ReadFile("testdata/workspace_graph_dotnet/fixture.dll")
	if err != nil {
		t.Fatal(err)
	}
	provider := filepath.Join(root, "provider")
	if err := os.MkdirAll(provider, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(provider, "fixture.dll"), data, 0644); err != nil {
		t.Fatal(err)
	}
	sender := filepath.Join(root, "sender")
	if err := os.MkdirAll(sender, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sender, "fixture.dll"), data, 0644); err != nil {
		t.Fatal(err)
	}
	addFiveMTestDocument(t, s, filepath.Join(sender, "fxmanifest.lua"), "fx_version 'cerulean'\nclient_script 'fixture.dll'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "included", "fxmanifest.lua"), "fx_version 'cerulean'\nclient_script '@sender/fixture.dll'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "glob", "fxmanifest.lua"), "fx_version 'cerulean'\nclient_script '@sender/*.dll'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "wide", "fxmanifest.lua"), "fx_version 'cerulean'\nclient_script '@sender/*'\n")
	addFiveMTestDocument(t, s, filepath.Join(provider, "fxmanifest.lua"), "server_script 'fixture.dll'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "source", "fxmanifest.lua"), "client_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "source", "main.lua"), "TriggerServerEvent('fixture:receive')\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "wrongside", "fxmanifest.lua"), "server_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "wrongside", "main.lua"), "TriggerClientEvent('fixture:receive', -1)\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "receiver", "fxmanifest.lua"), "server_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "receiver", "main.lua"), "RegisterNetEvent('fixture:send', function() end)\nRegisterNetEvent('fixture:stringarg', function() end)\nRegisterNetEvent('fixture:fields', function() end)\nAddEventHandler('fixture:local', function() end)\nGetConvar('fixture:compiled', '')\nSetConvar('fixture:lua', 'x')\nSetConvar('fixture:num', '1')\nSetConvar('fixture:bool', 'true')\nSetConvar('fixture:float', '1.0')\n")
	want := workspaceGraphEdge{s.pathToURI(filepath.Join(root, "source")), s.pathToURI(provider), "event", "fixture:receive"}
	got := s.workspaceResourceGraph(nil)
	if !slices.Contains(got.Edges, want) {
		t.Fatalf("missing compiled handler relation: %v", got.Edges)
	}
	wrong := workspaceGraphEdge{s.pathToURI(filepath.Join(root, "wrongside")), s.pathToURI(provider), "event", "fixture:receive"}
	if slices.Contains(got.Edges, wrong) {
		t.Fatalf("server handler matched a client event: %v", got.Edges)
	}
	// The assembly is declared on the server, so its client-to-server call
	// must not match a server handler until it is declared as a client script.
	emit := workspaceGraphEdge{s.pathToURI(provider), s.pathToURI(filepath.Join(root, "receiver")), "event", "fixture:send"}
	if slices.Contains(got.Edges, emit) {
		t.Fatalf("server-only script emitted a client-to-server event: %v", got.Edges)
	}
	emit.From = s.pathToURI(sender)
	if !slices.Contains(got.Edges, emit) {
		t.Fatalf("missing compiled client-to-server call: %v", got.Edges)
	}
	withString := workspaceGraphEdge{s.pathToURI(sender), s.pathToURI(filepath.Join(root, "receiver")), "event", "fixture:stringarg"}
	if !slices.Contains(got.Edges, withString) {
		t.Fatalf("missing compiled call with string arguments: %v", got.Edges)
	}
	withFields := workspaceGraphEdge{s.pathToURI(sender), s.pathToURI(filepath.Join(root, "receiver")), "event", "fixture:fields"}
	if !slices.Contains(got.Edges, withFields) {
		t.Fatalf("missing compiled call with field arguments: %v", got.Edges)
	}
	for _, want := range []workspaceGraphEdge{{s.pathToURI(sender), "missing:fixture:resource", "resource", "StartResource"}, {s.pathToURI(sender), "missing:fixture:state", "resource", "GetResourceState"}, {s.pathToURI(sender), "missing:fixture:files", "resource", "LoadResourceFile"}, {s.pathToURI(sender), "missing:fixture:meta", "resource", "GetNumResourceMetadata"}, {s.pathToURI(sender), "missing:fixture:metadata", "resource", "GetResourceMetadata"}} {
		if !slices.Contains(got.Edges, want) {
			t.Errorf("missing compiled resource API relation: %#v", want)
		}
	}
	compiled, receiver := s.pathToURI(sender), s.pathToURI(filepath.Join(root, "receiver"))
	for _, want := range []workspaceGraphEdge{{compiled, receiver, "convar", "fixture:compiled"}, {receiver, compiled, "convar", "fixture:lua"}, {receiver, compiled, "convar", "fixture:num"}, {receiver, compiled, "convar", "fixture:bool"}, {receiver, compiled, "convar", "fixture:float"}} {
		if !slices.Contains(got.Edges, want) {
			t.Errorf("missing compiled convar relation: %#v", want)
		}
	}
	for _, node := range got.Nodes {
		if node.Name == "fixture:fake" || node.Name == "fixture:not-target" {
			t.Error("unrelated API class was treated as CitizenFX")
		}
	}
	index := slices.Index(got.Edges, emit)
	if loc := got.Locations[index]; loc.URI != s.pathToURI(filepath.Join(sender, "fxmanifest.lua")) || loc.Range.Start.Line != 1 {
		t.Fatalf("compiled relation declaration = %#v, want manifest line 2", loc)
	}
	for _, resource := range []string{"included", "glob", "wide"} {
		edge := workspaceGraphEdge{s.pathToURI(filepath.Join(root, resource)), s.pathToURI(filepath.Join(root, "receiver")), "event", "fixture:send"}
		index := slices.Index(got.Edges, edge)
		if index < 0 {
			t.Errorf("missing compiled relation from %s", resource)
			continue
		}
		if loc := got.Locations[index]; loc.URI != s.pathToURI(filepath.Join(root, resource, "fxmanifest.lua")) || loc.Range.Start.Line != 1 {
			t.Errorf("%s declaration = %#v, want manifest line 2", resource, loc)
		}
	}
	for _, node := range got.Nodes {
		if node.ID == s.pathToURI(filepath.Join(root, "wide")) && !slices.Contains(node.Unanalysed, "@sender/*") {
			t.Errorf("wide glob did not report incomplete assembly analysis: %v", node.Unanalysed)
		}
	}
	local := workspaceGraphEdge{s.pathToURI(provider), s.pathToURI(filepath.Join(root, "receiver")), "event", "fixture:local"}
	if !slices.Contains(got.Edges, local) {
		t.Fatalf("missing compiled local event with empty arguments: %v", got.Edges)
	}
}

func TestWorkspaceGraphReportsOversizedDotNetGlob(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	resource := filepath.Join(root, "large")
	if err := os.MkdirAll(resource, 0755); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(resource, "large.dll"))
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate((16 << 20) + 1); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	addFiveMTestDocument(t, s, filepath.Join(resource, "fxmanifest.lua"), "server_script '*'\n")
	graph := s.workspaceResourceGraph(nil)
	if len(graph.Nodes) != 1 || !slices.Contains(graph.Nodes[0].Unanalysed, "*") {
		t.Fatalf("oversized assembly warning missing: %#v", graph.Nodes)
	}
}

func TestWorkspaceGraphOversizedDotNetRespectsIgnore(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	resource := filepath.Join(root, "ignored")
	if err := os.MkdirAll(filepath.Join(resource, "vendor_cache"), 0755); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(resource, "vendor_cache", "large.dll"))
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate((16 << 20) + 1); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	s.IgnoreGlobs = []string{"vendor*"}
	s.compileIgnorePatterns()
	addFiveMTestDocument(t, s, filepath.Join(resource, "fxmanifest.lua"), "server_script 'vendor_cache/large.dll'\n")
	node := s.FiveMResourceGraph.ByRoot[s.pathToURI(resource)]
	visited := false
	s.graphForeignScripts(node, nil, func(_ string, _ string, _ FileEnv) { visited = true })
	if visited {
		t.Fatal("oversized assembly in ignored directory was visited")
	}
}
