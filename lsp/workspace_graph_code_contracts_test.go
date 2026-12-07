package lsp

import (
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"testing"

	"github.com/coalaura/plain"
)

func TestWorkspaceGraphCommandAndStateBagRelations(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	s.Log = plain.New(plain.WithTarget(io.Discard))
	addFiveMTestDocument(t, s, filepath.Join(root, "sender", "fxmanifest.lua"), "client_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "receiver", "fxmanifest.lua"), "server_script 'main.lua'\n")
	addFiveMTestDocument(t, s, filepath.Join(root, "sender", "main.lua"), `
GlobalState.job = 'police'
GlobalState['account'] = 'bank'
RegisterCommand('fl:sender', function() end)
RegisterKeyMapping('fl:receiver', 'Receiver', 'keyboard', 'F1')
ExecuteCommand('fl:receiver arg')
local dynamic = 'not-static'
RegisterCommand(dynamic, function() end)
`)
	addFiveMTestDocument(t, s, filepath.Join(root, "receiver", "main.lua"), `
AddStateBagChangeHandler('job', nil, function() end)
AddStateBagChangeHandler('account', nil, function() end)
RegisterCommand('fl:receiver', function() end)
ExecuteCommand('fl:sender')
AddStateBagChangeHandler(dynamicKey, nil, function() end)
`)
	raw, err := s.MCPRequest("lugo/resourceGraph", nil)
	if err != nil {
		t.Fatal(err)
	}
	var graph workspaceGraph
	if err := json.Unmarshal(raw, &graph); err != nil {
		t.Fatal(err)
	}
	sender, receiver := s.pathToURI(filepath.Join(root, "sender")), s.pathToURI(filepath.Join(root, "receiver"))
	wants := []workspaceGraphEdge{{sender, receiver, "command", "fl:receiver"}, {receiver, sender, "command", "fl:sender"}, {sender, receiver, "statebag", "job"}, {sender, receiver, "statebag", "account"}}
	for _, want := range wants {
		if !slices.Contains(graph.Edges, want) {
			t.Errorf("missing %#v in %#v", want, graph.Edges)
		}
	}
	for _, edge := range graph.Edges {
		if edge.Kind == "command" && edge.Detail == "not-static" || edge.Kind == "statebag" && edge.Detail == "dynamicKey" {
			t.Errorf("unexpected relation from a computed name: %#v", edge)
		}
	}
	for i, edge := range graph.Edges {
		if edge == wants[0] {
			loc, ok := graph.Locations[i]
			if !ok || loc.URI != s.pathToURI(filepath.Join(root, "sender", "main.lua")) {
				t.Errorf("command invocation location = %#v, want sender source", loc)
			}
		}
	}
}
