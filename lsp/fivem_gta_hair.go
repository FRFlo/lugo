package lsp

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/FRFlo/lugo/ast"
)

//go:embed gta_hair/hair_colors.txt
var gtaHairColorData []byte

type gtaHairColor struct {
	Index int    `json:"index"`
	Hex   string `json:"hex"`
}

var gtaHairColors = sync.OnceValue(func() []gtaHairColor {
	var colors []gtaHairColor
	if json.Unmarshal(gtaHairColorData, &colors) != nil {
		return nil
	}
	return colors
})

// gtaHairColorLiteral locates the primary or highlight tint of the resolved
// native; the snapshot describes the vanilla freemode palette only.
func (s *Server) gtaHairColorLiteral(doc *Document, offset uint32) (ast.NodeID, float64, bool) {
	if s == nil || doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
		return ast.InvalidNode, 0, false
	}
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return ast.InvalidNode, 0, false
	}
	switch doc.Tree.Nodes[id].Kind {
	case ast.KindNumber, ast.KindUnaryExpr, ast.KindParenExpr:
	default:
		return ast.InvalidNode, 0, false
	}
	for {
		parent := doc.Tree.Nodes[id].Parent
		if parent == ast.InvalidNode || int(parent) >= len(doc.Tree.Nodes) {
			return ast.InvalidNode, 0, false
		}
		node := doc.Tree.Nodes[parent]
		if node.Kind == ast.KindCallExpr {
			if node.Left == ast.InvalidNode || int(node.Left) >= len(doc.Tree.Nodes) {
				return ast.InvalidNode, 0, false
			}
			fn := doc.Tree.Nodes[node.Left]
			if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) {
				return ast.InvalidNode, 0, false
			}
			canonical := gtaCanonicalNativeName(string(doc.Source()[fn.Start:fn.End]))
			switch canonical {
			case "SetPedHairTint":
				if callArgument(doc, node, 1) != id && callArgument(doc, node, 2) != id {
					return ast.InvalidNode, 0, false
				}
			case "GetPedHairRgbColor":
				if callArgument(doc, node, 0) != id {
					return ast.InvalidNode, 0, false
				}
			default:
				return ast.InvalidNode, 0, false
			}
			if !s.gtaResolvedNativeName(doc, node.Left, canonical) {
				return ast.InvalidNode, 0, false
			}
			value, ok := fiveMGTAUnitIntervalLiteral(doc, id)
			if !ok || math.IsInf(value, 0) || math.Trunc(value) != value {
				return ast.InvalidNode, 0, false
			}
			return id, value, true
		}
		if node.Kind != ast.KindParenExpr && node.Kind != ast.KindUnaryExpr {
			return ast.InvalidNode, 0, false
		}
		id = parent
	}
}

func gtaHairColorDocumentation(color gtaHairColor) string {
	return fmt.Sprintf("**Freemode hair colour** · index `%d`\n\nGTA V RGB: `%s`\n\nColours may differ for other models or game builds.\n\n[Hair colour data](https://github.com/DurtyFree/gta-v-data-dumps/blob/b65684e00f689fdec405c5f1055322c802d3c895/pedHairColors.json) · [CitizenFX SetPedHairTint](https://github.com/citizenfx/natives/blob/master/PED/SetPedHairTint.md)", color.Index, color.Hex)
}

func (s *Server) gtaHairColorHover(doc *Document, offset uint32) *Hover {
	id, value, ok := s.gtaHairColorLiteral(doc, offset)
	if !ok {
		return nil
	}
	for _, color := range gtaHairColors() {
		if value == float64(color.Index) {
			r := getNodeRange(doc.Tree, id)
			return &Hover{Contents: s.hoverContent(gtaHairColorDocumentation(color)), Range: &r}
		}
	}
	return nil
}

func (s *Server) gtaHairColorCompletion(doc *Document, offset uint32) (CompletionList, bool) {
	id, _, ok := s.gtaHairColorLiteral(doc, offset)
	if !ok {
		return CompletionList{}, false
	}
	node := doc.Tree.Nodes[id]
	if offset < node.Start || offset > node.End {
		return CompletionList{}, false
	}
	prefix := strings.TrimSpace(string(doc.Source()[node.Start:offset]))
	if strings.ContainsAny(prefix, "()") || strings.HasPrefix(prefix, "0x") || strings.HasPrefix(prefix, "0X") {
		prefix = ""
	}
	r := getNodeRange(doc.Tree, id)
	items := make([]CompletionItem, 0, len(gtaHairColors()))
	for _, color := range gtaHairColors() {
		value := strconv.Itoa(color.Index)
		if !strings.HasPrefix(value, prefix) {
			continue
		}
		documentation := s.completionContent(gtaHairColorDocumentation(color))
		items = append(items, CompletionItem{Label: value, Kind: FieldCompletion, Detail: "GTA V freemode hair · " + color.Hex, InsertText: value, TextEdit: &TextEdit{NewText: value, Range: r}, Documentation: &documentation})
	}
	return CompletionList{Items: items}, true
}
