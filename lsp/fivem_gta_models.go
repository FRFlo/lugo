package lsp

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/FRFlo/lugo/ast"
)

//go:embed gta_models/models.json.gz
var gtaModelsData []byte

type gtaModel struct {
	Name  string `json:"name"`
	Hash  uint32 `json:"hash"`
	Label string `json:"label"`
	DLC   string `json:"dlc"`
}

var gtaModels = sync.OnceValue(func() map[string][]gtaModel {
	r, err := gzip.NewReader(bytes.NewReader(gtaModelsData))
	if err != nil {
		return nil
	}
	defer r.Close()
	var models map[string][]gtaModel
	if json.NewDecoder(r).Decode(&models) != nil {
		return nil
	}
	return models
})

// gtaModelCall identifies only arguments that accept a model or weapon hash.
func gtaModelCall(doc *Document, call ast.Node, argID ast.NodeID) []string {
	if call.Kind != ast.KindCallExpr || call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) {
		return nil
	}
	fn := doc.Tree.Nodes[call.Left]
	if fn.Kind != ast.KindIdent || fn.Start > fn.End || fn.End > uint32(len(doc.Source())) {
		return nil
	}
	name := string(doc.Source()[fn.Start:fn.End])
	var index uint32
	var groups []string
	switch name {
	case "CreateVehicle", "CreateVehicleServerSetter", "IsThisModelAVehicle", "IsModelAVehicle":
		groups = []string{"vehicles"}
	case "CreateObject", "CreateObjectNoOffset":
		groups = []string{"objects"}
	case "CreatePed", "SetPlayerModel":
		index, groups = 1, []string{"peds"}
	case "CreatePedInsideVehicle":
		index, groups = 2, []string{"peds"}
	case "CanUseWeaponOnParachute", "CreateWeaponObject", "DoesWeaponTakeWeaponComponent", "GetWeaponAccuracySpread", "GetWeaponClipSize", "GetWeaponDamage", "GetWeaponDamageModifier", "GetWeaponDamageType", "GetWeaponHudStats", "GetWeaponRecoilShakeAmplitude", "GetWeaponTimeBetweenShots", "GetWeaponTintCount", "GetWeapontypeGroup", "GetWeapontypeModel", "GetWeapontypeSlot", "HasWeaponAssetLoaded", "HudSetWeaponWheelTopSlot", "IsVehicleWeaponDisabled", "IsWeaponValid", "PlaystatsWeaponModeChange", "RemoveAllProjectilesOfType", "RemoveWeaponAsset", "RequestWeaponAsset", "SetWeaponAccuracySpread", "SetWeaponDamageModifier", "SetWeaponExplosionRadiusMultiplier", "SetWeaponRecoilShakeAmplitude":
		groups = []string{"weapons"}
	case "AddAmmoToPed", "DisableVehicleWeapon", "ExplodePedHead", "ExplodeProjectiles", "GetAmmoInClip", "GetAmmoInPedWeapon", "GetCoordsOfProjectileTypeWithinDistance", "GetMaxAmmo", "GetMaxAmmoInClip", "GetPedAmmoTypeFromWeapon", "GetPedAmmoTypeFromWeapon_2", "GetPedWeaponLiveryColor", "GetPedWeaponTintIndex", "GetProjectileNearPed", "GetTimeOfLastPedWeaponDamage", "GiveDelayedWeaponToPed", "GiveWeaponComponentToPed", "GiveWeaponToPed", "HasEntityBeenDamagedByWeapon", "HasPedBeenDamagedByWeapon", "HasPedGotWeapon", "HasPedGotWeaponComponent", "IsPedWeaponComponentActive", "RemoveWeaponComponentFromPed", "RemoveWeaponFromPed", "SetAmmoInClip", "SetCanPedEquipWeapon", "SetCurrentPedVehicleWeapon", "SetCurrentPedWeapon", "SetPedAmmo", "SetPedDropsInventoryWeapon", "SetPedWeaponLiveryColor", "SetPedWeaponTintIndex":
		index, groups = 1, []string{"weapons"}
	case "HasVehicleGotProjectileAttached", "SetPedInfiniteAmmo":
		index, groups = 2, []string{"weapons"}
	case "CreateAirDefenceSphere":
		index, groups = 7, []string{"weapons"}
	case "IsProjectileTypeInAngledArea", "ShootSingleBulletBetweenCoords", "ShootSingleBulletBetweenCoordsIgnoreEntity", "ShootSingleBulletBetweenCoordsIgnoreEntityNew":
		index, groups = 8, []string{"weapons"}
	case "CreateAirDefenceAngledArea":
		index, groups = 10, []string{"weapons"}
	case "RequestModel", "HasModelLoaded", "IsModelValid", "IsModelInCdimage", "SetModelAsNoLongerNeeded":
		groups = []string{"vehicles", "peds", "objects"}
	default:
		return nil
	}
	if callArgument(doc, call, index) != argID {
		return nil
	}
	return groups
}

func (s *Server) gtaModelHashFunction(doc *Document, call ast.Node) bool {
	if call.Left == ast.InvalidNode || int(call.Left) >= len(doc.Tree.Nodes) {
		return false
	}
	fn := doc.Tree.Nodes[call.Left]
	if fn.Kind != ast.KindIdent || fn.End > uint32(len(doc.Source())) || doc.referenceAt(call.Left) != ast.InvalidNode {
		return false
	}
	switch string(doc.Source()[fn.Start:fn.End]) {
	case "GetHashKey":
		return s.gtaResolvedNative(doc, call.Left)
	case "joaat":
		ctx := s.resolveSymbolNode(doc.URI, doc, call.Left)
		if ctx == nil {
			return false
		}
		isJoaat := func(uri string) bool {
			return strings.HasPrefix(uri, embeddedStdlibURIPrefix) && strings.HasSuffix(uri, "/fivem_shared.lua")
		}
		if len(ctx.GlobalDefs) == 0 {
			return ctx.TargetDoc != nil && isJoaat(ctx.TargetDoc.URI)
		}
		for _, def := range ctx.GlobalDefs {
			if !isJoaat(def.URI) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// gtaModelCompletion proposes model names inside FiveM hash literals or a
// resolved joaat/GetHashKey call used as a known native's hash argument.
func (s *Server) gtaModelCompletion(doc *Document, offset uint32) (CompletionList, bool) {
	if s == nil || doc == nil || doc.Tree == nil || !s.getDocumentFiveMProfile(doc).HasResource() {
		return CompletionList{}, false
	}
	id := doc.Tree.NodeAt(offset)
	if id == ast.InvalidNode || int(id) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	arg := doc.Tree.Nodes[id]
	if (arg.Kind != ast.KindHashedString && arg.Kind != ast.KindString) || arg.Start >= arg.End || arg.End > uint32(len(doc.Source())) || offset <= arg.Start || offset > arg.End || arg.Parent == ast.InvalidNode || int(arg.Parent) >= len(doc.Tree.Nodes) {
		return CompletionList{}, false
	}
	raw := doc.Source()[arg.Start:arg.End]
	if (arg.Kind == ast.KindHashedString && raw[0] != '`') || (arg.Kind == ast.KindString && raw[0] != '\'' && raw[0] != '"') {
		return CompletionList{}, false
	}
	callID := arg.Parent
	call := doc.Tree.Nodes[callID]
	target := id
	if arg.Kind == ast.KindString {
		if call.Kind != ast.KindCallExpr || callArgument(doc, call, 0) != id || !s.gtaModelHashFunction(doc, call) || call.Parent == ast.InvalidNode || int(call.Parent) >= len(doc.Tree.Nodes) {
			return CompletionList{}, false
		}
		target = callID
		callID = call.Parent
		call = doc.Tree.Nodes[callID]
	}
	groups := gtaModelCall(doc, call, target)
	if len(groups) == 0 {
		if group := s.gtaWeaponComponentGroup(doc, call, target); group != "" {
			groups = []string{group}
		}
	}
	if len(groups) == 0 || !s.gtaResolvedNative(doc, call.Left) {
		return CompletionList{}, false
	}
	data := gtaModels()
	if len(data) == 0 {
		return CompletionList{}, false
	}
	prefix := strings.ToLower(gtaCompletionPrefix(doc.Source(), arg.Start, offset))
	end := arg.End
	if len(raw) > 1 && raw[len(raw)-1] == raw[0] {
		end--
	}
	editRange := getRange(doc.Tree, arg.Start+1, end)
	const limit = 100
	items := make([]CompletionItem, 0, limit)
	for _, group := range groups {
		for _, model := range data[group] {
			if !strings.HasPrefix(strings.ToLower(model.Name), prefix) {
				continue
			}
			if len(items) == limit {
				return CompletionList{Items: items, IsIncomplete: true}, true
			}
			text := model.Name
			if arg.Kind == ast.KindString {
				text = strings.NewReplacer(`\`, `\\`, string(raw[0]), `\`+string(raw[0]), "\n", `\n`, "\r", `\r`).Replace(text)
			}
			description := fmt.Sprintf("**%s** · hash `0x%08X`", model.Name, model.Hash)
			if model.Label != "" {
				description += "\n\n" + model.Label
			}
			if model.DLC != "" {
				description += "\n\nDLC: " + model.DLC
			}
			sourceFile := group + ".json"
			if group == "objects" {
				sourceFile = "ObjectList.ini"
			}
			if strings.HasPrefix(group, "components:") {
				sourceFile = "weapons.json"
			}
			description += "\n\n[GTA V data dump](https://github.com/DurtyFree/gta-v-data-dumps/blob/master/" + sourceFile + ")"
			documentation := s.completionContent(description)
			items = append(items, CompletionItem{Label: model.Name, Kind: FieldCompletion, Detail: "GTA V " + strings.TrimSuffix(group, "s"), InsertText: text, TextEdit: &TextEdit{NewText: text, Range: editRange}, Documentation: &documentation})
		}
	}
	return CompletionList{Items: items}, true
}
