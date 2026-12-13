package features

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/FRFlo/lugo/live"
	"github.com/FRFlo/lugo/localization"
	"github.com/google/jsonschema-go/jsonschema"
)

func testConfig(t *testing.T) *live.Config {
	t.Helper()
	config, err := live.ParseConfig([]byte(`{"environment":"development","server":{"address":"127.0.0.1:30120"},"companion":{"token":{"env":"LUGO_FEATURES_TEST_TOKEN"}},"clients":[{"name":"me","identifier":"license:1"}],"dataDir":` + quote(t.TempDir()) + `}`))
	if err != nil {
		t.Fatal(err)
	}
	return config
}

func quote(s string) string { data, _ := json.Marshal(s); return string(data) }

func TestEveryActionIsDocumentedAndWellFormed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	env, err := Start(ctx, testConfig(t), noWorkspace{})
	if err != nil {
		t.Fatal(err)
	}
	actions := env.Registry.Actions()
	if len(actions) == 0 {
		t.Fatal("no action registered")
	}
	tools := map[string]string{}
	for _, action := range actions {
		key := "live.action." + action.Name
		for _, locale := range []string{"en", "fr"} {
			if text := localization.Message(locale, key); text == key || len(text) < 20 {
				t.Errorf("%s has no %s description", action.Name, locale)
			}
		}
		if localization.Message("fr", key) == localization.Message("en", key) {
			t.Errorf("%s: the French description is the English one", action.Name)
		}
		tool := ToolName(action.Name)
		if len(tool) > 64 {
			t.Errorf("tool name %s is longer than 64 characters", tool)
		}
		if other, exists := tools[tool]; exists {
			t.Errorf("%s and %s are both %s", other, action.Name, tool)
		}
		tools[tool] = action.Name
		var schema jsonschema.Schema
		if err := json.Unmarshal(action.Input, &schema); err != nil {
			t.Errorf("%s: invalid schema: %v", action.Name, err)
			continue
		}
		if _, err := schema.Resolve(nil); err != nil {
			t.Errorf("%s: schema does not resolve: %v", action.Name, err)
		}
		var top struct {
			AdditionalProperties *bool `json:"additionalProperties"`
		}
		_ = json.Unmarshal(action.Input, &top)
		if top.AdditionalProperties == nil || *top.AdditionalProperties {
			t.Errorf("%s: the schema must set additionalProperties false", action.Name)
		}
	}
}

func TestStartRegistersCoreAndTheAgentStarts(t *testing.T) {
	env, err := Start(context.Background(), testConfig(t), noWorkspace{})
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, action := range env.Registry.Actions() {
		names[action.Name] = true
	}
	for _, want := range []string{"live.status", "live.stop", "live.timeline"} {
		if !names[want] {
			t.Errorf("%s is not registered", want)
		}
	}
	if _, err := StartAgent(context.Background(), testConfig(t)); err != nil {
		t.Fatal(err)
	}
}
