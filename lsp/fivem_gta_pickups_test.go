package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAPickupCompletion(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_pickups")
	complete := func(marker string) (CompletionList, bool) {
		m := h.requireMarker(marker)
		doc := h.docForMarker(marker)
		return h.server.gtaPickupCompletion(doc, doc.Tree.Offset(m.Position.Line, m.Position.Character))
	}
	for _, marker := range []string{"pickup_backtick", "pickup_joaat", "pickup_hashkey", "pickup_toggle"} {
		t.Run(marker, func(t *testing.T) {
			list, ok := complete(marker)
			if !ok {
				t.Fatal("expected pickup context")
			}
			for _, item := range list.Items {
				if item.Label != "PICKUP_WEAPON_PISTOL50" {
					continue
				}
				if item.TextEdit == nil || item.Documentation == nil || !strings.Contains(item.Documentation.Value, "pickup hash `0x6C5B941A`") || !strings.Contains(item.Documentation.Value, "W_PI_PISTOL50") || !strings.Contains(item.Documentation.Value, "pickupTypes.json") {
					t.Fatalf("missing type hash, model, source or edit: %#v", item)
				}
				doc := h.docForMarker(marker)
				start := doc.Tree.Offset(item.TextEdit.Range.Start.Line, item.TextEdit.Range.Start.Character)
				end := doc.Tree.Offset(item.TextEdit.Range.End.Line, item.TextEdit.Range.End.Character)
				got := string(doc.Source()[:start]) + item.TextEdit.NewText + string(doc.Source()[end:])
				if !strings.Contains(got, "PICKUP_WEAPON_PISTOL50") {
					t.Fatalf("edit did not replace full string: %s", got)
				}
				return
			}
			t.Fatal("missing pickup")
		})
	}
	if list, ok := complete("pickup_limit"); !ok || !list.IsIncomplete || len(list.Items) != 100 {
		t.Fatalf("pickup results are not bounded: ok=%v incomplete=%v count=%d", ok, list.IsIncomplete, len(list.Items))
	}
	for _, marker := range []string{"pickup_model_wrong", "pickup_local", "pickup_plain"} {
		if _, ok := complete(marker); ok {
			t.Errorf("%s: unexpected pickup completion", marker)
		}
	}
}

func TestFiveMGTAPickupGlobalShadow(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_pickup_shadow")
	for _, marker := range []string{"pickup_global_same", "pickup_global_other", "pickup_hash_shadow"} {
		m := h.requireMarker(marker)
		doc := h.docForMarker(marker)
		if _, ok := h.server.gtaPickupCompletion(doc, doc.Tree.Offset(m.Position.Line, m.Position.Character)); ok {
			t.Errorf("%s: project function was mistaken for a native", marker)
		}
	}
}
