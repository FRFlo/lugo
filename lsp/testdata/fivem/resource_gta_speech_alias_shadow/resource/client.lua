function PlayAmbientSpeechWithVoice(...) end
PlayAmbientSpeechWithVoice(0, 'ACULT_A--[[@speech_alias_global]]', 'ACULT', '', false)
PlayAmbientSpeech1(0, 'ACULT_A--[[@speech_alias_other]]', '')
do
 local PlayAmbientSpeech2 = function(...) end
 PlayAmbientSpeech2(0, 'ACULT_A--[[@speech_alias_local]]', '')
end
PlayAmbientSpeechAtCoords = PlayPedAmbientSpeechNative
PlayAmbientSpeechAtCoords('ACULT_A--[[@speech_alias_wrong_target]]', 'ACULT', 0, 0, 0, '')
