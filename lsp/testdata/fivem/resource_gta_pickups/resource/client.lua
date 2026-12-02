CreatePickup(`PICKUP_WEAPON_PIST--[[@pickup_backtick]]OL50`, 0, 0, 0, 0, 1, false, 0)
CreateAmbientPickup(joaat('PICKUP_WEAPON_PIST--[[@pickup_joaat]]OL50'), 0, 0, 0, 0, 1, 0, false, false)
RemoveAllPickupsOfType(GetHashKey("PICKUP_WEAPON_PIST--[[@pickup_hashkey]]OL50"))
ToggleUsePickupsForPlayer(0, `PICKUP_WEAPON_PIST--[[@pickup_toggle]]OL50`, true)
CreatePickup(0, 0, 0, 0, 0, 1, false, `PICKUP_WEAPON_PIST--[[@pickup_model_wrong]]OL50`)
local function CreatePortablePickup(...) end
CreatePortablePickup(`PICKUP_WEAPON_PIST--[[@pickup_local]]OL50`, 0, 0, 0, false, 0)
CreatePickup(`--[[@pickup_limit]]`, 0, 0, 0, 0, 1, false, 0)
