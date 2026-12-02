package lsp

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/FRFlo/lugo/ast"
)

// gtaModelHover only describes literal model hashes in known native arguments.
func (s *Server) gtaModelHover(doc *Document, offset uint32) *Hover {
	if s == nil || doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
		return nil
	}
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return nil
	}
	original := id
	node := doc.Tree.Nodes[id]
	if node.Kind != ast.KindString && node.Kind != ast.KindHashedString && node.Kind != ast.KindNumber && node.Kind != ast.KindUnaryExpr && node.Kind != ast.KindParenExpr {
		return nil
	}
	for {
		parent := doc.Tree.Nodes[id].Parent
		if parent == ast.InvalidNode || int(parent) >= len(doc.Tree.Nodes) {
			return nil
		}
		p := doc.Tree.Nodes[parent]
		if p.Kind != ast.KindParenExpr && p.Kind != ast.KindUnaryExpr {
			break
		}
		id = parent
	}
	argID := id
	node = doc.Tree.Nodes[argID]
	for node.Kind == ast.KindParenExpr {
		if node.Left == ast.InvalidNode || int(node.Left) >= len(doc.Tree.Nodes) {
			return nil
		}
		node = doc.Tree.Nodes[node.Left]
	}
	if node.Start >= node.End || node.End > uint32(len(doc.Source())) {
		return nil
	}
	var name string
	var hash uint32
	byHash := false
	switch node.Kind {
	case ast.KindHashedString:
		raw := string(doc.Source()[node.Start:node.End])
		if len(raw) < 2 || raw[0] != '`' || raw[len(raw)-1] != '`' {
			return nil
		}
		name = raw[1 : len(raw)-1]
	case ast.KindString:
		raw := string(doc.Source()[node.Start:node.End])
		if len(raw) < 2 || (raw[0] != '\'' && raw[0] != '"') || raw[len(raw)-1] != raw[0] {
			return nil
		}
		name = gtaPrefixEscapes.Replace(unquoteLuaString(raw))
		hashCallID := doc.Tree.Nodes[argID].Parent
		if hashCallID == ast.InvalidNode || int(hashCallID) >= len(doc.Tree.Nodes) {
			return nil
		}
		hashCall := doc.Tree.Nodes[hashCallID]
		if hashCall.Kind != ast.KindCallExpr || callArgument(doc, hashCall, 0) != argID || !s.gtaModelHashFunction(doc, hashCall) {
			return nil
		}
		argID = hashCallID
		for {
			parent := doc.Tree.Nodes[argID].Parent
			if parent == ast.InvalidNode || int(parent) >= len(doc.Tree.Nodes) || doc.Tree.Nodes[parent].Kind != ast.KindParenExpr {
				break
			}
			argID = parent
		}
	case ast.KindNumber, ast.KindUnaryExpr, ast.KindParenExpr:
		var ok bool
		hash, ok = gtaModelLiteralHash(doc, argID)
		if !ok {
			return nil
		}
		byHash = true
	default:
		return nil
	}
	if !byHash && name == "" {
		return nil
	}
	callID := doc.Tree.Nodes[argID].Parent
	if callID == ast.InvalidNode || int(callID) >= len(doc.Tree.Nodes) {
		return nil
	}
	call := doc.Tree.Nodes[callID]
	groups := gtaModelCall(doc, call, argID)
	if len(groups) == 0 || !s.gtaResolvedNative(doc, call.Left) {
		return nil
	}
	model, group, ok := gtaUniqueModel(gtaModels(), groups, name, hash, byHash)
	if !ok {
		return nil
	}
	var text strings.Builder
	fmt.Fprintf(&text, "**%s** · hash `0x%08X`", model.Name, model.Hash)
	if model.Label != "" {
		text.WriteString("\n\n" + model.Label)
	}
	if model.DLC != "" {
		text.WriteString("\n\nDLC: " + model.DLC)
	}
	source := group + ".json"
	if group == "objects" {
		source = "ObjectList.ini"
	}
	text.WriteString("\n\n[GTA V data dump](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/" + source + ")")
	r := getNodeRange(doc.Tree, original)
	return &Hover{Contents: s.hoverContent(text.String()), Range: &r}
}

// A numeric hash can identify several distinct names, so do not claim a
// unique model when the selected native's categories contain a collision.
func gtaUniqueModel(catalog map[string][]gtaModel, groups []string, name string, hash uint32, byHash bool) (gtaModel, string, bool) {
	var found gtaModel
	var foundGroup string
	matched := false
	for _, group := range groups {
		for _, model := range catalog[group] {
			if byHash && model.Hash != hash || !byHash && !strings.EqualFold(model.Name, name) {
				continue
			}
			if matched && (!strings.EqualFold(found.Name, model.Name) || found.Hash != model.Hash) {
				return gtaModel{}, "", false
			}
			found, foundGroup, matched = model, group, true
		}
	}
	return found, foundGroup, matched
}

// gtaModelLiteralHash accepts only integer literals representable as a 32-bit hash.
func gtaModelLiteralHash(doc *Document, id ast.NodeID) (uint32, bool) {
	negative := false
	for id != ast.InvalidNode && int(id) < len(doc.Tree.Nodes) {
		node := doc.Tree.Nodes[id]
		if node.Start >= node.End || node.End > uint32(len(doc.Source())) {
			return 0, false
		}
		switch node.Kind {
		case ast.KindParenExpr:
			id = node.Left
		case ast.KindUnaryExpr:
			if doc.Source()[node.Start] != '-' {
				return 0, false
			}
			negative = !negative
			id = node.Right
		case ast.KindNumber:
			raw := string(doc.Source()[node.Start:node.End])
			base := 10
			if strings.HasPrefix(raw, "0x") || strings.HasPrefix(raw, "0X") {
				base = 0
			}
			value, err := strconv.ParseUint(raw, base, 32)
			if err != nil || negative && value > 1<<31 {
				return 0, false
			}
			if negative {
				return uint32(-int64(value)), true
			}
			return uint32(value), true
		default:
			return 0, false
		}
	}
	return 0, false
}
