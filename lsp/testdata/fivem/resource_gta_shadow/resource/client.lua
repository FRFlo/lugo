function ShakeGameplayCam(name, intensity) end
function RequestAnimDict(name) end
function PlaySoundFrontend(id, name, ref, p) end
ShakeGameplayCam("--[[@shadow_cam]]", 1)
RequestAnimDict("agency_heist_--[[@shadow_anim]]")
PlaySoundFrontend(0, "--[[@shadow_audio]]", "", false)
UseParticleFxAsset("--[[@shadow_particle]]")
