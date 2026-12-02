package lsp

import (
	"strings"
	"testing"
)

func TestFiveMGTAWeaponExplosionHairExtendedLSP(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_weapon_more")
	for _, marker := range []string{"more_weapon_first", "more_weapon_second", "more_weapon_third", "more_weapon_ninth", "more_weapon_lowercase"} {
		t.Run(marker, func(t *testing.T) {
			if !completionHasLabel(h.completion(marker), "WEAPON_PISTOL") {
				t.Fatal("missing weapon hash completion")
			}
		})
	}
	for _, marker := range []string{"more_wrong_ammo", "more_global_shadow", "more_local_shadow"} {
		for _, item := range h.completion(marker).Items {
			if item.Label == "WEAPON_PISTOL" && strings.Contains(item.Detail, "GTA V") {
				t.Errorf("%s: unexpected weapon completion", marker)
			}
		}
	}
	for _, marker := range []string{"more_exp_area", "more_exp_sphere", "more_exp_entity_area", "more_exp_alias_area"} {
		hover := h.hover(marker)
		if hover == nil || !strings.Contains(hover.Contents.Value, "AIR_DEFENCE") {
			t.Errorf("%s: missing explosion hover: %#v", marker, hover)
		}
	}
	if hover := h.hover("more_hair"); hover == nil || !strings.Contains(hover.Contents.Value, "#1C1F21") {
		t.Errorf("missing hair palette hover: %#v", hover)
	}
}

func TestFiveMGTAExtendedEnumShadowLSP(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_weapon_more_shadow")
	for _, marker := range []string{"more_exp_global", "more_hair_local"} {
		hover := h.hover(marker)
		if hover != nil && (strings.Contains(hover.Contents.Value, "AIR_DEFENCE") || strings.Contains(hover.Contents.Value, "Freemode hair colour")) {
			t.Errorf("%s: user function received native hover: %#v", marker, hover)
		}
		for _, item := range h.completion(marker).Items {
			if strings.Contains(item.Detail, "GTA V explosion") || strings.Contains(item.Detail, "GTA V freemode hair") {
				t.Errorf("%s: user function received native completion: %#v", marker, item)
				break
			}
		}
	}
}
