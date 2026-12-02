package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAIPLandRadioLSP(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_ipl_radio")
	for _, tc := range []struct{ marker, text string }{{"ipl_info", "prologue01"}, {"ipl_escaped", "prologue01"}, {"radio_info", "Los Santos Rock Radio"}, {"radio_track_alias", "Los Santos Rock Radio"}, {"radio_initial", "Los Santos Rock Radio"}} {
		hover := h.hover(tc.marker)
		if hover == nil || !strings.Contains(hover.Contents.Value, tc.text) {
			t.Errorf("%s: missing metadata: %#v", tc.marker, hover)
		}
	}
}
