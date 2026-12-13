-- Evaluation inside another resource through its trace file, and the probe,
-- patch and inspect helpers that run there.
local eq = Mock.eq
local EVAL = RESOURCE_DIR .. '/../../eval'
local TOKEN = string.rep('t', 40)

local function slurp(name)
  local f = assert(io.open(EVAL .. '/' .. name, 'rb'))
  local text = f:read('a')
  f:close()
  return text
end
local ENGINE = slurp('engine.lua')
local SNIPPETS = { probe = slurp('probe.lua'), patch = slurp('patch.lua'), inspect = slurp('inspect.lua') }

local w = Mock.new{ convars = { lugo_token = TOKEN } }
local server = w:startCompanion{ players = { { id = 1, identifiers = { 'license:abc' } } } }
local json = server.env.Lugo.json

local GARAGE = [[
Garage = { calls = 0 }
local spawned = 0
function Garage.spawnVehicle(model, plate)
  spawned = spawned + 1
  Garage.calls = Garage.calls + 1
  return spawned, model, nil
end
function Garage.slow() Wait(100) return 'slow' end
function Garage.boom(x) error('boom ' .. tostring(x)) end
function Garage.varargs(...) return ... end
function GlobalHelper(a) return a end
function Garage.stateless(a) return a end
function Garage.viaFile() local r = Garage.spawnVehicle('via'); return r end
]]
w.resources.lugo_companion = 'started'
local garage = w:server('garage', Mock.resource(TMP_DIR, 'garage', {
  ['fxmanifest.lua'] = "shared_script '@lugo_companion/trace.lua'\nserver_script 'server.lua'\n", ['server.lua'] = GARAGE,
}))
local plain = w:server('plain', Mock.resource(TMP_DIR, 'plain', { ['fxmanifest.lua'] = "server_script 'server.lua'\n", ['server.lua'] = 'X = 1' }))
garage:start()
plain:start()
w:advance(500)

local function call(params, opts)
  params.version = 1
  local answer = w:call('eval.run', params, opts)
  if answer.error and answer.error.message == 'engine_missing' then
    params.engine = ENGINE
    answer = w:call('eval.run', params, opts)
  end
  return answer
end

local function run(params)
  local answer = call(params)
  assert(answer.ok, 'call failed: ' .. tostring(answer.error and answer.error.code) .. ' ' .. tostring(answer.error and answer.error.message))
  return answer.result
end

local function helper(name, args)
  local result = run({ resource = 'garage', code = SNIPPETS[name], file = true, chunk = '=eval.' .. name, args = { args } })
  assert(result.ok, 'helper failed: ' .. tostring(result.error and result.error.message))
  return result.values[1]
end

local function entries(cursor)
  local resp = w:await(w:http({ method = 'GET', path = '/lugo_companion/v1/events?cursor=' .. (cursor or 0) .. '&waitMs=0', headers = { Authorization = 'Bearer ' .. TOKEN } }))
  local body = json.decode(resp.body)
  return body.entries, body.cursor
end

local function probes(name)
  local list = {}
  for _, e in ipairs((entries(0))) do
    if e.kind == 'probe' and e.name == name then list[#list + 1] = e end
  end
  return list
end

do -- a resource without the trace file is refused with the line to add
  local answer = call({ resource = 'plain', code = '1' })
  eq(answer.error.code, 'unsupported')
  assert(answer.error.message:find("shared_script '@lugo_companion/trace.lua'", 1, true), answer.error.message)
  eq(call({ resource = 'nothing', code = '1' }).error.code, 'not_found')
end

do -- code runs in the resource's own globals, with the engine's features
  local result = run({ resource = 'garage', code = 'Garage.calls' })
  eq(result.ok, true, tostring(result.error and result.error.message))
  eq(result.values[1], 0)
  assert(garage.env.__lugo_eval, 'the engine was injected once')
  local first = garage.env.__lugo_eval
  run({ resource = 'garage', code = 'return 1' })
  eq(garage.env.__lugo_eval, first, 'and kept')
  local twice = run({ resource = 'garage', code = 'n = (n or 0) + 1; return n', session = 'g' })
  eq(twice.values[1], 1)
  eq(run({ resource = 'garage', code = 'n = (n or 0) + 1; return n', session = 'g' }).values[1], 2)
  eq(run({ resource = 'garage', code = 'print("hi"); Wait(30); return select("#", ...), ...', args = json.raw('[1,null,3]') }).output, 'hi')
  local big = run({ resource = 'garage', code = 'return string.rep("y", 3000)' })
  eq(#big.values[1], 3000, 'the answer is not cut like a trace value')
  local failure = run({ resource = 'garage', code = 'local g = Garage\nreturn g.nothing.x' })
  eq(failure.ok, false)
  eq(failure.error.line, 2)
  assert(failure.error.stack ~= nil)
  local runaway = run({ resource = 'garage', code = 'Wait(5000)', timeoutMs = 300 })
  eq(runaway.error.kind, 'timeout')
end

do -- probe: semantics unchanged, calls recorded
  local before = garage.env.Garage.spawnVehicle
  local added = helper('probe', { action = 'add', path = 'Garage.spawnVehicle', maxHits = 4 })
  eq(added.path, 'Garage.spawnVehicle')
  assert(garage.env.Garage.spawnVehicle ~= before, 'wrapped')
  local result = run({ resource = 'garage', code = 'return Garage.spawnVehicle("adder", "AB 123")' })
  local values, n = result.values, json.len(result.values)
  eq(n, 3)
  eq(values[1], 1)
  eq(values[2], 'adder')
  eq(values[3], nil)
  w:advance(100)
  local list = probes('Garage.spawnVehicle')
  eq(#list, 1)
  eq(list[1].resource, 'garage')
  eq(list[1].data.hit, 1)
  eq(list[1].data.args[1], 'adder')
  eq(list[1].data.args[2], 'AB 123')
  eq(list[1].data.returns[1], 1)
  eq(json.len(list[1].data.returns), 3, 'a trailing nil is kept')
  assert(list[1].data.durationMs >= 0)
  assert(list[1].text:find('Garage.spawnVehicle', 1, true))
  -- max hits removes the probe and restores the original
  run({ resource = 'garage', code = 'Garage.spawnVehicle("a"); Garage.spawnVehicle("b"); Garage.viaFile()' })
  w:advance(100)
  local recorded = probes('Garage.spawnVehicle')
  eq(#recorded, 4)
  assert(recorded[4].file:find('server.lua$'), 'the caller is a file of the resource: ' .. tostring(recorded[4].file))
  eq(recorded[4].line, 13)
  eq(garage.env.Garage.spawnVehicle, before, 'restored after the last hit')
  eq(#helper('probe', { action = 'list' }).probes, 0)
end

do -- probe: errors, yields and varargs pass through untouched
  helper('probe', { action = 'add', path = 'Garage.boom' })
  helper('probe', { action = 'add', path = 'Garage.slow' })
  helper('probe', { action = 'add', path = 'Garage.varargs' })
  local boom = run({ resource = 'garage', code = 'return pcall(Garage.boom, 7)' })
  eq(boom.values[1], false)
  assert(boom.values[2]:find('boom 7', 1, true), boom.values[2])
  local slow = run({ resource = 'garage', code = 'local t = GetGameTimer(); local r = Garage.slow(); return r, GetGameTimer() - t >= 100' })
  eq(slow.values[1], 'slow')
  eq(slow.values[2], true)
  local va = run({ resource = 'garage', code = 'return select("#", Garage.varargs(nil, 2, nil)), Garage.varargs(nil, 2, nil)' })
  eq(va.values[1], 3)
  eq(va.values[3], 2)
  w:advance(200)
  local err = probes('Garage.boom')[1]
  assert(err.data.error:find('boom 7', 1, true))
  assert(#err.data.stack > 0)
  local slowEntry = probes('Garage.slow')[1]
  assert(slowEntry.data.durationMs >= 100, 'the duration covers the yield')
  eq(#helper('probe', { action = 'list' }).probes, 3)
  for _, name in ipairs({ 'Garage.boom', 'Garage.slow', 'Garage.varargs' }) do
    local removed = helper('probe', { action = 'remove', path = name })
    eq(removed.restored, true)
  end
  eq(helper('probe', { action = 'remove', path = 'Garage.boom' }).fail.code, 'not_found')
end

do -- probe: condition on the arguments
  helper('probe', { action = 'add', path = 'Garage.spawnVehicle', condition = 'args[1] == "zentorno"', maxHits = 10 })
  run({ resource = 'garage', code = 'Garage.spawnVehicle("adder"); Garage.spawnVehicle("zentorno", "Z"); Garage.spawnVehicle("adder")' })
  w:advance(100)
  local seen = {}
  for _, e in ipairs(probes('Garage.spawnVehicle')) do seen[#seen + 1] = e.data.args[1] end
  eq(seen[#seen], 'zentorno')
  eq(#seen, 5, 'only the matching call was added to the four before')
  eq(helper('probe', { action = 'add', path = 'Garage.spawnVehicle' }).fail.code, 'invalid_argument', 'already probed')
  eq(helper('probe', { action = 'add', path = 'Garage.nothing' }).fail.code, 'not_found')
  eq(helper('probe', { action = 'add', path = 'Garage.calls' }).fail.code, 'invalid_argument', 'not a function')
  eq(helper('probe', { action = 'add', path = 'Garage.stateless', condition = 'args[' }).fail.code, 'invalid_argument', 'bad condition')
  -- replaced by somebody else: the original is not put back over it
  local other = function() return 'other' end
  garage.env.Garage.spawnVehicle = other
  local removed = helper('probe', { action = 'remove', path = 'Garage.spawnVehicle' })
  eq(removed.restored, false)
  eq(garage.env.Garage.spawnVehicle, other)
end

do -- patch: new code, the same upvalues, reversible
  -- define the garage again: the probe test left a foreign function behind
  assert(load(GARAGE, '=garage', 't', garage.env))()
  local source = [[function(model, plate) spawned = spawned + 100; return spawned, 'patched:' .. model end]]
  local patched = helper('patch', { action = 'add', path = 'Garage.spawnVehicle', source = source })
  eq(patched.joined[1], 'spawned', 'the counter is shared with the old function')
  assert(patched.note:find('file on disk is unchanged', 1, true))
  local result = run({ resource = 'garage', code = 'return Garage.spawnVehicle("adder")' })
  eq(result.values[1], 100)
  eq(result.values[2], 'patched:adder')
  eq(helper('patch', { action = 'list' }).patches[1].path, 'Garage.spawnVehicle')
  eq(helper('patch', { action = 'add', path = 'Garage.spawnVehicle', source = source }).fail.code, 'invalid_argument', 'already patched')
  local undone = helper('patch', { action = 'remove', path = 'Garage.spawnVehicle' })
  eq(undone.restored, true)
  eq(run({ resource = 'garage', code = 'return (Garage.spawnVehicle("adder"))' }).values[1], 101, 'the original continues from the shared counter')
  eq(helper('patch', { action = 'add', path = 'Garage.spawnVehicle', source = 'not lua (' }).fail.code, 'invalid_argument')
  eq(helper('patch', { action = 'add', path = 'Garage.spawnVehicle', source = '42' }).fail.code, 'invalid_argument')
  eq(helper('patch', { action = 'add', path = 'Garage.calls', source = 'function() end' }).fail.code, 'invalid_argument')
  -- without debug.upvaluejoin the lost upvalues are named
  local join = debug.upvaluejoin
  debug.upvaluejoin = nil
  local lost = helper('patch', { action = 'add', path = 'Garage.spawnVehicle', source = source })
  debug.upvaluejoin = join
  eq(lost.lostUpvalues[1], 'spawned')
  helper('patch', { action = 'remove', path = 'Garage.spawnVehicle' })
  -- replaced since: left alone
  helper('patch', { action = 'add', path = 'Garage.stateless', source = 'function(a) return a end' })
  local other = function() return 'other' end
  garage.env.Garage.stateless = other
  eq(helper('patch', { action = 'remove', path = 'Garage.stateless' }).restored, false)
  eq(garage.env.Garage.stateless, other)
end

do -- inspect: values, functions with upvalues, own globals
  local info = helper('inspect', { path = 'Garage' })
  eq(info.type, 'table')
  local names = {}
  for _, item in ipairs(info.keys) do names[item.key] = item.type end
  eq(names.spawnVehicle, 'function')
  eq(names.calls, 'number')
  local fn = helper('inspect', { path = 'Garage.spawnVehicle' })
  eq(fn.kind, 'lua')
  eq(fn.params, 2)
  assert(fn.at:find('^garage:%d+$'), fn.at)
  local ups = {}
  for _, up in ipairs(fn.upvalues) do ups[up.name] = true end
  assert(ups.spawned and ups.Garage == nil)
  eq(helper('inspect', { path = 'Garage.calls' }).value >= 0, true)
  eq(helper('inspect', { path = 'Nope.x' }).fail.code, 'not_found')
  -- the native loader names the chunk of a native after it
  garage.env.GetSomething = assert(load('return 1', '@GetSomething.lua', 't'))
  local globals = helper('inspect', { globals = true, maxKeys = 500 })
  local found = {}
  for _, g in ipairs(globals.globals) do found[g.name] = g end
  assert(found.Garage and found.GlobalHelper, 'own globals are listed')
  assert(not found.GetSomething, 'natives are not own globals')
  assert(not found.print and not found.Wait and not found.__lugo_eval and not found.string, 'standard globals are not')
end

do -- stopping the companion undoes what it installed in other resources
  local original = garage.env.Garage.stateless
  helper('probe', { action = 'add', path = 'Garage.stateless' })
  assert(garage.env.Garage.stateless ~= original)
  server:stop()
  w:advance(100)
  eq(garage.env.Garage.stateless, original)
end

print('PASS')
