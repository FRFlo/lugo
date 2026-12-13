-- Lugo live control: the world around the tested player (client).
-- Shared helpers come from LugoPlayerKit (player.lua), looked up at call time.
local fail = Lugo.fail

local function kit()
  return LugoPlayerKit
end

-- world.entities ---------------------------------------------------------------

local pools = { ped = 'CPed', vehicle = 'CVehicle', object = 'CObject', pickup = 'CPickup' }

local function describe(K, kind, h)
  if kind == 'pickup' then
    return { handle = h, type = 'pickup', position = K.vec(GetPickupCoords(h)) }
  end
  local info = kind == 'vehicle' and K.vehicleInfo(h) or K.entityInfo(h)
  if kind == 'ped' then
    info.isPlayer = IsPedAPlayer(h) and true or false
    info.health = GetEntityHealth(h)
    info.dead = IsEntityDead(h) and true or false
  end
  return info
end

Lugo.method('world.entities', function(p)
  local K = kit()
  local player = PlayerPedId()
  local origin = p.x and { x = p.x, y = p.y, z = p.z or 0.0 } or GetEntityCoords(player, true)
  local radius, limit = p.radius or 50.0, p.limit or 50
  local wanted = p.model and (GetHashKey(p.model) & 0xFFFFFFFF) or nil
  local found = {}
  for _, kind in ipairs(p.types or { 'ped', 'vehicle', 'object' }) do
    for _, h in ipairs(GetGamePool(pools[kind])) do
      local pos = kind == 'pickup' and GetPickupCoords(h) or GetEntityCoords(h, true)
      local d = K.dist2(pos, origin)
      if d <= radius and h ~= player then
        local keep = true
        if kind ~= 'pickup' then
          keep = (not wanted or (GetEntityModel(h) & 0xFFFFFFFF) == wanted)
            and (not p.networkedOnly or NetworkGetEntityIsNetworked(h))
        elseif wanted or p.networkedOnly then
          keep = false
        end
        if keep then
          found[#found + 1] = { kind = kind, handle = h, distance = d }
        end
      end
    end
  end
  table.sort(found, function(a, b)
    return a.distance < b.distance
  end)
  local entities = {}
  for i = 1, math.min(limit, #found) do
    local item = found[i]
    local info = describe(K, item.kind, item.handle)
    info.distance = K.round(item.distance, 2)
    entities[i] = info
  end
  return { count = #found, truncated = #found > limit, entities = entities }
end)

-- world.look_at ------------------------------------------------------------------

Lugo.method('world.look_at', function(p, ctx)
  local K = kit()
  local origin, dir = GetWorldCoordFromScreenCoord(0.5, 0.5)
  local reach = p.distance or 100.0
  local target = { x = origin.x + dir.x * reach, y = origin.y + dir.y * reach, z = origin.z + dir.z * reach }
  local probe = StartShapeTestLosProbe(origin.x, origin.y, origin.z, target.x, target.y, target.z, -1, PlayerPedId(), 7)
  local status, hit, endCoords, normal, entity
  local ready = K.waitUntil(ctx, 1000, 0, function()
    status, hit, endCoords, normal, entity = GetShapeTestResult(probe)
    return status ~= 1
  end)
  if not ready or status ~= 2 then
    fail('failed', 'the game did not answer the raycast')
  end
  local out = { hit = hit and true or false, origin = K.vec(origin), direction = K.vec(dir) }
  if out.hit then
    out.position = K.vec(endCoords)
    out.normal = K.vec(normal)
    out.distance = K.round(math.sqrt((endCoords.x - origin.x) ^ 2 + (endCoords.y - origin.y) ^ 2 + (endCoords.z - origin.z) ^ 2), 2)
    if entity and entity ~= 0 and DoesEntityExist(entity) then
      local kind = K.entityType(entity)
      if pools[kind] then
        out.entity = describe(K, kind, entity)
      end
    end
  end
  return out
end)

-- world.screen -------------------------------------------------------------------

Lugo.method('world.screen', function(p)
  local K = kit()
  local width, height = GetScreenResolution()
  if p.x then
    local onScreen, sx, sy = GetScreenCoordFromWorldCoord(p.x, p.y, p.z)
    local out = { onScreen = onScreen and true or false, width = width, height = height }
    if out.onScreen then
      out.screenX, out.screenY = K.round(sx, 4), K.round(sy, 4)
      out.pixelX, out.pixelY = math.floor(sx * width), math.floor(sy * height)
    end
    return out
  end
  local world, normal = GetWorldCoordFromScreenCoord(p.screenX, p.screenY)
  return { width = width, height = height, world = K.vec(world), direction = K.vec(normal) }
end)

-- world.prompts ------------------------------------------------------------------

Lugo.method('world.prompts', function(p)
  local K = kit()
  local origin = GetEntityCoords(PlayerPedId(), true)
  local radius, limit = p.radius or 100.0, p.limit or 20
  local blips = {}
  for sprite = 1, 900 do
    local blip, guard = GetFirstBlipInfoId(sprite), 0
    while blip ~= 0 and DoesBlipExist(blip) and guard < 20 do
      local pos = GetBlipInfoIdCoord(blip)
      local d = K.dist2(pos, origin)
      if d <= radius then
        blips[#blips + 1] = { handle = blip, sprite = sprite, position = K.vec(pos), distance = K.round(d, 1) }
      end
      blip, guard = GetNextBlipInfoId(sprite), guard + 1
    end
  end
  table.sort(blips, function(a, b)
    return a.distance < b.distance
  end)
  for i = #blips, limit + 1, -1 do
    blips[i] = nil
  end
  local waypoint
  if IsWaypointActive() then
    local blip = GetFirstBlipInfoId(8)
    if blip ~= 0 then
      waypoint = K.vec(GetBlipInfoIdCoord(blip))
    end
  end
  local why = 'cannot be read from another resource: enable the opt-in companion trace to observe it'
  return {
    helpTextDisplayed = IsHelpMessageBeingDisplayed() and true or false,
    helpTextFadingOut = IsHelpMessageFadingOut() and true or false,
    pauseMenu = IsPauseMenuActive() and true or false,
    nuiFocused = IsNuiFocused() and true or false,
    waypoint = waypoint,
    blips = blips,
    unavailable = {
      { what = 'helpTextContent', reason = 'the game says whether a help text is shown, not its text' },
      { what = 'notifications', reason = 'on-screen notifications ' .. why },
      { what = 'texts3d', reason = 'DrawText and 3D texts drawn by other resources ' .. why },
      { what = 'markers', reason = 'DrawMarker calls of other resources ' .. why },
    },
  }
end)

-- world.spawn_ped ----------------------------------------------------------------

local spawners = {
  ped = function(hash, pos, heading, networked)
    local h = CreatePed(4, hash, pos.x, pos.y, pos.z, heading, networked, false)
    if h ~= 0 then
      SetBlockingOfNonTemporaryEvents(h, true)
    end
    return h
  end,
  vehicle = function(hash, pos, heading, networked)
    return CreateVehicle(hash, pos.x, pos.y, pos.z, heading, networked, false)
  end,
  object = function(hash, pos, _, networked)
    return CreateObject(hash, pos.x, pos.y, pos.z, networked, false, false)
  end,
}

Lugo.method('world.spawn_ped', function(p, ctx)
  local K = kit()
  local kind = p.kind or 'ped'
  K.canSpawn()
  local player = PlayerPedId()
  local pos
  if p.x then
    pos = { x = p.x, y = p.y, z = p.z }
    if not pos.z then
      local found, gz = GetGroundZFor_3dCoord(p.x, p.y, GetEntityCoords(player, true).z + 50.0, false)
      pos.z = found and gz or GetEntityCoords(player, true).z - 1.0
    end
  else
    pos = GetOffsetFromEntityInWorldCoords(player, 0.0, 3.0, -1.0)
  end
  local heading = p.heading or GetEntityHeading(player)
  local networked = p.networked ~= false
  local h = K.withModel(ctx, p.model, p.timeoutMs or 10000, function(hash)
    local created = spawners[kind](hash, pos, heading, networked)
    if created == 0 or not DoesEntityExist(created) then
      fail('failed', 'the game did not create the ' .. kind)
    end
    K.track(created, kind, p.model)
    return created
  end)
  Wait(100)
  return { confirmed = DoesEntityExist(h), entity = describe(K, kind, h) }
end)

-- world.cleanup ------------------------------------------------------------------

Lugo.method('world.cleanup', function()
  local deleted, remaining = kit().deleteAll()
  return { confirmed = #remaining == 0, deleted = deleted, remaining = remaining }
end)

-- world.set ----------------------------------------------------------------------

local weatherTypes = {
  'EXTRASUNNY', 'CLEAR', 'CLOUDS', 'SMOG', 'FOGGY', 'OVERCAST', 'RAIN', 'THUNDER', 'CLEARING',
  'NEUTRAL', 'SNOW', 'BLIZZARD', 'SNOWLIGHT', 'XMAS', 'HALLOWEEN',
}

local function weatherName(hash)
  for _, name in ipairs(weatherTypes) do
    if (GetHashKey(name) & 0xFFFFFFFF) == (hash & 0xFFFFFFFF) then
      return name
    end
  end
end

-- hold is the state kept by the freeze thread; generation ends stale threads.
local hold = { generation = 0, time = nil, weather = nil }

local function release()
  hold.generation = hold.generation + 1
  hold.time, hold.weather = nil, nil
  ClearOverrideWeather()
  NetworkClearClockTimeOverride()
  PauseClock(false)
end

local function startHolding()
  hold.generation = hold.generation + 1
  local mine = hold.generation
  CreateThread(function()
    local lastWeather = 0
    while hold.generation == mine do
      if hold.time then
        NetworkOverrideClockTime(hold.time.hour, hold.time.minute, 0)
      end
      if hold.weather and GetGameTimer() - lastWeather >= 500 then
        SetOverrideWeather(hold.weather)
        SetWeatherTypeNowPersist(hold.weather)
        lastWeather = GetGameTimer()
      end
      Wait(0)
    end
  end)
end

local function onStop()
  if hold.time or hold.weather then
    release()
  end
  Lugo.onStop(onStop)
end
Lugo.onStop(onStop)

Lugo.method('world.set', function(p, ctx)
  local K = kit()
  if p.release then
    release()
    return { confirmed = true, released = true }
  end
  local want = { hour = p.hour, minute = p.minute or 0, weather = p.weather }
  if want.hour then
    NetworkOverrideClockTime(want.hour, want.minute, 0)
    PauseClock(p.freeze and true or false)
  end
  if want.weather then
    SetOverrideWeather(want.weather)
    SetWeatherTypeNowPersist(want.weather)
  end
  -- A new request replaces what was held before for the same field.
  if want.hour then
    hold.time = p.freeze and { hour = want.hour, minute = want.minute } or nil
  end
  if want.weather then
    hold.weather = p.freeze and want.weather or nil
  end
  if hold.time or hold.weather then
    startHolding()
  else
    hold.generation = hold.generation + 1
  end
  -- Weather and time sync scripts of frameworks tend to override us: look again.
  K.waitUntil(ctx, 1500, 100, function()
    return false
  end)
  local out = { confirmed = true, frozen = p.freeze and true or false }
  if want.hour then
    local hour, minute = GetClockHours(), GetClockMinutes()
    local diff = math.abs((hour * 60 + minute) - (want.hour * 60 + want.minute))
    diff = math.min(diff, 1440 - diff)
    local ok = diff <= 2
    out.time = { hour = hour, minute = minute, confirmed = ok }
    out.confirmed = out.confirmed and ok
  end
  if want.weather then
    local previous, nxt = weatherName(GetPrevWeatherTypeHashName()), weatherName(GetNextWeatherTypeHashName())
    local ok = nxt == want.weather and previous == want.weather
    out.weather = { requested = want.weather, previous = previous, next = nxt, confirmed = ok }
    out.confirmed = out.confirmed and ok
  end
  if not out.confirmed then
    out.note = 'a time or weather sync script probably overrides the change: stop it, or set freeze to keep reapplying'
  end
  return out
end)
