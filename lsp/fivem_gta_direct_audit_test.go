package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTADirectAuditCompletion(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_direct_audit")
	for _, tc := range []struct{ marker, label string }{
		{"audit_track", "RADIO_01_CLASS_ROCK"}, {"audit_station", "RADIO_01_CLASS_ROCK"},
		{"audit_track_alias", "RADIO_01_CLASS_ROCK"},
		{"audit_track_list", "RADIO_01_CLASS_ROCK"}, {"audit_ambient_cache", "int_carrier_hanger"},
		{"audit_cut_request", "abigail_mcs_1_concat"}, {"audit_cut_loaded", "abigail_mcs_1_concat"},
		{"audit_cut_remove", "abigail_mcs_1_concat"}, {"audit_cut_sections", "abigail_mcs_1_concat"},
		{"audit_patrol", "WORLD_HUMAN_GUARD_STAND"}, {"audit_network", "mini@arm_wrestling"},
		{"audit_network_advanced", "mini@arm_wrestling"}, {"audit_vehicle_anim", "idle_speedo"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			if !completionHasLabel(h.completion(tc.marker), tc.label) {
				t.Fatalf("missing %q", tc.label)
			}
		})
	}
	if len(h.completion("audit_bank").Items) == 0 {
		t.Error("missing script audio banks")
	}
	for _, marker := range []string{"audit_cut_shadow", "audit_anim_shadow", "audit_track_alias_shadow"} {
		for _, item := range h.completion(marker).Items {
			if strings.HasPrefix(item.Detail, "GTA V") {
				t.Errorf("%s: local function received GTA completion %q", marker, item.Label)
			}
		}
	}
}
