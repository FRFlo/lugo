package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAExtraCatalogsLSP(t *testing.T) {
	events := newFiveMFixtureHarness(t, "resource_gta_event_types")
	hover := events.hover("ev_damage")
	if hover == nil || !strings.Contains(hover.Contents.Value, "EVENT_DAMAGE") {
		t.Fatalf("missing event hover: %#v", hover)
	}
	found := false
	for _, item := range events.completion("ev_damage").Items {
		if item.Label == "17" && item.TextEdit != nil {
			found = true
			break
		}
	}
	if !found {
		t.Error("missing event completion")
	}
	pickups := newFiveMFixtureHarness(t, "resource_gta_pickups")
	found = false
	for _, item := range pickups.completion("pickup_backtick").Items {
		if item.Label == "PICKUP_WEAPON_PISTOL50" && item.TextEdit != nil {
			found = true
			break
		}
	}
	if !found {
		t.Error("missing pickup completion")
	}
	speeches := newFiveMFixtureHarness(t, "resource_gta_speech")
	found = false
	for _, item := range speeches.completion("speech_name").Items {
		if item.Label == "ACULT_AJAA" && item.TextEdit != nil {
			found = true
			break
		}
	}
	if !found {
		t.Error("missing speech completion")
	}
}
