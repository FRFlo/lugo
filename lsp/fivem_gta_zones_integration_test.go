package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAZoneLSPHover(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_zones")
	hover := h.hover("zone_single")
	if hover == nil || !strings.Contains(hover.Contents.Value, "Possible GTA V zones") || !strings.Contains(hover.Contents.Value, "may differ") {
		t.Fatalf("missing cautious zone hover: %#v", hover)
	}
}

func TestFiveMGTAZoneNativeHoverPreserved(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_zones")
	hover := h.hover("zone_function")
	if hover == nil || !strings.Contains(hover.Contents.Value, "GetNameOfZone") || strings.Contains(hover.Contents.Value, "Possible GTA V zones") {
		t.Fatalf("native hover was replaced: %#v", hover)
	}
}
