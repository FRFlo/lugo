package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAParticleCompletion(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_particles")
	for _, tc := range []struct{ marker, label string }{
		{"particle_request", "core"},
		{"particle_use", "scr_indep_fireworks"},
		{"particle_case", "core"},
	} {
		t.Run(tc.marker, func(t *testing.T) {
			list := h.completion(tc.marker)
			for _, item := range list.Items {
				if item.Label != tc.label {
					continue
				}
				if item.Documentation == nil || !strings.Contains(item.Documentation.Value, "particleEffectsCompact.json") || item.TextEdit == nil {
					t.Fatalf("missing source or edit: %#v", item)
				}
				doc := h.docForMarker(tc.marker)
				start := doc.Tree.Offset(item.TextEdit.Range.Start.Line, item.TextEdit.Range.Start.Character)
				end := doc.Tree.Offset(item.TextEdit.Range.End.Line, item.TextEdit.Range.End.Character)
				if got := string(doc.Source()[:start]) + item.TextEdit.NewText + string(doc.Source()[end:]); !strings.Contains(got, "'"+tc.label+"'") {
					t.Fatalf("incorrect inserted value: %s", got)
				}
				return
			}
			t.Fatalf("missing completion %q", tc.label)
		})
	}
	for _, marker := range []string{"particle_local", "particle_effect"} {
		if completionHasLabel(h.completion(marker), "core") {
			t.Errorf("%s: unintended particle completion", marker)
		}
	}
	list := h.completion("particle_limit")
	if len(list.Items) != 100 || !list.IsIncomplete {
		t.Fatalf("list = %d, incomplete=%t", len(list.Items), list.IsIncomplete)
	}
}

func TestFiveMGTAParticleAliases(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_particles")
	for _, marker := range []string{"alias_ptfx_set", "alias_ptfx_use"} {
		if !completionHasLabel(h.completion(marker), "core") {
			t.Errorf("%s: missing core", marker)
		}
	}
	shadow := newFiveMFixtureHarness(t, "resource_gta_alias_shadow")
	for _, marker := range []string{"alias_shadow_local", "alias_shadow_ptfx_global"} {
		m := shadow.requireMarker(marker)
		doc := shadow.docForMarker(marker)
		if _, ok := shadow.server.gtaParticleCompletion(doc, doc.Tree.Offset(m.Position.Line, m.Position.Character)); ok {
			t.Errorf("%s: project function mistaken for particle alias", marker)
		}
	}
}
