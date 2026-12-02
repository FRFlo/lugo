package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAExplosionAssistance(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_explosion")
	for _, tc := range []struct{ marker, name, dump string }{
		{"exp_grenade", "GRENADE", "EXP_TAG_GRENADE"},
		{"exp_owned", "AIR_DEFENCE", "EXP_TAG_AIR_DEFENCE"},
		{"exp_hex", "AIR_DEFENCE", "EXP_TAG_AIR_DEFENCE"},
		{"exp_any", "DONTCARE", ""},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			marker := h.requireMarker(tc.marker)
			doc := h.docForMarker(tc.marker)
			hover := h.server.gtaExplosionHover(doc, uint32(marker.Offset))
			if hover == nil || !strings.Contains(hover.Contents.Value, tc.name) || (tc.dump != "" && !strings.Contains(hover.Contents.Value, tc.dump)) {
				t.Fatalf("unexpected hover: %#v", hover)
			}
		})
	}
	for _, marker := range []string{"exp_unknown", "exp_wrong", "exp_dynamic", "exp_local", "exp_global"} {
		m := h.requireMarker(marker)
		if got := h.server.gtaExplosionHover(h.docForMarker(marker), uint32(m.Offset)); got != nil {
			t.Errorf("%s: unexpected hover: %#v", marker, got)
		}
	}
	m := h.requireMarker("exp_owned")
	list, ok := h.server.gtaExplosionCompletion(h.docForMarker("exp_owned"), uint32(m.Offset))
	if !ok {
		t.Fatal("missing explosion completion")
	}
	found := false
	for _, item := range list.Items {
		if item.Label == "42" && item.TextEdit != nil && strings.Contains(item.Detail, "AIR_DEFENCE") {
			found = true
		}
	}
	if !found {
		t.Fatal("missing explicit numeric completion for AIR_DEFENCE")
	}
}
