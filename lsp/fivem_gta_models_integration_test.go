package lsp

import "testing"

func TestFiveMGTAModelLSPCompletion(t *testing.T) {
	h := newFiveMFixtureHarness(t, "resource_gta_models")
	list := h.completion("model_vehicle")
	for _, item := range list.Items {
		if item.Label == "adder" && item.TextEdit != nil {
			return
		}
	}
	t.Fatal("missing vehicle hash completion with an explicit edit")
}
