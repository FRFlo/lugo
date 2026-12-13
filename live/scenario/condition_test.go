package scenario

import (
	"encoding/json"
	"testing"
)

func decode(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestEveryOperator(t *testing.T) {
	root := decode(t, `{"n":5,"s":"hello world","list":["a",{"k":1}],"pos":{"x":1,"y":2,"z":3},"arr":[1,2,3],"nothing":null,"flag":false,"obj":{"a.b":1}}`)
	tol := func(v float64) *float64 { return &v }
	for _, tc := range []struct {
		name string
		c    Condition
		ok   bool
	}{
		{"equals number", Condition{Path: "n", Op: "equals", Value: 5.0}, true},
		{"equals false", Condition{Path: "flag", Op: "equals", Value: false}, true},
		{"equals mismatch", Condition{Path: "n", Op: "equals", Value: 6.0}, false},
		{"equals object", Condition{Path: "pos", Op: "equals", Value: map[string]any{"x": 1.0, "y": 2.0, "z": 3.0}}, true},
		{"not_equals", Condition{Path: "n", Op: "not_equals", Value: 6.0}, true},
		{"not_equals missing", Condition{Path: "zzz", Op: "not_equals", Value: 6.0}, true},
		{"equals missing", Condition{Path: "zzz", Op: "equals", Value: 6.0}, false},
		{"contains string", Condition{Path: "s", Op: "contains", Value: "lo wo"}, true},
		{"contains array element", Condition{Path: "list", Op: "contains", Value: "a"}, true},
		{"contains array object", Condition{Path: "list", Op: "contains", Value: map[string]any{"k": 1.0}}, true},
		{"contains key", Condition{Path: "pos", Op: "contains", Value: "y"}, true},
		{"contains none", Condition{Path: "s", Op: "contains", Value: "xyz"}, false},
		{"matches", Condition{Path: "s", Op: "matches", Value: `^hel+o\s\w+$`}, true},
		{"matches number text", Condition{Path: "n", Op: "matches", Value: `^5$`}, true},
		{"matches no", Condition{Path: "s", Op: "matches", Value: `^world`}, false},
		{"exists", Condition{Path: "s", Op: "exists"}, true},
		{"exists null", Condition{Path: "nothing", Op: "exists"}, false},
		{"exists missing", Condition{Path: "zz", Op: "exists"}, false},
		{"absent missing", Condition{Path: "zz", Op: "absent"}, true},
		{"absent null", Condition{Path: "nothing", Op: "absent"}, true},
		{"absent present", Condition{Path: "n", Op: "absent"}, false},
		{"gt", Condition{Path: "n", Op: "gt", Value: 4.0}, true},
		{"gt equal", Condition{Path: "n", Op: "gt", Value: 5.0}, false},
		{"gte equal", Condition{Path: "n", Op: "gte", Value: 5.0}, true},
		{"lt", Condition{Path: "n", Op: "lt", Value: 6.0}, true},
		{"lt equal", Condition{Path: "n", Op: "lt", Value: 5.0}, false},
		{"lte equal", Condition{Path: "n", Op: "lte", Value: 5.0}, true},
		{"gt on string", Condition{Path: "s", Op: "gt", Value: 1.0}, false},
		{"near number", Condition{Path: "n", Op: "near", Value: 5.4, Tolerance: tol(0.5)}, true},
		{"near number far", Condition{Path: "n", Op: "near", Value: 6.0, Tolerance: tol(0.5)}, false},
		{"near vector", Condition{Path: "pos", Op: "near", Value: map[string]any{"x": 1.5, "y": 2.0, "z": 3.0}, Tolerance: tol(0.6)}, true},
		{"near vector far", Condition{Path: "pos", Op: "near", Value: map[string]any{"x": 5.0, "y": 2.0, "z": 3.0}, Tolerance: tol(1)}, false},
		{"near vector partial axes", Condition{Path: "pos", Op: "near", Value: map[string]any{"x": 1.0, "y": 2.0}, Tolerance: tol(0.1)}, true},
		{"near array actual", Condition{Path: "arr", Op: "near", Value: map[string]any{"x": 1.0, "y": 2.0, "z": 3.1}, Tolerance: tol(0.2)}, true},
		{"index", Condition{Path: "arr[1]", Op: "equals", Value: 2.0}, true},
		{"negative index", Condition{Path: "arr[-1]", Op: "equals", Value: 3.0}, true},
		{"dotted index", Condition{Path: "list.1.k", Op: "equals", Value: 1.0}, true},
		{"pointer", Condition{Path: "/pos/z", Op: "equals", Value: 3.0}, true},
		{"pointer escape", Condition{Path: "/obj/a.b", Op: "equals", Value: 1.0}, true},
		{"root", Condition{Op: "exists"}, true},
		{"out of range", Condition{Path: "arr[9]", Op: "exists"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ok, actual, err := tc.c.Check(root)
			if err != nil || ok != tc.ok {
				t.Fatalf("ok=%v err=%v actual=%s", ok, err, actual)
			}
		})
	}
}

func TestMalformedConditions(t *testing.T) {
	root := decode(t, `{"n":1}`)
	for name, c := range map[string]Condition{
		"unknown op":        {Path: "n", Op: "like"},
		"near no tolerance": {Path: "n", Op: "near", Value: 1.0},
		"near bad operand":  {Path: "n", Op: "near", Value: "x", Tolerance: new(float64)},
		"bad regex":         {Path: "n", Op: "matches", Value: "("},
		"regex not string":  {Path: "n", Op: "matches", Value: 1.0},
		"bad path":          {Path: "a[1", Op: "exists"},
	} {
		if _, _, err := c.Check(root); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestPartialMatch(t *testing.T) {
	actual := decode(t, `{"a":{"b":1,"c":[1,2,{"d":4}]},"e":"x"}`)
	for expected, want := range map[string]bool{
		`{"a":{"b":1}}`:         true,
		`{"a":{"c":[2,1]}}`:     true,
		`{"a":{"c":[{"d":4}]}}`: true,
		`{"a":{"c":[3]}}`:       false,
		`{"e":"y"}`:             false,
		`{"zz":1}`:              false,
		`{"a":1}`:               false,
	} {
		if got := partialMatch(decode(t, expected), actual); got != want {
			t.Errorf("%s: got %v", expected, got)
		}
	}
}

func TestInterpolationKeepsTypes(t *testing.T) {
	vars := map[string]any{"id": 7.0, "pos": map[string]any{"x": 1.5}, "name": "bob", "list": []any{"a"}, "flag": true}
	got, err := interpolate(decode(t, `{"id":"${id}","pos":"${pos}","x":"${pos.x}","mixed":"p${id}-${name}","l":"${list[0]}","flag":"${flag}","lit":"$${id}","arr":["${name}"],"plain":"$5 and $"}`), vars)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(got)
	want := `{"arr":["bob"],"flag":true,"id":7,"l":"a","lit":"${id}","mixed":"p7-bob","plain":"$5 and $","pos":{"x":1.5},"x":1.5}`
	if string(data) != want {
		t.Fatalf("got %s\nwant %s", data, want)
	}
}

func TestInterpolationErrors(t *testing.T) {
	for _, s := range []string{"${missing}", "a ${pos.nope}", "${unterminated", "x${}"} {
		if _, err := interpolate(s, map[string]any{"pos": map[string]any{}}); err == nil {
			t.Errorf("%q should fail", s)
		}
	}
}
