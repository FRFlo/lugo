package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAModelHoverLSP(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_model_hover")
	hover := h.hover("hover_signed")
	if hover == nil || !strings.Contains(hover.Contents.Value, "adder") || !strings.Contains(hover.Contents.Value, "0xB779A091") {
		t.Fatalf("missing model hover: %#v", hover)
	}
}
