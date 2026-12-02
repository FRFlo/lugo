package lsp

import (
	"strings"

	"github.com/FRFlo/lugo/ast"
)

// A project definition sharing a native's name makes the call ambiguous.
func (s *Server) gtaResolvedNative(doc *Document, id ast.NodeID) bool {
	if doc.referenceAt(id) != ast.InvalidNode {
		return false
	}
	ctx := s.resolveSymbolNode(doc.URI, doc, id)
	if ctx == nil {
		return false
	}
	if len(ctx.GlobalDefs) == 0 {
		_, ok := fiveMNativeMetadataFor(ctx.TargetDoc, ctx.TargetDefID)
		return ok
	}
	for _, def := range ctx.GlobalDefs {
		if _, ok := fiveMNativeMetadataFor(s.Documents[def.URI], def.NodeID); !ok {
			return false
		}
	}
	return true
}

// gtaResolvedNativeAlias follows an embedded native alias only when every
// applicable definition is the same assignment to an unambiguous native.
func (s *Server) gtaResolvedNativeAlias(doc *Document, id ast.NodeID) string {
	if doc == nil || doc.Tree == nil || id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) || doc.referenceAt(id) != ast.InvalidNode {
		return ""
	}
	ctx := s.resolveSymbolNode(doc.URI, doc, id)
	if ctx == nil {
		return ""
	}
	targetName := func(target *Document, def ast.NodeID) string {
		if target == nil || target.Tree == nil || !strings.HasPrefix(target.URI, embeddedStdlibURIPrefix) || !strings.Contains(target.URI, "natives_") || def == ast.InvalidNode || int(def) >= len(target.Tree.Nodes) {
			return ""
		}
		value := target.getAssignedValue(def)
		if value == ast.InvalidNode || int(value) >= len(target.Tree.Nodes) || target.Tree.Nodes[value].Kind != ast.KindIdent || !s.gtaResolvedNative(target, value) {
			return ""
		}
		return string(target.nodeSource(value))
	}
	if len(ctx.GlobalDefs) == 0 {
		return targetName(ctx.TargetDoc, ctx.TargetDefID)
	}
	var name string
	for _, def := range ctx.GlobalDefs {
		current := targetName(s.Documents[def.URI], def.NodeID)
		if current == "" || name != "" && name != current {
			return ""
		}
		name = current
	}
	return name
}
