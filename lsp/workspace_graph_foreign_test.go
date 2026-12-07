package lsp

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/coalaura/plain"
)

func TestWorkspaceGraphForeignRuntimeScripts(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	for _, name := range []string{"sender", "receiver"} {
		if err := os.MkdirAll(filepath.Join(root, name, "src"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	addFiveMTestDocument(t, s, filepath.Join(root, "sender", "fxmanifest.lua"), "shared_script 'src/*.js'\nshared_script 'src/*.ts'\nshared_script '@receiver/src/included.js'\nfile 'ui.js'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "receiver", "fxmanifest.lua"), "server_script 'src/listener.cs'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "receiver", "main.lua"), "AddEventHandler('lua:handler', function() end)\nAddEventHandler('include:trigger', function() end)\nAddEventHandler('ts:trigger', function() end)\nRegisterNetEvent('latent:server')\nESX.RegisterServerCallback('framework:callback', function() end)\nTriggerEvent('js:handler')\n")
	files := map[string]string{
		"sender/src/main.js": `// emit('fake:comment')
const text = "emit('fake:string')";
const regex = /emit('fake:regex')/;
exports.fakeCommonJS = 1; exports['fakeCommonJS2'] = function() {};
emit('lua:handler'); on('js:handler', handler); TriggerLatentServerEvent('latent:server', 1000);
ESX.TriggerServerCallback('framework:callback', callback);
exports['receiver'][dynamicMethod](); GetResourceState('receiver');
`,
		"receiver/src/included.js": `emit('include:trigger')`,
		"sender/src/typed.ts":      `emit('ts:trigger')`,
		"sender/ui.js":             `emit('fake:ui')`,
		"receiver/src/listener.cs": `[EventHandler(@"cross:cs")] void Handle() { } TriggerEvent("cross:js"); EventHandlers["indexed:" + "cs"] += Handler; API.TriggerClientEvent(Players[id], "client:js");`,
		"sender/src/other.js":      `emitNet('cross:cs'); onNet('cross:js', handler); emit('indexed:cs'); onNet('client:js', handler);`,
	}
	for name, source := range files {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(source), 0644); err != nil {
			t.Fatal(err)
		}
	}
	from, to := s.pathToURI(filepath.Join(root, "sender")), s.pathToURI(filepath.Join(root, "receiver"))
	got := s.workspaceResourceGraph(nil)
	for _, want := range []workspaceGraphEdge{{from, to, "event", "lua:handler"}, {from, to, "event", "include:trigger"}, {from, to, "event", "ts:trigger"}, {to, from, "event", "js:handler"}, {from, to, "export", "receiver"}, {from, to, "resource", "GetResourceState"}, {from, to, "event", "cross:cs"}, {to, from, "event", "cross:js"}, {from, to, "event", "indexed:cs"}, {to, from, "event", "client:js"}, {from, to, "event", "latent:server"}, {from, to, "callback", "framework:callback"}} {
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
		if edge.From == from && edge.To == to && edge.Kind == "event" && edge.Detail == "cross:cs" {
			loc, ok := got.Locations[i]
			if !ok || loc.URI != s.pathToURI(filepath.Join(root, "sender", "src", "other.js")) {
				t.Errorf("JS event source = %#v", loc)
			}
		}
	}
	for _, edge := range got.Edges {
		if edge.Detail == "fake:comment" || edge.Detail == "fake:string" || edge.Detail == "fake:ui" || edge.Detail == "fake:regex" || edge.Detail == "fakeCommonJS" || edge.Detail == "fakeCommonJS2" {
			t.Errorf("unexpected link from non-runtime source: %#v", edge)
		}
	}
}

func TestWorkspaceGraphForeignQBCoreAndOxCallbacks(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	for _, resource := range []string{"client", "server"} {
		if err := os.MkdirAll(filepath.Join(root, resource), 0755); err != nil {
			t.Fatal(err)
		}
	}
	addFiveMTestDocument(t, s, filepath.Join(root, "client", "fxmanifest.lua"), "client_script 'main.js'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "server", "fxmanifest.lua"), "server_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "server", "main.lua"), "QBCore.Functions.CreateCallback('qb:server', function() end)\nlib.callback.register('ox:server', function() end)\n")
	if err := os.WriteFile(filepath.Join(root, "client", "main.js"), []byte("QBCore.Functions.TriggerCallback('qb:server', () => {}); lib.callback.await('ox:server');"), 0644); err != nil {
		t.Fatal(err)
	}
	client, server := s.pathToURI(filepath.Join(root, "client")), s.pathToURI(filepath.Join(root, "server"))
	got := s.workspaceResourceGraph(nil)
	for _, want := range []workspaceGraphEdge{{client, server, "callback", "qb:server"}, {client, server, "callback", "ox:server"}} {
		if !slices.Contains(got.Edges, want) {
			t.Errorf("missing %#v in %#v", want, got.Edges)
		}
	}
	for _, edge := range got.Edges {
		if edge.Kind == "callback" && edge.Detail == "ox:server" && edge.From == server {
			t.Errorf("ox_lib registration created a reverse link: %#v", edge)
		}
	}
}

func TestGraphForeignFactsIgnoresNonCalls(t *testing.T) {
	source := `
// emit('comment')
const text = "on('string')";
const pattern = /emit('regex')/;
exports.fake = 1;
exports['alsoFake'] = function() {};
widget.on('not-runtime', callback);
emit('prefix:' + suffix);
emit('real');
emit('pre:' + 'fixed');
const eventName = 'const:' + 'event'; emit(eventName);
const resourceName = 'resource'; exports[resourceName].call();
const shadow = 'wrong'; function local(shadow) { emit(shadow); }
exports['res' + 'ource'].call();
exports.provider[method]();
exports['dynamic-provider'][method]();
TriggerLatentServerEvent('latent:static', 1000);
TriggerLatentClientEvent('latent:client', -1, 1000);
ESX.TriggerServerCallback('framework:trigger', callback);
ESX.RegisterServerCallback('framework:register', callback);
QBCore.Functions.TriggerCallback('qb:trigger', callback);
QBCore.Functions.CreateCallback('qb:register', callback);
QBCore.Functions.TriggerClientCallback('qb:client-trigger', callback);
QBCore.Functions.CreateClientCallback('qb:client-register', callback);
lib.callback.await('ox:await');
lib.callback.register('ox:register', callback);
other.await('not-a-callback');
`
	got := graphForeignFacts(source)
	want := []graphForeignFact{{kind: "trigger", name: "real"}, {kind: "trigger", name: "pre:fixed"}, {kind: "trigger", name: "const:event"}, {kind: "export", name: "resource", detail: "call"}, {kind: "export", name: "resource", detail: "call"}, {kind: "export", name: "provider"}, {kind: "export", name: "dynamic-provider"}, {kind: "triggerServer", name: "latent:static"}, {kind: "triggerClient", name: "latent:client"}, {kind: "triggerCallback", name: "framework:trigger"}, {kind: "handlerCallback", name: "framework:register"}, {kind: "callbackTriggerServer", name: "qb:trigger"}, {kind: "callbackRegisterServer", name: "qb:register"}, {kind: "callbackTriggerClient", name: "qb:client-trigger"}, {kind: "callbackRegisterClient", name: "qb:client-register"}, {kind: "callbackAwait", name: "ox:await"}, {kind: "callbackRegister", name: "ox:register"}}
	for i := range got {
		got[i].start = 0
		got[i].end = 0
	}
	if !slices.Equal(got, want) {
		t.Fatalf("facts = %#v, want %#v", got, want)
	}
}

func TestGraphForeignScriptsRejectsPathsOutsideResource(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	resource := filepath.Join(root, "resource")
	if err := os.MkdirAll(resource, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "outside.js"), []byte("outside"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resource, "inside.js"), []byte("inside"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "outside.js"), filepath.Join(resource, "link.js")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	ignoredDir := filepath.Join(resource, "vendor_cache")
	if err := os.MkdirAll(ignoredDir, 0755); err != nil {
		t.Fatal(err)
	}
	ignoredFile := filepath.Join(ignoredDir, "ignored.js")
	s.IgnoreGlobs = []string{"vendor*"}
	s.compileIgnorePatterns()
	if _, ok := s.graphReadSource(resource, ignoredFile, map[string]string{ignoredFile: "ignored"}); ok {
		t.Error("ignored ancestor was read from an unsaved overlay")
	}
	uri := s.pathToURI(resource)
	node := &FiveMResourceGraphNode{RootURI: uri, Resource: &FiveMResource{RootURI: uri}, ServerEntries: []FiveMResourceGraphExpansion{{Kind: FiveMResourceGraphExpansionLocal, Pattern: "*.js"}, {Kind: FiveMResourceGraphExpansionLocal, Pattern: "../outside.js"}}}
	var sources []string
	s.graphForeignScripts(node, nil, func(_ string, source string, _ FileEnv) { sources = append(sources, source) })
	if !slices.Equal(sources, []string{"inside"}) {
		t.Fatalf("sources = %#v, want only resource's regular file", sources)
	}
}

func TestWorkspaceGraphUsesUnsavedScripts(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	s.Log = plain.New(plain.WithTarget(io.Discard))
	if err := os.MkdirAll(filepath.Join(root, "sender", "src"), 0755); err != nil {
		t.Fatal(err)
	}
	addFiveMTestDocument(t, s, filepath.Join(root, "sender", "fxmanifest.lua"), "server_script 'main.js'\nserver_script 'src/*.js'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "receiver", "fxmanifest.lua"), "server_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "receiver", "main.lua"), "AddEventHandler('saved', function() end)\nAddEventHandler('dirty', function() end)\nAddEventHandler('new', function() end)\n")
	path := filepath.Join(root, "sender", "main.js")
	if err := os.WriteFile(path, []byte("emit('saved')"), 0644); err != nil {
		t.Fatal(err)
	}
	params, err := json.Marshal(map[string]any{"overlays": []map[string]string{{"uri": s.pathToURI(path), "text": "emit('dirty')"}, {"uri": s.pathToURI(filepath.Join(root, "sender", "src", "new.js")), "text": "emit('new')"}}})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := s.MCPRequest("lugo/resourceGraph", params)
	if err != nil {
		t.Fatal(err)
	}
	var got workspaceGraph
	if err = json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	from, to := s.pathToURI(filepath.Join(root, "sender")), s.pathToURI(filepath.Join(root, "receiver"))
	if !slices.Contains(got.Edges, workspaceGraphEdge{from, to, "event", "dirty"}) || !slices.Contains(got.Edges, workspaceGraphEdge{from, to, "event", "new"}) || slices.Contains(got.Edges, workspaceGraphEdge{from, to, "event", "saved"}) {
		t.Fatalf("unsaved script not reflected: %#v", got.Edges)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "emit('saved')" {
		t.Fatalf("disk file changed: %q, %v", data, err)
	}
}

func TestWorkspaceGraphForeignNetworkDirections(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	for _, name := range []string{"sender", "server", "client"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	addFiveMTestDocument(t, s, filepath.Join(root, "sender", "fxmanifest.lua"), "client_script 'client.js'\nserver_script 'server.js'\nshared_script 'shared.js'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "server", "fxmanifest.lua"), "server_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "client", "fxmanifest.lua"), "client_script 'main.lua'\n")
	for _, name := range []string{"server", "client"} {
		addFiveMTestDocument(t, s, filepath.Join(root, name, "main.lua"), "RegisterNetEvent('client:event', function() end)\nRegisterNetEvent('server:event', function() end)\nRegisterNetEvent('shared:event', function() end)\n")
	}
	for name, src := range map[string]string{"client.js": "emitNet('client:event')", "server.js": "emitNet('server:event')", "shared.js": "emitNet('shared:event')"} {
		if err := os.WriteFile(filepath.Join(root, "sender", name), []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	from, server, client := s.pathToURI(filepath.Join(root, "sender")), s.pathToURI(filepath.Join(root, "server")), s.pathToURI(filepath.Join(root, "client"))
	graph := s.workspaceResourceGraph(nil)
	for _, want := range []workspaceGraphEdge{{from, server, "event", "client:event"}, {from, client, "event", "server:event"}, {from, server, "event", "shared:event"}, {from, client, "event", "shared:event"}} {
		if !slices.Contains(graph.Edges, want) {
			t.Errorf("missing %#v", want)
		}
	}
	for _, wrong := range []workspaceGraphEdge{{from, client, "event", "client:event"}, {from, server, "event", "server:event"}} {
		if slices.Contains(graph.Edges, wrong) {
			t.Errorf("invalid direction %#v", wrong)
		}
	}
}
