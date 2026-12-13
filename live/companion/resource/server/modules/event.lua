-- event.trigger on the server: a local event, or a net event to a declared client.
-- The other two directions run on the client (see client/modules/event.lua).

local Lugo = Lugo

Lugo.method('event.trigger', function(params)
  local direction = Lugo.check.string(params, 'direction')
  local name = Lugo.eventName(params, 'name')
  local args, count = Lugo.arguments(params)
  if direction == 'server' then
    TriggerEvent(name, table.unpack(args, 1, count))
  elseif direction == 'server_to_client' then
    local identifier = Lugo.check.string(params, 'identifier')
    local player = Lugo.source(identifier)
    if not player then Lugo.fail('unavailable', 'the client is not connected or not declared') end
    TriggerClientEvent(name, player, table.unpack(args, 1, count))
  else
    Lugo.fail('invalid_argument', 'the server runs only the directions server and server_to_client')
  end
  return { triggered = true, direction = direction, argCount = count }
end)
