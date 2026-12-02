package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTADecorationCompletion(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_decorations")
	complete := func(marker string) (CompletionList, bool) {
		m := h.requireMarker(marker)
		doc := h.docForMarker(marker)
		return h.server.gtaDecorationCompletion(doc, doc.Tree.Offset(m.Position.Line, m.Position.Character))
	}
	for _, tc := range []struct{ marker, label string }{
		{"dec_collection", "multiplayer_overlays"},
		{"dec_overlay", "FM_CREW_M_000_A"},
		{"dec_joaat", "FM_CREW_M_000_A"},
		{"dec_numeric", "FM_CREW_M_000_A"},
		{"dec_signed", "MP_IHeartLC_000_M"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			list, ok := complete(tc.marker)
			if !ok {
				t.Fatal("unsupported context")
			}
			for _, item := range list.Items {
				if item.Label != tc.label {
					continue
				}
				if item.TextEdit == nil || item.Documentation == nil || !strings.Contains(item.Documentation.Value, "pedOverlayCollections.json") {
					t.Fatalf("missing edit or source: %#v", item)
				}
				return
			}
			t.Fatalf("missing %q", tc.label)
		})
	}
	for _, marker := range []string{"dec_custom", "dec_dynamic", "dec_local"} {
		if _, ok := complete(marker); ok {
			t.Errorf("%s: unexpected completion", marker)
		}
	}
	list, ok := complete("dec_overlay")
	if !ok || completionHasLabel(list, "MP_IHeartLC_000_M") {
		t.Fatal("overlays from a different collection were offered")
	}
}

func TestFiveMGTADecorationShadow(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_decorations_shadow")
	for _, marker := range []string{"dec_global_same", "dec_global_other", "dec_joaat_shadow"} {
		m := h.requireMarker(marker)
		doc := h.docForMarker(marker)
		if _, ok := h.server.gtaDecorationCompletion(doc, doc.Tree.Offset(m.Position.Line, m.Position.Character)); ok {
			t.Errorf("%s: project function was mistaken for a native", marker)
		}
	}
}

func TestFiveMGTADecorationCompletionLimit(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_decorations")
	m := h.requireMarker("dec_limit")
	doc := h.docForMarker("dec_limit")
	list, ok := h.server.gtaDecorationCompletion(doc, doc.Tree.Offset(m.Position.Line, m.Position.Character))
	if !ok || !list.IsIncomplete || len(list.Items) != 100 {
		t.Fatalf("completion = ok %v, incomplete %v, %d items", ok, list.IsIncomplete, len(list.Items))
	}
}
