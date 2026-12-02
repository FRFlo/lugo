package lsp

import (
	_ "embed"
	"encoding/json"
	"strings"
	"sync"

	"github.com/FRFlo/lugo/ast"
)

//go:embed gta_particle_effects/effects.txt
var gtaParticleEffectData []byte

var gtaParticleEffects = sync.OnceValue(func() map[string][]string {
	var effects map[string][]string
	if json.Unmarshal(gtaParticleEffectData, &effects) != nil {
		return nil
	}
	return effects
})

// gtaParticleLiteralArg accepts literals and local variable reads, which cannot
// execute code between asset selection and the particle call.
func gtaParticleLiteralArg(doc *Document, id ast.NodeID) bool {
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return false
	}
	n := doc.Tree.Nodes[id]
	switch n.Kind {
	case ast.KindNumber, ast.KindString, ast.KindTrue, ast.KindFalse, ast.KindNil:
		return true
	case ast.KindIdent:
		return doc.referenceAt(id) != ast.InvalidNode
	case ast.KindParenExpr:
		return gtaParticleLiteralArg(doc, n.Left)
	case ast.KindUnaryExpr:
		return n.Start < uint32(len(doc.Source())) && doc.Source()[n.Start] == '-' && n.Right != ast.InvalidNode && int(n.Right) < len(doc.Tree.Nodes) && doc.Tree.Nodes[n.Right].Kind == ast.KindNumber
	default:
		return false
	}
}

// gtaParticleEffectCompletion only infers the asset when a direct preceding
// statement selects it and no argument evaluation can execute other code.
func (s *Server) gtaParticleEffectCompletion(doc *Document, offset uint32) (CompletionList, bool) {
	if s == nil || doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
		return CompletionList{}, false
	}
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	arg := doc.Tree.Nodes[id]
	if arg.Kind != ast.KindString || arg.Start >= arg.End || arg.End > uint32(len(doc.Source())) || offset <= arg.Start || offset > arg.End || arg.Parent == ast.InvalidNode || int(arg.Parent) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	if doc.Source()[arg.Start] != '\'' && doc.Source()[arg.Start] != '"' {
		return CompletionList{}, false
	}
	callID := arg.Parent
	call := doc.Tree.Nodes[callID]
	if call.Kind != ast.KindCallExpr || call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) || callArgument(doc, call, 0) != id {
		return CompletionList{}, false
	}
	fn := doc.Tree.Nodes[call.Left]
	if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) {
		return CompletionList{}, false
	}
	canonical := gtaCanonicalNativeName(string(doc.Source()[fn.Start:fn.End]))
	switch canonical {
	case "StartParticleFxNonLoopedOnEntity", "StartParticleFxNonLoopedOnPedBone", "StartParticleFxNonLoopedAtCoord", "StartParticleFxLoopedOnEntity", "StartParticleFxLoopedOnEntityBone", "StartParticleFxLoopedAtCoord", "StartParticleFxLoopedOnPedBone", "StartNetworkedParticleFxNonLoopedOnEntityBone", "StartNetworkedParticleFxNonLoopedOnPedBone", "StartNetworkedParticleFxNonLoopedOnEntity", "StartNetworkedParticleFxNonLoopedAtCoord", "StartNetworkedParticleFxLoopedOnEntity", "StartNetworkedParticleFxLoopedOnEntityBone":
	default:
		return CompletionList{}, false
	}
	for i := uint32(1); i < call.Count; i++ {
		if !gtaParticleLiteralArg(doc, callArgument(doc, call, i)) {
			return CompletionList{}, false
		}
	}
	statementID := callID
	parent := call.Parent
	if parent == ast.InvalidNode || int(parent) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	if list := doc.Tree.Nodes[parent]; list.Kind == ast.KindExprList && list.Count == 1 {
		localID := list.Parent
		if localID == ast.InvalidNode || int(localID) >= len(doc.Tree.Nodes) {
			return CompletionList{}, false
		}
		local := doc.Tree.Nodes[localID]
		if local.Kind != ast.KindLocalAssign || local.Right != parent {
			return CompletionList{}, false
		}
		statementID = localID
		parent = local.Parent
	}
	if parent == ast.InvalidNode || int(parent) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	block := doc.Tree.Nodes[parent]
	if block.Kind != ast.KindBlock || block.Extra > uint32(len(doc.Tree.ExtraList)) || block.Count > uint32(len(doc.Tree.ExtraList))-block.Extra {
		return CompletionList{}, false
	}
	var previous ast.NodeID
	for i := uint32(1); i < block.Count; i++ {
		if doc.Tree.ExtraList[block.Extra+i] == statementID {
			previous = doc.Tree.ExtraList[block.Extra+i-1]
			break
		}
	}
	if previous == ast.InvalidNode || int(previous) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	use := doc.Tree.Nodes[previous]
	if use.Kind != ast.KindCallExpr || use.Count != 1 || use.Left == ast.InvalidNode || int(use.Left) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	useFn := doc.Tree.Nodes[use.Left]
	if useFn.Kind != ast.KindIdent || useFn.Start > useFn.End || useFn.End > uint32(len(doc.Source())) {
		return CompletionList{}, false
	}
	switch string(doc.Source()[useFn.Start:useFn.End]) {
	case "UseParticleFxAsset":
		if !s.gtaResolvedNative(doc, use.Left) {
			return CompletionList{}, false
		}
	case "SetPtfxAssetNextCall", "UseParticleFxAssetNextCall":
		if s.gtaResolvedNativeAlias(doc, use.Left) != "UseParticleFxAsset" {
			return CompletionList{}, false
		}
	default:
		return CompletionList{}, false
	}
	assetID := callArgument(doc, use, 0)
	if assetID == ast.InvalidNode || int(assetID) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	asset := doc.Tree.Nodes[assetID]
	if asset.Kind != ast.KindString || asset.End > uint32(len(doc.Source())) {
		return CompletionList{}, false
	}
	if !s.gtaResolvedNativeName(doc, call.Left, canonical) {
		return CompletionList{}, false
	}
	name := unquoteLuaString(string(doc.Source()[asset.Start:asset.End]))
	effects, ok := gtaParticleEffects()[name]
	if !ok {
		return CompletionList{}, false
	}
	prefix := strings.ToLower(gtaCompletionPrefix(doc.Source(), arg.Start, offset))
	const limit = 100
	items := make([]CompletionItem, 0, limit)
	documentation := s.completionContent("[GTA V particle effects](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/particleEffectsCompact.json)")
	for _, effect := range effects {
		if !strings.HasPrefix(strings.ToLower(effect), prefix) {
			continue
		}
		if len(items) == limit {
			return CompletionList{Items: items, IsIncomplete: true}, true
		}
		items = append(items, CompletionItem{Label: effect, Kind: FieldCompletion, Detail: "GTA V particle · " + name, InsertText: effect, Documentation: &documentation})
	}
	return CompletionList{Items: items}, true
}
