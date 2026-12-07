package localization

import (
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestArgparseFormatArgumentsMatch(t *testing.T) {
	pattern := regexp.MustCompile(`%\([a-zA-Z_][a-zA-Z_0-9]*\)[a-zA-Z]|%[sr]`)
	for key, text := range english {
		if !strings.HasPrefix(key, "argparse.") {
			continue
		}
		want := pattern.FindAllString(text, -1)
		got := pattern.FindAllString(french[key], -1)
		slices.Sort(want)
		slices.Sort(got)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: French format arguments %v, want %v", key, got, want)
		}
	}
}
