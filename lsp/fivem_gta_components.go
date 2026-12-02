package lsp

import (
	"strconv"
	"strings"

	"github.com/FRFlo/lugo/ast"
)

// Component membership is useful only when the weapon is statically known.
func (s *Server) gtaWeaponComponentGroup(doc *Document, call ast.Node, component ast.NodeID) string {
	if call.Kind != ast.KindCallExpr || call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) || callArgument(doc, call, 2) != component {
		return ""
	}
	fn := doc.Tree.Nodes[call.Left]
	if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) {
		return ""
	}
	switch string(doc.Source()[fn.Start:fn.End]) {
	case "GiveWeaponComponentToPed", "RemoveWeaponComponentFromPed", "HasPedGotWeaponComponent":
	default:
		return ""
	}
	id := callArgument(doc, call, 1)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return ""
	}
	n := doc.Tree.Nodes[id]
	if n.Start >= n.End || n.End > uint32(len(doc.Source())) {
		return ""
	}
	var name string
	switch n.Kind {
	case ast.KindHashedString:
		raw := string(doc.Source()[n.Start:n.End])
		if len(raw) < 2 || raw[0] != '`' || raw[len(raw)-1] != '`' {
			return ""
		}
		name = raw[1 : len(raw)-1]
	case ast.KindCallExpr:
		if !s.gtaModelHashFunction(doc, n) {
			return ""
		}
		arg := callArgument(doc, n, 0)
		if arg == ast.InvalidNode || int(arg) >= len(doc.Tree.Nodes) {
			return ""
		}
		str := doc.Tree.Nodes[arg]
		if str.Kind != ast.KindString || str.Start >= str.End || str.End > uint32(len(doc.Source())) {
			return ""
		}
		name = unquoteLuaString(string(doc.Source()[str.Start:str.End]))
	case ast.KindNumber, ast.KindUnaryExpr:
		negative := n.Kind == ast.KindUnaryExpr
		if negative {
			if doc.Source()[n.Start] != '-' || n.Right == ast.InvalidNode || int(n.Right) >= len(doc.Tree.Nodes) {
				return ""
			}
			n = doc.Tree.Nodes[n.Right]
			if n.Kind != ast.KindNumber || n.Start >= n.End || n.End > uint32(len(doc.Source())) {
				return ""
			}
		}
		raw := string(doc.Source()[n.Start:n.End])
		base := 10
		if strings.HasPrefix(raw, "0x") || strings.HasPrefix(raw, "0X") {
			base = 0
		}
		hash, err := strconv.ParseUint(raw, base, 32)
		if err != nil || (negative && hash > 1<<31) {
			return ""
		}
		if negative {
			hash = uint64(uint32(-int64(hash)))
		}
		for _, weapon := range gtaModels()["weapons"] {
			if weapon.Hash == uint32(hash) {
				name = weapon.Name
				break
			}
		}
	default:
		return ""
	}
	key := "components:" + strings.ToLower(name)
	if _, ok := gtaModels()[key]; !ok {
		return ""
	}
	return key
}
