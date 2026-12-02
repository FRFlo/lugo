package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAInteriorModLSP(t *testing.T) {
	interiors := newFiveMFixtureHarness(t, "resource_gta_interiors")
	hover := interiors.hover("interior_origin")
	if hover == nil || !strings.Contains(hover.Contents.Value, "do not predict") {
		t.Fatalf("missing cautious interior hover: %#v", hover)
	}
	found := false
	for _, item := range interiors.completion("interior_type").Items {
		if item.Label == "V_Michael" && item.TextEdit != nil {
			found = true
			break
		}
	}
	if !found {
		t.Error("missing interior candidate")
	}
	mods := newFiveMFixtureHarness(t, "resource_gta_vehicle_mods")
	hover = mods.hover("mod_type")
	if hover == nil || !strings.Contains(hover.Contents.Value, "VMT_WHEELS") {
		t.Fatalf("missing mod type hover: %#v", hover)
	}
	found = false
	for _, item := range mods.completion("mod_type").Items {
		if item.Label == "23" && item.TextEdit != nil {
			found = true
			break
		}
	}
	if !found {
		t.Error("missing mod type completion")
	}
}
