ShakeCinematicCam('--[[@ext_cam]]', 1)
AnimpostfxIsRunning('--[[@ext_fx_running]]')
AnimpostfxStopAndDoUnk('--[[@ext_fx_stop]]')
AnimpostfxGetUnk('--[[@ext_fx_get]]')
UnlockRadioStationTrackList('RADIO_01_CLASS_--[[@ext_radio_unlock]]', '')
LockRadioStationTrackList('RADIO_01_CLASS_--[[@ext_radio_lock]]', '')
SetCustomRadioTrackList('RADIO_01_CLASS_--[[@ext_radio_setlist]]', '', false)
ClearCustomRadioTrackList('RADIO_01_CLASS_--[[@ext_radio_clear]]')
SetRadioTrackMix('RADIO_01_CLASS_--[[@ext_radio_mix]]', '', 0)
GetCurrentRadioTrackPlaybackTime('RADIO_01_CLASS_--[[@ext_radio_time]]')
SetRadioTrack('RADIO_01_CLASS_--[[@ext_radio_track]]', '')
CloneTimecycleModifier('poll--[[@ext_timecycle_source]]', 'poll--[[@ext_timecycle_destination]]')
SetEmitterRadioStation('se_mp_apt_11_--[[@ext_emitter]]', 'RADIO_01_CLASS_--[[@ext_emitter_radio]]')
DoesContextExistForThisPed(0, 'ACULT_A--[[@ext_speech]]', false)
do
 local SetEmitterRadioStation = function(...) end
 SetEmitterRadioStation('se_mp_apt_11_--[[@ext_emitter_local]]', 'RADIO_01_CLASS_--[[@ext_emitter_radio_local]]')
 local DoesContextExistForThisPed = function(...) end
 DoesContextExistForThisPed(0, 'ACULT_A--[[@ext_speech_local]]', false)
end
