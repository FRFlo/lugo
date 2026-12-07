package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/FRFlo/lugo/ast"
	"github.com/FRFlo/lugo/localization"
)

func TestBuiltinEventDescriptionsHaveTranslations(t *testing.T) {
	for name, event := range EventsBuiltin {
		key := "event.description." + name
		for _, locale := range []string{"en", "fr"} {
			if got := localization.Message(locale, key); got == "" || got == key {
				t.Errorf("event %q has no %s description", name, locale)
			}
		}
		if event.Name != name {
			t.Errorf("event %q has name %q; its description lookup would use the wrong key", name, event.Name)
		}
	}
}

func TestBuiltinFrameworkDetailsAreTranslated(t *testing.T) {
	s := &Server{locale: "fr"}
	for _, pack := range FrameworkAdapterPacks() {
		for _, symbol := range pack.Symbols {
			got := s.frameworkCompletionDetail(symbol.Detail)
			if got == "" || got == symbol.Detail {
				t.Errorf("%s: %q has no French detail: %q", pack.Name, symbol.Name, got)
			}
		}
	}
	if got := s.frameworkCompletionDetail("description personnalisée"); got != "description personnalisée" {
		t.Fatalf("custom detail changed: %q", got)
	}
}

func TestLocaleDiagnostics(t *testing.T) {
	for _, tt := range []struct {
		name, locale, want, wantAction string
	}{
		{"default", "", "This block is empty.", "Remove empty 'do' block"},
		{"french", "fr", "Ce bloc est vide.", "Supprimer le bloc 'do' vide"},
		{"regional french", "fr-CA", "Ce bloc est vide.", "Supprimer le bloc 'do' vide"},
		{"unsupported", "de", "This block is empty.", "Remove empty 'do' block"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := newFiveMFixtureHarnessWithoutIndex(t)
			h.writeWorkspaceFile("main.lua", "do end\n")
			params, err := json.Marshal(InitializeParams{Locale: tt.locale})
			if err != nil {
				t.Fatal(err)
			}
			h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: params})
			applyCodeActionClientCaps(h.server, `{"codeActionLiteralSupport":{"codeActionKind":{"valueSet":["quickfix"]}}}`)
			h.server.DiagEmptyBlock = true
			h.reindex()
			for _, diag := range h.diagnostics("main.lua") {
				if diag.Code == "empty-block" {
					if diag.Message != tt.want {
						t.Fatalf("diagnostic = %q, want %q", diag.Message, tt.want)
					}
					actions := h.codeActions("main.lua", diag.Range, []Diagnostic{diag})
					for _, action := range actions {
						if action.Title == tt.wantAction && action.Edit != nil {
							return
						}
					}
					t.Fatalf("localized diagnostic has no removal fix: %#v", actions)
				}
			}
			t.Fatal("empty-block diagnostic not found")
		})
	}
}

func TestLocaleDoesNotChangeQuickFixEdit(t *testing.T) {
	var baseline []TextEdit
	for _, locale := range []string{"en", "fr"} {
		h := newFiveMFixtureHarnessWithoutIndex(t)
		h.writeWorkspaceFile("main.lua", "do end\n")
		params, _ := json.Marshal(InitializeParams{Locale: locale})
		h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: params})
		applyCodeActionClientCaps(h.server, `{"codeActionLiteralSupport":{"codeActionKind":{"valueSet":["quickfix"]}}}`)
		h.server.DiagEmptyBlock = true
		h.reindex()
		uri := h.server.pathToURI(filepath.Join(h.root, "main.lua"))
		var edits []TextEdit
		for _, diag := range h.diagnostics("main.lua") {
			if diag.Code != "empty-block" {
				continue
			}
			for _, action := range h.codeActions("main.lua", diag.Range, []Diagnostic{diag}) {
				if action.Edit != nil && len(action.Edit.Changes[uri]) > 0 {
					edits = action.Edit.Changes[uri]
					break
				}
			}
		}
		if len(edits) == 0 {
			t.Fatalf("%s: no quick-fix edit", locale)
		}
		if baseline == nil {
			baseline = edits
		} else if !reflect.DeepEqual(edits, baseline) {
			t.Fatalf("%s: edits = %#v, want %#v", locale, edits, baseline)
		}
	}
}

func TestFrenchManifestDiagnosticKeepsCleanupFix(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("resource/fxmanifest.lua", "fx_version 'cerulean'\ngame 'gta5'\ndependency 'resource'\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.reindex()
	uri := h.server.pathToURI(filepath.Join(h.root, "resource", "fxmanifest.lua"))
	for _, diag := range h.diagnostics("resource/fxmanifest.lua") {
		if diag.Code == "fivem-self-dependency" {
			if diag.Message != "La ressource 'resource' dépend d’elle-même." {
				t.Fatalf("diagnostic = %q", diag.Message)
			}
			action, ok := h.server.manifestCleanupQuickFix(h.server.Documents[uri], uri, diag)
			if !ok || action.Title != "Supprimer la directive de manifeste redondante" {
				t.Fatal("localized diagnostic lost its cleanup fix")
			}
			return
		}
	}
	t.Fatal("self-dependency diagnostic not found")
}

func TestFrenchEventDiagnosticKeepsQuickFix(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("resource/fxmanifest.lua", "fx_version 'cerulean'\ngame 'gta5'\nserver_script 'server.lua'\n")
	h.writeWorkspaceFile("resource/server.lua", "TriggerServerEvent('custom:event', 7)\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.reindex()
	uri := h.server.pathToURI(filepath.Join(h.root, "resource", "server.lua"))
	for _, diag := range h.diagnostics("resource/server.lua") {
		if diag.Code == "fivem-event-direction" {
			if diag.Message != "TriggerServerEvent dans un script serveur — utilisez TriggerEvent pour les événements locaux" {
				t.Fatalf("diagnostic = %q", diag.Message)
			}
			action, ok := h.server.eventDirectionQuickFix(h.server.Documents[uri], uri, diag)
			if !ok || action.Title != "Utiliser 'TriggerEvent' pour un événement local" || action.Edit.Changes[uri][0].NewText != "TriggerEvent" {
				t.Fatalf("quick fix = %#v, ok = %v", action, ok)
			}
			return
		}
	}
	t.Fatal("event direction diagnostic not found")
}

func TestFrenchEventNameQuickFixes(t *testing.T) {
	for _, tc := range []struct {
		name, serverEvent, file, code, target, replacement string
	}{
		{"unknown", "custom:helo", "resource/server.lua", "fivem-unknown-event", "resource/server.lua", "'custom:hello'"},
		{"unregistered", "custom:hello", "resource/client.lua", "fivem-unregistered-net-event", "resource/server.lua", "RegisterNetEvent('custom:hello')\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFiveMFixtureHarnessWithoutIndex(t)
			h.writeWorkspaceFile("resource/fxmanifest.lua", "fx_version 'cerulean'\ngame 'gta5'\nclient_script 'client.lua'\nserver_script 'server.lua'\n")
			h.writeWorkspaceFile("resource/client.lua", "TriggerServerEvent('custom:hello', 1)\n")
			h.writeWorkspaceFile("resource/server.lua", "AddEventHandler('"+tc.serverEvent+"', function() end)\n")
			h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
			h.reindex()
			uri := h.server.pathToURI(filepath.Join(h.root, tc.file))
			target := h.server.pathToURI(filepath.Join(h.root, tc.target))
			for _, diag := range h.diagnostics(tc.file) {
				if diag.Code != tc.code {
					continue
				}
				var action CodeAction
				var ok bool
				if tc.name == "unknown" {
					action, ok = h.server.unknownEventQuickFix(h.server.Documents[uri], uri, diag)
				} else {
					action, ok = h.server.unregisteredEventQuickFix(h.server.Documents[uri], uri, diag)
				}
				if !ok || action.Edit == nil || len(action.Edit.Changes[target]) == 0 || action.Edit.Changes[target][0].NewText != tc.replacement {
					t.Fatalf("action = %#v, ok = %v", action, ok)
				}
				return
			}
			t.Fatalf("diagnostic %s not found", tc.code)
		})
	}
}

func TestFrenchManifestDirectiveKeepsQuickFix(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("resource/fxmanifest.lua", "Client_script 'main.lua'\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.reindex()
	uri := h.server.pathToURI(filepath.Join(h.root, "resource", "fxmanifest.lua"))
	for _, diag := range h.diagnostics("resource/fxmanifest.lua") {
		if diag.Code == "fivem-manifest-unknown-directive" {
			if diag.Message != "Directive de manifeste inconnue 'Client_script'. Les directives doivent utiliser des identifiants en minuscules ; les API d’exécution ne sont pas disponibles dans les fichiers de manifeste." {
				t.Fatalf("diagnostic = %q", diag.Message)
			}
			action, ok := h.server.manifestDirectiveQuickFix(h.server.Documents[uri], uri, diag)
			if !ok || action.Title != "Remplacer la directive du manifeste par 'client_script'" || action.Edit.Changes[uri][0].NewText != "client_script" {
				t.Fatalf("quick fix = %#v, ok = %v", action, ok)
			}
			return
		}
	}
	t.Fatal("manifest directive diagnostic not found")
}

func TestFrenchCommandDiagnosticAndAlternatives(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("fxmanifest.lua", "fx_version 'cerulean'\ngame 'gta5'\nclient_script 'client.lua'\n")
	h.writeWorkspaceFile("client.lua", "RegisterKeyMapping('inspect', 'Inspect', 'keyboard', 'I')\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.reindex()
	uri := h.server.pathToURI(filepath.Join(h.root, "client.lua"))
	for _, diag := range h.diagnostics("client.lua") {
		if diag.Code == "fivem-command-missing-declaration" {
			if !strings.Contains(diag.Message, "commande non déclarée 'inspect'") {
				t.Fatalf("diagnostic = %q", diag.Message)
			}
			actions := h.server.fiveMCommandQuickFixes(h.server.Documents[uri], uri, diag)
			if len(actions) != 2 || actions[0].Title != "Déclarer 'inspect' comme restreinte (permission ACE requise)" || actions[1].Title != "Déclarer 'inspect' comme non restreinte" {
				t.Fatalf("actions = %#v", actions)
			}
			if !strings.Contains(actions[0].Edit.Changes[uri][0].NewText, "RegisterCommand('inspect'") {
				t.Fatal("command skeleton was not preserved")
			}
			return
		}
	}
	t.Fatal("command diagnostic not found")
}

func TestFrenchOALDiagnosticKeepsQuickFix(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("resource/fxmanifest.lua", "fx_version 'cerulean'\ngame 'gta5'\nuse_experimental_fxv2_oal 'yes'\nclient_script 'client.lua'\n")
	h.writeWorkspaceFile("resource/client.lua", "local pos = vector3(1, 2, 3)\nSetEntityCoords(PlayerPedId(), pos)\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.reindex()
	uri := h.server.pathToURI(filepath.Join(h.root, "resource", "client.lua"))
	for _, diag := range h.diagnostics("resource/client.lua") {
		if diag.Code == "fivem-oal-vector-argument" {
			if !strings.Contains(diag.Message, "Transmettez explicitement ses composantes .x, .y, .z") {
				t.Fatalf("diagnostic = %q", diag.Message)
			}
			action, ok := h.server.oalVectorQuickFix(h.server.Documents[uri], uri, diag)
			if !ok || action.Title != "Transmettre explicitement les composantes vector3" || action.Edit.Changes[uri][0].NewText != "pos.x, pos.y, pos.z" {
				t.Fatalf("quick fix = %#v, ok = %v", action, ok)
			}
			return
		}
	}
	t.Fatal("OAL vector diagnostic not found")
}

func TestFrenchPerformanceDiagnosticAndDelayFixes(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("fxmanifest.lua", "fx_version 'cerulean'\ngame 'gta5'\nclient_script 'client.lua'\n")
	h.writeWorkspaceFile("client.lua", "while true do\n  Wait(0)\nend\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.server.DiagFiveMPerformance = true
	h.reindex()
	uri := h.server.pathToURI(filepath.Join(h.root, "client.lua"))
	for _, diag := range h.diagnostics("client.lua") {
		if diag.Code == "fivem-performance-wait-zero" {
			if !strings.Contains(diag.Message, "cette boucle serrée appelle Wait(0)") {
				t.Fatalf("diagnostic = %q", diag.Message)
			}
			actions := fiveMPerformanceQuickFixes(h.server.Documents[uri], uri, diag, h.server.locale)
			if len(actions) != 2 || actions[0].Title != "Définir le délai Wait à 100 ms" || actions[0].Edit.Changes[uri][0].NewText != "100" {
				t.Fatalf("actions = %#v", actions)
			}
			return
		}
	}
	t.Fatal("performance diagnostic not found")
}

func TestFrenchStateBagDiagnosticKeepsQuickFix(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("resource/fxmanifest.lua", "fx_version 'cerulean'\ngame 'gta5'\nshared_script 'shared.lua'\n")
	h.writeWorkspaceFile("resource/shared.lua", "LocalPlayer.state:set('Health', 1)\nlocal x = LocalPlayer.state.health\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.reindex()
	uri := h.server.pathToURI(filepath.Join(h.root, "resource", "shared.lua"))
	doc := h.server.Documents[uri]
	for _, diag := range h.server.buildFiveMStateBagDiagnostics(doc) {
		if diag.Code == "fivem-state-bag-inconsistent-key" {
			if diag.Message != "La clé de state bag 'health' diffère de la clé indexée 'Health'." {
				t.Fatalf("diagnostic = %q", diag.Message)
			}
			action, ok := h.server.stateBagKeyQuickFix(doc, uri, diag)
			if !ok || action.Title != "Remplacer la clé de state bag par 'Health'" || action.Edit.Changes[uri][0].NewText != "Health" {
				t.Fatalf("quick fix = %#v, ok = %v", action, ok)
			}
			return
		}
	}
	t.Fatal("state bag diagnostic not found")
}

func TestFrenchWorkspaceProgress(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("main.lua", "print('hello')\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.server.workDoneProgressSupport = true
	h.resetRPC()
	h.server.refreshWorkspace()
	reader := bufio.NewReader(bytes.NewReader(h.rpcOut.Bytes()))
	for {
		message, err := ReadMessage(reader)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		var notification struct {
			Method string `json:"method"`
			Params struct {
				Value struct {
					Message string `json:"message"`
				} `json:"value"`
			} `json:"params"`
		}
		if err := json.Unmarshal(message, &notification); err != nil {
			t.Fatal(err)
		}
		if notification.Method == "$/progress" && notification.Params.Value.Message == "Analyse des diagnostics : 1/1 fichiers" {
			return
		}
	}
	t.Fatal("French diagnostic progress notification not found")
}

func TestFrenchWorkspaceProgressLifecycle(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("main.lua", "print('hello')\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.server.workDoneProgressSupport = true
	h.resetRPC()
	h.server.refreshWorkspace()
	reader := bufio.NewReader(bytes.NewReader(h.rpcOut.Bytes()))
	var values []string
	for {
		message, err := ReadMessage(reader)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		var notification struct {
			Method string `json:"method"`
			Params struct {
				Value struct {
					Title   string `json:"title"`
					Message string `json:"message"`
				} `json:"value"`
			} `json:"params"`
		}
		if err := json.Unmarshal(message, &notification); err != nil {
			t.Fatal(err)
		}
		if notification.Method == "$/progress" {
			values = append(values, notification.Params.Value.Title, notification.Params.Value.Message)
		}
	}
	joined := strings.Join(values, "\n")
	for _, want := range []string{"Lugo : préparation de l’espace de travail", "fichiers à traiter trouvés", "Analyse des diagnostics de l’espace de travail", "Espace de travail prêt en"} {
		if !strings.Contains(joined, want) {
			t.Errorf("progression %q absente de %q", want, joined)
		}
	}
}

func TestFrenchCircularResourceDiagnostic(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("alpha/fxmanifest.lua", "fx_version 'cerulean'\ngame 'gta5'\ndependency 'beta'\n")
	h.writeWorkspaceFile("beta/fxmanifest.lua", "fx_version 'cerulean'\ngame 'gta5'\ndependency 'alpha'\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.reindex()
	for _, diag := range h.diagnostics("alpha/fxmanifest.lua") {
		if diag.Code == "fivem-circular-dependency" {
			if !strings.HasPrefix(diag.Message, "Dépendance circulaire entre ressources FiveM détectée") || !strings.Contains(diag.Message, "alpha") || !strings.Contains(diag.Message, "beta") {
				t.Fatalf("diagnostic = %q", diag.Message)
			}
			return
		}
	}
	t.Fatal("circular dependency diagnostic not found")
}

func TestFrenchServerConfigDiagnostic(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("server.cfg", "exec server.cfg\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.server.DiagFiveMServerConfig = true
	h.resetRPC()
	h.server.publishFiveMServerConfigDiagnostics()
	var notification struct {
		Params PublishDiagnosticsParams `json:"params"`
	}
	if err := json.Unmarshal(h.lastNotification("textDocument/publishDiagnostics"), &notification); err != nil {
		t.Fatal(err)
	}
	if len(notification.Params.Diagnostics) != 1 || !strings.HasPrefix(notification.Params.Diagnostics[0].Message, "cycle d’inclusions de configuration : ") {
		t.Fatalf("diagnostics = %#v", notification.Params.Diagnostics)
	}
}

func TestCILocaleAppliesToAnnotationsAndSARIF(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.lua"), []byte("do end\n"), 0600); err != nil {
		t.Fatal(err)
	}
	config := CIConfig{
		Locale:           "fr-CA",
		WorkspaceFolders: []string{root},
		Settings:         defaultInitializationOptions(),
		CIPolicy:         CIPolicy{SARIFPath: "report.sarif"},
	}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(root, "ci.json")
	if err := os.WriteFile(configPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	s := NewServer("test")
	s.Writer = &output
	if got := s.RunCI(configPath); got != 0 {
		t.Fatalf("RunCI = %d, output = %q", got, output.String())
	}
	if !strings.Contains(output.String(), "Ce bloc est vide.") {
		t.Fatalf("CI annotations = %q", output.String())
	}
	report, err := os.ReadFile(filepath.Join(root, "report.sarif"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(report), "Ce bloc est vide.") {
		t.Fatalf("SARIF report = %s", report)
	}
}

func TestCILocaleBeforeConfigAndExplicitOverride(t *testing.T) {
	t.Setenv("LUGO_MCP_LOCALE", "fr")
	root := t.TempDir()
	missing := NewServer("test")
	if got := missing.RunCI(filepath.Join(root, "missing.json")); got != 1 || missing.locale != "fr" {
		t.Fatalf("missing config: exit = %d, locale = %q", got, missing.locale)
	}
	invalidPath := filepath.Join(root, "invalid.json")
	if err := os.WriteFile(invalidPath, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	invalid := NewServer("test")
	if got := invalid.RunCI(invalidPath); got != 1 || invalid.locale != "fr" {
		t.Fatalf("invalid config: exit = %d, locale = %q", got, invalid.locale)
	}
	validPath := filepath.Join(root, "valid.json")
	if err := os.WriteFile(validPath, []byte(`{"locale":"en"}`), 0600); err != nil {
		t.Fatal(err)
	}
	valid := NewServer("test")
	valid.Writer = io.Discard
	if got := valid.RunCI(validPath); got != 0 || valid.locale != "en" {
		t.Fatalf("valid config: exit = %d, locale = %q", got, valid.locale)
	}
}

func TestCIJSONErrorLocalization(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{`{`, "fin inattendue du JSON à l’octet"},
		{`{"locale": }`, "caractère '}' invalide à l’octet"},
		{`{"locale": 5}`, "valeur nombre incompatible avec le type string du champ locale à l’octet"},
	} {
		var cfg CIConfig
		err := json.Unmarshal([]byte(tc.input), &cfg)
		if err == nil {
			t.Fatalf("expected error for %s", tc.input)
		}
		if got := ciJSONError("fr-CA", []byte(tc.input), err); !strings.Contains(got, tc.want) {
			t.Errorf("French error = %q, want %q", got, tc.want)
		}
		if got := ciJSONError("en", []byte(tc.input), err); got != err.Error() {
			t.Errorf("English error = %q, want %q", got, err)
		}
	}
}

func TestCIJSONErrorLocalizedValuesAndUnicode(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{`{"locale": é}`, "caractère 'é' invalide à l’octet 12"},
		{`{"locale": true}`, "valeur booléenne incompatible"},
		{`{"locale": []}`, "valeur tableau incompatible"},
		{`{"locale": {}}`, "valeur objet incompatible"},
		{`{"workspaceFolders": "test"}`, "valeur chaîne incompatible"},
	} {
		var cfg CIConfig
		err := json.Unmarshal([]byte(tc.input), &cfg)
		if err == nil {
			t.Fatalf("expected error for %s", tc.input)
		}
		if got := ciJSONError("fr", []byte(tc.input), err); !strings.Contains(got, tc.want) {
			t.Errorf("error = %q, want %q", got, tc.want)
		}
	}
}

func TestCIJSONErrorRetainsSyntaxContext(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{`{"locale" ! "fr"}`, "après une clé d’objet"},
		{`{"locale": }`, "lecture d’une valeur"},
		{`{"locale": 1.}`, "après le séparateur décimal"},
		{`{"locale": trXe}`, "dans le littéral true (u attendu)"},
		{`{"locale": "\u00xz"}`, "dans une séquence Unicode"},
	} {
		var cfg CIConfig
		err := json.Unmarshal([]byte(tc.input), &cfg)
		if err == nil {
			t.Fatalf("expected error for %s", tc.input)
		}
		if got := ciJSONError("fr", []byte(tc.input), err); !strings.Contains(got, tc.want) {
			t.Errorf("error = %q, want context %q", got, tc.want)
		}
	}
}

func TestFrenchProtocolErrorPreservesCode(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.server.initializeReceived = true
	h.resetRPC()
	h.server.handleMessage(Request{RPC: "2.0", ID: 2, Method: "missing/example"})
	var response struct {
		Error ResponseError `json:"error"`
	}
	if err := json.Unmarshal(h.lastResponse(2), &response); err != nil {
		t.Fatal(err)
	}
	if response.Error.Code != -32601 || response.Error.Message != "méthode introuvable : missing/example" {
		t.Fatalf("error = %#v", response.Error)
	}
}

func TestMCPLocaleAppliesToDiagnostics(t *testing.T) {
	t.Setenv("LUGO_MCP_LOCALE", "fr")
	root := t.TempDir()
	path := filepath.Join(root, "main.lua")
	if err := os.WriteFile(path, []byte("do end\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := NewMCPWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	missingURI := s.MCPDocumentURI(filepath.Join(root, "missing.lua"))
	if _, err := s.MCPDiagnostics(missingURI); err == nil || err.Error() != "le document n’est pas indexé : "+missingURI {
		t.Fatalf("missing document error = %v", err)
	}
	result, err := s.MCPDiagnostics(s.MCPDocumentURI(path))
	if err != nil {
		t.Fatal(err)
	}
	var params PublishDiagnosticsParams
	if err := json.Unmarshal(result, &params); err != nil {
		t.Fatal(err)
	}
	for _, diag := range params.Diagnostics {
		if diag.Code == "empty-block" && diag.Message == "Ce bloc est vide." {
			return
		}
	}
	t.Fatalf("MCP diagnostics = %#v", params.Diagnostics)
}

func TestFrenchFormattingValidationPreservesErrorCode(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.server.FeatureFormatting = true
	for name, handler := range map[string]func(Request){"document": h.server.handleFormatting, "range": h.server.handleRangeFormatting} {
		t.Run(name, func(t *testing.T) {
			h.resetRPC()
			handler(Request{RPC: "2.0", ID: 2, Params: json.RawMessage(`{"textDocument":{"uri":"file:///main.lua"},"options":{"tabSize":0,"insertSpaces":true},"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":0}}}`)})
			var response struct {
				Error ResponseError `json:"error"`
			}
			if err := json.Unmarshal(h.lastResponse(2), &response); err != nil {
				t.Fatal(err)
			}
			if response.Error.Code != -32602 || response.Error.Message != "tabSize doit être compris entre 1 et 16" {
				t.Fatalf("error = %#v", response.Error)
			}
		})
	}
}

func TestFrenchLuaDiagnosticQuickFix(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("main.lua", "local function f() return ... end\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	applyCodeActionClientCaps(h.server, `{"codeActionLiteralSupport":{"codeActionKind":{"valueSet":["quickfix"]}}}`)
	h.reindex()
	for _, diag := range h.diagnostics("main.lua") {
		if diag.Code == "incorrect-vararg" {
			for _, action := range h.codeActions("main.lua", diag.Range, []Diagnostic{diag}) {
				if action.Title == "Ajouter un paramètre variadique" && action.Edit != nil {
					return
				}
			}
			t.Fatal("French vararg quick fix not found")
		}
	}
	t.Fatal("incorrect-vararg diagnostic not found")
}

func TestFrenchBuiltinEventHoverAndCompletion(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("fxmanifest.lua", "fx_version 'cerulean'\ngame 'gta5'\nserver_script 'server.lua'\n")
	h.writeWorkspaceFile("server.lua", "AddEventHandler(\"--[[@event_hover]]playerConnecting\", function() end)\nTriggerServerEvent(\"--[[@event_completion]]\")\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.reindex()
	hover := h.hover("event_hover")
	if hover == nil || !strings.Contains(hover.Contents.Value, "lorsqu’un joueur se connecte au serveur") || !strings.Contains(hover.Contents.Value, "Profil : SERVER") || !strings.Contains(hover.Contents.Value, "gestionnaire") {
		t.Fatalf("hover = %#v", hover)
	}
	item := completionItemByLabel(h.completion("event_completion"), "playerConnecting")
	if item == nil || item.Documentation == nil || !strings.Contains(item.Documentation.Value, "lorsqu’un joueur se connecte au serveur") {
		t.Fatalf("completion = %#v", item)
	}
}

func TestFrenchHoverLabelsKeepUserDocumentation(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("main.lua", "---@param value string user supplied description\n---@return string result from user\nlocal function --[[@hover_function]]f(value) return value end\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.reindex()
	hover := h.hover("hover_function")
	if hover == nil || !strings.Contains(hover.Contents.Value, "Paramètres") || !strings.Contains(hover.Contents.Value, "Valeurs de retour") || !strings.Contains(hover.Contents.Value, "user supplied description") {
		t.Fatalf("hover = %#v", hover)
	}
}

func TestFrenchDiagnosticInterpolatesIdentifier(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("main.lua", "print(missing_global)\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.server.DiagUndefinedGlobals = true
	h.reindex()
	for _, diag := range h.diagnostics("main.lua") {
		if diag.Code == "undefined-global" && diag.Message == "Variable globale non définie 'missing_global'." {
			return
		}
	}
	t.Fatal("French diagnostic did not retain the undefined identifier")
}

func TestFrenchParserDiagnostic(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("main.lua", "function bad(..., a) end\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr-CA"}`)})
	h.reindex()
	for _, diag := range h.diagnostics("main.lua") {
		if diag.Code == "parse-error" && diag.Message == "erreur de syntaxe : le paramètre variadique '...' doit être le dernier paramètre" {
			return
		}
	}
	t.Fatal("French parser diagnostic not found")
}

func TestStdlibDocumentationLocale(t *testing.T) {
	for _, tc := range []struct{ locale, want string }{
		{"en", "Receives any number of arguments and prints their values to stdout."},
		{"fr-CA", "Reçoit un nombre quelconque d’arguments et affiche leurs valeurs sur la sortie standard."},
		{"de", "Receives any number of arguments and prints their values to stdout."},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			h := newFiveMFixtureHarnessWithoutIndex(t)
			h.writeWorkspaceFile("main.lua", "--[[@print_hover]]print('hello')\n")
			params, err := json.Marshal(InitializeParams{Locale: tc.locale})
			if err != nil {
				t.Fatal(err)
			}
			h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: params})
			h.reindex()
			hover := h.hover("print_hover")
			if hover == nil || !strings.Contains(hover.Contents.Value, tc.want) {
				t.Fatalf("hover = %#v; want %q", hover, tc.want)
			}
		})
	}
}

func TestStdlibTranslationLeavesWorkspaceDocumentationUntouched(t *testing.T) {
	s := &Server{locale: "fr"}
	text := "Receives any number of arguments and prints their values to stdout."
	if got := s.stdlibDocumentation(&Document{URI: "file:///workspace/main.lua"}, text); got != text {
		t.Fatalf("workspace documentation changed: %q", got)
	}
}

func TestFrenchStdlibSignatureDocumentation(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("main.lua", "print(--[[@print_signature]]'hello')\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.reindex()
	help := h.signatureHelp("print_signature")
	if help == nil || len(help.Signatures) == 0 || help.Signatures[0].Documentation == nil || !strings.Contains(help.Signatures[0].Documentation.Value, "Reçoit un nombre quelconque d’arguments") {
		t.Fatalf("signature help = %#v", help)
	}
}

func TestNonNativeStdlibDescriptionsAreCatalogued(t *testing.T) {
	data, err := os.ReadFile("../localization/en.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog map[string]string
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	known := make(map[string]bool)
	for key, value := range catalog {
		if strings.HasPrefix(key, "stdlib.") {
			known[value] = true
		}
	}
	entries, err := stdlibFS.ReadDir("stdlib")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".lua") || strings.HasPrefix(entry.Name(), "natives_") {
			continue
		}
		data, err := stdlibFS.ReadFile("stdlib/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "---") && !strings.HasPrefix(line, "---@") && !known[line[3:]] {
				t.Errorf("%s: description absent du catalogue : %q", entry.Name(), line[3:])
			}
		}
	}
}

func TestNativeDocumentationKeepsUpstreamText(t *testing.T) {
	description := "This native does not have an official description.\nNativeDB Introduced: v323\n```lua\n-- Define the allowed model hashes\n```"
	meta := fiveMNativeMetadata{Namespace: "CFX", Context: "shared", Doc: &LuaDoc{Description: "**`CFX` `shared`**\n[Native Documentation](https://example.test)\n" + description}}
	for _, locale := range []string{"en", "fr"} {
		if got := fiveMNativeDocumentation(meta, locale); !strings.Contains(got, description) {
			t.Fatalf("%s native documentation = %q", locale, got)
		}
	}
	s := &Server{locale: "fr"}
	text := "Receives any number of arguments and prints their values to stdout."
	if got := s.stdlibDocumentation(&Document{URI: embeddedStdlibURIPrefix + "natives_client.lua"}, text); got != text {
		t.Fatalf("native fallback changed: %q", got)
	}
}

func TestFrenchCompletionDetails(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("main.lua", "--[[@framework_completion]]ESX\n")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.server.FrameworkAdapters = selectFrameworkAdapters([]FrameworkAdapterConfig{{Name: "esx"}})
	h.reindex()
	item := completionItemByLabel(h.completion("framework_completion"), "esx:playerLoaded")
	if item == nil || item.Detail != "événement ESX" {
		t.Fatalf("framework completion = %#v", item)
	}
	if got := h.server.frameworkCompletionDetail("custom description"); got != "custom description" {
		t.Fatalf("custom detail = %q", got)
	}
}

func TestFrenchManifestCompletionDetail(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	s.locale = "fr"
	addFiveMTestDocument(t, s, filepath.Join(root, "resource", "client.lua"), "return true")
	manifest := addFiveMTestDocument(t, s, filepath.Join(root, "resource", "fxmanifest.lua"), "client_script 'client.lua'\n")
	items := s.manifestPathCompletions(manifest, 15)
	for _, item := range items {
		if item.Label == "client.lua" {
			if item.Detail != "chemin de manifeste" {
				t.Fatalf("detail = %q", item.Detail)
			}
			return
		}
	}
	t.Fatalf("manifest completion missing: %#v", items)
}

func TestFrenchManifestLinkTooltip(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	s.locale = "fr"
	s.Writer = new(bytes.Buffer)
	addFiveMTestDocument(t, s, filepath.Join(root, "resource", "client.lua"), "return true")
	manifest := addFiveMTestDocument(t, s, filepath.Join(root, "resource", "fxmanifest.lua"), "client_script 'client.lua'\n")
	params, _ := json.Marshal(DocumentLinkParams{TextDocument: TextDocumentIdentifier{URI: manifest.URI}})
	s.handleDocumentLink(Request{RPC: "2.0", ID: 1, Params: params})
	var links []DocumentLink
	decodeManifestResponse(t, s, &links)
	if len(links) != 1 || links[0].Tooltip != "Ouvrir client.lua" {
		t.Fatalf("manifest links = %#v", links)
	}
}

func TestFrenchSyntheticDocumentSymbols(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	s.locale = "fr"
	s.Writer = new(bytes.Buffer)
	doc := addFiveMTestDocument(t, s, filepath.Join(root, "main.lua"), "local function outer() return function() end end\nregister(function() end)\n")
	params, _ := json.Marshal(DocumentSymbolParams{TextDocument: TextDocumentIdentifier{URI: doc.URI}})
	s.handleDocumentSymbol(Request{RPC: "2.0", ID: 1, Params: params})
	var symbols []DocumentSymbol
	decodeManifestResponse(t, s, &symbols)
	data, err := json.Marshal(symbols)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"outer", "(fonction retournée)", "fonction de rappel dans register"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("symbol %q missing from %s", want, data)
		}
	}
}

func TestFrenchSyntheticCallHierarchyNames(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	s.locale = "fr"
	doc := addFiveMTestDocument(t, s, filepath.Join(root, "main.lua"), "register(function() end)\n")
	var anonymous ast.NodeID
	for i, node := range doc.Tree.Nodes {
		if node.Kind == ast.KindFunctionExpr {
			anonymous = ast.NodeID(i)
			break
		}
	}
	if anonymous == ast.InvalidNode {
		t.Fatal("anonymous function not found")
	}
	item := s.buildCallHierarchyItemFromDef(doc.URI, doc, anonymous)
	if item.Name != "(fonction anonyme)" || item.URI != doc.URI || item.Kind != SymbolKindFunction {
		t.Fatalf("call hierarchy item = %#v", item)
	}
	data, ok := item.Data.(map[string]any)
	if !ok || data["uri"] != doc.URI || data["defId"] != float64(anonymous) {
		t.Fatalf("call hierarchy identity = %#v", item.Data)
	}
}

func TestFrenchDocumentSymbolKeepsUserParameterName(t *testing.T) {
	s, root := newFiveMProfileTestServer(t)
	s.locale = "fr"
	s.Writer = new(bytes.Buffer)
	doc := addFiveMTestDocument(t, s, filepath.Join(root, "main.lua"), "local function register(handler) end\nregister(function() end)\n")
	params, _ := json.Marshal(DocumentSymbolParams{TextDocument: TextDocumentIdentifier{URI: doc.URI}})
	s.handleDocumentSymbol(Request{RPC: "2.0", ID: 1, Params: params})
	var symbols []DocumentSymbol
	decodeManifestResponse(t, s, &symbols)
	data, err := json.Marshal(symbols)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "handler dans register") {
		t.Fatalf("document symbols = %s", data)
	}
}

func TestFrenchMetatableCompletionDetail(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t)
	h.writeWorkspaceFile("main.lua", `local base = { inherited = true }
local value = setmetatable({}, { __index = base })
value.`+"--[[@completion]]")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.reindex()
	item := completionItemByLabel(h.completion("completion"), "inherited")
	if item == nil || item.Detail != "champ de métatable" {
		t.Fatalf("inherited completion = %#v", item)
	}
}

func TestFrenchNativeHoverKeepsUpstreamDocumentation(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t, "resource_natives")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.reindex()
	hover := h.hover("native_client_call")
	if hover == nil || !strings.Contains(hover.Contents.Value, "Returns the entity handle for the local player ped") || !strings.Contains(hover.Contents.Value, "SET_PLAYER_MODEL") {
		t.Fatalf("native hover = %#v", hover)
	}
}

func TestFrenchNativeCompletionAndSignatureKeepUpstreamDocumentation(t *testing.T) {
	h := newFiveMFixtureHarnessWithoutIndex(t, "resource_natives")
	h.server.handleInitialize(Request{RPC: "2.0", ID: 1, Params: json.RawMessage(`{"locale":"fr"}`)})
	h.reindex()
	const upstream = "Returns the entity handle for the local player ped."
	help := h.signatureHelp("native_native_signature")
	if help == nil || len(help.Signatures) == 0 || help.Signatures[0].Documentation == nil || !strings.Contains(help.Signatures[0].Documentation.Value, upstream) {
		t.Fatalf("native signature = %#v", help)
	}
	items := h.completion("native_native_completion")
	var native *CompletionItem
	for i := range items.Items {
		if items.Items[i].Label == "PlayerPedId" {
			native = &items.Items[i]
			break
		}
	}
	if native == nil {
		t.Fatal("native completion missing")
	}
	params, err := json.Marshal(native)
	if err != nil {
		t.Fatal(err)
	}
	h.resetRPC()
	h.server.handleCompletionResolve(Request{RPC: "2.0", ID: 1, Params: params})
	var response struct {
		Result CompletionItem `json:"result"`
	}
	if err := json.Unmarshal(h.lastResponse(1), &response); err != nil {
		t.Fatal(err)
	}
	if response.Result.Documentation == nil || !strings.Contains(response.Result.Documentation.Value, upstream) {
		t.Fatalf("resolved native completion = %#v", response.Result)
	}
}
