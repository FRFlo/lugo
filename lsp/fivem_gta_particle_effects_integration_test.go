package lsp

import "testing"

func TestFiveMGTAParticleEffectLSP(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_particle_effects")
	for _, item := range h.completion("effect_direct").Items {
		if item.Label == "ent_dst_concrete_large" && item.TextEdit != nil {
			return
		}
	}
	t.Fatal("missing particle effect completion with explicit edit")
}
