package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAVehicleModType(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_vehicle_mods")
	for _, tc := range []struct{ marker, name string }{{"mod_type", "VMT_WHEELS"}, {"mod_hex", "VMT_WHEELS_REAR_OR_HYDRAULICS"}} {
		t.Run(tc.marker, func(t *testing.T) {
			m := h.requireMarker(tc.marker)
			doc := h.docForMarker(tc.marker)
			hover := h.server.gtaVehicleModTypeHover(doc, uint32(m.Offset))
			if hover == nil || !strings.Contains(hover.Contents.Value, tc.name) || !strings.Contains(hover.Contents.Value, "depend on the vehicle and active mod kit") {
				t.Fatalf("unexpected hover: %#v", hover)
			}
		})
	}
	for _, marker := range []string{"mod_index", "mod_livery", "mod_kit", "mod_unknown", "mod_dynamic", "mod_local"} {
		m := h.requireMarker(marker)
		if hover := h.server.gtaVehicleModTypeHover(h.docForMarker(marker), uint32(m.Offset)); hover != nil {
			t.Errorf("%s: unexpected hover %#v", marker, hover)
		}
	}
	m := h.requireMarker("mod_type")
	list, ok := h.server.gtaVehicleModTypeCompletion(h.docForMarker("mod_type"), uint32(m.Offset))
	if !ok {
		t.Fatal("missing completion")
	}
	for _, item := range list.Items {
		if item.Label == "23" && item.TextEdit != nil && strings.Contains(item.Detail, "VMT_WHEELS") {
			return
		}
	}
	t.Fatal("missing wheels completion")
}

func TestFiveMGTAVehicleModTypeGlobalShadow(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_vehicle_mods_shadow")
	for _, marker := range []string{"mod_global_other", "mod_global_same"} {
		m := h.requireMarker(marker)
		doc := h.docForMarker(marker)
		if hover := h.server.gtaVehicleModTypeHover(doc, uint32(m.Offset)); hover != nil {
			t.Errorf("%s: global function received native hover: %#v", marker, hover)
		}
		if _, ok := h.server.gtaVehicleModTypeCompletion(doc, uint32(m.Offset)); ok {
			t.Errorf("%s: global function received native completion", marker)
		}
	}
}
