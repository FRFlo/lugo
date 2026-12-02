AddExplosion(0, 0, 0, --[[@exp_grenade]]0, 1, true, false, 0)
AddOwnedExplosion(0, 0, 0, 0, --[[@exp_owned]]42, 1, true, false, 0)
IsExplosionInArea(--[[@exp_any]]-1, 0, 0, 0, 0, 0, 0)
AddExplosion(0, 0, 0, --[[@exp_hex]]0x2A, 1, true, false, 0)
AddExplosion(0, 0, 0, --[[@exp_unknown]]999, 1, true, false, 0)
AddExplosion(--[[@exp_wrong]]0, 0, 0, 1, 1, true, false, 0)
AddExplosion(0, 0, 0, --[[@exp_dynamic]]explosion, 1, true, false, 0)
do
 local AddExplosion = function(...) end
 AddExplosion(0, 0, 0, --[[@exp_local]]0, 1, true, false, 0)
end
IsExplosionInSphere(--[[@exp_global]]0, 0, 0, 0, 5)
