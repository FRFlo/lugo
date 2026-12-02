package lsp

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/FRFlo/lugo/ast"
)

// Values are explicit in CitizenFX's eVehicleModType, not dump positions.
var gtaVehicleModTypes = [...]string{
	"VMT_SPOILER",
	"VMT_BUMPER_F",
	"VMT_BUMPER_R",
	"VMT_SKIRT",
	"VMT_EXHAUST",
	"VMT_CHASSIS",
	"VMT_GRILL",
	"VMT_BONNET",
	"VMT_WING_L",
	"VMT_WING_R",
	"VMT_ROOF",
	"VMT_ENGINE",
	"VMT_BRAKES",
	"VMT_GEARBOX",
	"VMT_HORN",
	"VMT_SUSPENSION",
	"VMT_ARMOUR",
	"VMT_NITROUS",
	"VMT_TURBO",
	"VMT_SUBWOOFER",
	"VMT_TYRE_SMOKE",
	"VMT_HYDRAULICS",
	"VMT_XENON_LIGHTS",
	"VMT_WHEELS",
	"VMT_WHEELS_REAR_OR_HYDRAULICS",
	"VMT_PLTHOLDER",
	"VMT_PLTVANITY",
	"VMT_INTERIOR1",
	"VMT_INTERIOR2",
	"VMT_INTERIOR3",
	"VMT_INTERIOR4",
	"VMT_INTERIOR5",
	"VMT_SEATS",
	"VMT_STEERING",
	"VMT_KNOB",
	"VMT_PLAQUE",
	"VMT_ICE",
	"VMT_TRUNK",
	"VMT_HYDRO",
	"VMT_ENGINEBAY1",
	"VMT_ENGINEBAY2",
	"VMT_ENGINEBAY3",
	"VMT_CHASSIS2",
	"VMT_CHASSIS3",
	"VMT_CHASSIS4",
	"VMT_CHASSIS5",
	"VMT_DOOR_L",
	"VMT_DOOR_R",
	"VMT_LIVERY_MOD",
	"VMT_LIGHTBAR",
}

// gtaVehicleModTypeLiteral identifies only native arguments documented as eVehicleModType.
func (s *Server) gtaVehicleModTypeLiteral(doc *Document, offset uint32) (ast.NodeID, float64, bool) {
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
		p := doc.Tree.Nodes[parent]
		if p.Kind == ast.KindCallExpr {
			if p.Left == ast.InvalidNode || int(p.Left) >= len(doc.Tree.Nodes) {
				return ast.InvalidNode, 0, false
			}
			fn := doc.Tree.Nodes[p.Left]
			if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) {
				return ast.InvalidNode, 0, false
			}
			canonical := gtaCanonicalNativeName(string(doc.Source()[fn.Start:fn.End]))
			switch canonical {
			case "SetVehicleMod", "GetVehicleMod", "GetNumVehicleMods", "GetModTextLabel", "RemoveVehicleMod", "GetVehicleModVariation", "GetVehicleModIdentifierHash":
			default:
				return ast.InvalidNode, 0, false
			}
			if callArgument(doc, p, 1) != id || !s.gtaResolvedNativeName(doc, p.Left, canonical) {
				return ast.InvalidNode, 0, false
			}
			value, ok := fiveMGTAUnitIntervalLiteral(doc, id)
			if !ok || math.IsInf(value, 0) || math.Trunc(value) != value {
				return ast.InvalidNode, 0, false
			}
			return id, value, true
		}
		if p.Kind != ast.KindParenExpr && p.Kind != ast.KindUnaryExpr {
			return ast.InvalidNode, 0, false
		}
		id = parent
	}
}

func gtaVehicleModTypeDocumentation(name string) string {
	return "**Vehicle modification type** `" + name + "`\n\nAvailable modification indices depend on the vehicle and active mod kit. " +
		"[CitizenFX mod types](https://github.com/citizenfx/natives/blob/master/VEHICLE/SetVehicleMod.md) · [GTA V mod kits](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/vehicleModKits.json)"
}

// Unknown values are left valid: custom resources or later game builds may differ.
func (s *Server) gtaVehicleModTypeHover(doc *Document, offset uint32) *Hover {
	id, value, ok := s.gtaVehicleModTypeLiteral(doc, offset)
	if !ok || value < 0 || value >= float64(len(gtaVehicleModTypes)) {
		return nil
	}
	r := getNodeRange(doc.Tree, id)
	return &Hover{Contents: s.hoverContent(gtaVehicleModTypeDocumentation(gtaVehicleModTypes[int(value)])), Range: &r}
}

func (s *Server) gtaVehicleModTypeCompletion(doc *Document, offset uint32) (CompletionList, bool) {
	id, _, ok := s.gtaVehicleModTypeLiteral(doc, offset)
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
	items := make([]CompletionItem, 0, len(gtaVehicleModTypes))
	for index, name := range gtaVehicleModTypes {
		value := strconv.Itoa(index)
		if !strings.HasPrefix(value, prefix) {
			continue
		}
		documentation := s.completionContent(gtaVehicleModTypeDocumentation(name))
		items = append(items, CompletionItem{Label: value, Kind: FieldCompletion, Detail: fmt.Sprintf("%s · GTA V modification type", name), InsertText: value, TextEdit: &TextEdit{NewText: value, Range: r}, Documentation: &documentation})
	}
	return CompletionList{Items: items}, true
}
