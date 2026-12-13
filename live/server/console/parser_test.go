package console

import (
	"encoding/json"
	"testing"

	"github.com/FRFlo/lugo/live"
)

func drain(p *Parser, lines ...[2]string) []live.Entry {
	var out []live.Entry
	for _, l := range lines {
		if e, ok := p.Line(l[0], l[1]); ok {
			out = append(out, e)
		}
	}
	for {
		e, ok := p.Flush()
		if !ok {
			return out
		}
		out = append(out, e)
	}
}

func TestPlainLineLosesColours(t *testing.T) {
	entries := drain(NewParser(nil), [2]string{"", "[ script:garage] ^2hello\x1b[0m ^7world\r"})
	if len(entries) != 1 {
		t.Fatalf("entries = %v", entries)
	}
	e := entries[0]
	if e.Kind != live.KindLog || e.Text != "hello world" || e.Name != "script:garage" || e.Resource != "garage" {
		t.Fatalf("entry = %+v", e)
	}
}

func TestScriptErrorWithStack(t *testing.T) {
	p := NewParser(func(path string) string {
		if path != "@garage/server/main.lua" {
			t.Errorf("resolve(%q)", path)
		}
		return "resources/garage/server/main.lua"
	})
	entries := drain(p,
		[2]string{"", "before"},
		[2]string{"", "^1SCRIPT ERROR: @garage/server/main.lua:12: attempt to index a nil value^7"},
		[2]string{"", "> handler (@garage/server/main.lua:12)"},
		[2]string{"", "> (@garage/server/other.lua:3)"},
		[2]string{"", "after"},
	)
	if len(entries) != 3 {
		t.Fatalf("entries = %+v", entries)
	}
	e := entries[1]
	if e.Kind != live.KindError || e.Resource != "garage" || e.Line != 12 || e.File != "resources/garage/server/main.lua" ||
		e.Text != "@garage/server/main.lua:12: attempt to index a nil value" {
		t.Fatalf("error = %+v", e)
	}
	var data struct{ Stack []string }
	if err := json.Unmarshal(e.Data, &data); err != nil || len(data.Stack) != 2 || data.Stack[0] != "handler (@garage/server/main.lua:12)" {
		t.Fatalf("stack = %s (%v)", e.Data, err)
	}
	if entries[0].Text != "before" || entries[2].Text != "after" {
		t.Fatalf("order = %+v", entries)
	}
}

func TestErrorWithoutLocationAndConsecutiveErrors(t *testing.T) {
	entries := drain(NewParser(nil),
		[2]string{"", "SCRIPT ERROR: error object is not a string"},
		[2]string{"", "Error parsing script @res/a.lua in resource res: @res/a.lua:5: unexpected symbol"},
	)
	if len(entries) != 2 || entries[0].Kind != live.KindError || entries[0].Resource != "" || entries[1].Resource != "res" || entries[1].Line != 5 {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestEmptyAndFlushNothing(t *testing.T) {
	p := NewParser(nil)
	if _, ok := p.Line("", "^7 \r"); ok {
		t.Fatal("blank line recorded")
	}
	if _, ok := p.Flush(); ok {
		t.Fatal("flush of nothing")
	}
}

func TestStackIsBounded(t *testing.T) {
	p := NewParser(nil)
	p.Line("", "SCRIPT ERROR: x")
	for i := 0; i < 1000; i++ {
		p.Line("", "> frame")
	}
	e, ok := p.Flush()
	var data struct{ Stack []string }
	_ = json.Unmarshal(e.Data, &data)
	if !ok || len(data.Stack) != maxStack {
		t.Fatalf("stack length = %d", len(data.Stack))
	}
}
