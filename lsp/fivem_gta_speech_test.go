package lsp

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFiveMGTASpeechCompletion(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_speech")
	complete := func(marker string) (CompletionList, bool) {
		m := h.requireMarker(marker)
		doc := h.docForMarker(marker)
		return h.server.gtaSpeechCompletion(doc, doc.Tree.Offset(m.Position.Line, m.Position.Character))
	}
	for _, tc := range []struct{ marker, label string }{
		{"speech_name", "ACULT_AJAA"}, {"speech_voice", "ACULT"},
		{"speech_parameter", "SPEECH_PARAMS_STANDARD"}, {"speech_position", "ACULT_AJAA"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			list, ok := complete(tc.marker)
			if !ok || !completionHasLabel(list, tc.label) {
				t.Fatalf("missing %q: ok=%v", tc.label, ok)
			}
		})
	}
	list, ok := complete("speech_voice")
	if !ok || completionHasLabel(list, "S_M_Y_SHERIFF_01_WHITE_FULL_01") {
		t.Error("voice without that speech was proposed")
	}
	list, ok = complete("speech_global")
	if !ok || !list.IsIncomplete || len(list.Items) != 100 {
		t.Errorf("global list not capped: ok=%v incomplete=%v len=%d", ok, list.IsIncomplete, len(list.Items))
	}
	for _, marker := range []string{"speech_custom", "speech_local"} {
		if _, ok := complete(marker); ok {
			t.Errorf("%s: unexpected inference", marker)
		}
	}
	m := h.requireMarker("speech_name")
	doc := h.docForMarker("speech_name")
	list, ok = complete("speech_name")
	if !ok {
		t.Fatal("missing speech completion")
	}
	gtaCompletionEdits(doc, uint32(m.Offset), list.Items)
	for _, item := range list.Items {
		if item.Label == "ACULT_AJAA" {
			if item.TextEdit == nil || !strings.Contains(item.Documentation.Value, "speeches.json") {
				t.Fatalf("missing edit or source: %#v", item)
			}
			return
		}
	}
	t.Fatal("missing expected speech")
}

func TestFiveMGTASpeechGlobalShadow(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_speech_shadow")
	for _, marker := range []string{"speech_global_shadow", "speech_other_shadow"} {
		m := h.requireMarker(marker)
		doc := h.docForMarker(marker)
		if _, ok := h.server.gtaSpeechCompletion(doc, doc.Tree.Offset(m.Position.Line, m.Position.Character)); ok {
			t.Errorf("%s: project function mistaken for native", marker)
		}
	}
}

func TestFiveMGTASpeechAliases(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_speech")
	for _, marker := range []string{"speech_alias_voice", "speech_alias_one", "speech_alias_two", "speech_alias_coords"} {
		m := h.requireMarker(marker)
		doc := h.docForMarker(marker)
		list, ok := h.server.gtaSpeechCompletion(doc, doc.Tree.Offset(m.Position.Line, m.Position.Character))
		if !ok || !completionHasLabel(list, "ACULT_AJAA") {
			t.Errorf("%s: alias completion missing", marker)
		}
	}
	if !completionHasLabel(h.completion("speech_alias_voice"), "ACULT_AJAA") {
		t.Error("alias completion is missing from the LSP response")
	}
	shadow := newFiveMFixtureHarness(t, "resource_gta_speech_alias_shadow")
	for _, marker := range []string{"speech_alias_global", "speech_alias_other", "speech_alias_local", "speech_alias_wrong_target"} {
		m := shadow.requireMarker(marker)
		doc := shadow.docForMarker(marker)
		if _, ok := shadow.server.gtaSpeechCompletion(doc, doc.Tree.Offset(m.Position.Line, m.Position.Character)); ok {
			t.Errorf("%s: shadowed alias received native completion", marker)
		}
	}
}

func TestFiveMGTAVoiceNameNatives(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("resource/fxmanifest.lua", "fx_version 'cerulean'\ngame 'gta5'\nclient_script 'client.lua'\n")
	source := `SetAmbientVoiceName(0, 'ACU')
AddPedToConversation(0, 0, 'ACU')
InterruptConversation(0, 'CUSTOM_CONTEXT', 'ACU')
InterruptConversationAndPause(0, 'CUSTOM_CONTEXT', 'ACU')
SetAmbientVoiceName('ACU', 0)
do
 local SetAmbientVoiceName = function(...) end
 SetAmbientVoiceName(0, 'ACU')
end
`
	h.writeWorkspaceFile("resource/client.lua", source)
	h.reindex()
	var doc *Document
	for _, d := range h.server.Documents {
		if strings.HasSuffix(d.URI, "/resource/client.lua") {
			doc = d
			break
		}
	}
	if doc == nil {
		t.Fatal("missing fixture document")
	}
	for _, prefix := range []string{"SetAmbientVoiceName(0, 'ACU", "AddPedToConversation(0, 0, 'ACU", "InterruptConversation(0, 'CUSTOM_CONTEXT', 'ACU", "InterruptConversationAndPause(0, 'CUSTOM_CONTEXT', 'ACU"} {
		t.Run(prefix, func(t *testing.T) {
			offset := strings.Index(source, prefix) + len(prefix)
			list, ok := h.server.gtaSpeechCompletion(doc, uint32(offset))
			if !ok || !completionHasLabel(list, "ACULT") {
				t.Fatalf("missing ACULT voice: ok=%v", ok)
			}
		})
	}
	offset := strings.Index(source, "SetAmbientVoiceName('ACU") + len("SetAmbientVoiceName('ACU")
	if _, ok := h.server.gtaSpeechCompletion(doc, uint32(offset)); ok {
		t.Error("voice completion offered for the ped argument")
	}
	offset = strings.LastIndex(source, "SetAmbientVoiceName(0, 'ACU") + len("SetAmbientVoiceName(0, 'ACU")
	if _, ok := h.server.gtaSpeechCompletion(doc, uint32(offset)); ok {
		t.Error("shadowed local function received native completion")
	}
	offset = strings.Index(source, "SetAmbientVoiceName(0, 'ACU") + len("SetAmbientVoiceName(0, 'ACU")
	line, character := doc.Tree.Position(uint32(offset))
	params, err := json.Marshal(CompletionParams{TextDocument: TextDocumentIdentifier{URI: doc.URI}, Position: Position{Line: line, Character: character}})
	if err != nil {
		t.Fatal(err)
	}
	h.resetRPC()
	h.server.handleCompletion(Request{RPC: "2.0", ID: 1, Params: params})
	var response struct {
		Result CompletionList `json:"result"`
	}
	if err := json.Unmarshal(h.lastResponse(1), &response); err != nil {
		t.Fatal(err)
	}
	if !completionHasLabel(response.Result, "ACULT") {
		t.Error("voice missing from LSP completion")
	}
}

func TestFiveMGTAVoiceNameGlobalShadow(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("resource/fxmanifest.lua", "fx_version 'cerulean'\ngame 'gta5'\nclient_scripts { 'client.lua', 'other.lua' }\n")
	source := "function AddPedToConversation(...) end\nAddPedToConversation(0, 0, 'ACU')\nInterruptConversationAndPause(0, '', 'ACU')\n"
	h.writeWorkspaceFile("resource/client.lua", source)
	h.writeWorkspaceFile("resource/other.lua", "function InterruptConversationAndPause(...) end\n")
	h.reindex()
	var doc *Document
	for _, d := range h.server.Documents {
		if strings.HasSuffix(d.URI, "/resource/client.lua") {
			doc = d
			break
		}
	}
	if doc == nil {
		t.Fatal("missing fixture document")
	}
	for _, prefix := range []string{"AddPedToConversation(0, 0, 'ACU", "InterruptConversationAndPause(0, '', 'ACU"} {
		offset := strings.Index(source, prefix) + len(prefix)
		if _, ok := h.server.gtaSpeechCompletion(doc, uint32(offset)); ok {
			t.Errorf("%s: project global mistaken for native", prefix)
		}
	}
}
