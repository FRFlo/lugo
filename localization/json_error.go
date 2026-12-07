package localization

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// JSONError translates recognized JSON errors and preserves unknown details.
func JSONError(locale string, data []byte, err error) string {
	locale = strings.ToLower(locale)
	if locale != "fr" && !strings.HasPrefix(locale, "fr-") {
		return err.Error()
	}
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return fmt.Sprintf(Message(locale, "ci.json-unexpected-end"), len(data))
	}
	if field, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return fmt.Sprintf(Message(locale, "json.unknown-field"), field)
	}
	switch e := err.(type) {
	case *json.SyntaxError:
		if e.Error() == "unexpected end of JSON input" {
			return fmt.Sprintf(Message(locale, "ci.json-unexpected-end"), e.Offset)
		}
		if e.Offset > 0 && e.Offset <= int64(len(data)) {
			character, size := utf8.DecodeRune(data[e.Offset-1:])
			if character == utf8.RuneError && size == 1 {
				character = rune(data[e.Offset-1])
			}
			result := fmt.Sprintf(Message(locale, "ci.json-invalid-character"), character, e.Offset)
			for _, context := range []struct{ suffix, key string }{
				{"looking for beginning of object key string", "ci.json-context-object-key"},
				{"looking for beginning of value", "ci.json-context-value"},
				{"after object key:value pair", "ci.json-context-object-pair"},
				{"after object key", "ci.json-context-after-key"},
				{"after array element", "ci.json-context-array"},
				{"after top-level value", "ci.json-context-top-level"},
				{"after decimal point in numeric literal", "ci.json-context-decimal"},
				{"in exponent of numeric literal", "ci.json-context-exponent"},
				{"in numeric literal", "ci.json-context-number"},
				{"in string literal", "ci.json-context-string"},
				{"in string escape code", "ci.json-context-escape"},
				{"in \\u hexadecimal character escape", "ci.json-context-unicode"},
				{"exceeded max depth", "ci.json-context-depth"},
			} {
				if strings.HasSuffix(e.Error(), " "+context.suffix) {
					return fmt.Sprintf(Message(locale, "ci.json-with-context"), result, Message(locale, context.key))
				}
			}
			for _, literal := range []string{"true", "false", "null"} {
				prefix := " in literal " + literal + " (expecting '"
				if _, expected, ok := strings.Cut(e.Error(), prefix); ok && len(expected) == 3 && expected[1:] == "')" {
					context := fmt.Sprintf(Message(locale, "ci.json-context-literal"), literal, expected[:1])
					return fmt.Sprintf(Message(locale, "ci.json-with-context"), result, context)
				}
			}
			return result
		}
	case *json.UnmarshalTypeError:
		value := e.Value
		for _, kind := range []string{"string", "number", "bool", "array", "object"} {
			if value == kind || strings.HasPrefix(value, kind+" ") {
				value = Message(locale, "ci.json-value-"+kind) + strings.TrimPrefix(value, kind)
				if e.Field == "" {
					return fmt.Sprintf(Message(locale, "ci.json-type"), value, e.Type, e.Offset)
				}
				return fmt.Sprintf(Message(locale, "ci.json-field-type"), value, e.Type, e.Field, e.Offset)
			}
		}
	}
	return err.Error()
}
