SetPedHairTint(0, --[[@hair_primary]]0, --[[@hair_highlight]]0x1)
SetPedHairTint(0, --[[@hair_nested]]((2)), 1)
SetPedHairTint(--[[@hair_wrong]]0, 0, 0)
SetPedHairTint(0, --[[@hair_unknown]]999, 0)
local dynamic = 1
SetPedHairTint(0, --[[@hair_dynamic]]dynamic, 0)
do
 local SetPedHairTint = function(...) end
 SetPedHairTint(0, --[[@hair_local]]0, 0)
end
