package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAAnimationCompletion(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_animations")
	for _, tc := range []struct{ marker, label string }{
		{"anim_duration", "spiral_smoke_04"},
		{"anim_playing", "spiral_smoke_04"},
		{"anim_camera", "spiral_smoke_04"},
		{"anim_sync_camera", "spiral_smoke_04"},
		{"anim_sync_map", "spiral_smoke_04"},
		{"anim_dict", "agency_heist_3a"},
		{"anim_facial", "facials@gen_female@base"},
		{"anim_clip", "spiral_smoke_04"},
		{"anim_entity_clip", "spiral_smoke_04"},
		{"anim_escaped_prefix", "don't_help_me"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			if !completionHasLabel(h.completion(tc.marker), tc.label) {
				t.Fatalf("missing %q", tc.label)
			}
		})
	}
	for _, marker := range []string{"anim_custom", "anim_local"} {
		if completionHasLabel(h.completion(marker), "spiral_smoke_04") || completionHasLabel(h.completion(marker), "agency_heist_3a") {
			t.Errorf("%s: unexpected GTA completion", marker)
		}
	}
}

func TestFiveMGTACompletionReplacesStringContents(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_animations")
	for _, tc := range []struct{ marker, label, want string }{
		{"anim_replace", "anim@scripted@island@special_peds@dave@hs4_dave_ig2", `"anim@scripted@island@special_peds@dave@hs4_dave_ig2"`},
		{"anim_apostrophe", "don't_help_me", `'don\'t_help_me'`},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			doc := h.docForMarker(tc.marker)
			for _, item := range h.completion(tc.marker).Items {
				if item.Label != tc.label {
					continue
				}
				if item.TextEdit == nil {
					t.Fatal("missing text edit")
				}
				start := doc.Tree.Offset(item.TextEdit.Range.Start.Line, item.TextEdit.Range.Start.Character)
				end := doc.Tree.Offset(item.TextEdit.Range.End.Line, item.TextEdit.Range.End.Character)
				source := string(doc.Source()[:start]) + item.TextEdit.NewText + string(doc.Source()[end:])
				if !strings.Contains(source, tc.want) {
					t.Fatalf("edit did not produce %q: %s", tc.want, source)
				}
				return
			}
			t.Fatalf("missing completion %q", tc.label)
		})
	}
}
