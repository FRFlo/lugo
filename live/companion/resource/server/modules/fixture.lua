-- Player state for fixtures: what the server can read about a declared player
-- (ped, vehicle, routing bucket, framework) and the parts of it the server can
-- put back. Health, armour, position and weather are restored by other means.
LugoFixture = LugoFixture or {}
local F = LugoFixture

local function ped(src)
  local entity = GetPlayerPed(src)
  if not entity or entity == 0 or not DoesEntityExist(entity) then
    Lugo.fail('unavailable', 'the player has no ped yet; wait until the client has spawned')
  end
  return entity
end

local function seatOf(vehicle, entity)
  for seat = -1, 8 do
    if GetPedInVehicleSeat(vehicle, seat) == entity then return seat end
  end
end

local function vehicleOf(entity)
  local vehicle = GetVehiclePedIsIn(entity, false)
  if not vehicle or vehicle == 0 then return nil end
  return { netId = NetworkGetNetworkIdFromEntity(vehicle), model = GetEntityModel(vehicle),
    plate = GetVehicleNumberPlateText(vehicle), seat = seatOf(vehicle, entity) }
end

local function read(src)
  local entity = ped(src)
  local coords = GetEntityCoords(entity)
  local result = {
    position = { x = coords.x, y = coords.y, z = coords.z },
    heading = GetEntityHeading(entity), health = GetEntityHealth(entity), armour = GetPedArmour(entity),
    bucket = GetPlayerRoutingBucket(src), vehicle = vehicleOf(entity),
  }
  local adapter = F.framework()
  local p = adapter and adapter.player(src)
  if p then result.framework = F.state(adapter, src, p) end
  return result
end

Lugo.method('fixture.read', function(params)
  local src = Lugo.source(F.str(params, 'identifier'))
  if not src then Lugo.fail('unavailable', 'the client is not connected') end
  return read(src)
end)

local function step(steps, name, fn)
  local ok, err = pcall(fn)
  steps[#steps + 1] = { step = name, ok = ok, note = (not ok) and tostring(type(err) == 'table' and err.message or err):sub(1, 300) or nil }
end

-- restoreFramework moves the live framework state to the captured one: job,
-- every captured account, then the inventory difference per item.
local function restoreFramework(src, want, steps)
  local adapter = F.framework()
  local p = adapter and adapter.player(src)
  if not p or adapter.name ~= want.name then
    steps[#steps + 1] = { step = 'framework', ok = false, note = 'the captured framework is not running or the character is not loaded' }
    return
  end
  local state = F.state(adapter, src, p)
  if want.characterId ~= state.characterId then
    steps[#steps + 1] = { step = 'framework', ok = false, note = 'another character is loaded; its state was left alone' }
    return
  end
  local job = want.job or {}
  if job.name and (state.job.name ~= job.name or tonumber(state.job.grade) ~= tonumber(job.grade)) then
    step(steps, 'job', function() adapter.setJob(src, p, job.name, tonumber(job.grade) or 0) end)
  end
  for account, amount in pairs(want.accounts or {}) do
    if state.accounts[account] ~= amount then
      step(steps, 'account ' .. account, function() adapter.setMoney(src, p, account, amount) end)
    end
  end
  local inventory = F.inventory(adapter)
  if inventory and want.inventory then
    local names = {}
    for name in pairs(want.inventory) do names[name] = true end
    for name in pairs(state.inventory or {}) do names[name] = true end
    for name in pairs(names) do
      local have, wanted = (state.inventory or {})[name] or 0, want.inventory[name] or 0
      if have < wanted then
        step(steps, 'give ' .. name, function()
          local ok, reason = inventory.add(src, p, name, wanted - have)
          if not ok then error(reason or 'refused', 0) end
        end)
      elseif have > wanted then
        step(steps, 'remove ' .. name, function()
          local ok, reason = inventory.remove(src, p, name, have - wanted)
          if not ok then error(reason or 'refused', 0) end
        end)
      end
    end
  end
end

Lugo.method('fixture.apply', function(params)
  local src = Lugo.source(F.str(params, 'identifier'))
  if not src then Lugo.fail('unavailable', 'the client is not connected') end
  local want = params.state
  if type(want) ~= 'table' then Lugo.fail('invalid_argument', 'state must be an object') end
  local entity = ped(src)
  local steps = {}
  if want.bucket and GetPlayerRoutingBucket(src) ~= want.bucket then
    step(steps, 'bucket', function() SetPlayerRoutingBucket(src, want.bucket) end)
  end
  if type(want.framework) == 'table' then restoreFramework(src, want.framework, steps) end
  local result = { steps = steps, vehicle = false }
  local wanted = want.vehicle
  if wanted and wanted.netId then
    local current = vehicleOf(entity)
    if current and current.netId == wanted.netId then
      result.vehicle = true
    else
      local vehicle = NetworkGetEntityFromNetworkId(wanted.netId)
      if vehicle and vehicle ~= 0 and DoesEntityExist(vehicle) and GetVehicleNumberPlateText(vehicle) == wanted.plate then
        step(steps, 'vehicle', function() SetPedIntoVehicle(entity, vehicle, wanted.seat or -1) end)
        result.vehicle = steps[#steps].ok
      else
        steps[#steps + 1] = { step = 'vehicle', ok = false, note = 'the captured vehicle no longer exists' }
      end
    end
  end
  return result
end)
