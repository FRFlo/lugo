package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCIConfigFileErrors(t *testing.T) {
	if path := os.Getenv("LUGO_TEST_CI_FILE"); path != "" {
		os.Args = []string{"lugo", "--ci", path}
		main()
		return
	}
	t.Setenv("LUGO_MCP_LOCALE", "fr")
	root := t.TempDir()
	protected := filepath.Join(root, "protected.json")
	if err := os.WriteFile(protected, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(protected, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(protected, 0600) })
	for _, tc := range []struct{ name, path, want string }{
		{"missing", filepath.Join(root, "missing.json"), "Fichier de configuration CI introuvable"},
		{"permission", protected, "Accès refusé au fichier de configuration CI"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "permission" {
				if _, err := os.ReadFile(tc.path); err == nil {
					t.Skip("current user can read a file without permissions")
				}
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestCIConfigFileErrors$")
			cmd.Env = append(os.Environ(), "LUGO_TEST_CI_FILE="+tc.path)
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(output), tc.want) || !strings.Contains(string(output), tc.path) {
				t.Fatalf("output = %q, error = %v", output, err)
			}
		})
	}
}

func TestParseCLI(t *testing.T) {
	for _, tc := range []struct {
		name, locale, wantCI, wantText string
		args                           []string
		wantCode                       int
	}{
		{"valid", "fr", "ci.json", "", []string{"--ci", "ci.json"}, -1},
		{"terminated", "fr", "", "", []string{"--", "--unknown"}, -1},
		{"help french", "fr", "", "Utilisation de lugo :", []string{"--help"}, 0},
		{"help english", "en", "", "Usage of lugo:", []string{"--help"}, 0},
		{"unknown french", "fr", "", "option inconnue : -unknown", []string{"--unknown"}, 2},
		{"unknown english", "en", "", "flag provided but not defined: -unknown", []string{"--unknown"}, 2},
		{"missing argument", "fr", "", "option nécessitant une valeur : -ci", []string{"--ci"}, 2},
		{"invalid syntax", "fr", "", "syntaxe d’option invalide : ---ci", []string{"---ci"}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			ci, code := parseCLI(tc.args, "lugo", tc.locale, &output)
			if ci != tc.wantCI || code != tc.wantCode || !strings.Contains(output.String(), tc.wantText) {
				t.Fatalf("parseCLI = %q, %d, %q", ci, code, output.String())
			}
			if tc.wantCode == 2 && !strings.Contains(output.String(), "-ci string") {
				t.Fatalf("missing usage: %q", output.String())
			}
		})
	}
}
