package lsp

import "github.com/FRFlo/lugo/ast"

// The generated native stubs expose these deprecated names as direct aliases.
// The resolver still checks each assignment against the expected target.
var gtaNativeAliases = map[string]string{
	"SetPedFacialDecoration":             "AddPedDecorationFromHashesInCorona",
	"ApplyPedOverlay":                    "AddPedDecorationFromHashes",
	"SetPedDecoration":                   "AddPedDecorationFromHashes",
	"GetTattooZone":                      "GetPedDecorationZoneFromHashes",
	"UnkGetInteriorAtCoords":             "GetInteriorAtCoordsWithTypehash",
	"SetVehicleHeadlightsColour":         "SetVehicleXenonLightsColor",
	"SetVehicleXenonLightsColour":        "SetVehicleXenonLightsColor",
	"GetVehicleModData":                  "GetVehicleModIdentifierHash",
	"AddSpecfxExplosion":                 "AddExplosionWithUserVfx",
	"GetPedInsideExplosionArea":          "GetEntityInsideExplosionArea",
	"SetPedHairColor":                    "SetPedHairTint",
	"StartParticleFxLoopedOnEntity2":     "StartNetworkedParticleFxLoopedOnEntity",
	"StartParticleFxNonLoopedOnPedBone2": "StartNetworkedParticleFxNonLoopedOnPedBone",
	"StartParticleFxNonLoopedOnEntity2":  "StartNetworkedParticleFxNonLoopedOnEntity",
	"StartParticleFxLoopedOnEntityBone2": "StartNetworkedParticleFxLoopedOnEntityBone",
	"StartParticleFxNonLoopedAtCoord2":   "StartNetworkedParticleFxNonLoopedAtCoord",
	"GetWeaponHashFromPickup":            "GetWeaponTypeFromPickupType",
	"CreatePortablePickup2":              "CreateNonNetworkedPortablePickup",
	"IsPickupWithinRadius":               "DoesPickupOfTypeExistInArea",
}

func gtaCanonicalNativeName(name string) string {
	if canonical, ok := gtaNativeAliases[name]; ok {
		return canonical
	}
	return name
}

func (s *Server) gtaResolvedNativeName(doc *Document, id ast.NodeID, canonical string) bool {
	name := string(doc.nodeSource(id))
	if name == canonical {
		return s.gtaResolvedNative(doc, id)
	}
	return s.gtaResolvedNativeAlias(doc, id) == canonical
}
