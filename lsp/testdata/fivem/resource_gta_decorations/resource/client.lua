AddPedDecorationFromHashes(0, `multi--[[@dec_collection]]`, `FM_CREW_M_000_A`)
AddPedDecorationFromHashes(0, `multiplayer_overlays`, `FM_CREW_M_000_--[[@dec_overlay]]`)
AddPedDecorationFromHashesInCorona(0, joaat('multiplayer_overlays'), joaat('FM_CREW_M_000_--[[@dec_joaat]]'))
GetPedDecorationZoneFromHashes(598190139, `FM_CREW_M_000_--[[@dec_numeric]]`)
AddPedDecorationFromHashes(0, -1542189594, `MP_IHeartLC_--[[@dec_signed]]`)
AddPedDecorationFromHashes(0, `my_custom_collection`, `FM_CREW_M_000_--[[@dec_custom]]`)
local myCollection = `multiplayer_overlays`
AddPedDecorationFromHashes(0, myCollection, `FM_CREW_M_000_--[[@dec_dynamic]]`)
do
 local AddPedDecorationFromHashes = function(...) end
 AddPedDecorationFromHashes(0, `multiplayer_overlays`, `FM_CREW_M_000_--[[@dec_local]]`)
end
AddPedDecorationFromHashes(0, `multiplayer_overlays`, `--[[@dec_limit]]`)
