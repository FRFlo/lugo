package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTADrivingStyleHover(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_flags")
	cases := []struct {
		marker   string
		expected []string
		absent   bool
	}{
		{"flags_combo", []string{"DF_StopForCars", "DF_StopAtLights", "129"}, false},
		{"flags_unknown", []string{"DF_StopForCars", "0x80000000", "not listed"}, false},
		{"flags_zero", []string{"No flags set"}, false},
		{"flags_wrong_arg", nil, true},
		{"flags_local", nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.marker, func(t *testing.T) {
			doc := h.docForMarker(tc.marker)
			mark := h.requireMarker(tc.marker)
			result := h.server.gtaDrivingStyleHover(doc, uint32(mark.Offset))
			if tc.absent {
				if result != nil {
					t.Fatalf("unexpected hover: %#v", result)
				}
				return
			}
			if result == nil {
				t.Fatal("missing hover")
			}
			for _, want := range tc.expected {
				if !strings.Contains(result.Contents.Value, want) {
					t.Errorf("hover %q missing %q", result.Contents.Value, want)
				}
			}
		})
	}
}

func TestFiveMGTADrivingStyleHoverLSP(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_flags")
	hover := h.hover("flags_combo")
	if hover == nil || !strings.Contains(hover.Contents.Value, "DF_StopAtLights") {
		t.Fatalf("LSP hover missing driving style flags: %#v", hover)
	}
}
