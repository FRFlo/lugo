package setup

import (
	"bytes"
	"regexp"
	"strings"
)

const (
	blockStart = "# >>> Lugo live control (managed by lugo_setup_apply)"
	blockEnd   = "# <<< Lugo live control"
)

var startsResource = regexp.MustCompile(`(?i)^\s*(ensure|start)\s`)

// editServerCfg replaces the managed block, or adds it before the first
// started resource so that the companion can trace them. It is idempotent and
// keeps the line endings and everything else. It returns nil when the markers
// are damaged.
func editServerCfg(cfg []byte, lines []string) []byte {
	newline := "\n"
	if bytes.Contains(cfg, []byte("\r\n")) {
		newline = "\r\n"
	}
	block := strings.Join(append(append([]string{blockStart}, lines...), blockEnd), newline) + newline
	text := string(cfg)
	start, end := strings.Index(text, blockStart), strings.Index(text, blockEnd)
	if start >= 0 || end >= 0 {
		if start < 0 || end < start || strings.Count(text, blockStart) > 1 || strings.Count(text, blockEnd) > 1 {
			return nil
		}
		after := text[end+len(blockEnd):]
		after = strings.TrimPrefix(strings.TrimPrefix(after, "\r"), "\n")
		return []byte(text[:start] + block + after)
	}
	offset := 0
	for line := range strings.SplitAfterSeq(text, "\n") {
		if startsResource.MatchString(line) {
			return []byte(text[:offset] + block + newline + text[offset:])
		}
		offset += len(line)
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += newline
	}
	return []byte(text + newline + block)
}
