package lsp

import (
	_ "embed"
	"encoding/json"
	"strings"
	"sync"

	"github.com/FRFlo/lugo/ast"
)

//go:embed gta_particles/dictionaries.txt
var gtaParticleData []byte

var gtaParticleDictionaries = sync.OnceValue(func() []string {
	var names []string
	if json.Unmarshal(gtaParticleData, &names) != nil {
		return nil
	}
	return names
})

// Particle asset selection affects a later native call; it is not inferred
// across statements, so only dictionary arguments are completed here.
func (s *Server) gtaParticleCompletion(doc *Document, offset uint32) (CompletionList, bool) {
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
	if call.Kind != ast.KindCallExpr || call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) || callArgument(doc, call, 0) != id {
		return CompletionList{}, false
	}
	fn := doc.Tree.Nodes[call.Left]
	if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) || doc.referenceAt(call.Left) != ast.InvalidNode {
		return CompletionList{}, false
	}
	switch string(doc.Source()[fn.Start:fn.End]) {
	case "RequestNamedPtfxAsset", "HasNamedPtfxAssetLoaded", "RemoveNamedPtfxAsset", "UseParticleFxAsset":
		if !s.gtaResolvedNative(doc, call.Left) {
			return CompletionList{}, false
		}
	case "SetPtfxAssetNextCall", "UseParticleFxAssetNextCall":
		if s.gtaResolvedNativeAlias(doc, call.Left) != "UseParticleFxAsset" {
			return CompletionList{}, false
		}
	default:
		return CompletionList{}, false
	}
	names := gtaParticleDictionaries()
	if len(names) == 0 {
		return CompletionList{}, false
	}
	prefix := gtaCompletionPrefix(doc.Source(), arg.Start, offset)
	const limit = 100
	items := make([]CompletionItem, 0, limit)
	documentation := s.completionContent("[GTA V particle effects](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/particleEffectsCompact.json)")
	for _, name := range names {
		if !strings.HasPrefix(strings.ToLower(name), strings.ToLower(prefix)) {
			continue
		}
		if len(items) == limit {
			return CompletionList{Items: items, IsIncomplete: true}, true
		}
		items = append(items, CompletionItem{Label: name, Kind: FieldCompletion, Detail: "GTA V particle dictionary", InsertText: name, Documentation: &documentation})
	}
	return CompletionList{Items: items}, true
}
