package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAModelCompletion(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_models")
	complete := func(marker string) (CompletionList, bool) {
		m := h.requireMarker(marker)
		doc := h.docForMarker(marker)
		return h.server.gtaModelCompletion(doc, doc.Tree.Offset(m.Position.Line, m.Position.Character))
	}
	for _, tc := range []struct{ marker, label string }{
		{"model_vehicle", "adder"}, {"model_ped", "A_C_Boar"}, {"model_weapon", "WEAPON_PISTOL"},
		{"model_joaat", "adder"}, {"model_hashkey", "WEAPON_PISTOL"},
		{"model_signed_weapon", "COMPONENT_KNIFE_VARMOD_XM3"}, {"model_numeric_weapon", "COMPONENT_PISTOL_CLIP_01"}, {"model_object", "prop_barrel_02a"}, {"model_component", "COMPONENT_PISTOL_CLIP_01"}, {"model_component_joaat", "COMPONENT_PISTOL_CLIP_01"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			list, ok := complete(tc.marker)
			if !ok {
				t.Fatal("not a supported context")
			}
			for _, item := range list.Items {
				if item.Label != tc.label {
					continue
				}
				if item.TextEdit == nil || item.Documentation == nil || !strings.Contains(item.Documentation.Value, "hash `0x") {
					t.Fatalf("missing edit or hash metadata: %#v", item)
				}
				doc := h.docForMarker(tc.marker)
				start := doc.Tree.Offset(item.TextEdit.Range.Start.Line, item.TextEdit.Range.Start.Character)
				end := doc.Tree.Offset(item.TextEdit.Range.End.Line, item.TextEdit.Range.End.Character)
				got := string(doc.Source()[:start]) + item.TextEdit.NewText + string(doc.Source()[end:])
				if !strings.Contains(got, "`"+tc.label+"`") && !strings.Contains(got, "'"+tc.label+"'") {
					t.Fatalf("edit is invalid: %s", got)
				}
				return
			}
			t.Fatalf("missing %q", tc.label)
		})
	}
	for _, marker := range []string{"model_plain", "model_shadow", "model_dynamic_weapon", "model_custom_weapon", "model_signed_overflow", "model_fractional_weapon"} {
		if _, ok := complete(marker); ok {
			t.Errorf("%s: unexpected completion", marker)
		}
	}
	list, ok := complete("model_wrong_category")
	if !ok {
		t.Fatal("missing ped context")
	}
	if completionHasLabel(list, "adder") {
		t.Error("vehicle proposed as ped")
	}
}

func TestFiveMGTAModelGlobalShadow(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_model_shadow")
	for _, marker := range []string{"model_global_same", "model_global_other", "model_hash_shadow"} {
		m := h.requireMarker(marker)
		doc := h.docForMarker(marker)
		if _, ok := h.server.gtaModelCompletion(doc, doc.Tree.Offset(m.Position.Line, m.Position.Character)); ok {
			t.Errorf("%s: user function was mistaken for a native", marker)
		}
	}
}
