package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAHairColorAssistance(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_hair")
	for _, tc := range []struct{ marker, color string }{
		{"hair_primary", "#1C1F21"},
		{"hair_highlight", "#272A2C"},
		{"hair_nested", "#312E2C"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			m := h.requireMarker(tc.marker)
			doc := h.docForMarker(tc.marker)
			hover := h.server.gtaHairColorHover(doc, uint32(m.Offset))
			if hover == nil || !strings.Contains(hover.Contents.Value, tc.color) || !strings.Contains(hover.Contents.Value, "Freemode") {
				t.Fatalf("unexpected hover: %#v", hover)
			}
		})
	}
	for _, marker := range []string{"hair_wrong", "hair_unknown", "hair_dynamic", "hair_local"} {
		m := h.requireMarker(marker)
		if hover := h.server.gtaHairColorHover(h.docForMarker(marker), uint32(m.Offset)); hover != nil {
			t.Errorf("%s: unexpected hover %#v", marker, hover)
		}
	}
	m := h.requireMarker("hair_primary")
	list, ok := h.server.gtaHairColorCompletion(h.docForMarker("hair_primary"), uint32(m.Offset))
	if !ok {
		t.Fatal("missing hair colour completion")
	}
	for _, item := range list.Items {
		if item.Label == "0" && item.TextEdit != nil && strings.Contains(item.Detail, "#1C1F21") {
			return
		}
	}
	t.Fatal("missing hair colour index 0 completion")
}

func TestFiveMGTAHairGlobalShadow(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_hair_shadow")
	m := h.requireMarker("hair_global")
	doc := h.docForMarker("hair_global")
	if hover := h.server.gtaHairColorHover(doc, uint32(m.Offset)); hover != nil {
		t.Errorf("project function received native hover: %#v", hover)
	}
	if _, ok := h.server.gtaHairColorCompletion(doc, uint32(m.Offset)); ok {
		t.Error("project function received native completion")
	}
}
