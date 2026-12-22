-- Lugo live control: what only the server can do for the tested player.
Lugo.method('player.bucket', function(p)
  local source = Lugo.source(p.identifier)
  if not source then
    Lugo.fail('not_found', 'the declared client is not connected to the server')
  end
  local before = GetPlayerRoutingBucket(source)
  if p.bucket == nil then
    return { confirmed = true, bucket = before }
  end
  SetPlayerRoutingBucket(source, p.bucket)
  -- The vehicle is a separate entity: leaving it behind would eject the player.
  local ped = GetPlayerPed(source)
  local vehicle = ped ~= 0 and GetVehiclePedIsIn(ped, false) or 0
  if vehicle ~= 0 then
    SetEntityRoutingBucket(vehicle, p.bucket)
  end
  local after = GetPlayerRoutingBucket(source)
  return { confirmed = after == p.bucket, before = before, bucket = after, vehicleMoved = vehicle ~= 0 }
end)
