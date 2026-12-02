package lsp

import "testing"

func TestFiveMGTAParticleEffectCompletion(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_particle_effects")
	complete := func(marker string) (CompletionList, bool) {
		m := h.requireMarker(marker)
		doc := h.docForMarker(marker)
		return h.server.gtaParticleEffectCompletion(doc, doc.Tree.Offset(m.Position.Line, m.Position.Character))
	}
	for _, tc := range []struct{ marker, name string }{{"effect_direct", "ent_dst_concrete_large"}, {"effect_local_assign", "bul_gravel_heli"}, {"effect_local_arg", "bul_gravel_heli"}} {
		list, ok := complete(tc.marker)
		if !ok || !completionHasLabel(list, tc.name) {
			t.Errorf("%s: expected %q, got ok=%v", tc.marker, tc.name, ok)
		}
	}
	for _, marker := range []string{"effect_interrupted", "effect_side_effect", "effect_custom", "effect_branch", "effect_shadow", "effect_global_arg"} {
		if _, ok := complete(marker); ok {
			t.Errorf("%s: unexpected inferred asset", marker)
		}
	}
}

func TestFiveMGTAParticleEffectAliases(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_particle_effects")
	for _, marker := range []string{"effect_alias_set", "effect_alias_use"} {
		if !completionHasLabel(h.completion(marker), "ent_dst_concrete_large") {
			t.Errorf("%s: missing effect", marker)
		}
	}
	shadow := newFiveMFixtureHarness(t, "resource_gta_alias_shadow")
	for _, marker := range []string{"effect_alias_shadow", "effect_alias_shadow_global"} {
		m := shadow.requireMarker(marker)
		doc := shadow.docForMarker(marker)
		if _, ok := shadow.server.gtaParticleEffectCompletion(doc, doc.Tree.Offset(m.Position.Line, m.Position.Character)); ok {
			t.Errorf("%s: project function mistaken for particle alias", marker)
		}
	}
}
