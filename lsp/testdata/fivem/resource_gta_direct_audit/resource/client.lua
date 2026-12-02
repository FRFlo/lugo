GetCurrentTrackSoundName("RADIO_01_CLASS_--[[@audit_track]]")
SetInitialPlayerStation("RADIO_01_CLASS_--[[@audit_station]]")
ReleaseNamedScriptAudioBank("--[[@audit_bank]]")
RequestCutFile("abigail_--[[@audit_cut_request]]")
HasCutFileLoaded("abigail_--[[@audit_cut_loaded]]")
RemoveCutFile("abigail_--[[@audit_cut_remove]]")
GetCutFileNumSections("abigail_--[[@audit_cut_sections]]")
AddPatrolRouteNode(0, "WORLD_HUMAN_GUARD_--[[@audit_patrol]]", 0, 0, 0, 0, 0, 0, 0)
TaskMoveNetworkByName(0, "task", 0, false, "mini@arm_--[[@audit_network]]", 0)
TaskMoveNetworkAdvancedByName(0, "task", 0, 0, 0, 0, 0, 0, 0, 0, false, "mini@arm_--[[@audit_network_advanced]]", 0)
TaskVehiclePlayAnim(0, "rcmnigel1b", "idle_--[[@audit_vehicle_anim]]")
do
 local RequestCutFile = function(name) end
 RequestCutFile("abigail_--[[@audit_cut_shadow]]")
 local TaskVehiclePlayAnim = function(...) end
 TaskVehiclePlayAnim(0, "rcmnigel1b", "idle_--[[@audit_anim_shadow]]")
end
ForceMusicTrackList("RADIO_01_CLASS_--[[@audit_track_list]]", "", 0)
PresetInteriorAmbientCache("int_carrier_--[[@audit_ambient_cache]]")
GetCurrentRadioTrackName("RADIO_01_CLASS_--[[@audit_track_alias]]")
do
 local GetCurrentRadioTrackName = function(name) end
 GetCurrentRadioTrackName("RADIO_01_CLASS_--[[@audit_track_alias_shadow]]")
end
