package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAIPLandRadioMetadata(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_ipl_radio")
	for _, tc := range []struct {
		marker   string
		expected []string
	}{
		{"ipl_info", []string{"prologue01", "basegame", "4729.81", "ipls.json", "does not indicate"}},
		{"radio_info", []string{"RADIO_01_CLASS_ROCK", "Los Santos Rock Radio", "Genre code: `1`", "radioStations.json"}},
		{"radio_vehicle", []string{"Los Santos Rock Radio"}},
		{"radio_emitter", []string{"Los Santos Rock Radio"}},
		{"ipl_escaped", []string{"prologue01", "basegame"}},
		{"radio_track", []string{"Los Santos Rock Radio"}},
		{"radio_track_alias", []string{"Los Santos Rock Radio"}},
		{"radio_initial", []string{"Los Santos Rock Radio"}},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			m := h.requireMarker(tc.marker)
			hover := h.server.gtaIPLandRadioHover(h.docForMarker(tc.marker), uint32(m.Offset))
			if hover == nil {
				t.Fatal("missing hover")
			}
			for _, expected := range tc.expected {
				if !strings.Contains(hover.Contents.Value, expected) {
					t.Errorf("missing %q in %q", expected, hover.Contents.Value)
				}
			}
		})
	}
	for _, marker := range []string{"ipl_unknown", "radio_wrong", "radio_dynamic", "ipl_local"} {
		m := h.requireMarker(marker)
		if got := h.server.gtaIPLandRadioHover(h.docForMarker(marker), uint32(m.Offset)); got != nil {
			t.Errorf("%s: unexpected hover %#v", marker, got)
		}
	}
	shadow := newFiveMFixtureHarness(t, "resource_gta_ipl_radio_shadow")
	m := shadow.requireMarker("radio_global")
	if got := shadow.server.gtaIPLandRadioHover(shadow.docForMarker("radio_global"), uint32(m.Offset)); got != nil {
		t.Fatalf("global function received native hover: %#v", got)
	}
}
