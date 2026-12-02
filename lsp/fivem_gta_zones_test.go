package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAZoneCandidates(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_zones")
	for _, tc := range []struct {
		marker string
		want   []string
		ok     bool
	}{
		{"zone_single", []string{"WVine", "West Vinewood", "Possible GTA V zones", "may differ"}, true},
		{"zone_overlap", []string{"AirP", "OCEANA", "may differ"}, true},
		{"zone_arg", []string{"WVine"}, true},
		{"zone_nested", []string{"WVine"}, true},
		{"zone_dynamic", nil, false},
		{"zone_outside", nil, false},
		{"zone_local", nil, false},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			marker := h.requireMarker(tc.marker)
			doc := h.docForMarker(tc.marker)
			text, r, ok := h.server.gtaZoneHover(doc, uint32(marker.Offset))
			if ok != tc.ok {
				t.Fatalf("got ok=%v text=%q", ok, text)
			}
			if ok && r == nil {
				t.Fatal("missing hover range")
			}
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Errorf("missing %q in %q", want, text)
				}
			}
		})
	}
}

func TestFiveMGTAZoneGlobalShadow(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_zone_shadow")
	marker := h.requireMarker("zone_global")
	if text, _, ok := h.server.gtaZoneHover(h.docForMarker("zone_global"), uint32(marker.Offset)); ok {
		t.Fatalf("unexpected hover %q", text)
	}
}
