package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAExtraAliasesUserShadows(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_alias_extra_shadow")
	for _, tc := range []struct{ marker, unexpected string }{
		{"extra_color_global", "ElectricBlue"}, {"extra_exp_global", "AIR_DEFENCE"}, {"extra_hair_local", "#1C1F21"},
	} {
		hover := h.hover(tc.marker)
		if hover != nil && strings.Contains(hover.Contents.Value, tc.unexpected) {
			t.Errorf("%s: project function received native hover: %#v", tc.marker, hover)
		}
	}
	for _, tc := range []struct{ marker, unexpected string }{
		{"extra_dec_global", "FM_CREW_M_000_A"}, {"extra_dec_local", "FM_CREW_M_000_A"},
		{"extra_pick_global", "PICKUP_WEAPON_PISTOL50"}, {"extra_pick_local", "PICKUP_WEAPON_PISTOL50"},
	} {
		if completionHasLabel(h.completion(tc.marker), tc.unexpected) {
			t.Errorf("%s: project function received native completion %q", tc.marker, tc.unexpected)
		}
	}
}
