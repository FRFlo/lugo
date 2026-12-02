AddShockingEventForEntity(--[[@ev_damage]]17, 0, 1.0)
BlockDecisionMakerEvent(0, --[[@ev_shocking]]79)
SuppressShockingEventTypeNextFrame(--[[@ev_invalid]]-1)
AddShockingEventAtPosition(--[[@ev_hex]]0x11, 0, 0, 0, 1.0)
AddShockingEventForEntity(--[[@ev_unknown]]999, 0, 1.0)
AddShockingEventForEntity(17, --[[@ev_wrong]]0, 1.0)
local dynamic = 17
AddShockingEventForEntity(--[[@ev_dynamic]]dynamic, 0, 1.0)
do
 local AddShockingEventForEntity = function(...) end
 AddShockingEventForEntity(--[[@ev_local]]17, 0, 1.0)
end
