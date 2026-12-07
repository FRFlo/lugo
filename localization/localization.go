// Package localization provides the English and French message catalogs shared
// by the parser and the language server.
package localization

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed en.json
var englishJSON []byte

//go:embed fr.json
var frenchJSON []byte

var english = load(englishJSON)
var french = load(frenchJSON)
var parserKeys = makeParserKeys()

func makeParserKeys() map[string]string {
	keys := make(map[string]string)
	for key, message := range english {
		if strings.HasPrefix(key, "parser.") {
			keys[message] = key
		}
	}
	return keys
}

func load(data []byte) map[string]string {
	var messages map[string]string
	if err := json.Unmarshal(data, &messages); err != nil {
		panic(err)
	}
	return messages
}

// Message returns the translated message, falling back to English.
func Message(locale, key string) string {
	locale = strings.ToLower(locale)
	if locale == "fr" || strings.HasPrefix(locale, "fr-") {
		if message, ok := french[key]; ok {
			return message
		}
	}
	if message, ok := english[key]; ok {
		return message
	}
	return key
}

// ParserMessage translates an English parser error without changing the
// parser's public error representation.
func ParserMessage(locale, english string) string {
	if key, ok := parserKeys[english]; ok {
		return Message(locale, key)
	}
	return english
}

var stdlibDocumentationKeys = func() map[string]string {
	keys := make(map[string]string)
	for key, text := range english {
		if strings.HasPrefix(key, "stdlib.") {
			keys[text] = key
		}
	}
	return keys
}()

// StdlibDocumentation translates catalogued lines while retaining unknown text.
func StdlibDocumentation(locale, text string) string {
	lines := strings.Split(text, "\n")
	var fence byte
	var fenceLength int
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " ")
		if len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			marker := trimmed[0]
			length := 0
			for length < len(trimmed) && trimmed[length] == marker {
				length++
			}
			if length >= 3 {
				if fence == 0 {
					fence, fenceLength = marker, length
				} else if fence == marker && length >= fenceLength && strings.TrimSpace(trimmed[length:]) == "" {
					fence = 0
				}
				continue
			}
		}
		if fence == 0 {
			if key, ok := stdlibDocumentationKeys[line]; ok {
				lines[i] = Message(locale, key)
			}
		}
	}
	return strings.Join(lines, "\n")
}
