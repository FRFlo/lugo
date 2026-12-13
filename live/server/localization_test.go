package server

import (
	"testing"

	"github.com/FRFlo/lugo/localization"
)

func TestEveryActionIsDescribedInBothLanguages(t *testing.T) {
	env := newEnv(t, liveServerConfig())
	_ = Register(env)
	for _, action := range env.Registry.Actions() {
		key := "live.action." + action.Name
		en, fr := localization.Message("en", key), localization.Message("fr", key)
		if en == key || fr == key || en == fr {
			t.Errorf("%s: en=%q fr=%q", key, en, fr)
		}
	}
}
