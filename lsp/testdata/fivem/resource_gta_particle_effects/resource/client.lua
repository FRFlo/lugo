UseParticleFxAsset('core')
StartParticleFxLoopedAtCoord('ent_dst_concrete_--[[@effect_direct]]', 0, 0, 0, 0, 0, 0, 1, false, false, false, false)
UseParticleFxAsset('core')
local handle = StartParticleFxLoopedAtCoord('bul_gravel_--[[@effect_local_assign]]', 0, 0, 0, 0, 0, 0, 1, false, false, false, false)
UseParticleFxAsset('core')
Wait(0)
StartParticleFxLoopedAtCoord('--[[@effect_interrupted]]', 0, 0, 0, 0, 0, 0, 1, false, false, false, false)
UseParticleFxAsset('core')
StartParticleFxLoopedAtCoord('--[[@effect_side_effect]]', DoSomething(), 0, 0, 0, 0, 0, 1, false, false, false, false)
UseParticleFxAsset('custom_dict')
StartParticleFxLoopedAtCoord('--[[@effect_custom]]', 0, 0, 0, 0, 0, 0, 1, false, false, false, false)
UseParticleFxAsset('core')
if true then
 StartParticleFxLoopedAtCoord('--[[@effect_branch]]', 0, 0, 0, 0, 0, 0, 1, false, false, false, false)
end
do
 local UseParticleFxAsset = function(name) end
 UseParticleFxAsset('core')
 StartParticleFxLoopedAtCoord('--[[@effect_shadow]]', 0, 0, 0, 0, 0, 0, 1, false, false, false, false)
end
local entity = 1
UseParticleFxAsset('core')
StartParticleFxNonLoopedOnEntity('bul_gravel_--[[@effect_local_arg]]', entity, 0, 0, 0, 0, 0, 0, 1, false, false, false)
UseParticleFxAsset('core')
StartParticleFxNonLoopedOnEntity('--[[@effect_global_arg]]', unknownGlobal, 0, 0, 0, 0, 0, 0, 1, false, false, false)
SetPtfxAssetNextCall('core')
StartParticleFxLoopedAtCoord('ent_dst_concrete_--[[@effect_alias_set]]', 0, 0, 0, 0, 0, 0, 1, false, false, false, false)
UseParticleFxAssetNextCall('core')
StartParticleFxLoopedAtCoord('ent_dst_concrete_--[[@effect_alias_use]]', 0, 0, 0, 0, 0, 0, 1, false, false, false, false)
