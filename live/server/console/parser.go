// Package console turns FiveM console lines into timeline entries. It is shared
// by the server and the game client features, which see the same line formats.
package console

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/FRFlo/lugo/live"
)

const maxStack = 40

var (
	// FiveM colour codes (^0 to ^9) and ANSI escape sequences.
	colours = regexp.MustCompile(`\^[0-9]|\x1b\[[0-9;?]*[A-Za-z]`)
	// "[   script:garage] text": the channel is shown between brackets.
	channelPrefix = regexp.MustCompile(`^\[\s*([^\]\s]+)\s*\]\s?`)
	scriptError   = regexp.MustCompile(`^SCRIPT ERROR(?: in [^:]+)?:\s*(.*)$`)
	loadError     = regexp.MustCompile(`^Error (?:parsing|loading) script \S+ in resource \S+:\s*(.*)$`)
	// "@garage/client/main.lua:12": the runtime name of a script and its line.
	location  = regexp.MustCompile(`(@([^/\s:]+)/[^\s:]+):(\d+)`)
	stackLine = regexp.MustCompile(`^(>|\s+\S)`)
)

// Parser groups the lines of one console into entries. A script error spans
// several lines (the message, then its stack), so the entry is only complete
// when the next unrelated line arrives. It is not safe for concurrent use.
type Parser struct {
	resolve func(string) string
	pending *live.Entry
	stack   []string
	queue   []live.Entry
}

// NewParser returns a parser. resolve maps a runtime script name such as
// "@garage/client/main.lua" to a workspace-relative path, or "". It may be nil.
func NewParser(resolve func(string) string) *Parser {
	return &Parser{resolve: resolve}
}

// Clean removes colour codes and carriage returns.
func Clean(text string) string {
	return strings.TrimRight(colours.ReplaceAllString(strings.ReplaceAll(text, "\r", ""), ""), "\n ")
}

// Line consumes one console line. channel may be empty when the console does
// not tell it. The caller sets Source and Client on the returned entry. The
// boolean is false when there is nothing to record yet, which is the case while
// a script error still collects its stack. Because one line can finish an error
// and be an entry itself, an entry may be returned one line late: call Flush
// until it returns false when the console goes quiet or ends.
func (p *Parser) Line(channel, text string) (live.Entry, bool) {
	text = Clean(text)
	if text == "" {
		return live.Entry{}, false
	}
	if channel == "" {
		if m := channelPrefix.FindStringSubmatch(text); m != nil {
			channel, text = m[1], text[len(m[0]):]
		}
	}
	if p.pending != nil && stackLine.MatchString(text) {
		if len(p.stack) < maxStack {
			p.stack = append(p.stack, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), ">")))
		}
		return p.next()
	}
	p.finish()
	if message, ok := errorMessage(text); ok {
		entry := live.Entry{Kind: live.KindError, Name: channel, Text: message}
		if m := location.FindStringSubmatch(message); m != nil {
			entry.Resource = m[2]
			entry.Line, _ = strconv.Atoi(m[3])
			if p.resolve != nil {
				entry.File = p.resolve(m[1])
			}
		}
		p.pending = &entry
		return p.next()
	}
	entry := live.Entry{Kind: live.KindLog, Name: channel, Text: text}
	if resource, ok := strings.CutPrefix(channel, "script:"); ok {
		entry.Resource = resource
	}
	p.queue = append(p.queue, entry)
	return p.next()
}

// Flush returns the next entry still held back, oldest first.
func (p *Parser) Flush() (live.Entry, bool) {
	p.finish()
	return p.next()
}

func errorMessage(text string) (string, bool) {
	if m := scriptError.FindStringSubmatch(text); m != nil {
		return m[1], true
	}
	if m := loadError.FindStringSubmatch(text); m != nil {
		return m[1], true
	}
	return "", false
}

// finish moves the pending error to the queue.
func (p *Parser) finish() {
	if p.pending == nil {
		return
	}
	if len(p.stack) > 0 {
		p.pending.Data, _ = json.Marshal(map[string]any{"stack": p.stack})
	}
	p.queue = append(p.queue, *p.pending)
	p.pending, p.stack = nil, nil
}

func (p *Parser) next() (live.Entry, bool) {
	if len(p.queue) == 0 {
		return live.Entry{}, false
	}
	entry := p.queue[0]
	p.queue = p.queue[1:]
	return entry, true
}
