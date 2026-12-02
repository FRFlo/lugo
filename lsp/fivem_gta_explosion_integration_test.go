package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAExplosionLSP(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_explosion")
	hover := h.hover("exp_owned")
	if hover == nil || !strings.Contains(hover.Contents.Value, "AIR_DEFENCE") {
		t.Fatalf("missing explosion hover: %#v", hover)
	}
	for _, item := range h.completion("exp_owned").Items {
		if item.Label == "42" && item.TextEdit != nil {
			return
		}
	}
	t.Fatal("missing explosion ID completion")
}
