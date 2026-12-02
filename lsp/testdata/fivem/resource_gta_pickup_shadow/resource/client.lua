function CreatePickup(...) end
CreatePickup(`PICKUP_WEAPON_PIST--[[@pickup_global_same]]OL50`, 0, 0, 0, 0, 1, false, 0)
RemoveAllPickupsOfType(`PICKUP_WEAPON_PIST--[[@pickup_global_other]]OL50`)
function joaat(name) return name end
CreateAmbientPickup(joaat('PICKUP_WEAPON_PIST--[[@pickup_hash_shadow]]OL50'), 0, 0, 0, 0, 1, 0, false, false)
