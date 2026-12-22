package game

import (
	"testing"

	"github.com/FRFlo/lugo/localization"
)

func TestEveryActionHasADescription(t *testing.T) {
	r := newRig(t, "127.0.0.1:1")
	for _, a := range r.m.actions() {
		key := "live.action." + a.Name
		en, fr := localization.Message("en", key), localization.Message("fr", key)
		if en == key || fr == key || en == fr {
			t.Errorf("%s: missing or untranslated description", a.Name)
		}
	}
}
