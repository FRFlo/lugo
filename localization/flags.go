package localization

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"regexp"
	"strings"
)

var invalidFlagValue = regexp.MustCompile(`^invalid value ("(?:\\.|[^"\\])*") for flag ([^:]+): (.*)$`)

// FlagError translates flag parsing errors while preserving option names and values.
func FlagError(locale string, err error) string {
	text := err.Error()
	for _, item := range []struct{ prefix, key string }{
		{"flag provided but not defined: ", "cli.flag_unknown"},
		{"flag needs an argument: ", "cli.flag_argument"},
		{"bad flag syntax: ", "cli.flag_syntax"},
	} {
		if value, ok := strings.CutPrefix(text, item.prefix); ok {
			return fmt.Sprintf(Message(locale, item.key), value)
		}
	}
	if parts := invalidFlagValue.FindStringSubmatch(text); parts != nil {
		reason := parts[3]
		switch reason {
		case "parse error":
			reason = Message(locale, "cli.flag-parse-error")
		case "value out of range":
			reason = Message(locale, "cli.flag-out-of-range")
		}
		return fmt.Sprintf(Message(locale, "cli.flag-invalid-value"), parts[1], parts[2], reason)
	}
	return text
}

// ParseFlags prints localized help or errors and returns -1 on success.
func ParseFlags(flags *flag.FlagSet, args []string, locale string) int {
	output := flags.Output()
	var captured bytes.Buffer
	flags.SetOutput(&captured)
	err := flags.Parse(args)
	flags.SetOutput(output)
	if err == nil {
		return -1
	}
	if err == flag.ErrHelp {
		_, _ = io.Copy(output, &captured)
		return 0
	}
	fmt.Fprintln(output, FlagError(locale, err))
	flags.Usage()
	return 2
}

// PrintFlagDefaults translates the standard flag package's default-value label.
func PrintFlagDefaults(flags *flag.FlagSet, locale string) {
	output := flags.Output()
	var buffer bytes.Buffer
	flags.SetOutput(&buffer)
	flags.PrintDefaults()
	flags.SetOutput(output)
	text := strings.ReplaceAll(buffer.String(), " (default ", Message(locale, "cli.flag-default-prefix"))
	fmt.Fprint(output, text)
}
