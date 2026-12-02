package lsp

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/FRFlo/lugo/ast"
)

// IDs are explicit values from CitizenFX's eExplosionTag, not positions in
// the alphabetically sorted DurtyFree dump. The latter is a distinct source.
var gtaExplosionTypes = []struct {
	id       int
	name     string
	dumpName string
}{
	{-1, "DONTCARE", ""},
	{0, "GRENADE", "EXP_TAG_GRENADE"},
	{1, "GRENADELAUNCHER", "EXP_TAG_GRENADELAUNCHER"},
	{2, "STICKYBOMB", "EXP_TAG_STICKYBOMB"},
	{3, "MOLOTOV", "EXP_TAG_MOLOTOV"},
	{4, "ROCKET", "EXP_TAG_ROCKET"},
	{5, "TANKSHELL", "EXP_TAG_TANKSHELL"},
	{6, "HI_OCTANE", "EXP_TAG_HI_OCTANE"},
	{7, "CAR", "EXP_TAG_CAR"},
	{8, "PLANE", "EXP_TAG_PLANE"},
	{9, "PETROL_PUMP", "EXP_TAG_PETROL_PUMP"},
	{10, "BIKE", "EXP_TAG_BIKE"},
	{11, "DIR_STEAM", "EXP_TAG_DIR_STEAM"},
	{12, "DIR_FLAME", "EXP_TAG_DIR_FLAME"},
	{13, "DIR_WATER_HYDRANT", "EXP_TAG_DIR_WATER_HYDRANT"},
	{14, "DIR_GAS_CANISTER", "EXP_TAG_DIR_GAS_CANISTER"},
	{15, "BOAT", "EXP_TAG_BOAT"},
	{16, "SHIP_DESTROY", "EXP_TAG_SHIP_DESTROY"},
	{17, "TRUCK", "EXP_TAG_TRUCK"},
	{18, "BULLET", "EXP_TAG_BULLET"},
	{19, "SMOKE_GRENADE_LAUNCHER", "EXP_TAG_SMOKEGRENADELAUNCHER"},
	{20, "SMOKE_GRENADE", "EXP_TAG_SMOKEGRENADE"},
	{21, "BZGAS", "EXP_TAG_BZGAS"},
	{22, "FLARE", "EXP_TAG_FLARE"},
	{23, "GAS_CANISTER", "EXP_TAG_GAS_CANISTER"},
	{24, "EXTINGUISHER", "EXP_TAG_EXTINGUISHER"},
	{25, "PROGRAMMABLEAR", "EXP_TAG_PROGRAMMABLEAR"},
	{26, "TRAIN", "EXP_TAG_TRAIN"},
	{27, "BARREL", "EXP_TAG_BARREL"},
	{28, "PROPANE", "EXP_TAG_PROPANE"},
	{29, "BLIMP", "EXP_TAG_BLIMP"},
	{30, "DIR_FLAME_EXPLODE", "EXP_TAG_DIR_FLAME_EXPLODE"},
	{31, "TANKER", "EXP_TAG_TANKER"},
	{32, "PLANE_ROCKET", "EXP_TAG_PLANE_ROCKET"},
	{33, "VEHICLE_BULLET", "EXP_TAG_VEHICLE_BULLET"},
	{34, "GAS_TANK", "EXP_TAG_GAS_TANK"},
	{35, "BIRD_CRAP", "EXP_TAG_BIRD_CRAP"},
	{36, "RAILGUN", "EXP_TAG_RAILGUN"},
	{37, "BLIMP2", "EXP_TAG_BLIMP2"},
	{38, "FIREWORK", "EXP_TAG_FIREWORK"},
	{39, "SNOWBALL", "EXP_TAG_SNOWBALL"},
	{40, "PROXMINE", "EXP_TAG_PROXMINE"},
	{41, "VALKYRIE_CANNON", "EXP_TAG_VALKYRIE_CANNON"},
	{42, "AIR_DEFENCE", "EXP_TAG_AIR_DEFENCE"},
	{43, "PIPEBOMB", "EXP_TAG_PIPEBOMB"},
	{44, "VEHICLEMINE", "EXP_TAG_VEHICLEMINE"},
	{45, "EXPLOSIVEAMMO", "EXP_TAG_EXPLOSIVEAMMO"},
	{46, "APCSHELL", "EXP_TAG_APCSHELL"},
	{47, "BOMB_CLUSTER", "EXP_TAG_BOMB_CLUSTER"},
	{48, "BOMB_GAS", "EXP_TAG_BOMB_GAS"},
	{49, "BOMB_INCENDIARY", "EXP_TAG_BOMB_INCENDIARY"},
	{50, "BOMB_STANDARD", "EXP_TAG_BOMB_STANDARD"},
	{51, "TORPEDO", "EXP_TAG_TORPEDO"},
	{52, "TORPEDO_UNDERWATER", "EXP_TAG_TORPEDO_UNDERWATER"},
	{53, "BOMBUSHKA_CANNON", "EXP_TAG_BOMBUSHKA_CANNON"},
	{54, "BOMB_CLUSTER_SECONDARY", "EXP_TAG_BOMB_CLUSTER_SECONDARY"},
	{55, "HUNTER_BARRAGE", "EXP_TAG_HUNTER_BARRAGE"},
	{56, "HUNTER_CANNON", "EXP_TAG_HUNTER_CANNON"},
	{57, "ROGUE_CANNON", "EXP_TAG_ROGUE_CANNON"},
	{58, "MINE_UNDERWATER", "EXP_TAG_MINE_UNDERWATER"},
	{59, "ORBITAL_CANNON", "EXP_TAG_ORBITAL_CANNON"},
	{60, "BOMB_STANDARD_WIDE", "EXP_TAG_BOMB_STANDARD_WIDE"},
	{61, "EXPLOSIVEAMMO_SHOTGUN", "EXP_TAG_EXPLOSIVEAMMO_SHOTGUN"},
	{62, "OPPRESSOR2_CANNON", "EXP_TAG_OPPRESSOR2_CANNON"},
	{63, "MORTAR_KINETIC", "EXP_TAG_MORTAR_KINETIC"},
	{64, "VEHICLEMINE_KINETIC", "EXP_TAG_VEHICLEMINE_KINETIC"},
	{65, "VEHICLEMINE_EMP", "EXP_TAG_VEHICLEMINE_EMP"},
	{66, "VEHICLEMINE_SPIKE", "EXP_TAG_VEHICLEMINE_SPIKE"},
	{67, "VEHICLEMINE_SLICK", "EXP_TAG_VEHICLEMINE_SLICK"},
	{68, "VEHICLEMINE_TAR", "EXP_TAG_VEHICLEMINE_TAR"},
	{69, "SCRIPT_DRONE", "EXP_TAG_SCRIPT_DRONE"},
	{70, "RAYGUN", "EXP_TAG_RAYGUN"},
	{71, "BURIEDMINE", "EXP_TAG_BURIEDMINE"},
	{72, "SCRIPT_MISSILE", "EXP_TAG_SCRIPT_MISSILE"},
	{73, "RCTANK_ROCKET", "EXP_TAG_RCTANK_ROCKET"},
	{74, "BOMB_WATER", "EXP_TAG_BOMB_WATER"},
	{75, "BOMB_WATER_SECONDARY", "EXP_TAG_BOMB_WATER_SECONDARY"},
	{76, "MINE_CNCSPIKE", ""},
	{77, "BZGAS_MK2", ""},
	{78, "FLASHGRENADE", ""},
	{79, "STUNGRENADE", ""},
	{80, "CNC_KINETICRAM", ""},
	{81, "SCRIPT_MISSILE_LARGE", "EXP_TAG_SCRIPT_MISSILE_LARGE"},
	{82, "SUBMARINE_BIG", "EXP_TAG_SUBMARINE_BIG"},
	{83, "EMPLAUNCHER_EMP", "EXP_TAG_EMPLAUNCHER_EMP"},
}

// gtaExplosionLiteral locates a numeric explosion-type argument and checks
// that the call resolves unambiguously to an embedded FiveM native.
func (s *Server) gtaExplosionLiteral(doc *Document, offset uint32) (ast.NodeID, float64, bool) {
	if s == nil || doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
		return ast.InvalidNode, 0, false
	}
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return ast.InvalidNode, 0, false
	}
	if n := doc.Tree.Nodes[id]; n.Kind != ast.KindNumber && n.Kind != ast.KindUnaryExpr && n.Kind != ast.KindParenExpr {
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
			var index uint32
			canonical := gtaCanonicalNativeName(string(doc.Source()[fn.Start:fn.End]))
			switch canonical {
			case "AddExplosion", "AddExplosionWithUserVfx":
				index = 3
			case "AddOwnedExplosion":
				index = 4
			case "IsExplosionInArea", "IsExplosionInSphere", "IsExplosionInAngledArea", "IsExplosionActiveInArea", "GetEntityInsideExplosionSphere", "GetEntityInsideExplosionArea":
				index = 0
			default:
				return ast.InvalidNode, 0, false
			}
			if callArgument(doc, p, index) != id || !s.gtaResolvedNativeName(doc, p.Left, canonical) {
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

func gtaExplosionDocumentation(name, dumpName string) string {
	text := "**Explosion type** `" + name + "`"
	if dumpName != "" {
		text += " · GTA V dump: `" + dumpName + "`"
	}
	text += "\n\n[CitizenFX explosion IDs](https://github.com/citizenfx/natives/blob/master/FIRE/AddExplosion.md) · [GTA V explosion names](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/explosionTypesCompact.json)"
	return text
}

// gtaExplosionHover describes documented integer IDs only. Unknown values
// stay valid, since the engine and dump can have newer or custom values.
func (s *Server) gtaExplosionHover(doc *Document, offset uint32) *Hover {
	id, value, ok := s.gtaExplosionLiteral(doc, offset)
	if !ok {
		return nil
	}
	for _, entry := range gtaExplosionTypes {
		if value == float64(entry.id) {
			r := getNodeRange(doc.Tree, id)
			text := gtaExplosionDocumentation(entry.name, entry.dumpName)
			return &Hover{Contents: s.hoverContent(text), Range: &r}
		}
	}
	return nil
}

// gtaExplosionCompletion replaces the numeric literal, including a sign or
// parentheses, with an explicit ID; labels remain numeric for LSP filtering.
func (s *Server) gtaExplosionCompletion(doc *Document, offset uint32) (CompletionList, bool) {
	id, _, ok := s.gtaExplosionLiteral(doc, offset)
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
	items := make([]CompletionItem, 0, len(gtaExplosionTypes))
	for _, entry := range gtaExplosionTypes {
		value := strconv.Itoa(entry.id)
		if !strings.HasPrefix(value, prefix) {
			continue
		}
		documentation := s.completionContent(gtaExplosionDocumentation(entry.name, entry.dumpName))
		items = append(items, CompletionItem{Label: value, Kind: FieldCompletion, Detail: fmt.Sprintf("%s · GTA V explosion", entry.name), InsertText: value, TextEdit: &TextEdit{NewText: value, Range: r}, Documentation: &documentation})
	}
	return CompletionList{Items: items}, true
}
