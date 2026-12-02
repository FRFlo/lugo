PlaySoundFrontend(-1, "--[[@audio_name]]", "HUD_FRONTEND_DEFAULT_SOUNDSET", true)
PlaySoundFrontend(-1, "SELECT", "--[[@audio_ref]]", true)
PlaySoundFromEntity(-1, "--[[@audio_entity]]", 0, "HUD_FRONTEND_DEFAULT_SOUNDSET", false, 0)
PlaySoundFromCoord(-1, "--[[@audio_coord]]", 0, 0, 0, "HUD_FRONTEND_DEFAULT_SOUNDSET", false, 0, false)
PlaySoundFrontend(-1, "--[[@audio_dynamic]]", customSoundSet, true)
PlaySoundFrontend(-1, "--[[@audio_custom]]", "CUSTOM_SOUNDSET", true)
do
 local PlaySoundFrontend = function(...) end
 PlaySoundFrontend(-1, "--[[@audio_local]]", "HUD_FRONTEND_DEFAULT_SOUNDSET", true)
end
PlayDeferredSoundFrontend("--[[@audio_deferred_name]]", "HUD_FRONTEND_DEFAULT_SOUNDSET")
PlayDeferredSoundFrontend("SELECT", "--[[@audio_deferred_ref]]")
SetVehicleStartupRevSound(0, "--[[@audio_startup_name]]", "HUD_FRONTEND_DEFAULT_SOUNDSET")
SetVehicleStartupRevSound(0, "SELECT", "--[[@audio_startup_ref]]")
