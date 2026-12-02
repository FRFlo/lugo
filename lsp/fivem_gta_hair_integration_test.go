package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAHairLSP(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_hair")
	hover := h.hover("hair_primary")
	if hover == nil || !strings.Contains(hover.Contents.Value, "#1C1F21") {
		t.Fatalf("missing hair colour hover: %#v", hover)
	}
	for _, item := range h.completion("hair_primary").Items {
		if item.Label == "0" && item.TextEdit != nil {
			return
		}
	}
	t.Fatal("missing hair colour completion")
}
