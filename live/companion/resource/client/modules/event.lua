-- event.trigger on the client. client_to_server is raised here so that the
-- server sees the real player as source.

local Lugo = Lugo

Lugo.method('event.trigger', function(params)
  local direction = Lugo.check.string(params, 'direction')
  local name = Lugo.eventName(params, 'name')
  local args, count = Lugo.arguments(params)
  if direction == 'client' then
    TriggerEvent(name, table.unpack(args, 1, count))
  elseif direction == 'client_to_server' then
    TriggerServerEvent(name, table.unpack(args, 1, count))
  else
    Lugo.fail('invalid_argument', 'the client runs only the directions client and client_to_server')
  end
  return { triggered = true, direction = direction, argCount = count }
end)
