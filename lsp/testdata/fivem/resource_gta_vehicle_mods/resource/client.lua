SetVehicleMod(0, --[[@mod_type]]23, 0, false)
GetNumVehicleMods(0, --[[@mod_hex]]0x18)
SetVehicleMod(0, 0, --[[@mod_index]]23, false)
SetVehicleLivery(0, --[[@mod_livery]]23)
SetVehicleModKit(0, --[[@mod_kit]]0)
SetVehicleMod(0, --[[@mod_unknown]]999, 0, false)
local which = 1
SetVehicleMod(0, --[[@mod_dynamic]]which, 0, false)
do
 local SetVehicleMod = function(...) end
 SetVehicleMod(0, --[[@mod_local]]23, 0, false)
end
