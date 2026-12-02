RequestNamedPtfxAsset('co--[[@particle_request]]re')
UseParticleFxAsset('scr_indep_--[[@particle_use]]fireworks')
HasNamedPtfxAssetLoaded('--[[@particle_limit]]')
RemoveNamedPtfxAsset('CO--[[@particle_case]]')
StartParticleFxLoopedAtCoord('--[[@particle_effect]]', 0, 0, 0, 0, 0, 0, 1, false, false, false, false)
do
 local RequestNamedPtfxAsset = function(name) end
 RequestNamedPtfxAsset('co--[[@particle_local]]')
end
SetPtfxAssetNextCall('co--[[@alias_ptfx_set]]')
UseParticleFxAssetNextCall('co--[[@alias_ptfx_use]]')
