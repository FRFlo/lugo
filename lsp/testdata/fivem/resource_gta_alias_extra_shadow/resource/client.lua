SetVehicleHeadlightsColour(0, --[[@extra_color_global]]2)
SetPedDecoration(0, `multiplayer_overlays`, `FM_CREW_M_000_--[[@extra_dec_global]]`)
GetWeaponHashFromPickup(`PICKUP_WEAPON_PISTOL--[[@extra_pick_global]]`)
AddSpecfxExplosion(0, 0, 0, --[[@extra_exp_global]]42, 0, 0, false, false, 0)
do
 local SetPedHairColor = function(...) end
 SetPedHairColor(0, --[[@extra_hair_local]]0, 0)
 local ApplyPedOverlay = function(...) end
 ApplyPedOverlay(0, `multiplayer_overlays`, `FM_CREW_M_000_--[[@extra_dec_local]]`)
 local CreatePortablePickup2 = function(...) end
 CreatePortablePickup2(`PICKUP_WEAPON_PISTOL--[[@extra_pick_local]]`, 0, 0, 0, false, 0)
end
