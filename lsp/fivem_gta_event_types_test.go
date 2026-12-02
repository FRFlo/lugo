package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAEventTypeAssistance(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_event_types")
	for _, tc := range []struct{ marker, name string }{
		{"ev_damage", "EVENT_DAMAGE"},
		{"ev_shocking", "EVENT_SHOCKING_CAR_CRASH"},
		{"ev_invalid", "EVENT_INVALID"},
		{"ev_hex", "EVENT_DAMAGE"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			m := h.requireMarker(tc.marker)
			doc := h.docForMarker(tc.marker)
			hover := h.server.gtaEventTypeHover(doc, uint32(m.Offset))
			if hover == nil || !strings.Contains(hover.Contents.Value, tc.name) || !strings.Contains(hover.Contents.Value, "vary by game build") {
				t.Fatalf("unexpected hover: %#v", hover)
			}
		})
	}
	for _, marker := range []string{"ev_unknown", "ev_wrong", "ev_dynamic", "ev_local"} {
		m := h.requireMarker(marker)
		if hover := h.server.gtaEventTypeHover(h.docForMarker(marker), uint32(m.Offset)); hover != nil {
			t.Errorf("%s: unexpected hover %#v", marker, hover)
		}
	}
	m := h.requireMarker("ev_damage")
	list, ok := h.server.gtaEventTypeCompletion(h.docForMarker("ev_damage"), uint32(m.Offset))
	if !ok {
		t.Fatal("missing event completion")
	}
	for _, item := range list.Items {
		if item.Label == "17" && item.TextEdit != nil && strings.Contains(item.Detail, "EVENT_DAMAGE") {
			return
		}
	}
	t.Fatal("missing EVENT_DAMAGE completion")
}

func TestFiveMGTAEventTypeGlobalShadow(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_event_type_shadow")
	for _, marker := range []string{"ev_global_same", "ev_global_other"} {
		m := h.requireMarker(marker)
		doc := h.docForMarker(marker)
		if hover := h.server.gtaEventTypeHover(doc, uint32(m.Offset)); hover != nil {
			t.Errorf("%s: project function received native hover: %#v", marker, hover)
		}
		if _, ok := h.server.gtaEventTypeCompletion(doc, uint32(m.Offset)); ok {
			t.Errorf("%s: project function received native completion", marker)
		}
	}
}
