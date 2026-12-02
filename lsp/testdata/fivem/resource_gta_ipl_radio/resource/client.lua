RequestIpl("--[[@ipl_info]]prologue01")
RemoveIpl("--[[@ipl_unknown]]my_custom_ipl")
SetRadioToStationName("--[[@radio_info]]RADIO_01_CLASS_ROCK")
SetVehRadioStation(0, "--[[@radio_vehicle]]RADIO_01_CLASS_ROCK")
SetEmitterRadioStation("--[[@radio_wrong]]RADIO_01_CLASS_ROCK", "--[[@radio_emitter]]RADIO_01_CLASS_ROCK")
local name = "RADIO_01_CLASS_ROCK"
SetRadioToStationName(--[[@radio_dynamic]]name)
do
 local RequestIpl = function(name) end
 RequestIpl("--[[@ipl_local]]prologue01")
end

RequestIpl("--[[@ipl_escaped]]prologue\x30\049")
GetCurrentTrackSoundName("--[[@radio_track]]RADIO_01_CLASS_ROCK")
GetCurrentRadioTrackName("--[[@radio_track_alias]]RADIO_01_CLASS_ROCK")
SetInitialPlayerStation("--[[@radio_initial]]RADIO_01_CLASS_ROCK")
