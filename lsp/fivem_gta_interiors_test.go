package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAInteriorCompletion(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_interiors")
	complete := func(marker string) (CompletionList, bool) {
		m := h.requireMarker(marker)
		return h.server.gtaInteriorCompletion(h.docForMarker(marker), uint32(m.Offset))
	}
	list, ok := complete("interior_type")
	if !ok || !completionHasLabel(list, "V_Michael") {
		t.Fatalf("missing documented interior candidate: ok=%v", ok)
	}
	list, ok = complete("interior_limit")
	if !ok || len(list.Items) != 3 || list.IsIncomplete || completionHasLabel(list, "ap1_01_b_lsiaterm_subway") {
		t.Fatalf("unexpected documented types: ok=%v count=%d incomplete=%v", ok, len(list.Items), list.IsIncomplete)
	}
	if _, ok := complete("interior_local"); ok {
		t.Fatal("local function received native completion")
	}
	shadow := newFiveMFixtureHarness(t, "resource_gta_interiors_shadow")
	m := shadow.requireMarker("interior_global_other")
	if _, ok := shadow.server.gtaInteriorCompletion(shadow.docForMarker("interior_global_other"), uint32(m.Offset)); ok {
		t.Fatal("global function received native completion")
	}
}

func TestFiveMGTAInteriorNearbyOrigin(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_interiors")
	for _, marker := range []string{"interior_origin", "interior_coord"} {
		m := h.requireMarker(marker)
		hover := h.server.gtaInteriorHover(h.docForMarker(marker), uint32(m.Offset))
		if hover == nil || !strings.Contains(hover.Contents.Value, "v_michael") || !strings.Contains(hover.Contents.Value, "do not predict") {
			t.Errorf("%s: expected cautious origin hover: %#v", marker, hover)
		}
	}
	for _, marker := range []string{"interior_dynamic", "interior_far", "interior_function"} {
		m := h.requireMarker(marker)
		if hover := h.server.gtaInteriorHover(h.docForMarker(marker), uint32(m.Offset)); hover != nil {
			t.Errorf("%s: unexpected origin hover: %#v", marker, hover)
		}
	}
	shadow := newFiveMFixtureHarness(t, "resource_gta_interiors_shadow")
	m := shadow.requireMarker("interior_global")
	if hover := shadow.server.gtaInteriorHover(shadow.docForMarker("interior_global"), uint32(m.Offset)); hover != nil {
		t.Fatalf("global function received native hover: %#v", hover)
	}
}
