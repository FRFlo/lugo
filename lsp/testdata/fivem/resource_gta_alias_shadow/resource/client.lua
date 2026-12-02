function StopScreenEffect(...) end
StopScreenEffect('DeathFailOut--[[@alias_shadow_global]]')
StartScreenEffect('DeathFailOut--[[@alias_shadow_other]]', 0, false)
do
 local SetPtfxAssetNextCall = function(...) end
 SetPtfxAssetNextCall('co--[[@alias_shadow_local]]')
 SetPtfxAssetNextCall('core')
 StartParticleFxLoopedAtCoord('ent_dst_concrete_--[[@effect_alias_shadow]]', 0, 0, 0, 0, 0, 0, 1, false, false, false, false)
end
UseParticleFxAssetNextCall('co--[[@alias_shadow_ptfx_global]]')
UseParticleFxAssetNextCall('core')
StartParticleFxLoopedAtCoord('ent_dst_concrete_--[[@effect_alias_shadow_global]]', 0, 0, 0, 0, 0, 0, 1, false, false, false, false)
