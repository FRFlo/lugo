package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAData(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_data")
	for _, marker := range []string{"gta_cam", "gta_shake"} {
		items := h.completion(marker)
		found := false
		for _, item := range items.Items {
			if item.Label == "HAND_SHAKE" && item.Documentation != nil && strings.Contains(item.Documentation.Value, "camShakeTypesCompact.json") {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: missing GTA camera shake completion", marker)
		}
	}
	for _, item := range h.completion("gta_local").Items {
		if item.Label == "HAND_SHAKE" {
			t.Error("local function received native completions")
		}
	}
	for _, d := range h.diagnostics("resource/client.lua") {
		if d.Code == "fivem-empty-gta-value" {
			t.Fatal("an undocumented empty-string restriction was reported")
		}
	}
}

func TestFiveMGTACatalogCompletions(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_data")
	cases := []struct{ marker, value, file string }{
		{"gta_animset", "move_action@generic@2h_melee_weapon@idles@high_energy@a", "movementClipsetsCompact"},
		{"gta_clipset", "move_action@generic@2h_melee_weapon@idles@high_energy@a", "movementClipsetsCompact"},
		{"gta_scenario_group", "Agency_Heist_Peds", "scenarioGroupNames"},
		{"gta_alarm", "AGENCY_HEIST_FIB_TOWER_ALARMS", "alarmSounds"},
		{"gta_radio", "RADIO_01_CLASS_ROCK", "radioStations"},
		{"gta_timecycle", "polluted", "timecycleModifiers"},
		{"gta_ipl", "prologue01", "ipls"},
		{"gta_damage", "BigHitByVehicle", "pedDamagePacks"},
		{"gta_waypoint", "accommarching01", "waypointRecordings"},
		{"gta_cutscene", "abigail_mcs_1_concat", "cutsceneNames"},
		{"gta_audio_scene", "AGENCY_H_1_DRIVE_TO_FACTORY", "audioSceneNames"},
	}
	for _, tc := range cases {
		t.Run(tc.marker, func(t *testing.T) {
			count := 0
			for _, item := range h.completion(tc.marker).Items {
				if item.Label == tc.value {
					count++
					if item.Documentation == nil || !strings.Contains(item.Documentation.Value, tc.file+".json") {
						t.Errorf("missing source link: %#v", item)
					}
				}
			}
			if count != 1 {
				t.Errorf("completion %q occurred %d times, want one", tc.value, count)
			}
		})
	}
}

func TestFiveMGTABankCompletionEscaping(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_data")
	for _, tc := range []struct{ marker, insert string }{
		{"gta_bank_double", `SCRIPT\\ASSASSINATION_MULTI`},
		{"gta_bank_single", `SCRIPT\\ASSASSINATION_MULTI`},
		{"gta_bank_long", `SCRIPT\ASSASSINATION_MULTI`},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			for _, item := range h.completion(tc.marker).Items {
				if item.Label == `SCRIPT\ASSASSINATION_MULTI` {
					if item.InsertText != tc.insert {
						t.Fatalf("insert text = %q, want %q", item.InsertText, tc.insert)
					}
					return
				}
			}
			t.Fatal("missing script audio bank completion")
		})
	}
}

func TestFiveMGTACatalogCompletionLimit(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_data")
	all := h.completion("gta_capped")
	if len(all.Items) != 200 || !all.IsIncomplete {
		t.Fatalf("unfiltered result has %d items, incomplete=%t", len(all.Items), all.IsIncomplete)
	}
	filtered := h.completion("gta_audio_scene")
	if filtered.IsIncomplete {
		t.Fatal("filtered result should be complete")
	}
	for _, item := range filtered.Items {
		if !strings.HasPrefix(strings.ToLower(item.Label), "ag") {
			t.Errorf("unexpected completion %q", item.Label)
		}
	}
}

func TestFiveMGTAWaypointThirdArgument(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_data")
	for _, item := range h.completion("gta_waypoint_task").Items {
		if item.Label == "accommarching01" {
			return
		}
	}
	t.Fatal("waypoint recording was not suggested for the third argument")
}

func TestFiveMGTACatalogAliases(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_data")
	for _, tc := range []struct{ marker, label string }{
		{"alias_radio_visible", "RADIO_01_CLASS_ROCK"}, {"alias_radio_disabled", "RADIO_01_CLASS_ROCK"},
		{"alias_cutscene", "abigail_mcs_1_concat"}, {"alias_stop_effect", "DeathFailOut"}, {"alias_start_effect", "DeathFailOut"},
	} {
		if !completionHasLabel(h.completion(tc.marker), tc.label) {
			t.Errorf("%s: missing %s", tc.marker, tc.label)
		}
	}
	shadow := newFiveMFixtureHarness(t, "resource_gta_alias_shadow")
	for _, marker := range []string{"alias_shadow_global", "alias_shadow_other"} {
		m := shadow.requireMarker(marker)
		doc := shadow.docForMarker(marker)
		id := doc.Tree.NodeAt(doc.Tree.Offset(m.Position.Line, m.Position.Character))
		if id == 0 {
			t.Fatalf("%s: missing node", marker)
		}
		if _, ok := shadow.server.gtaCatalogForCall(doc, doc.Tree.Nodes[doc.Tree.Nodes[id].Parent]); ok {
			t.Errorf("%s: user global mistaken for native", marker)
		}
	}
}
