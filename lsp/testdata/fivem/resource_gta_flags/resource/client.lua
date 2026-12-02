TaskVehicleDriveToCoordLongrange(0, 0, 0, 0, 0, 60, --[[@flags_combo]]129, 20)
TaskVehicleDriveWander(0, 0, 60, --[[@flags_unknown]]0x80000001)
SetDriveTaskDrivingStyle(0, --[[@flags_zero]]0)
TaskVehicleDriveWander(0, 0, --[[@flags_wrong_arg]]60, 1)
do
 local SetDriveTaskDrivingStyle = function(ped, style) end
 SetDriveTaskDrivingStyle(0, --[[@flags_local]]129)
end
