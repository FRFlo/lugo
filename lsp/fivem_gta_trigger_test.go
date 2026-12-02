package lsp

import (
	"encoding/json"
	"testing"
)

func TestFiveMGTAStringTrigger(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_data", "resource_events")
	complete := func(marker string, kind int, trigger string) CompletionList {
		m := h.requireMarker(marker)
		params, err := json.Marshal(map[string]any{"textDocument": map[string]any{"uri": m.URI}, "position": m.Position, "context": map[string]any{"triggerKind": kind, "triggerCharacter": trigger}})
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
		return response.Result
	}
	if items := complete("gta_ordinary", 2, `"`).Items; len(items) != 0 {
		t.Fatalf("automatic ordinary string completion returned %d items", len(items))
	}
	if items := complete("gta_ordinary", 1, "").Items; len(items) == 0 {
		t.Fatal("manual completion unexpectedly suppressed")
	}
	if !completionHasLabel(complete("gta_cam", 2, `"`), "HAND_SHAKE") {
		t.Fatal("native completion unexpectedly suppressed")
	}
	if !completionHasLabel(complete("event_trigger_def", 2, `"`), "shared:reloadUI") {
		t.Fatal("event completion unexpectedly suppressed")
	}
}
