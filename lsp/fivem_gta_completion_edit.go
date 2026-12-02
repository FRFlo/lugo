package lsp

import (
	"strconv"
	"strings"

	"github.com/FRFlo/lugo/ast"
)

// Replace the entire string content: Lua names can contain punctuation that
// editors do not consider part of the current word.
func gtaCompletionEdits(doc *Document, offset uint32, items []CompletionItem) {
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return
	}
	n := doc.Tree.Nodes[id]
	source := doc.Source()
	if n.Kind != ast.KindString || n.Start >= n.End || n.End > uint32(len(source)) {
		return
	}
	raw := string(source[n.Start:n.End])
	start, end := n.Start+1, n.End
	quote := raw[0]
	closing := ""
	if quote == '\'' || quote == '"' {
		if len(raw) > 1 && raw[len(raw)-1] == quote {
			end--
		}
	} else if quote == '[' {
		i := strings.IndexByte(raw[1:], '[')
		if i < 0 {
			return
		}
		start = n.Start + uint32(i+2)
		closing = "]" + strings.Repeat("=", i) + "]"
		if strings.HasSuffix(raw, closing) {
			end -= uint32(len(closing))
		}
	} else {
		return
	}
	if start > end {
		return
	}
	for i := range items {
		value := items[i].Label
		editStart, editEnd := start, end
		switch {
		case closing != "" && strings.Contains(value, closing):
			value, editStart, editEnd = strconv.Quote(value), n.Start, n.End
		case closing == "":
			value = strings.NewReplacer(`\`, `\\`, string(quote), `\`+string(quote), "\n", `\n`, "\r", `\r`).Replace(value)
		}
		items[i].TextEdit = &TextEdit{NewText: value, Range: getRange(doc.Tree, editStart, editEnd)}
	}
}
