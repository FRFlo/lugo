-- Scenarios for harness.lua. Each has a method and either params or a setup
-- function that configures the mocked world W and returns the params. `after`
-- runs once the method returned, inside the scheduler.

local function player()
  return W.entities[W.player]
end

local function call(method, params)
  local ok, result = pcall(Lugo.methods[method], params, { cancelled = function() return false end })
  return ok and { result = result } or { error = result.code or tostring(result) }
end

local S = {}

S.state = {
  method = 'player.state',
  setup = function()
    W.bags['player:7'] = { job = 'police', flags = { 1, 2 } }
    return {}
  end,
}

S.state_in_vehicle = {
  method = 'player.state',
  setup = function()
    local veh = W.newEntity(2, { x = 10.0, y = 20.0, z = 30.0 }, 0.0, 'adder')
    player().vehicle = veh
    W.entities[veh].seats = { [-1] = W.player }
    return {}
  end,
}

-- Teleport ------------------------------------------------------------------------

S.teleport_ground = {
  method = 'player.teleport',
  setup = function()
    return { x = 300.0, y = -200.0, heading = 45.0, timeoutMs = 5000 }
  end,
}

S.teleport_given_z = {
  method = 'player.teleport',
  setup = function()
    return { x = 300.0, y = -200.0, z = 55.0 }
  end,
}

S.teleport_no_ground = {
  method = 'player.teleport',
  setup = function()
    W.groundZ = false
    return { x = 300.0, y = -200.0, timeoutMs = 2000 }
  end,
}

S.teleport_collision_timeout = {
  method = 'player.teleport',
  setup = function()
    W.collisionAfter = false
    return { x = 300.0, y = -200.0, z = 12.0, timeoutMs = 1000 }
  end,
}

S.teleport_cancel = {
  method = 'player.teleport',
  setup = function()
    W.collisionAfter = false
    W.ticks[#W.ticks + 1] = function()
      if GetGameTimer() >= 400 then W.cancel() end
    end
    return { x = 300.0, y = -200.0, z = 12.0, timeoutMs = 30000 }
  end,
}

S.teleport_vehicle = {
  method = 'player.teleport',
  setup = function()
    local veh = W.newEntity(2, { x = 10.0, y = 20.0, z = 30.0 }, 0.0, 'adder')
    player().vehicle = veh
    W.entities[veh].seats = { [-1] = W.player }
    return { x = 300.0, y = -200.0, withVehicle = true }
  end,
}

-- Move ----------------------------------------------------------------------------

S.move_arrived = {
  method = 'player.move',
  setup = function()
    W.walkSpeed = 3.0
    return { x = 40.0, y = 20.0, z = 30.0, timeoutMs = 20000 }
  end,
}

S.move_stuck = {
  method = 'player.move',
  setup = function()
    W.walkSpeed = 0.0
    return { x = 40.0, y = 20.0, timeoutMs = 60000 }
  end,
}

S.move_timeout = {
  method = 'player.move',
  setup = function()
    W.walkSpeed = 0.4
    return { x = 40.0, y = 20.0, timeoutMs = 3000 }
  end,
}

S.move_dead = {
  method = 'player.move',
  setup = function()
    W.walkSpeed = 1.0
    W.deadAt = 1000
    return { x = 40.0, y = 20.0, timeoutMs = 20000 }
  end,
}

S.move_cancel = {
  method = 'player.move',
  setup = function()
    W.walkSpeed = 1.0
    W.ticks[#W.ticks + 1] = function()
      if GetGameTimer() >= 600 then W.cancel() end
    end
    return { x = 40.0, y = 20.0, timeoutMs = 20000 }
  end,
}

local function inVehicle()
  local veh = W.newEntity(2, { x = 10.0, y = 20.0, z = 30.0 }, 0.0, 'adder')
  player().vehicle = veh
  W.entities[veh].seats = { [-1] = W.player }
  return veh
end

S.move_drive = {
  method = 'player.move',
  setup = function()
    inVehicle()
    W.walkSpeed = 10.0
    return { x = 80.0, y = 20.0, timeoutMs = 20000 }
  end,
}

S.move_left_vehicle = {
  method = 'player.move',
  setup = function()
    inVehicle()
    W.walkSpeed = 1.0
    W.ticks[#W.ticks + 1] = function()
      if GetGameTimer() >= 800 then player().vehicle = nil end
    end
    return { x = 80.0, y = 20.0, timeoutMs = 20000 }
  end,
}

S.move_walk_in_vehicle = {
  method = 'player.move',
  setup = function()
    inVehicle()
    return { x = 80.0, y = 20.0, mode = 'walk' }
  end,
}

-- Models and entities -----------------------------------------------------------------

S.spawn_ped = {
  method = 'world.spawn_ped',
  setup = function()
    return { model = 'a_m_y_hipster_01' }
  end,
}

S.spawn_unknown_model = {
  method = 'world.spawn_ped',
  setup = function()
    return { model = 'not_a_model' }
  end,
}

S.spawn_model_never_loads = {
  method = 'world.spawn_ped',
  setup = function()
    W.noModelLoads = true
    return { model = 'adder', kind = 'vehicle', timeoutMs = 1000 }
  end,
}

S.spawn_limit = {
  method = 'world.spawn_ped',
  setup = function()
    return { model = 'a_m_y_hipster_01', kind = 'ped' }
  end,
  after = function(outcome)
    for _ = 1, 60 do
      local r = call('world.spawn_ped', { model = 'prop_barrel_01a', kind = 'object' })
      if r.error then
        outcome.limit = r.error
        break
      end
    end
    outcome.cleanup = call('world.cleanup', {}).result
  end,
}

-- cleanup deletes what the companion spawned, never a foreign entity, and the
-- stop hook does the same.
S.cleanup = {
  method = 'world.spawn_ped',
  setup = function()
    W.foreign = W.newEntity(1, { x = 12.0, y = 20.0, z = 30.0 }, 0.0, 'a_m_y_hipster_01')
    return { model = 'a_m_y_hipster_01' }
  end,
  after = function(outcome)
    outcome.vehicle = call('player.vehicle', { action = 'spawn', model = 'adder' })
    outcome.deleteForeign = call('player.vehicle', { action = 'delete', vehicle = W.entities[W.foreign].netId })
    outcome.cleanup = call('world.cleanup', {}).result
    outcome.foreignAlive = W.entities[W.foreign] ~= nil
    call('world.spawn_ped', { model = 'prop_barrel_01a', kind = 'object' })
    outcome.beforeStop = 0
    for _ in pairs(W.entities) do outcome.beforeStop = outcome.beforeStop + 1 end
    Lugo.stop()
  end,
}

S.cleanup_stubborn = {
  method = 'world.spawn_ped',
  setup = function()
    return { model = 'a_m_y_hipster_01' }
  end,
  after = function(outcome)
    for h in pairs(LugoPlayerKit.tracked) do W.undeletable = h end
    outcome.cleanup = call('world.cleanup', {}).result
  end,
}

S.vehicle_spawn = {
  method = 'player.vehicle',
  setup = function()
    return { action = 'spawn', model = 'adder' }
  end,
}

S.vehicle_enter_leave = {
  method = 'player.vehicle',
  setup = function()
    W.newEntity(2, { x = 14.0, y = 20.0, z = 30.0 }, 0.0, 'adder')
    return { action = 'enter' }
  end,
  after = function(outcome)
    outcome.leave = call('player.vehicle', { action = 'leave' }).result
  end,
}

S.vehicle_enter_none = {
  method = 'player.vehicle',
  setup = function()
    return { action = 'enter', radius = 5.0 }
  end,
}

S.vehicle_enter_timeout = {
  method = 'player.vehicle',
  setup = function()
    W.newEntity(2, { x = 14.0, y = 20.0, z = 30.0 }, 0.0, 'adder')
    rawset(_G, 'TaskEnterVehicle', function() end)
    return { action = 'enter', timeoutMs = 1000 }
  end,
}

S.vehicle_repair = {
  method = 'player.vehicle',
  setup = function()
    local veh = inVehicle()
    W.entities[veh].body, W.entities[veh].engine = 200.0, 300.0
    return { action = 'repair' }
  end,
}

S.entities = {
  method = 'world.entities',
  setup = function()
    W.newEntity(1, { x = 15.0, y = 20.0, z = 30.0 }, 0.0, 'a_m_y_hipster_01')
    W.newEntity(2, { x = 30.0, y = 20.0, z = 30.0 }, 0.0, 'adder')
    W.newEntity(2, { x = 500.0, y = 20.0, z = 30.0 }, 0.0, 'adder')
    W.newEntity(3, { x = 11.0, y = 20.0, z = 30.0 }, 0.0, 'prop_barrel_01a')
    W.bags['entity:1102'] = { owner = 'lugo' }
    W.pools.CPed[#W.pools.CPed + 1] = W.player
    return { types = { 'ped', 'vehicle', 'object', 'pickup' }, radius = 100.0, limit = 3 }
  end,
}

S.entities_model = {
  method = 'world.entities',
  setup = function()
    W.newEntity(2, { x = 30.0, y = 20.0, z = 30.0 }, 0.0, 'adder')
    W.newEntity(3, { x = 11.0, y = 20.0, z = 30.0 }, 0.0, 'prop_barrel_01a')
    return { model = 'adder', types = { 'vehicle', 'object' } }
  end,
}

S.look_at = {
  method = 'world.look_at',
  setup = function()
    W.shapeEntity = W.newEntity(2, { x = 10.0, y = 40.0, z = 32.0 }, 0.0, 'adder')
    return {}
  end,
}

S.screen_to_screen = { method = 'world.screen', params = { x = 1.0, y = 2.0, z = 3.0 } }
S.screen_to_world = { method = 'world.screen', params = { screenX = 0.5, screenY = 0.5 } }
S.prompts = { method = 'world.prompts', params = {} }

-- Time and weather -----------------------------------------------------------------------

S.set_ok = {
  method = 'world.set',
  params = { hour = 21, minute = 30, weather = 'RAIN' },
}

S.set_overridden = {
  method = 'world.set',
  setup = function()
    W.syncOverrides = true
    return { hour = 21, weather = 'RAIN' }
  end,
}

S.set_freeze_release = {
  method = 'world.set',
  setup = function()
    return { hour = 6, minute = 0, weather = 'FOGGY', freeze = true }
  end,
  after = function(outcome)
    outcome.release = call('world.set', { release = true }).result
  end,
}

-- Player -----------------------------------------------------------------------------------

S.health_heal = {
  method = 'player.health',
  setup = function()
    player().health = 120
    return { action = 'heal' }
  end,
}

S.health_revive = {
  method = 'player.health',
  setup = function()
    player().health = 0
    return { action = 'revive' }
  end,
}

S.health_kill = { method = 'player.health', params = { action = 'kill' } }
S.health_armour = { method = 'player.health', params = { action = 'armour', amount = 60 } }

S.interact = { method = 'player.interact', params = { control = 'INPUT_CONTEXT', durationMs = 200 } }
S.interact_index = { method = 'player.interact', params = { control = 38, durationMs = 100 } }
S.interact_unknown = { method = 'player.interact', params = { control = 'NOT_A_CONTROL' } }

S.look_heading = { method = 'player.look', params = { heading = 270.0, pitch = 10.0 } }
S.look_coords = { method = 'player.look', params = { x = 10.0, y = 120.0, z = 30.0 } }

return S
