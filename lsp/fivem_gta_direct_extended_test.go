package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTADirectExtendedCompletion(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_direct_extended")
	cases := []struct{ marker, label, file string }{
		{"ext_cam", "HAND_SHAKE", "camShakeTypesCompact"},
		{"ext_fx_running", "ArenaEMP", "animPostFxNamesCompact"}, {"ext_fx_stop", "ArenaEMP", "animPostFxNamesCompact"}, {"ext_fx_get", "ArenaEMP", "animPostFxNamesCompact"},
		{"ext_radio_unlock", "RADIO_01_CLASS_ROCK", "radioStations"}, {"ext_radio_lock", "RADIO_01_CLASS_ROCK", "radioStations"}, {"ext_radio_setlist", "RADIO_01_CLASS_ROCK", "radioStations"}, {"ext_radio_clear", "RADIO_01_CLASS_ROCK", "radioStations"}, {"ext_radio_mix", "RADIO_01_CLASS_ROCK", "radioStations"}, {"ext_radio_time", "RADIO_01_CLASS_ROCK", "radioStations"}, {"ext_radio_track", "RADIO_01_CLASS_ROCK", "radioStations"},
		{"ext_timecycle_source", "polluted", "timecycleModifiers"},
		{"ext_emitter", "se_mp_apt_11_3", "staticEmitters"}, {"ext_emitter_radio", "RADIO_01_CLASS_ROCK", "radioStations"},
		{"ext_speech", "ACULT_AJAA", "speeches"},
	}
	for _, tc := range cases {
		t.Run(tc.marker, func(t *testing.T) {
			for _, item := range h.completion(tc.marker).Items {
				if item.Label == tc.label {
					if item.TextEdit == nil || item.Documentation == nil || !strings.Contains(item.Documentation.Value, tc.file+".json") {
						t.Fatalf("missing edit or source: %#v", item)
					}
					return
				}
			}
			t.Fatalf("missing %q", tc.label)
		})
	}
	for _, tc := range []struct{ marker, unexpected string }{
		{"ext_timecycle_destination", "polluted"}, {"ext_emitter_local", "se_mp_apt_11_3"}, {"ext_emitter_radio_local", "RADIO_01_CLASS_ROCK"}, {"ext_speech_local", "ACULT_AJAA"},
	} {
		if completionHasLabel(h.completion(tc.marker), tc.unexpected) {
			t.Errorf("%s: unexpected completion %q", tc.marker, tc.unexpected)
		}
	}
	shadow := newFiveMFixtureHarness(t, "resource_gta_direct_shadow")
	for _, tc := range []struct{ marker, unexpected string }{
		{"ext_emitter_global", "se_mp_apt_11_3"}, {"ext_emitter_radio_global", "RADIO_01_CLASS_ROCK"}, {"ext_speech_global", "ACULT_AJAA"},
	} {
		if completionHasLabel(shadow.completion(tc.marker), tc.unexpected) {
			t.Errorf("%s: project function received native completion %q", tc.marker, tc.unexpected)
		}
	}
}
