PlayPedAmbientSpeechWithVoiceNative(0, 'ACULT_A--[[@speech_name]]', 'ACULT', 'SPEECH_PARAMS_STANDARD', false)
PlayPedAmbientSpeechWithVoiceNative(0, 'ACULT_AJAA', '--[[@speech_voice]]', 'SPEECH_PARAMS_STANDARD', false)
PlayPedAmbientSpeechWithVoiceNative(0, 'ACULT_AJAA', 'MY_CUSTOM_VOICE', '--[[@speech_parameter]]', false)
PlayAmbientSpeechFromPositionNative('ACULT_A--[[@speech_position]]', 'ACULT', 0, 0, 0, 'SPEECH_PARAMS_STANDARD')
PlayPedAmbientSpeechNative(0, '--[[@speech_global]]', 'SPEECH_PARAMS_STANDARD')
PlayPedAmbientSpeechWithVoiceNative(0, 'ACULT_A--[[@speech_custom]]', 'MY_CUSTOM_VOICE', 'SPEECH_PARAMS_STANDARD', false)
do
 local PlayPedAmbientSpeechWithVoiceNative = function(...) end
 PlayPedAmbientSpeechWithVoiceNative(0, 'ACULT_A--[[@speech_local]]', 'ACULT', 'SPEECH_PARAMS_STANDARD', false)
end
PlayAmbientSpeechWithVoice(0, 'ACULT_A--[[@speech_alias_voice]]', 'ACULT', 'SPEECH_PARAMS_STANDARD', false)
PlayAmbientSpeech1(0, 'ACULT_A--[[@speech_alias_one]]', 'SPEECH_PARAMS_STANDARD')
PlayAmbientSpeech2(0, 'ACULT_A--[[@speech_alias_two]]', 'SPEECH_PARAMS_STANDARD')
PlayAmbientSpeechAtCoords('ACULT_A--[[@speech_alias_coords]]', 'ACULT', 0, 0, 0, 'SPEECH_PARAMS_STANDARD')
