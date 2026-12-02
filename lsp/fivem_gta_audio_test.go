package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAAudioCompletion(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_audio")
	for _, tc := range []struct{ marker, label string }{
		{"audio_name", "SELECT"},
		{"audio_ref", "HUD_FRONTEND_DEFAULT_SOUNDSET"},
		{"audio_entity", "SELECT"},
		{"audio_coord", "SELECT"},
		{"audio_deferred_name", "SELECT"},
		{"audio_deferred_ref", "HUD_FRONTEND_DEFAULT_SOUNDSET"},
		{"audio_startup_name", "SELECT"},
		{"audio_startup_ref", "HUD_FRONTEND_DEFAULT_SOUNDSET"},
		{"audio_dynamic", "1st_Person_Transition"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			list := h.completion(tc.marker)
			if !completionHasLabel(list, tc.label) {
				t.Fatalf("missing %q", tc.label)
			}
			for _, item := range list.Items {
				if item.Label == tc.label && (item.Documentation == nil || !strings.Contains(item.Documentation.Value, "soundNames.json")) {
					t.Errorf("missing source link: %#v", item)
				}
			}
		})
	}
	if completionHasLabel(h.completion("audio_name"), "1st_Person_Transition") {
		t.Error("sound from another soundset appeared")
	}
	for _, marker := range []string{"audio_custom", "audio_local"} {
		if completionHasLabel(h.completion(marker), "SELECT") {
			t.Errorf("%s: unexpected GTA completion", marker)
		}
	}
	list := h.completion("audio_dynamic")
	if len(list.Items) > 100 || !list.IsIncomplete {
		t.Fatalf("unbounded dynamic completions: %d, incomplete=%t", len(list.Items), list.IsIncomplete)
	}
}
