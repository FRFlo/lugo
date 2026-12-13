-- Runs one scenario of scenarios.lua against the real Lugo shared core and the
-- player/world client modules, with the game natives mocked.
--   lua harness.lua <resource dir> <scenario>
-- It prints one JSON line: {"result":..., "error":..., "world":...}.

local resource, name = arg[1], arg[2]
local here = arg[0]:match('^(.*)/[^/]*$') or '.'

-- Clock and scheduler ------------------------------------------------------------

local clock, FRAME = 0, 16
local tasks, nextId = {}, 0
W = { ticks = {}, models = {}, requested = 0, released = 0, bags = {} }

local function spawn(fn)
  nextId = nextId + 1
  local task = { id = nextId, co = coroutine.create(fn), wake = clock }
  tasks[#tasks + 1] = task
  return task
end

function Wait(ms)
  coroutine.yield(math.max(ms or 0, FRAME))
end
function CreateThread(fn)
  spawn(fn)
end
function GetGameTimer()
  return math.floor(clock)
end

-- Natives are listed explicitly: a call to an unlisted name is a test failure,
-- which catches typos in the modules.
setmetatable(_G, {
  __index = function(_, key)
    if type(key) == 'string' and key:match('^%u') and not key:match('^Lugo') and key ~= 'W' then
      error('native not mocked: ' .. key, 2)
    end
  end,
})

local function vec(x, y, z)
  return { x = x, y = y, z = z }
end

-- World model --------------------------------------------------------------------

local function newWorld()
  W.player = 1
  W.entities = {
    [1] = { type = 1, pos = vec(10.0, 20.0, 30.0), heading = 90.0, health = 200, armour = 0, frozen = false, visible = true, name = 'mp_m_freemode_01' },
  }
  W.fade = 'in'
  W.collisionAfter = 3 -- frames after SetEntityCoords before collision is loaded; false = never
  W.groundZ = 40.0 -- false = no ground anywhere
  W.knownModels = { adder = true, a_m_y_hipster_01 = true, prop_barrel_01a = true }
  W.loadFrames = 3
  W.noModelLoads = false
  W.nextHandle = 100
  W.focus = false
  W.scene = false
  W.clockHour, W.clockMinute = 12, 0
  W.weather = 'CLEAR'
  W.syncOverrides = false
  W.pools = { CPed = {}, CVehicle = {}, CObject = {}, CPickup = {} }
  W.blips = {}
  W.task = nil
  W.deadAt = nil
  W.lastCollisionRequest = nil
end

local function ent(h)
  return W.entities[h]
end

local function dist(a, b)
  return math.sqrt((a.x - b.x) ^ 2 + (a.y - b.y) ^ 2)
end

local function newEntity(type_, pos, heading, name)
  W.nextHandle = W.nextHandle + 1
  W.entities[W.nextHandle] = { type = type_, pos = pos, heading = heading, health = 200, frozen = false, visible = true, name = name, netId = W.nextHandle + 1000 }
  local pool = type_ == 1 and 'CPed' or type_ == 2 and 'CVehicle' or 'CObject'
  table.insert(W.pools[pool], W.nextHandle)
  return W.nextHandle
end
W.newEntity = newEntity

local function poolRemove(h)
  for _, list in pairs(W.pools) do
    for i, v in ipairs(list) do
      if v == h then
        table.remove(list, i)
        break
      end
    end
  end
end

local function hash(s)
  local h = 5381
  for _, c in ipairs({ s:lower():byte(1, -1) }) do
    h = (h * 33 + c) & 0xFFFFFFFF
  end
  return h
end

-- Natives -----------------------------------------------------------------------------

local function define(natives)
  for k, v in pairs(natives) do
    rawset(_G, k, v)
  end
end

local function moved(e)
  e.movedAt = clock
end

define({
  PlayerPedId = function() return W.player end,
  PlayerId = function() return 0 end,
  GetPlayerServerId = function() return 7 end,
  GetHashKey = hash,
  GetEntityCoords = function(h) local e = ent(h); return vec(e.pos.x, e.pos.y, e.pos.z) end,
  GetEntityHeading = function(h) return ent(h).heading end,
  SetEntityHeading = function(h, v) ent(h).heading = v % 360 end,
  GetEntityHealth = function(h) return ent(h).health end,
  SetEntityHealth = function(h, v) ent(h).health = v end,
  GetEntityMaxHealth = function() return 200 end,
  GetPedArmour = function(h) return ent(h).armour or 0 end,
  SetPedArmour = function(h, v) ent(h).armour = v end,
  IsEntityDead = function(h) return ent(h).health <= 0 end,
  IsPedDeadOrDying = function(h) return ent(h).health <= 0 end,
  ClearPedBloodDamage = function() end,
  DoesEntityExist = function(h) return h ~= nil and ent(h) ~= nil end,
  GetEntityType = function(h) return ent(h).type end,
  GetEntityModel = function(h) return hash(ent(h).name or 'unknown') end,
  GetEntityArchetypeName = function(h) return ent(h).name or '' end,
  NetworkGetEntityIsNetworked = function(h) return ent(h).netId ~= nil end,
  NetworkGetNetworkIdFromEntity = function(h) return ent(h).netId end,
  NetworkGetEntityFromNetworkId = function(id)
    for h, e in pairs(W.entities) do
      if e.netId == id then return h end
    end
    return 0
  end,
  NetworkGetEntityOwner = function() return 0 end,
  GetStateBagKeys = function(bag)
    local keys = {}
    for key in pairs(W.bags[bag] or {}) do
      keys[#keys + 1] = key
    end
    table.sort(keys)
    return keys
  end,
  GetStateBagValue = function(bag, key) return W.bags[bag][key] end,
  GetInteriorFromEntity = function() return 0 end,
  GetSelectedPedWeapon = function() return hash('WEAPON_UNARMED') end,
  IsPlayerControlOn = function() return true end,
  NetworkIsPlayerActive = function() return true end,
  GetIsLoadingScreenActive = function() return W.loading or false end,
  IsPlayerSwitchInProgress = function() return false end,
  IsNuiFocused = function() return W.focus end,
  IsScreenFadingOut = function() return false end,
  IsScreenFadingIn = function() return false end,
  IsScreenFadedOut = function() return W.fade == 'out' end,
  IsScreenFadedIn = function() return W.fade == 'in' end,
  DoScreenFadeOut = function() W.fade = 'out' end,
  DoScreenFadeIn = function() W.fade = 'in' end,
  IsCinematicCamRendering = function() return false end,
  IsGameplayCamRendering = function() return true end,
  GetFinalRenderedCamRot = function() return vec(-5.0, 0.0, W.entities[W.player].heading) end,
  GetFinalRenderedCamCoord = function() return vec(10.0, 15.0, 32.0) end,
  GetFinalRenderedCamFov = function() return 50.0 end,
  GetVehiclePedIsIn = function(p) return ent(p).vehicle or 0 end,
  GetPedInVehicleSeat = function(v, seat)
    local e = ent(v)
    return e and e.seats and e.seats[seat] or 0
  end,
  GetVehicleModelNumberOfSeats = function() return 4 end,
  GetVehicleNumberPlateText = function() return 'LUGO 01 ' end,
  GetEntitySpeed = function() return 0.0 end,
  GetVehicleEngineHealth = function(v) return ent(v).engine or 1000.0 end,
  GetVehicleBodyHealth = function(v) return ent(v).body or 1000.0 end,
  SetVehicleFixed = function(v) ent(v).body = 1000.0 end,
  SetVehicleEngineHealth = function(v, h) ent(v).engine = h end,
  SetVehicleDirtLevel = function() end,
  SetVehicleOnGroundProperly = function() return true end,
  IsPedAPlayer = function(h) return h == W.player end,
  IsEntityPositionFrozen = function(h) return ent(h).frozen end,
  FreezeEntityPosition = function(h, v) ent(h).frozen = v end,
  SetEntityCoordsNoOffset = function(h, x, y, z)
    ent(h).pos = vec(x, y, z)
    moved(ent(h))
  end,
  RequestCollisionAtCoord = function(x, y) W.lastCollisionRequest = vec(x, y, 0) end,
  HasCollisionLoadedAroundEntity = function(h)
    local e = ent(h)
    return W.collisionAfter ~= false and e.movedAt ~= nil and clock - e.movedAt >= W.collisionAfter * FRAME
  end,
  SetFocusPosAndVel = function() W.focus = true end,
  ClearFocus = function() W.focus = false end,
  NewLoadSceneStart = function() W.scene = true return true end,
  NewLoadSceneStop = function() W.scene = false end,
  IsNewLoadSceneLoaded = function() return W.scene end,
  GetGroundZFor_3dCoord = function(x, y, z)
    if W.groundZ and W.lastCollisionRequest and z > W.groundZ then
      return true, W.groundZ
    end
    return false, 0.0
  end,
  ClearPedTasks = function(h) W.task = nil; W.cleared = (W.cleared or 0) + 1 end,
  TaskFollowNavMeshToCoord = function(ped, x, y, z, ratio, time, radius)
    W.task = { kind = 'walk', ped = ped, x = x, y = y, radius = radius }
  end,
  TaskVehicleDriveToCoord = function(ped, veh, x, y, z, speed, _, _, _, radius)
    W.task = { kind = 'drive', ped = ped, veh = veh, x = x, y = y, radius = radius }
  end,
  TaskVehicleTempAction = function(ped, veh, action) W.stopped = action end,
  TaskEnterVehicle = function(ped, veh, _, seat)
    W.enter = { ped = ped, veh = veh, seat = seat, at = clock }
  end,
  TaskLeaveVehicle = function(ped) W.leave = { ped = ped, at = clock } end,
  GetGamePool = function(pool) return W.pools[pool] end,
  GetPickupCoords = function(h) return vec(12.0, 20.0, 30.0) end,
  -- models
  IsModelInCdimage = function(h) return W.knownByHash[h] == true end,
  IsModelValid = function(h) return W.knownByHash[h] == true end,
  RequestModel = function(h) W.requested = W.requested + 1; W.requestedAt = clock; W.models[h] = true end,
  HasModelLoaded = function(h) return not W.noModelLoads and clock - W.requestedAt >= W.loadFrames * FRAME end,
  SetModelAsNoLongerNeeded = function(h) W.released = W.released + 1; W.models[h] = nil end,
  CreatePed = function(_, h, x, y, z, heading) return newEntity(1, vec(x, y, z), heading, W.nameByHash[h]) end,
  CreateVehicle = function(h, x, y, z, heading) return newEntity(2, vec(x, y, z), heading, W.nameByHash[h]) end,
  CreateObject = function(h, x, y, z) return newEntity(3, vec(x, y, z), 0.0, W.nameByHash[h]) end,
  SetBlockingOfNonTemporaryEvents = function() end,
  SetEntityAsMissionEntity = function(h) ent(h).mission = true end,
  DeleteEntity = function(h)
    if W.undeletable == h then return end
    W.entities[h] = nil
    poolRemove(h)
  end,
  SetPedIntoVehicle = function(ped, veh, seat)
    ent(ped).vehicle = veh
    ent(veh).seats = ent(veh).seats or {}
    ent(veh).seats[seat] = ped
  end,
  GetOffsetFromEntityInWorldCoords = function(h, ox, oy, oz) local p = ent(h).pos; return vec(p.x + ox, p.y + oy, p.z + oz) end,
  NetworkResurrectLocalPlayer = function() ent(W.player).health = 120 end,
  -- camera, hud, input
  SetGameplayCamRelativeHeading = function() end,
  SetGameplayCamRelativePitch = function() end,
  EnableControlAction = function() end,
  SetControlNormal = function(pad, control, v) W.controlSet = (W.controlSet or 0) + 1; W.lastControl = control end,
  IsControlPressed = function(pad, control) return W.lastControl == control end,
  IsDisabledControlPressed = function() return false end,
  IsHelpMessageBeingDisplayed = function() return true end,
  IsHelpMessageFadingOut = function() return false end,
  IsPauseMenuActive = function() return false end,
  IsWaypointActive = function() return false end,
  GetFirstBlipInfoId = function(sprite) return sprite == 1 and 501 or 0 end,
  GetNextBlipInfoId = function() return 0 end,
  DoesBlipExist = function(b) return b == 501 end,
  GetBlipInfoIdCoord = function() return vec(40.0, 20.0, 30.0) end,
  GetScreenResolution = function() return 1920, 1080 end,
  GetScreenCoordFromWorldCoord = function(x, y, z) return true, 0.5, 0.25 end,
  GetWorldCoordFromScreenCoord = function() return vec(10.0, 15.0, 32.0), vec(0.0, 1.0, 0.0) end,
  StartShapeTestLosProbe = function() return 77 end,
  GetShapeTestResult = function()
    return 2, true, vec(10.0, 40.0, 32.0), vec(0.0, -1.0, 0.0), W.shapeEntity or 0
  end,
  -- time and weather
  NetworkOverrideClockTime = function(h, m) if not W.syncOverrides then W.clockHour, W.clockMinute = h, m end end,
  NetworkClearClockTimeOverride = function() end,
  PauseClock = function(v) W.paused = v end,
  GetClockHours = function() return W.clockHour end,
  GetClockMinutes = function() return W.clockMinute end,
  SetOverrideWeather = function(w) if not W.syncOverrides then W.weather = w end end,
  SetWeatherTypeNowPersist = function(w) if not W.syncOverrides then W.weather = w end end,
  ClearOverrideWeather = function() W.overrideCleared = true end,
  GetPrevWeatherTypeHashName = function() return hash(W.weather) end,
  GetNextWeatherTypeHashName = function() return hash(W.weather) end,
})

-- Game physics: what happens between two frames.
local function physics(dt)
  local task = W.task
  if task and task.kind == 'walk' and W.walkSpeed then
    local e = ent(task.ped)
    local d = dist(e.pos, task)
    if d > 0.01 then
      local step = math.min(d, W.walkSpeed * dt / 1000)
      e.pos = vec(e.pos.x + (task.x - e.pos.x) / d * step, e.pos.y + (task.y - e.pos.y) / d * step, e.pos.z)
    end
  elseif task and task.kind == 'drive' and W.walkSpeed then
    local e = ent(task.veh)
    local d = dist(e.pos, task)
    if d > 0.01 then
      local step = math.min(d, W.walkSpeed * dt / 1000)
      e.pos = vec(e.pos.x + (task.x - e.pos.x) / d * step, e.pos.y + (task.y - e.pos.y) / d * step, e.pos.z)
      ent(task.ped).pos = e.pos
    end
  end
  if W.deadAt and clock >= W.deadAt then
    ent(W.player).health = 0
  end
  local enter = W.enter
  if enter and clock - enter.at >= 400 then
    ent(enter.ped).vehicle = enter.veh
    ent(enter.veh).seats = ent(enter.veh).seats or {}
    ent(enter.veh).seats[enter.seat] = enter.ped
    W.enter = nil
  end
  if W.leave and clock - W.leave.at >= 400 then
    local p = ent(W.leave.ped)
    if p.vehicle then ent(p.vehicle).seats = {} end
    p.vehicle = nil
    W.leave = nil
  end
  for _, tick in ipairs(W.ticks) do
    tick(dt)
  end
end

-- Loading ---------------------------------------------------------------------------

-- The few engine globals the Lugo shared core needs.
define({
  IsDuplicityVersion = function() return false end,
  GetCurrentResourceName = function() return 'lugo_companion' end,
  AddEventHandler = function() return 1 end,
  RemoveEventHandler = function() end,
  RegisterNetEvent = function() end,
})
dofile(resource .. '/shared/core.lua')
Lugo.record = function(entry) W.records = W.records or {}; W.records[#W.records + 1] = entry end
dofile(resource .. '/client/modules/player.lua')
dofile(resource .. '/client/modules/world.lua')

local scenarios = dofile(here .. '/scenarios.lua')
local scenario = scenarios[name] or error('unknown scenario ' .. tostring(name))

newWorld()
local ctxCancelled = false
W.cancel = function() ctxCancelled = true end
local params = scenario.setup and scenario.setup(W) or scenario.params or {}
W.knownByHash, W.nameByHash = {}, {}
for model in pairs(W.knownModels) do
  W.knownByHash[hash(model)] = true
  W.nameByHash[hash(model)] = model
end

local outcome = {}
local function runMethod(method, p)
  local ok, result = pcall(Lugo.methods[method], p, { cancelled = function() return ctxCancelled end })
  if ok then
    outcome.result = result
  elseif type(result) == 'table' and result.lugoError then
    outcome.error = { code = result.code, message = result.message }
  else
    outcome.error = { code = 'crash', message = tostring(result) }
  end
end

local main = spawn(function() runMethod(scenario.method, params) end)
local limit = 600000
while main.co and coroutine.status(main.co) ~= 'dead' do
  local best
  for _, t in ipairs(tasks) do
    if coroutine.status(t.co) ~= 'dead' and (not best or t.wake < best.wake) then best = t end
  end
  if not best then break end
  if best.wake > clock then
    local dt = best.wake - clock
    clock = best.wake
    physics(dt)
  end
  if clock > limit then
    outcome.error = { code = 'hung', message = 'scenario exceeded 10 minutes of game time' }
    break
  end
  local ok, wait = coroutine.resume(best.co)
  if not ok then
    outcome.error = { code = 'crash', message = tostring(wait) }
    break
  end
  best.wake = clock + (wait or 0)
end

if scenario.after then
  -- A second phase run to completion: stop hooks, follow-up calls.
  local follow = spawn(function() scenario.after(outcome) end)
  while coroutine.status(follow.co) ~= 'dead' do
    local ok, wait = coroutine.resume(follow.co)
    if not ok then outcome.error = { code = 'crash', message = tostring(wait) } break end
    clock = clock + (wait or 0)
    physics(wait or 0)
  end
end

local player = ent(W.player)
outcome.world = {
  frozen = player.frozen,
  fade = W.fade,
  focus = W.focus,
  scene = W.scene,
  position = player.pos,
  entities = (function() local n = 0 for _ in pairs(W.entities) do n = n + 1 end return n end)(),
  requested = W.requested,
  released = W.released,
  tasksCleared = W.cleared or 0,
  stopped = W.stopped,
  task = W.task ~= nil,
  records = W.records and #W.records or 0,
}
print(Lugo.json.encode(outcome, { maxBytes = 1 << 20, maxItems = 5000 }))
