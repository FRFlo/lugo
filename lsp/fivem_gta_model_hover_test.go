package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAModelHover(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_model_hover")
	for _, tc := range []struct{ marker, name, hash string }{
		{"hover_name", "adder", "0xB779A091"}, {"hover_unsigned", "adder", "0xB779A091"},
		{"hover_signed", "adder", "0xB779A091"}, {"hover_hex", "adder", "0xB779A091"},
		{"hover_joaat", "adder", "0xB779A091"}, {"hover_weapon", "WEAPON_PISTOL", "0x1B06D571"},
		{"hover_object", "prop_barrel_02a", "0x4D6410F7"},
		{"hover_parenthesized", "prop_barrel_02a", "0x4D6410F7"}, {"hover_paren_joaat", "WEAPON_PISTOL", "0x1B06D571"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			m := h.requireMarker(tc.marker)
			hover := h.server.gtaModelHover(h.docForMarker(tc.marker), uint32(m.Offset))
			if hover == nil || !strings.Contains(hover.Contents.Value, tc.name) || !strings.Contains(hover.Contents.Value, tc.hash) {
				t.Fatalf("unexpected hover: %#v", hover)
			}
		})
	}
	for _, marker := range []string{"hover_native", "hover_wrong_category", "hover_custom", "hover_variable", "hover_overflow", "hover_fraction", "hover_rounded_fraction", "hover_negative_outside", "hover_local"} {
		m := h.requireMarker(marker)
		if hover := h.server.gtaModelHover(h.docForMarker(marker), uint32(m.Offset)); hover != nil {
			t.Errorf("%s: unexpected hover: %#v", marker, hover)
		}
	}
	shadow := newFiveMFixtureHarness(t, "resource_gta_model_hover_shadow")
	m := shadow.requireMarker("hover_global")
	if hover := shadow.server.gtaModelHover(shadow.docForMarker("hover_global"), uint32(m.Offset)); hover != nil {
		t.Errorf("global shadow: unexpected hover: %#v", hover)
	}
}

func TestFiveMGTAModelHoverCollision(t *testing.T) {
	catalog := map[string][]gtaModel{"vehicles": {{Name: "one", Hash: 123}}, "objects": {{Name: "two", Hash: 123}}}
	if _, _, ok := gtaUniqueModel(catalog, []string{"vehicles", "objects"}, "", 123, true); ok {
		t.Fatal("hash collision was treated as unique")
	}
	if m, _, ok := gtaUniqueModel(catalog, []string{"vehicles"}, "", 123, true); !ok || m.Name != "one" {
		t.Fatalf("category-specific lookup: %#v, %v", m, ok)
	}
}
