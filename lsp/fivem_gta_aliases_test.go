package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAExtraAliasesLSP(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_alias_extra")
	for _, tc := range []struct{ marker, text string }{
		{"alias_hair", "#1C1F21"}, {"alias_lights1", "ElectricBlue"}, {"alias_lights2", "ElectricBlue"},
		{"alias_mod", "VMT_WHEELS"}, {"alias_explosion", "AIR_DEFENCE"}, {"alias_interior", "v_michael"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			hover := h.hover(tc.marker)
			if hover == nil || !strings.Contains(hover.Contents.Value, tc.text) {
				t.Fatalf("missing %q hover: %#v", tc.text, hover)
			}
		})
	}
	for _, tc := range []struct{ marker, text string }{
		{"alias_dec1", "FM_CREW_M_000_A"}, {"alias_dec2", "FM_CREW_M_000_A"}, {"alias_dec3", "FM_CREW_M_000_A"}, {"alias_dec4", "FM_CREW_M_000_A"},
		{"alias_pick1", "PICKUP_WEAPON_PISTOL50"}, {"alias_pick2", "PICKUP_WEAPON_PISTOL50"}, {"alias_pick3", "PICKUP_WEAPON_PISTOL50"},
		{"alias_fx1", "ent_dst_concrete_large"}, {"alias_fx2", "ent_dst_concrete_large"}, {"alias_fx3", "ent_dst_concrete_large"}, {"alias_fx4", "ent_dst_concrete_large"}, {"alias_fx5", "ent_dst_concrete_large"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			if !completionHasLabel(h.completion(tc.marker), tc.text) {
				t.Fatalf("missing %q completion", tc.text)
			}
		})
	}
}
