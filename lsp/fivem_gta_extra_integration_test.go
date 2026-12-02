package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAExtraLSP(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_vehicle_colors")
	hover := h.hover("color_paint")
	if hover == nil || !strings.Contains(hover.Contents.Value, "Metallic Black") {
		t.Fatalf("missing colour hover: %#v", hover)
	}
	found := false
	for _, item := range h.completion("color_paint").Items {
		if item.Label == "0" && item.TextEdit != nil {
			found = true
			break
		}
	}
	if !found {
		t.Error("missing colour completion")
	}
	found = false
	decorations := newFiveMFixtureHarness(t, "resource_gta_decorations")
	for _, item := range decorations.completion("dec_overlay").Items {
		if item.Label == "FM_CREW_M_000_A" && item.TextEdit != nil {
			found = true
			break
		}
	}
	if !found {
		t.Error("missing decoration completion")
	}
}
