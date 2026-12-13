package scenario

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/FRFlo/lugo/live"
)

// Condition is one assertion on a JSON value.
type Condition struct {
	Path      string   `json:"path,omitempty"`
	Op        string   `json:"op"`
	Value     any      `json:"value,omitempty"`
	Tolerance *float64 `json:"tolerance,omitempty"`
}

var operators = map[string]bool{
	"equals": true, "not_equals": true, "contains": true, "matches": true, "exists": true,
	"absent": true, "gt": true, "gte": true, "lt": true, "lte": true, "near": true,
}

// splitPath turns "a.b[0].c" or "/a/b/0" into tokens. The empty path is the root.
func splitPath(path string) ([]string, error) {
	switch {
	case path == "":
		return nil, nil
	case strings.HasPrefix(path, "/"):
		tokens := strings.Split(path[1:], "/")
		for i, token := range tokens {
			tokens[i] = strings.NewReplacer("~1", "/", "~0", "~").Replace(token)
		}
		return tokens, nil
	}
	var tokens []string
	var current strings.Builder
	flush := func() {
		if current.Len() > 0 {
			tokens = append(tokens, current.String())
			current.Reset()
		}
	}
	for i := 0; i < len(path); i++ {
		switch path[i] {
		case '.':
			flush()
		case '[':
			end := strings.IndexByte(path[i:], ']')
			if end < 0 {
				return nil, fmt.Errorf("path %q: missing ]", path)
			}
			flush()
			tokens = append(tokens, path[i+1:i+end])
			i += end
		default:
			current.WriteByte(path[i])
		}
	}
	flush()
	return tokens, nil
}

// lookup follows a path in decoded JSON.
func lookup(root any, path string) (any, bool, error) {
	tokens, err := splitPath(path)
	if err != nil {
		return nil, false, err
	}
	value := root
	for _, token := range tokens {
		switch node := value.(type) {
		case map[string]any:
			next, ok := node[token]
			if !ok {
				return nil, false, nil
			}
			value = next
		case []any:
			index, err := strconv.Atoi(token)
			if err != nil {
				return nil, false, nil
			}
			if index < 0 {
				index += len(node)
			}
			if index < 0 || index >= len(node) {
				return nil, false, nil
			}
			value = node[index]
		default:
			return nil, false, nil
		}
	}
	return value, true, nil
}

func number(value any) (float64, bool) {
	f, ok := value.(float64)
	return f, ok
}

func text(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	data, _ := json.Marshal(value)
	return string(data)
}

// Check evaluates the condition on root. The error is for a malformed
// condition; a failed assertion is ok=false with a description of the actual value.
func (c Condition) Check(root any) (ok bool, actual string, err error) {
	if !operators[c.Op] {
		return false, "", live.Errorf(live.CodeInvalid, "unknown operator %q", c.Op)
	}
	value, found, err := lookup(root, c.Path)
	if err != nil {
		return false, "", live.Errorf(live.CodeInvalid, "%v", err)
	}
	if !found {
		actual = "(missing)"
	} else {
		actual = truncate(text(value), 300)
	}
	switch c.Op {
	case "exists":
		return found && value != nil, actual, nil
	case "absent":
		return !found || value == nil, actual, nil
	}
	if !found {
		return c.Op == "not_equals", actual, nil
	}
	switch c.Op {
	case "equals":
		return reflect.DeepEqual(value, c.Value), actual, nil
	case "not_equals":
		return !reflect.DeepEqual(value, c.Value), actual, nil
	case "contains":
		return contains(value, c.Value), actual, nil
	case "matches":
		pattern, isString := c.Value.(string)
		if !isString {
			return false, actual, live.Errorf(live.CodeInvalid, "matches needs a string pattern")
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return false, actual, live.Errorf(live.CodeInvalid, "invalid pattern: %v", err)
		}
		return re.MatchString(text(value)), actual, nil
	case "near":
		ok, err := c.near(value)
		return ok, actual, err
	}
	have, haveNumber := number(value)
	want, wantNumber := number(c.Value)
	if !haveNumber || !wantNumber {
		return false, actual, nil
	}
	switch c.Op {
	case "gt":
		return have > want, actual, nil
	case "gte":
		return have >= want, actual, nil
	case "lt":
		return have < want, actual, nil
	}
	return have <= want, actual, nil
}

func contains(value, wanted any) bool {
	switch node := value.(type) {
	case string:
		s, ok := wanted.(string)
		return ok && strings.Contains(node, s)
	case []any:
		for _, element := range node {
			if reflect.DeepEqual(element, wanted) {
				return true
			}
		}
	case map[string]any:
		key, ok := wanted.(string)
		_, present := node[key]
		return ok && present
	}
	return false
}

func (c Condition) near(value any) (bool, error) {
	if c.Tolerance == nil {
		return false, live.Errorf(live.CodeInvalid, "near needs a tolerance")
	}
	if want, ok := number(c.Value); ok {
		have, isNumber := number(value)
		return isNumber && math.Abs(have-want) <= *c.Tolerance, nil
	}
	want, ok := c.Value.(map[string]any)
	if !ok {
		return false, live.Errorf(live.CodeInvalid, "near needs a number or an object with x, y and z")
	}
	var sum float64
	for index, axis := range []string{"x", "y", "z"} {
		expected, present := want[axis]
		if !present {
			continue
		}
		wantAxis, ok := number(expected)
		if !ok {
			return false, live.Errorf(live.CodeInvalid, "near: %s must be a number", axis)
		}
		var actualAxis any
		switch node := value.(type) {
		case map[string]any:
			actualAxis = node[axis]
		case []any:
			if index < len(node) {
				actualAxis = node[index]
			}
		}
		haveAxis, ok := number(actualAxis)
		if !ok {
			return false, nil
		}
		sum += (haveAxis - wantAxis) * (haveAxis - wantAxis)
	}
	return math.Sqrt(sum) <= *c.Tolerance, nil
}

func (c Condition) String() string {
	path := c.Path
	if path == "" {
		path = "(value)"
	}
	if c.Op == "exists" || c.Op == "absent" {
		return path + " " + c.Op
	}
	suffix := ""
	if c.Tolerance != nil {
		suffix = fmt.Sprintf(" (tolerance %g)", *c.Tolerance)
	}
	return fmt.Sprintf("%s %s %s%s", path, c.Op, truncate(text(c.Value), 300), suffix)
}

func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return strings.ToValidUTF8(s[:limit], "") + "…"
}

// partialMatch reports whether actual contains everything expected holds:
// objects by key, arrays by element (any order), scalars by equality.
func partialMatch(expected, actual any) bool {
	switch want := expected.(type) {
	case map[string]any:
		have, ok := actual.(map[string]any)
		if !ok {
			return false
		}
		for key, wantValue := range want {
			haveValue, present := have[key]
			if !present || !partialMatch(wantValue, haveValue) {
				return false
			}
		}
		return true
	case []any:
		have, ok := actual.([]any)
		if !ok {
			return false
		}
		for _, wantElement := range want {
			found := false
			for _, haveElement := range have {
				if partialMatch(wantElement, haveElement) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(expected, actual)
}
