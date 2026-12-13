-- Lugo live control: the tested player (client). Natives are checked against
-- the generated stubs of this repository (go run ./cmd/rage-lua-natives).
-- Shared helpers live in the global LugoPlayerKit, which world.lua reads at call
-- time, so the load order of the two files does not matter.
local K = {}
LugoPlayerKit = K

local fail = Lugo.fail

local function round(v, places)
  local m = 10 ^ (places or 2)
  return math.floor(v * m + 0.5) / m
end
K.round = round

function K.vec(v)
  return { x = round(v.x, 3), y = round(v.y, 3), z = round(v.z, 3) }
end

local function dist2(a, b)
  local dx, dy = a.x - b.x, a.y - b.y
  return math.sqrt(dx * dx + dy * dy)
end
K.dist2 = dist2

local function angleDiff(a, b)
  local d = (a - b) % 360
  return d > 180 and 360 - d or d
end

function K.cancelled(ctx)
  if ctx.cancelled() then
    fail('stopped', 'the action was cancelled')
  end
end

-- waitUntil polls cond every interval ms (0 = every frame) and returns whether
-- it became true before timeoutMs. It always ends: deadline or cancellation.
function K.waitUntil(ctx, timeoutMs, interval, cond)
  local deadline = GetGameTimer() + timeoutMs
  while true do
    if cond() then
      return true
    end
    K.cancelled(ctx)
    if GetGameTimer() >= deadline then
      return false
    end
    Wait(interval)
  end
end

-- plain makes any value safe to encode as JSON.
function K.plain(v, depth)
  local t = type(v)
  if t == 'number' then
    if v ~= v or v == math.huge or v == -math.huge then
      return nil
    end
    return v
  elseif t == 'string' or t == 'boolean' then
    return v
  elseif t == 'vector3' or t == 'vector2' or t == 'vector4' or t == 'quaternion' then
    return { x = v.x, y = v.y, z = v.z, w = v.w }
  elseif t == 'table' then
    local level = depth or 0
    if level >= 3 then
      return '<table>'
    end
    if #v > 0 then
      local list = {}
      for i = 1, math.min(#v, 50) do
        list[i] = K.plain(v[i], level + 1)
      end
      return list
    end
    local out, n = {}, 0
    for key, value in pairs(v) do
      n = n + 1
      if n > 50 then
        break
      end
      out[tostring(key)] = K.plain(value, level + 1)
    end
    return out
  end
  return nil
end

-- bag returns the state bag values of a bag name, or nil when empty.
function K.bag(name)
  local ok, keys = pcall(GetStateBagKeys, name)
  if not ok or type(keys) ~= 'table' then
    return nil
  end
  local out, n = {}, 0
  for _, key in ipairs(keys) do
    if n >= 50 then
      break
    end
    local okValue, value = pcall(GetStateBagValue, name, key)
    if okValue then
      out[tostring(key)] = K.plain(value, 0)
      n = n + 1
    end
  end
  return next(out) and out or nil
end

function K.entityType(h)
  local t = GetEntityType(h)
  return t == 1 and 'ped' or t == 2 and 'vehicle' or t == 3 and 'object' or 'unknown'
end

-- entityInfo describes one entity; everything unavailable is left out.
function K.entityInfo(h)
  local info = {
    handle = h,
    type = K.entityType(h),
    position = K.vec(GetEntityCoords(h, true)),
    heading = round(GetEntityHeading(h), 1),
    model = GetEntityModel(h) & 0xFFFFFFFF,
  }
  local name = GetEntityArchetypeName(h)
  if name and name ~= '' then
    info.modelName = name
  end
  if NetworkGetEntityIsNetworked(h) then
    info.netId = NetworkGetNetworkIdFromEntity(h)
    local owner = NetworkGetEntityOwner(h)
    if owner and owner >= 0 then
      info.owner = GetPlayerServerId(owner)
    end
    info.stateBag = K.bag('entity:' .. info.netId)
  end
  return info
end

local function currentVehicle(ped)
  local v = GetVehiclePedIsIn(ped, false)
  if v ~= 0 and DoesEntityExist(v) then
    return v
  end
end
K.currentVehicle = currentVehicle

function K.vehicleInfo(veh, ped)
  local info = K.entityInfo(veh)
  info.plate = (GetVehicleNumberPlateText(veh) or ''):match('^%s*(.-)%s*$')
  info.speed = round(GetEntitySpeed(veh), 2)
  info.engineHealth = round(GetVehicleEngineHealth(veh), 1)
  info.bodyHealth = round(GetVehicleBodyHealth(veh), 1)
  if ped then
    for seat = -1, GetVehicleModelNumberOfSeats(GetEntityModel(veh)) - 2 do
      if GetPedInVehicleSeat(veh, seat) == ped then
        info.seat = seat
        break
      end
    end
  end
  return info
end

-- Models. loadModel checks the model exists, then loads it within the timeout;
-- withModel always releases it, so a failed or cancelled spawn leaks nothing.
function K.loadModel(ctx, name, timeoutMs)
  if type(name) ~= 'string' or name == '' then
    fail('invalid_argument', 'model must be a model name')
  end
  local hash = GetHashKey(name)
  if not IsModelInCdimage(hash) or not IsModelValid(hash) then
    fail('not_found', 'the model ' .. name .. ' does not exist in the game data')
  end
  RequestModel(hash)
  local ok, loaded = pcall(K.waitUntil, ctx, timeoutMs, 0, function()
    return HasModelLoaded(hash)
  end)
  if not ok or not loaded then
    SetModelAsNoLongerNeeded(hash)
  end
  if not ok then
    error(loaded, 0)
  end
  if not loaded then
    fail('timeout', 'the model ' .. name .. ' did not load in time')
  end
  return hash
end

function K.withModel(ctx, name, timeoutMs, fn)
  local hash = K.loadModel(ctx, name, timeoutMs)
  local ok, result = pcall(fn, hash)
  SetModelAsNoLongerNeeded(hash)
  if not ok then
    error(result, 0)
  end
  return result
end

-- Entities created by the companion. Only these are ever deleted.
local tracked, trackedCount = {}, 0
local maxTracked = 50
K.tracked = tracked

function K.isOwn(h)
  return tracked[h] ~= nil
end

function K.track(h, kind, model)
  if not tracked[h] then
    trackedCount = trackedCount + 1
  end
  tracked[h] = { kind = kind, model = model }
end

function K.untrack(h)
  if tracked[h] then
    tracked[h] = nil
    trackedCount = trackedCount - 1
  end
end

function K.trackedCount()
  return trackedCount
end

function K.canSpawn()
  if trackedCount >= maxTracked then
    fail('failed', 'the companion already owns ' .. maxTracked .. ' entities: run world.cleanup first')
  end
end

local function removeEntity(h)
  if DoesEntityExist(h) then
    SetEntityAsMissionEntity(h, true, true)
    DeleteEntity(h)
  end
  return not DoesEntityExist(h)
end

-- delete removes one tracked entity and reports whether it is really gone.
function K.delete(h)
  if not tracked[h] then
    return false
  end
  if removeEntity(h) then
    K.untrack(h)
    return true
  end
  return false
end

-- deleteAll removes every tracked entity, retrying once after a frame.
function K.deleteAll()
  local deleted = 0
  for attempt = 1, 2 do
    for h in pairs(tracked) do
      if K.delete(h) then
        deleted = deleted + 1
      end
    end
    if trackedCount == 0 then
      break
    end
    if attempt == 1 then
      Wait(100)
    end
  end
  local remaining = {}
  for h, entry in pairs(tracked) do
    remaining[#remaining + 1] = { handle = h, kind = entry.kind, model = entry.model }
  end
  return deleted, remaining
end

-- Work in flight that must be undone when the resource stops.
K.pending = nil

-- Stop hooks are dropped once they ran, so the hook registers itself again.
local function onStop()
  if K.pending then
    pcall(K.pending)
  end
  local deleted = K.deleteAll()
  if deleted > 0 then
    Lugo.record({ kind = 'state', name = 'world.cleanup', text = 'deleted ' .. deleted .. ' companion entities on stop' })
  end
  Lugo.onStop(onStop)
end
Lugo.onStop(onStop)

-- player.state ---------------------------------------------------------------

local function screenState()
  if IsScreenFadingOut() then
    return 'fadingOut'
  elseif IsScreenFadingIn() then
    return 'fadingIn'
  elseif IsScreenFadedOut() then
    return 'out'
  elseif IsScreenFadedIn() then
    return 'in'
  end
  return 'unknown'
end

local function cameraState()
  local mode = IsCinematicCamRendering() and 'cinematic' or IsGameplayCamRendering() and 'gameplay' or 'scripted'
  local rot = GetFinalRenderedCamRot(2)
  return {
    mode = mode,
    position = K.vec(GetFinalRenderedCamCoord()),
    pitch = round(rot.x, 1),
    heading = round(rot.z % 360, 1),
    fov = round(GetFinalRenderedCamFov(), 1),
  }
end

Lugo.method('player.state', function()
  local ped = PlayerPedId()
  local serverId = GetPlayerServerId(PlayerId())
  local out = {
    serverId = serverId,
    -- False on the loading screen and during the switch to the character.
    spawned = NetworkIsPlayerActive(PlayerId()) and not GetIsLoadingScreenActive() and not IsPlayerSwitchInProgress(),
    position = K.vec(GetEntityCoords(ped, true)),
    heading = round(GetEntityHeading(ped), 1),
    health = GetEntityHealth(ped),
    maxHealth = GetEntityMaxHealth(ped),
    armour = GetPedArmour(ped),
    dead = IsEntityDead(ped) and true or false,
    interior = GetInteriorFromEntity(ped),
    weapon = { hash = GetSelectedPedWeapon(ped) & 0xFFFFFFFF },
    controlsEnabled = IsPlayerControlOn(PlayerId()) and true or false,
    nuiFocused = IsNuiFocused() and true or false,
    screen = screenState(),
    camera = cameraState(),
    stateBag = K.bag('player:' .. serverId),
  }
  out.weapon.unarmed = out.weapon.hash == (GetHashKey('WEAPON_UNARMED') & 0xFFFFFFFF)
  local veh = currentVehicle(ped)
  if veh then
    out.vehicle = K.vehicleInfo(veh, ped)
  end
  return out
end)

-- player.teleport ------------------------------------------------------------

-- Ground probes start high and go down, because the native only finds ground
-- below the probe height.
local groundProbes = { 1000.0, 700.0, 400.0, 200.0, 100.0, 50.0 }

local function findGround(ctx, x, y, budgetMs)
  local found, gz
  local ok = K.waitUntil(ctx, budgetMs, 100, function()
    RequestCollisionAtCoord(x, y, groundProbes[1])
    for _, probe in ipairs(groundProbes) do
      local hit, z = GetGroundZFor_3dCoord(x, y, probe, false)
      if hit then
        found, gz = true, z
        return true
      end
    end
    return false
  end)
  return ok and found, gz
end

Lugo.method('player.teleport', function(p, ctx)
  local timeout = p.timeoutMs or 15000
  local ped = PlayerPedId()
  local veh = p.withVehicle and currentVehicle(ped) or nil
  local ent = veh or ped
  local from = GetEntityCoords(ent, true)
  local x, y = p.x, p.y
  local heading = p.heading
  local was = { frozen = IsEntityPositionFrozen(ent), faded = IsScreenFadedIn() }
  local fadedOut, moved = false, false

  local function restore()
    K.pending = nil
    if DoesEntityExist(ent) then
      FreezeEntityPosition(ent, was.frozen)
    end
    ClearFocus()
    NewLoadSceneStop()
    if fadedOut then
      DoScreenFadeIn(250)
      fadedOut = false
    end
  end
  K.pending = restore

  local ok, result = pcall(function()
    if was.faded then
      DoScreenFadeOut(250)
      fadedOut = true
      K.waitUntil(ctx, 1500, 0, IsScreenFadedOut)
    end
    FreezeEntityPosition(ent, true)
    local startZ = p.z or groundProbes[1]
    SetEntityCoordsNoOffset(ent, x, y, startZ, false, false, false)
    moved = true
    SetFocusPosAndVel(x, y, startZ, 0.0, 0.0, 0.0)
    NewLoadSceneStart(x, y, startZ, 0.0, 0.0, 0.0, 50.0, 0)
    local deadline = GetGameTimer() + timeout
    local loaded = K.waitUntil(ctx, timeout, 50, function()
      RequestCollisionAtCoord(x, y, startZ)
      return HasCollisionLoadedAroundEntity(ent)
    end)
    if not loaded then
      fail('timeout', 'the collision around the destination did not load in time')
    end
    -- The streamed scene is a best effort: collision is what keeps the player up.
    K.waitUntil(ctx, math.min(2000, math.max(0, deadline - GetGameTimer())), 50, IsNewLoadSceneLoaded)
    local finalZ, groundZ = p.z, nil
    if not finalZ then
      local found, gz = findGround(ctx, x, y, math.max(500, deadline - GetGameTimer()))
      if not found then
        fail('not_found', 'no ground was found at the destination: the position may be over void or not streamable')
      end
      groundZ, finalZ = gz, gz + (veh and 0.6 or 1.0)
    end
    SetEntityCoordsNoOffset(ent, x, y, finalZ, false, false, false)
    if heading then
      SetEntityHeading(ent, heading)
    end
    if veh then
      SetVehicleOnGroundProperly(veh)
    end
    return { finalZ = finalZ, groundZ = groundZ }
  end)
  if not ok and moved and DoesEntityExist(ent) then
    SetEntityCoordsNoOffset(ent, from.x, from.y, from.z, false, false, false)
  end
  restore()
  if not ok then
    error(result, 0)
  end

  -- Let physics act on the unfrozen entity, then read where it really is.
  Wait(300)
  if not veh then
    ent = PlayerPedId()
  end
  local pos = GetEntityCoords(ent, true)
  local planar = dist2(pos, { x = x, y = y })
  local expectedZ = result.finalZ
  local out = {
    confirmed = planar <= 3.0 and math.abs(pos.z - expectedZ) <= 5.0,
    position = K.vec(pos),
    heading = round(GetEntityHeading(ent), 1),
    distance = round(planar, 2),
    groundZ = result.groundZ and round(result.groundZ, 3) or nil,
    withVehicle = veh ~= nil,
  }
  return out
end)

-- player.move ----------------------------------------------------------------

Lugo.method('player.move', function(p, ctx)
  local ped = PlayerPedId()
  if IsEntityDead(ped) then
    fail('failed', 'the player is dead')
  end
  local veh = currentVehicle(ped)
  local driver = veh and GetPedInVehicleSeat(veh, -1) == ped
  local mode = p.mode or 'auto'
  if mode == 'auto' then
    mode = driver and 'drive' or 'walk'
  end
  if mode == 'drive' and not driver then
    fail('failed', 'driving needs the player to be the driver of a vehicle')
  elseif mode == 'walk' and veh then
    fail('failed', 'the player is in a vehicle: leave it first or use mode drive')
  end
  local drive = mode == 'drive'
  local x, y, z = p.x, p.y, p.z
  local from = GetEntityCoords(ped, true)
  if not z then
    local found, gz = GetGroundZFor_3dCoord(x, y, from.z + 50.0, false)
    z = found and gz or from.z
  end
  local radius = p.radius or (drive and 6.0 or 1.5)
  local speed = p.speed or (drive and 15.0 or 2.0)
  if not drive then
    speed = math.min(speed, 3.0)
  end
  local timeout = p.timeoutMs or 30000
  local stuckMs = drive and 10000 or 6000

  local function stop()
    K.pending = nil
    local current = PlayerPedId()
    if drive and GetVehiclePedIsIn(current, false) == veh then
      -- Clearing the task would let the vehicle roll on: brake instead.
      TaskVehicleTempAction(current, veh, 27, 1500)
    else
      ClearPedTasks(current)
    end
  end
  K.pending = stop

  if drive then
    -- 786603 is the "normal" driving style used by the game scripts.
    TaskVehicleDriveToCoord(ped, veh, x, y, z, speed, 1, GetEntityModel(veh), 786603, radius, 1.0)
  else
    -- 40000.0 means "no final heading" in the game scripts.
    TaskFollowNavMeshToCoord(ped, x, y, z, speed, -1, radius, 0, 40000.0)
  end

  local target = { x = x, y = y }
  local started = GetGameTimer()
  local best, lastProgress = dist2(from, target), started
  local outcome
  local ok, err = pcall(function()
    while not outcome do
      Wait(250)
      K.cancelled(ctx)
      local now = GetGameTimer()
      local current = PlayerPedId()
      if IsPedDeadOrDying(current, true) then
        outcome = 'dead'
      elseif drive and GetVehiclePedIsIn(current, false) ~= veh then
        outcome = 'left_vehicle'
      else
        local d = dist2(GetEntityCoords(current, true), target)
        if d <= radius then
          outcome = 'arrived'
        elseif now >= started + timeout then
          outcome = 'timeout'
        else
          if d < best - 0.5 then
            best, lastProgress = d, now
          end
          if now - lastProgress >= stuckMs then
            outcome = 'stuck'
          end
        end
      end
    end
  end)
  stop()
  if not ok then
    error(err, 0)
  end
  local final = GetEntityCoords(PlayerPedId(), true)
  return {
    outcome = outcome,
    mode = mode,
    position = K.vec(final),
    distance = round(dist2(final, target), 2),
    elapsedMs = GetGameTimer() - started,
  }
end)

-- player.look ----------------------------------------------------------------

Lugo.method('player.look', function(p, ctx)
  local ped = PlayerPedId()
  local pos = GetEntityCoords(ped, true)
  local heading, pitch
  if p.x then
    local dx, dy = p.x - pos.x, p.y - pos.y
    heading = math.deg(math.atan(-dx, dy)) % 360
    pitch = p.z and math.deg(math.atan(p.z - pos.z, math.sqrt(dx * dx + dy * dy))) or 0.0
  else
    heading = p.heading % 360
    pitch = p.pitch or 0.0
  end
  local inVehicle = currentVehicle(ped) ~= nil
  if not inVehicle then
    SetEntityHeading(ped, heading)
  end
  local useCamera = p.camera ~= false
  if useCamera then
    SetGameplayCamRelativeHeading(0.0)
    SetGameplayCamRelativePitch(pitch, 1.0)
  end
  local settled = false
  if not inVehicle then
    settled = K.waitUntil(ctx, 1000, 0, function()
      return angleDiff(GetEntityHeading(ped), heading) <= 3.0
    end)
  end
  local rot = GetFinalRenderedCamRot(2)
  return {
    confirmed = settled,
    heading = round(GetEntityHeading(ped), 1),
    requestedHeading = round(heading, 1),
    camera = useCamera and { heading = round(rot.z % 360, 1), pitch = round(rot.x, 1) } or nil,
    inVehicle = inVehicle,
  }
end)

-- player.interact ------------------------------------------------------------

-- Names follow the INPUT_ enumeration of the game; the prefix is optional.
local controls = {
  NEXT_CAMERA = 0, LOOK_LR = 1, LOOK_UD = 2, SPRINT = 21, JUMP = 22, ENTER = 23, ATTACK = 24, AIM = 25,
  LOOK_BEHIND = 26, PHONE = 27, SPECIAL_ABILITY_SECONDARY = 29, MOVE_UP_ONLY = 32, MOVE_DOWN_ONLY = 33,
  MOVE_LEFT_ONLY = 34, MOVE_RIGHT_ONLY = 35, DUCK = 36, SELECT_WEAPON = 37, PICKUP = 38, COVER = 44,
  TALK = 46, DETONATE = 47, CONTEXT = 51, RELOAD = 45, CHARACTER_WHEEL = 19, MULTIPLAYER_INFO = 20,
  THROW_GRENADE = 58, VEH_ACCELERATE = 71, VEH_BRAKE = 72, VEH_EXIT = 75, VEH_HANDBRAKE = 76,
  VEH_HORN = 86, VEH_HEADLIGHT = 74, VEH_NEXT_RADIO = 81, VEH_PREV_RADIO = 82, MELEE_ATTACK_LIGHT = 140,
  FRONTEND_PAUSE = 199, FRONTEND_ACCEPT = 201, FRONTEND_CANCEL = 202, FRONTEND_DOWN = 187,
  FRONTEND_UP = 188, FRONTEND_LEFT = 189, FRONTEND_RIGHT = 190, CELLPHONE_SELECT = 176,
  CELLPHONE_CANCEL = 177, INTERACTION_MENU = 244, MP_TEXT_CHAT_ALL = 245,
}

local function controlIndex(value)
  if math.type(value) == 'integer' then
    return value
  end
  if type(value) == 'number' then
    return math.tointeger(value) or fail('invalid_argument', 'control must be an integer or a name')
  end
  if type(value) ~= 'string' then
    fail('invalid_argument', 'control must be a name such as CONTEXT or an index')
  end
  local name = value:upper():gsub('^INPUT_', '')
  return controls[name] or fail('invalid_argument', 'unknown control name ' .. value)
end

Lugo.method('player.interact', function(p, ctx)
  local control = controlIndex(p.control)
  local pad = p.pad or 0
  local amount = p.amount or 1.0
  local duration = p.durationMs or 300
  local started = GetGameTimer()
  local frames, seen = 0, 0
  -- Every frame, because the game rebuilds its input state each frame.
  repeat
    EnableControlAction(pad, control, true)
    SetControlNormal(pad, control, amount)
    if IsControlPressed(pad, control) or IsDisabledControlPressed(pad, control) then
      seen = seen + 1
    end
    frames = frames + 1
    K.cancelled(ctx)
    Wait(0)
  until GetGameTimer() - started >= duration
  return { control = control, framesApplied = frames, framesSeenPressed = seen, durationMs = GetGameTimer() - started }
end)

-- player.health --------------------------------------------------------------

Lugo.method('player.health', function(p, ctx)
  local ped = PlayerPedId()
  local action = p.action
  local before = { health = GetEntityHealth(ped), armour = GetPedArmour(ped), dead = IsEntityDead(ped) }
  local confirmed
  if action == 'heal' then
    if before.dead then
      fail('failed', 'the player is dead: use revive')
    end
    local target = p.amount or GetEntityMaxHealth(ped)
    SetEntityHealth(ped, target)
    ClearPedBloodDamage(ped)
    confirmed = K.waitUntil(ctx, 1000, 0, function()
      return GetEntityHealth(PlayerPedId()) >= math.min(target, GetEntityMaxHealth(PlayerPedId()))
    end)
  elseif action == 'revive' then
    if before.dead then
      local pos = GetEntityCoords(ped, true)
      NetworkResurrectLocalPlayer(pos.x, pos.y, pos.z, GetEntityHeading(ped), 0, false)
    end
    ped = PlayerPedId()
    SetEntityHealth(ped, GetEntityMaxHealth(ped))
    ClearPedBloodDamage(ped)
    confirmed = K.waitUntil(ctx, 2000, 0, function()
      return not IsEntityDead(PlayerPedId()) and GetEntityHealth(PlayerPedId()) > 100
    end)
  elseif action == 'kill' then
    SetEntityHealth(ped, 0)
    confirmed = K.waitUntil(ctx, 2000, 0, function()
      return IsEntityDead(PlayerPedId())
    end)
  elseif action == 'armour' then
    local target = p.amount or 100
    SetPedArmour(ped, target)
    confirmed = K.waitUntil(ctx, 1000, 0, function()
      return GetPedArmour(PlayerPedId()) == target
    end)
  else
    fail('invalid_argument', 'unknown health action')
  end
  ped = PlayerPedId()
  return {
    action = action,
    confirmed = confirmed,
    before = before,
    after = { health = GetEntityHealth(ped), armour = GetPedArmour(ped), dead = IsEntityDead(ped) and true or false },
  }
end)

-- player.vehicle -------------------------------------------------------------

local function findVehicle(p, ped)
  if p.vehicle then
    local h = NetworkGetEntityFromNetworkId(p.vehicle)
    if h == 0 or not DoesEntityExist(h) then
      fail('not_found', 'no vehicle has this network id on this client')
    end
    return h
  end
  local pos, radius = GetEntityCoords(ped, true), p.radius or 20.0
  local best, bestDist
  for _, h in ipairs(GetGamePool('CVehicle')) do
    local d = dist2(GetEntityCoords(h, true), pos)
    if d <= radius and (not bestDist or d < bestDist) then
      best, bestDist = h, d
    end
  end
  return best
end

local function vehicleOrFail(p, ped)
  local veh = p.vehicle and findVehicle(p, ped) or currentVehicle(ped)
  if not veh then
    fail('not_found', 'the player is not in a vehicle and no vehicle was given')
  end
  return veh
end

local vehicleActions = {}

function vehicleActions.enter(p, ctx, ped)
  if currentVehicle(ped) then
    fail('failed', 'the player is already in a vehicle')
  end
  local veh = findVehicle(p, ped)
  if not veh then
    fail('not_found', 'no vehicle within reach')
  end
  local seat = p.seat or -1
  local timeout = p.timeoutMs or 15000
  TaskEnterVehicle(ped, veh, timeout, seat, 1.0, 1, 0)
  local ok, inside = pcall(K.waitUntil, ctx, timeout, 100, function()
    if GetVehiclePedIsIn(ped, false) ~= veh then
      return false
    end
    return seat < -1 or GetPedInVehicleSeat(veh, seat) == ped
  end)
  if not ok or not inside then
    ClearPedTasks(ped)
  end
  if not ok then
    error(inside, 0)
  end
  return { confirmed = inside, vehicle = DoesEntityExist(veh) and K.vehicleInfo(veh, ped) or nil }
end

function vehicleActions.leave(p, ctx, ped)
  local veh = currentVehicle(ped)
  if not veh then
    fail('failed', 'the player is not in a vehicle')
  end
  TaskLeaveVehicle(ped, veh, 0)
  local ok, left = pcall(K.waitUntil, ctx, p.timeoutMs or 10000, 100, function()
    return GetVehiclePedIsIn(ped, false) == 0
  end)
  if not ok or not left then
    ClearPedTasks(ped)
  end
  if not ok then
    error(left, 0)
  end
  return { confirmed = left }
end

function vehicleActions.spawn(p, ctx, ped)
  K.canSpawn()
  local timeout = p.timeoutMs or 15000
  local pos = GetOffsetFromEntityInWorldCoords(ped, 0.0, 5.0, 0.0)
  local heading = GetEntityHeading(ped)
  local warp = p.warp ~= false
  if warp then
    pos = GetEntityCoords(ped, true)
  end
  local veh = K.withModel(ctx, p.model, timeout, function(hash)
    local h = CreateVehicle(hash, pos.x, pos.y, pos.z, heading, true, false)
    if h == 0 or not DoesEntityExist(h) then
      fail('failed', 'the game did not create the vehicle')
    end
    K.track(h, 'vehicle', p.model)
    return h
  end)
  SetVehicleOnGroundProperly(veh)
  if warp then
    SetPedIntoVehicle(ped, veh, -1)
  end
  Wait(100)
  local info = K.vehicleInfo(veh, ped)
  return { confirmed = DoesEntityExist(veh) and (not warp or info.seat == -1), vehicle = info }
end

function vehicleActions.repair(p, ctx, ped)
  local veh = vehicleOrFail(p, ped)
  SetVehicleFixed(veh)
  SetVehicleEngineHealth(veh, 1000.0)
  SetVehicleDirtLevel(veh, 0.0)
  local fixed = K.waitUntil(ctx, 1000, 0, function()
    return GetVehicleBodyHealth(veh) >= 990.0 and GetVehicleEngineHealth(veh) >= 990.0
  end)
  return { confirmed = fixed, vehicle = K.vehicleInfo(veh, ped) }
end

function vehicleActions.delete(p, ctx, ped)
  local veh = vehicleOrFail(p, ped)
  if not K.isOwn(veh) then
    fail('not_allowed', 'this vehicle was not created by the companion: only own vehicles are deleted')
  end
  K.delete(veh)
  local gone = K.waitUntil(ctx, 1000, 0, function()
    return not DoesEntityExist(veh)
  end)
  return { confirmed = gone }
end

Lugo.method('player.vehicle', function(p, ctx)
  local run = vehicleActions[p.action]
  if not run then
    fail('invalid_argument', 'unknown vehicle action')
  end
  local result = run(p, ctx, PlayerPedId())
  result.action = p.action
  return result
end)
