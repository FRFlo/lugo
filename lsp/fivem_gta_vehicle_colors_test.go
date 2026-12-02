package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAVehicleColorAssistance(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_vehicle_colors")
	for _, tc := range []struct{ marker, name string }{
		{"color_paint", "Metallic Black"}, {"color_secondary", "Metallic Graphite Black"},
		{"color_wheel", "Metallic Graphite Black"}, {"color_window", "PURE_BLACK"},
		{"color_plate", "ECola"}, {"color_xenon", "ElectricBlue"}, {"color_default", "Default"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			marker := h.requireMarker(tc.marker)
			doc := h.docForMarker(tc.marker)
			hover := h.server.gtaVehicleColorHover(doc, uint32(marker.Offset))
			if hover == nil || !strings.Contains(hover.Contents.Value, tc.name) {
				t.Fatalf("missing %q hover: %#v", tc.name, hover)
			}
			list, ok := h.server.gtaVehicleColorCompletion(doc, uint32(marker.Offset))
			if !ok {
				t.Fatal("missing completion")
			}
			found := false
			for _, item := range list.Items {
				if strings.Contains(item.Detail, tc.name) && item.TextEdit != nil && item.Documentation != nil && strings.Contains(item.Documentation.Value, "vehicleColors.json") {
					found = true
				}
			}
			if !found {
				t.Errorf("missing %q completion", tc.name)
			}
		})
	}
	for _, markerName := range []string{"color_unknown", "color_wrong", "color_local"} {
		marker := h.requireMarker(markerName)
		doc := h.docForMarker(markerName)
		if hover := h.server.gtaVehicleColorHover(doc, uint32(marker.Offset)); hover != nil {
			t.Errorf("%s: unexpected hover", markerName)
		}
	}
}

func TestFiveMGTAVehicleColorGlobalShadow(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_vehicle_color_shadow")
	marker := h.requireMarker("color_global")
	doc := h.docForMarker("color_global")
	if hover := h.server.gtaVehicleColorHover(doc, uint32(marker.Offset)); hover != nil {
		t.Fatalf("global function received vehicle colour hover: %#v", hover)
	}
	if _, ok := h.server.gtaVehicleColorCompletion(doc, uint32(marker.Offset)); ok {
		t.Fatal("global function received vehicle colour completion")
	}
}

func TestFiveMGTAVehicleColorDocumentationARGB(t *testing.T) {
	for _, raw := range []string{"FF080808", "4FFFFFF"} {
		text := gtaVehicleColorDocumentation(gtaVehicleColor{Name: "test", Color: raw}, "WindowColors", "SetVehicleWindowTint")
		if !strings.Contains(text, "(ARGB): `0x"+raw+"`") || strings.Contains(text, "`#"+raw+"`") {
			t.Fatalf("colour is not labelled as ARGB: %s", text)
		}
	}
}
