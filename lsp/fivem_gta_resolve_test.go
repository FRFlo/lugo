package lsp

import "testing"

func TestFiveMGTAGlobalShadow(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_shadow")
	for _, marker := range []string{"shadow_cam", "shadow_anim", "shadow_audio", "shadow_particle"} {
		for _, item := range h.completion(marker).Items {
			if item.Detail == "GTA V animation" || item.Detail == "GTA V sound" || item.Detail == "GTA V particle dictionary" || item.Detail == "GTA V · camShakeTypesCompact" {
				t.Errorf("%s: global function received native completion %q", marker, item.Label)
			}
		}
	}
	for _, diag := range h.diagnostics("resource/client.lua") {
		if diag.Code == "fivem-empty-gta-value" {
			t.Fatalf("global function received native diagnostic: %#v", diag)
		}
	}
}
