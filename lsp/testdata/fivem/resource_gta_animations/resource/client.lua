RequestAnimDict("agency_heist_--[[@anim_dict]]3a")
TaskPlayAnim(0, "agency_heist_3a", "spiral_smoke_--[[@anim_clip]]", 1.0, 1.0, -1, 0, 0.0, false, false, false)
PlayEntityAnim(0, "spiral_smoke_--[[@anim_entity_clip]]", "agency_heist_3a", 1.0, false, false, false, 0, 0)
TaskPlayAnim(0, "custom_dict", "--[[@anim_custom]]", 1.0, 1.0, -1, 0, 0.0, false, false, false)
do
 local RequestAnimDict = function(dict) end
 RequestAnimDict("agency_heist_--[[@anim_local]]")
end
RequestAnimDict("anim@scripted@island@--[[@anim_replace]]wrong_suffix")
TaskPlayAnim(0, 'anim@scripted@island@special_peds@dave@hs4_dave_ig2', 'don--[[@anim_apostrophe]]wrong', 1.0, 1.0, -1, 0, 0.0, false, false, false)
TaskPlayAnim(0, 'anim@scripted@island@special_peds@dave@hs4_dave_ig2', 'don\'--[[@anim_escaped_prefix]]', 1.0, 1.0, -1, 0, 0.0, false, false, false)
GetAnimDuration("agency_heist_3a", "spiral_smoke_--[[@anim_duration]]")
IsEntityPlayingAnim(0, "agency_heist_3a", "spiral_smoke_--[[@anim_playing]]", 0)
PlayCamAnim(0, "spiral_smoke_--[[@anim_camera]]", "agency_heist_3a", 0, 0, 0, 0, 0, 0, false, 0)
NetworkAddSynchronisedSceneCamera(0, "agency_heist_3a", "spiral_smoke_--[[@anim_sync_camera]]")
NetworkAddMapEntityToSynchronisedScene(0, 0, 0, 0, 0, "agency_heist_3a", "spiral_smoke_--[[@anim_sync_map]]", 1, 1, 0)

SetFacialClipsetOverride(0, "facials@gen_female@--[[@anim_facial]]base")
