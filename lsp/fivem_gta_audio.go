package lsp

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"strings"
	"sync"

	"github.com/FRFlo/lugo/ast"
)

//go:embed gta_audio/soundNames.json.gz
var gtaAudioData []byte

type gtaAudioPair struct {
	AudioName string
	AudioRef  string
}

// The sound catalogue is only decoded when the user requests sound completion.
var loadGTAAudioCatalog = sync.OnceValue(func() []gtaAudioPair {
	r, err := gzip.NewReader(bytes.NewReader(gtaAudioData))
	if err != nil {
		return nil
	}
	defer r.Close()
	var pairs []gtaAudioPair
	if json.NewDecoder(r).Decode(&pairs) != nil {
		return nil
	}
	return pairs
})

// gtaAudioCompletion proposes sound names and references, filtered by the
// other argument when it is a non-empty literal. Custom values are allowed.
func (s *Server) gtaAudioCompletion(doc *Document, offset uint32) (CompletionList, bool) {
	if doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
		return CompletionList{}, false
	}
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	arg := doc.Tree.Nodes[id]
	if arg.Kind != ast.KindString || arg.Parent == ast.InvalidNode || int(arg.Parent) >= len(doc.Tree.Nodes) || offset <= arg.Start || offset > arg.End || arg.End > uint32(len(doc.Source())) {
		return CompletionList{}, false
	}
	quote := doc.Source()[arg.Start]
	if quote != '\'' && quote != '"' {
		return CompletionList{}, false
	}
	call := doc.Tree.Nodes[arg.Parent]
	if call.Kind != ast.KindCallExpr || call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	fn := doc.Tree.Nodes[call.Left]
	if fn.Kind != ast.KindIdent || fn.End > uint32(len(doc.Source())) || doc.referenceAt(call.Left) != ast.InvalidNode {
		return CompletionList{}, false
	}
	nameIndex := uint32(1)
	var refIndex uint32
	switch string(doc.Source()[fn.Start:fn.End]) {
	case "PlaySound", "PlaySoundFrontend", "SetVehicleStartupRevSound":
		refIndex = 2
	case "PlayDeferredSoundFrontend":
		nameIndex, refIndex = 0, 1
	case "PlaySoundFromEntity":
		refIndex = 3
	case "PlaySoundFromCoord":
		refIndex = 5
	default:
		return CompletionList{}, false
	}
	isName := callArgument(doc, call, nameIndex) == id
	if !isName && callArgument(doc, call, refIndex) != id {
		return CompletionList{}, false
	}
	if !s.gtaResolvedNative(doc, call.Left) {
		return CompletionList{}, false
	}
	otherIndex := nameIndex
	if isName {
		otherIndex = refIndex
	}
	var other string
	otherID := callArgument(doc, call, otherIndex)
	if otherID != ast.InvalidNode && int(otherID) < len(doc.Tree.Nodes) {
		n := doc.Tree.Nodes[otherID]
		if n.Kind == ast.KindString && n.End <= uint32(len(doc.Source())) {
			other = unquoteLuaString(string(doc.Source()[n.Start:n.End]))
		}
	}
	pairs := loadGTAAudioCatalog()
	if len(pairs) == 0 {
		return CompletionList{}, false
	}
	prefix := gtaCompletionPrefix(doc.Source(), arg.Start, offset)
	const limit = 100
	items := make([]CompletionItem, 0, limit)
	seen := make(map[string]bool)
	docText := s.completionContent("[GTA V sound names](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/soundNames.json)")
	for _, pair := range pairs {
		value, matched := pair.AudioRef, pair.AudioName
		if isName {
			value, matched = pair.AudioName, pair.AudioRef
		}
		if value == "" || other != "" && other != matched || !strings.HasPrefix(value, prefix) || seen[value] {
			continue
		}
		seen[value] = true
		if len(items) == limit {
			return CompletionList{Items: items, IsIncomplete: true}, true
		}
		escaped := strings.ReplaceAll(value, "\\", "\\\\")
		escaped = strings.ReplaceAll(escaped, string(quote), "\\"+string(quote))
		items = append(items, CompletionItem{Label: value, Kind: FieldCompletion, Detail: "GTA V sound", InsertText: escaped, Documentation: &docText})
	}
	// An unknown literal might belong to a custom resource, so do not claim that
	// the catalogue provides a complete result for it.
	if len(items) == 0 && other != "" {
		return CompletionList{}, false
	}
	return CompletionList{Items: items}, true
}
