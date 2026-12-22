package scenario

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/FRFlo/lugo/live"
)

// interpolate replaces ${name.path} references in every string of value. A
// string that is exactly one reference keeps the JSON type of the variable.
// "$${" writes a literal "${". Unknown variables are errors.
func interpolate(value any, vars map[string]any) (any, error) {
	switch node := value.(type) {
	case string:
		return interpolateString(node, vars)
	case []any:
		out := make([]any, len(node))
		for i, element := range node {
			var err error
			if out[i], err = interpolate(element, vars); err != nil {
				return nil, err
			}
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(node))
		for key, element := range node {
			var err error
			if out[key], err = interpolate(element, vars); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	return value, nil
}

func interpolateString(s string, vars map[string]any) (any, error) {
	if !strings.Contains(s, "${") {
		return s, nil
	}
	var out strings.Builder
	var typed any
	references, literal := 0, 0
	for rest := s; rest != ""; {
		switch {
		case strings.HasPrefix(rest, "$${"):
			out.WriteString("${")
			literal++
			rest = rest[3:]
		case strings.HasPrefix(rest, "${"):
			end := strings.IndexByte(rest, '}')
			if end < 0 {
				return nil, live.Errorf(live.CodeInvalid, "unterminated ${ in %q", truncate(s, 80))
			}
			name := strings.TrimSpace(rest[2:end])
			value, ok, err := lookup(vars, name)
			if err != nil || !ok || name == "" {
				return nil, live.Errorf(live.CodeInvalid, "unknown variable %q", name)
			}
			typed = value
			references++
			if str, isString := value.(string); isString {
				out.WriteString(str)
			} else {
				out.WriteString(text(value))
			}
			rest = rest[end+1:]
		default:
			next := strings.Index(rest[1:], "$")
			if next < 0 {
				out.WriteString(rest)
				rest = ""
			} else {
				out.WriteString(rest[:next+1])
				rest = rest[next+1:]
			}
		}
	}
	if references == 1 && literal == 0 && strings.HasPrefix(s, "${") && strings.IndexByte(s, '}') == len(s)-1 {
		return typed, nil
	}
	return out.String(), nil
}

// normalize converts any value to decoded JSON, the form conditions work on.
func normalize(value any) (any, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("decode result: %w", err)
	}
	return out, nil
}
