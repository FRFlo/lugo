package localization

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestLiteralMessageKeysExist(t *testing.T) {
	goKey := regexp.MustCompile(`(?:\bmessage|\.message)\("([\w.:-]+)"\s*\)|localization\.Message\([^,]+,\s*"([\w.:-]+)"\s*\)`)
	jsKey := regexp.MustCompile(`\bt\("([\w.:-]+)"\s*[,)]`)
	pythonKey := regexp.MustCompile(`\bmessage\("([\w.:-]+)"\s*\)`)
	for _, dir := range []string{".", "lsp", "mcpserver", "parser", "vscode", "cmd/rage-lua-natives", "scripts/benchmark-gate", "scripts/workspace-perf", "scripts/lsp-benchmark"} {
		entries, err := os.ReadDir(filepath.Join("..", dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || strings.Contains(name, "test") {
				continue
			}
			pattern := goKey
			if strings.HasSuffix(name, ".js") {
				pattern = jsKey
			} else if strings.HasSuffix(name, ".py") {
				pattern = pythonKey
			} else if !strings.HasSuffix(name, ".go") {
				continue
			}
			data, err := os.ReadFile(filepath.Join("..", dir, name))
			if err != nil {
				t.Fatal(err)
			}
			for _, match := range pattern.FindAllStringSubmatch(string(data), -1) {
				for _, key := range match[1:] {
					if key != "" && english[key] == "" {
						t.Errorf("%s/%s references missing message %q", dir, name, key)
					}
				}
			}
		}
	}
}

func TestParserMessagesAreUniqueAndTranslated(t *testing.T) {
	seen := make(map[string]string)
	for key, english := range english {
		if !strings.HasPrefix(key, "parser.") {
			continue
		}
		if previous, exists := seen[english]; exists {
			t.Errorf("parser messages %q and %q have the same english text", previous, key)
		}
		seen[english] = key
		if french[key] == "" {
			t.Errorf("missing french message for %q", key)
		}
		if got := ParserMessage("fr", english); got != french[key] {
			t.Errorf("ParserMessage(%q) = %q", key, got)
		}
	}
	if got := ParserMessage("fr", "external error"); got != "external error" {
		t.Errorf("unknown parser error = %q", got)
	}
}

func TestMessageLocaleFallback(t *testing.T) {
	for _, tc := range []struct{ locale, want string }{
		{"fr", "Ce bloc est vide."},
		{"FR-ca", "Ce bloc est vide."},
		{"", "This block is empty."},
		{"de", "This block is empty."},
		{"france", "This block is empty."},
	} {
		if got := Message(tc.locale, "empty-block"); got != tc.want {
			t.Errorf("Message(%q) = %q, want %q", tc.locale, got, tc.want)
		}
	}
	if got := Message("fr", "missing.key"); got != "missing.key" {
		t.Errorf("unknown key = %q", got)
	}
}

func TestParserErrorKeysAreCatalogued(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "parser", "parser.go"))
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`p\.error(?:At)?\([^\n]*"(parser\.[\w.-]+)"\)`)
	matches := pattern.FindAllStringSubmatch(string(data), -1)
	if len(matches) == 0 {
		t.Fatal("no parser error keys found")
	}
	for _, match := range matches {
		key := match[1]
		if english[key] == "" || french[key] == "" {
			t.Errorf("parser error %q is missing from a catalog", key)
		}
	}
}

func TestCatalogsMatch(t *testing.T) {
	verb := regexp.MustCompile(`%[sdqvwT]`)
	for key, message := range english {
		if french[key] == "" {
			t.Errorf("missing French message %q", key)
		}
		if !reflect.DeepEqual(verb.FindAllString(message, -1), verb.FindAllString(french[key], -1)) {
			t.Errorf("format arguments differ for %q", key)
		}
	}
	for key := range french {
		if english[key] == "" {
			t.Errorf("missing English message %q", key)
		}
	}
}

func TestCatalogsExcludeGeneratedNativeDocumentation(t *testing.T) {
	for _, catalog := range []map[string]string{english, french} {
		for key := range catalog {
			if strings.HasPrefix(key, "stdlib.native.") {
				t.Errorf("generated native documentation must not be catalogued: %q", key)
			}
		}
	}
}

func TestStdlibDocumentationMessagesAreUnique(t *testing.T) {
	seen := make(map[string]string)
	for key, text := range english {
		if !strings.HasPrefix(key, "stdlib.") {
			continue
		}
		if previous, exists := seen[text]; exists && french[previous] != french[key] {
			t.Errorf("stdlib messages %q and %q have the same English text but different translations", previous, key)
		}
		seen[text] = key
	}
}

func TestStdlibDocumentationPreservesFencedCode(t *testing.T) {
	english := "Receives any number of arguments and prints their values to stdout."
	french := "Reçoit un nombre quelconque d’arguments et affiche leurs valeurs sur la sortie standard."
	input := english + "\n```lua\n" + english + "\n```\n" + english
	want := french + "\n```lua\n" + english + "\n```\n" + french
	if got := StdlibDocumentation("fr", input); got != want {
		t.Fatalf("documentation = %q, want %q", got, want)
	}
}
