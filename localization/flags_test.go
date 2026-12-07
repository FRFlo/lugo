package localization

import (
	"bytes"
	"flag"
	"strings"
	"testing"
)

func TestPrintFlagDefaults(t *testing.T) {
	for _, tc := range []struct{ locale, want string }{
		{"en", `(default "lsp/stdlib")`},
		{"fr", `(par défaut : "lsp/stdlib")`},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			var output bytes.Buffer
			flags := flag.NewFlagSet("test", flag.ContinueOnError)
			flags.SetOutput(&output)
			flags.String("out", "lsp/stdlib", "path")
			PrintFlagDefaults(flags, tc.locale)
			if !strings.Contains(output.String(), tc.want) {
				t.Fatalf("help = %q, want %q", output.String(), tc.want)
			}
			if flags.Output() != &output {
				t.Fatal("original output was not restored")
			}
		})
	}
}

func TestParseFlagsFrench(t *testing.T) {
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"-unknown"}, 2, "option inconnue : -unknown"},
		{[]string{"-count"}, 2, "option nécessitant une valeur : -count"},
		{[]string{"-count", "nope"}, 2, "valeur \"nope\" invalide pour l’option -count : erreur d’analyse"},
		{[]string{"-count", "9223372036854775807999"}, 2, "valeur hors limites"},
		{[]string{"-help"}, 0, "-count"},
	} {
		var output bytes.Buffer
		flags := flag.NewFlagSet("test", flag.ContinueOnError)
		flags.SetOutput(&output)
		flags.Int("count", 0, "count")
		if code := ParseFlags(flags, tc.args, "fr"); code != tc.code || !strings.Contains(output.String(), tc.want) {
			t.Errorf("args %v: code %d, output %q, want %d and %q", tc.args, code, output.String(), tc.code, tc.want)
		}
	}
}
