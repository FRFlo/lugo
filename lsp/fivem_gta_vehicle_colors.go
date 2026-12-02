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

//go:embed gta_vehicle_colors/colors.txt
var gtaVehicleColorData []byte

type gtaVehicleColor struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

var gtaVehicleColors = sync.OnceValue(func() map[string][]gtaVehicleColor {
	var groups map[string][]gtaVehicleColor
	if json.Unmarshal(gtaVehicleColorData, &groups) != nil {
		return nil
	}
	// These names and additional indices come from the corresponding CitizenFX enums.
	names := map[string][]string{
		"XenonColors":      {"White", "Blue", "ElectricBlue", "MintGreen", "LimeGreen", "Yellow", "GoldenShower", "Orange", "Red", "PonyPink", "HotPink", "Purple", "Blacklight"},
		"WindowColors":     {"NONE", "PURE_BLACK", "DARKSMOKE", "LIGHTSMOKE", "STOCK", "LIMO", "GREEN"},
		"NumberPlateTypes": {"SanAndreasCursive", "SanAndreasBlack", "SanAndreasBlue", "SanAndreasPlain", "SRExcept", "NorthYankton", "ECola", "LasVenturas", "LiberyCity", "LSCarMeet", "LSPanic", "LSPounders", "Sprunk"},
	}
	for group, labels := range names {
		colors := make(map[int]string)
		for _, entry := range groups[group] {
			colors[entry.Index] = entry.Color
		}
		entries := make([]gtaVehicleColor, 0, len(labels)+1)
		for index, name := range labels {
			entries = append(entries, gtaVehicleColor{Index: index, Name: name, Color: colors[index]})
		}
		if group == "XenonColors" {
			entries = append(entries, gtaVehicleColor{Index: 255, Name: "Default"})
		}
		groups[group] = entries
	}
	return groups
})

// gtaVehicleColorLiteral recognizes documented colour or plate index arguments.
func (s *Server) gtaVehicleColorLiteral(doc *Document, offset uint32) (ast.NodeID, float64, string, string, bool) {
	if s == nil || doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
		return ast.InvalidNode, 0, "", "", false
	}
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return ast.InvalidNode, 0, "", "", false
	}
	switch doc.Tree.Nodes[id].Kind {
	case ast.KindNumber, ast.KindUnaryExpr, ast.KindParenExpr:
	default:
		return ast.InvalidNode, 0, "", "", false
	}
	for {
		parent := doc.Tree.Nodes[id].Parent
		if parent == ast.InvalidNode || int(parent) >= len(doc.Tree.Nodes) {
			return ast.InvalidNode, 0, "", "", false
		}
		node := doc.Tree.Nodes[parent]
		if node.Kind == ast.KindCallExpr {
			if node.Left == ast.InvalidNode || int(node.Left) >= len(doc.Tree.Nodes) {
				return ast.InvalidNode, 0, "", "", false
			}
			fn := doc.Tree.Nodes[node.Left]
			if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) {
				return ast.InvalidNode, 0, "", "", false
			}
			group, ref := "", ""
			canonical := gtaCanonicalNativeName(string(doc.Source()[fn.Start:fn.End]))
			switch canonical {
			case "SetVehicleColours", "SetVehicleExtraColours":
				if callArgument(doc, node, 1) != id && callArgument(doc, node, 2) != id {
					return ast.InvalidNode, 0, "", "", false
				}
				group, ref = "PrimarySecondaryColors", "SetVehicleColours"
			case "SetVehicleWindowTint":
				group, ref = "WindowColors", "SetVehicleWindowTint"
			case "SetVehicleNumberPlateTextIndex":
				group, ref = "NumberPlateTypes", "GetVehicleNumberPlateTextIndex"
			case "SetVehicleXenonLightsColor":
				group, ref = "XenonColors", "GetVehicleXenonLightsColor"
			default:
				return ast.InvalidNode, 0, "", "", false
			}
			if group != "PrimarySecondaryColors" && callArgument(doc, node, 1) != id {
				return ast.InvalidNode, 0, "", "", false
			}
			if !s.gtaResolvedNativeName(doc, node.Left, canonical) {
				return ast.InvalidNode, 0, "", "", false
			}
			value, ok := fiveMGTAUnitIntervalLiteral(doc, id)
			if !ok || math.IsInf(value, 0) || math.Trunc(value) != value {
				return ast.InvalidNode, 0, "", "", false
			}
			return id, value, group, ref, true
		}
		if node.Kind != ast.KindParenExpr && node.Kind != ast.KindUnaryExpr {
			return ast.InvalidNode, 0, "", "", false
		}
		id = parent
	}
}

func gtaVehicleColorDocumentation(entry gtaVehicleColor, group, ref string) string {
	var text strings.Builder
	fmt.Fprintf(&text, "**%s** · index `%d`", entry.Name, entry.Index)
	if entry.Color != "" {
		fmt.Fprintf(&text, "\n\nGTA V colour (ARGB): `0x%s`", entry.Color)
	}
	if group == "NumberPlateTypes" && entry.Index >= 6 {
		text.WriteString("\n\nRequires game build 3095 or later according to CitizenFX.")
	}
	fmt.Fprintf(&text, "\n\n[CitizenFX reference](https://github.com/citizenfx/natives/blob/master/VEHICLE/%s.md) · [GTA V vehicle colours](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/vehicleColors.json)", ref)
	return text.String()
}

func (s *Server) gtaVehicleColorHover(doc *Document, offset uint32) *Hover {
	id, value, group, ref, ok := s.gtaVehicleColorLiteral(doc, offset)
	if !ok {
		return nil
	}
	for _, entry := range gtaVehicleColors()[group] {
		if value == float64(entry.Index) {
			r := getNodeRange(doc.Tree, id)
			return &Hover{Contents: s.hoverContent(gtaVehicleColorDocumentation(entry, group, ref)), Range: &r}
		}
	}
	return nil
}

func (s *Server) gtaVehicleColorCompletion(doc *Document, offset uint32) (CompletionList, bool) {
	id, _, group, ref, ok := s.gtaVehicleColorLiteral(doc, offset)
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
	entries := gtaVehicleColors()[group]
	items := make([]CompletionItem, 0, len(entries))
	for _, entry := range entries {
		value := strconv.Itoa(entry.Index)
		if !strings.HasPrefix(value, prefix) {
			continue
		}
		documentation := s.completionContent(gtaVehicleColorDocumentation(entry, group, ref))
		items = append(items, CompletionItem{Label: value, Kind: FieldCompletion, Detail: entry.Name + " · GTA V vehicle", SortText: fmt.Sprintf("%03d", entry.Index), InsertText: value, TextEdit: &TextEdit{NewText: value, Range: r}, Documentation: &documentation})
	}
	return CompletionList{Items: items}, true
}
