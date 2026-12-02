SetVehicleColours(0, --[[@color_paint]]0, --[[@color_secondary]]1)
SetVehicleExtraColours(0, 0, --[[@color_wheel]]1)
SetVehicleWindowTint(0, --[[@color_window]]1)
SetVehicleNumberPlateTextIndex(0, --[[@color_plate]]6)
SetVehicleXenonLightsColor(0, --[[@color_xenon]]2)
SetVehicleXenonLightsColor(0, --[[@color_default]]255)
SetVehicleWindowTint(0, --[[@color_unknown]]999)
SetVehicleColours(--[[@color_wrong]]0, 1, 2)
do
 local SetVehicleWindowTint = function(...) end
 SetVehicleWindowTint(0, --[[@color_local]]1)
end
