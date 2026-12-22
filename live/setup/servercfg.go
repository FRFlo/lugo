package setup

import (
	"bytes"
	"strings"
)

const (
	blockStart = "# >>> Lugo live control (managed by lugo_setup_apply)"
	blockEnd   = "# <<< Lugo live control"
)

// editServerCfg puts the managed block at the end of server.cfg, moving it
// there when it is elsewhere, so that everything the file sets and starts
// comes first. It is idempotent and keeps the line endings and everything
// else. It returns nil when the markers are damaged.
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
		before := text[:start]
		if strings.TrimSpace(after) == "" {
			return []byte(before + block)
		}
		// Older versions put the block before the first started resource,
		// followed by a blank line.
		after = strings.TrimPrefix(strings.TrimPrefix(after, "\r"), "\n")
		text = before + after
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += newline
	}
	if text == "" {
		return []byte(block)
	}
	return []byte(text + newline + block)
}
