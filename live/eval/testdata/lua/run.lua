-- The eval engine under real Lua 5.4: expressions and chunks, sessions, varargs,
-- errors, print capture, Wait, aborting a runaway loop and the shape of values.
local eq = Mock.eq
local EVAL = RESOURCE_DIR .. '/../../eval'

local function slurp(name)
  local f = assert(io.open(EVAL .. '/' .. name, 'rb'))
  local text = f:read('a')
  f:close()
  return text
end
local ENGINE = slurp('engine.lua')

local w = Mock.new{ convars = { lugo_token = string.rep('t', 40) } }
local server, clients = w:startCompanion{ players = { { id = 1, identifiers = { 'license:abc' } } } }
local json = server.env.Lugo.json

-- call mimics Go: no engine first, the engine after engine_missing.
local function call(params, opts)
  params.version = 1
  local answer = w:call('eval.run', params, opts)
  if answer.error and answer.error.message == 'engine_missing' then
    params.engine = ENGINE
    answer = w:call('eval.run', params, opts)
  end
  return answer
end

local function run(params, opts)
  local answer = call(params, opts)
  assert(answer.ok, 'call failed: ' .. tostring(answer.error and answer.error.code) .. ' ' .. tostring(answer.error and answer.error.message))
  return answer.result
end

local function values(result)
  local list = {}
  for i = 1, json.len(result.values) do list[i] = result.values[i] end
  return list, json.len(result.values)
end

do -- the engine is requested once, then kept
  local answer = w:call('eval.run', { code = '1', version = 1 })
  eq(answer.ok, false)
  eq(answer.error.code, 'not_found')
  eq(answer.error.message, 'engine_missing')
  local result = run({ code = '1 + 2' })
  eq(result.ok, true)
  eq(result.values[1], 3)
  eq(w:call('eval.run', { code = '1', version = 1 }).ok, true, 'cached engine')
  eq(w:call('eval.run', { code = '1', version = 99 }).error.message, 'engine_missing', 'another version is not served')
end

do -- expression first, then chunk
  eq(run({ code = '1 + 2' }).values[1], 3)
  eq(run({ code = 'local a = 4; return a * 2' }).values[1], 8)
  local result = run({ code = 'x = 1' })
  eq(result.count, 0)
  eq(json.len(result.values), 0)
  eq(run({ code = '"a", nil, "c"' }).count, 3)
  eq(run({ code = 'return' }).count, 0)
end

do -- varargs keep their nils
  local result2 = run({ code = 'return select("#", ...), ...', args = json.raw('[1,null,3,null]') })
  local list, n = values(result2)
  eq(n, 5)
  eq(list[1], 4)
  eq(list[2], 1)
  eq(list[3], nil)
  eq(list[4], 3)
  eq(list[5], nil)
end

do -- sessions: globals persist, locals do not, no session leaves nothing behind
  eq(run({ code = 'counter = (counter or 0) + 1; return counter', session = 's' }).values[1], 1)
  eq(run({ code = 'counter = (counter or 0) + 1; return counter', session = 's' }).values[1], 2)
  eq(run({ code = 'counter = (counter or 0) + 1; return counter' }).values[1], 1, 'no session, no memory')
  eq(run({ code = 'counter = (counter or 0) + 1; return counter', session = 'other' }).values[1], 1, 'sessions are separate')
  run({ code = 'local hidden = 5', session = 's' })
  eq(run({ code = 'return hidden', session = 's' }).values[1], nil, 'locals do not persist')
  run({ code = 'function twice(n) return n * 2 end', session = 's' })
  eq(run({ code = 'twice(21)', session = 's' }).values[1], 42, 'functions persist')
  eq(run({ code = 'counter', session = 's', reset = true }).values[1], nil, 'reset clears the session')
  -- reading falls back to the real globals, writing needs _G
  server.env.RealGlobal = 'real'
  eq(run({ code = 'RealGlobal', session = 's' }).values[1], 'real')
  run({ code = '_G.Written = 7' })
  eq(server.env.Written, 7)
  eq(run({ code = 'Written' }).values[1], 7)
  for i = 1, 16 do run({ code = '1', session = 'many' .. i }) end
  local failed = run({ code = '1', session = 'one-too-many' })
  eq(failed.ok, false)
  assert(failed.error.message:find('too many sessions', 1, true))
  eq(call({ code = '1', session = 'bad name!' }).error.code, 'invalid_argument')
end

do -- runtime errors carry message, line and stack
  local result = run({ code = 'local t = nil\nlocal x = 1\nreturn t.field' })
  eq(result.ok, false)
  eq(result.error.kind, 'runtime')
  eq(result.error.line, 3)
  eq(result.error.at, 'eval:3')
  assert(result.error.message:find('attempt to index a nil value', 1, true), result.error.message)
  assert(result.error.stack:find('eval:3', 1, true), result.error.stack)
  assert(not result.error.stack:find('xpcall', 1, true), 'the stack stops at the evaluation')
  local nested = run({ code = 'local function inner() error("deep") end\nlocal function outer() inner() end\nouter()' })
  eq(nested.error.line, 1)
  assert(nested.error.stack:find('outer', 1, true) and nested.error.stack:find('inner', 1, true), nested.error.stack)
  local value = run({ code = 'error({ code = 5 })' })
  eq(value.error.value.code, 5)
  eq(run({ code = 'error("plain", 0)' }).error.message, 'plain')
end

do -- compile errors say where
  local result = run({ code = 'local a = 1\nreturn +' })
  eq(result.ok, false)
  eq(result.error.kind, 'compile')
  eq(result.error.line, 2)
  local file = run({ code = 'return ((', chunk = '@garage/server/main.lua', file = true })
  eq(file.error.kind, 'compile')
  eq(file.error.at, 'garage/server/main.lua:1')
  eq(file.error.line, 1)
  local longName = '@' .. string.rep('d/', 40) .. 'main.lua'
  local long = run({ code = 'error("x")', chunk = longName, file = true })
  eq(long.error.line, 1, 'a shortened chunk name still maps back')
end

do -- print is captured, with the real console left alone
  local before = #w.console
  local result = run({ code = 'print("a", 1, nil, true)\nprint()\nreturn "done"' })
  eq(result.output, 'a\t1\tnil\ttrue\n')
  eq(result.values[1], 'done')
  eq(#w.console, before, 'nothing reached the console')
  local flood = run({ code = 'for i = 1, 2000 do print(i) end' })
  eq(flood.outputTruncated, true)
  -- a callback that prints after the call ended goes to the console
  run({ code = 'later = function() print("from the callback") end', session = 'cb' })
  run({ code = 'x = later', session = 'cb' })
  w:advance(10)
end

do -- Wait, threads and exports work: the code runs in a scheduler thread
  local result = run({ code = 'local start = GetGameTimer(); Wait(250); return GetGameTimer() - start >= 250' })
  eq(result.values[1], true)
  eq(result.ok, true)
  assert(result.durationMs >= 250)
  server.env.exports('ping', function(a, b) return a + b, nil end)
  local exported = run({ code = 'return exports.lugo_companion:ping(1, 2)' })
  eq(exported.ok, true, tostring(exported.error and exported.error.message))
  eq(exported.values[1], 3)
end

do -- timeout while waiting: reported, and the code is stopped when it wakes up
  local result = run({ code = 'Wait(5000); reached = true', timeoutMs = 300 })
  eq(result.ok, false)
  eq(result.error.kind, 'timeout')
  w:advance(6000)
  eq(server.env.reached, nil, 'the late code did not run on')
  eq(#w.console == 0 and 0 or select(2, w:consoleText():gsub('SCRIPT ERROR', '')), 0, 'no script error was reported')
end

do -- a loop that never waits is aborted by the count hook
  local real = server.env.GetGameTimer
  local ticks = 0
  server.env.GetGameTimer = function() ticks = ticks + 1; return real() + ticks end
  local result = run({ code = 'while true do end', timeoutMs = 200 })
  eq(result.ok, false)
  eq(result.error.kind, 'aborted')
  assert(result.error.message:find('without waiting', 1, true), result.error.message)
  -- Only an error can stop a loop, so a pcall inside it may catch the abort once;
  -- the code then simply goes on and ends by itself.
  local caught = run({ code = 'local ok, err = pcall(function() while true do end end) return ok, err', timeoutMs = 200 })
  eq(caught.values[1], false)
  assert(caught.values[2]:find('aborted', 1, true))
  server.env.GetGameTimer = real
end

do -- values: vectors, functions, entities, cycles, depth, size
  local v = run({ code = 'return vector3(1.5, 2, 3)' })
  eq(v.values[1].x, 1.5)
  local f = run({ code = 'return function() end, string.format' })
  assert(f.values[1]:find('^function: eval:%d+$'), f.values[1])
  eq(f.values[2], 'function: builtin')
  local cyc = run({ code = 'local t = { name = "a" }; t.self = t; return t' })
  eq(cyc.values[1].self, '<cycle>')
  local deep = run({ code = 'return { a = { b = { c = { d = { e = { f = { g = 1 } } } } } } }' })
  assert(deep.values[1].a.b.c.d.e.f:find('table', 1, true))
  local list = run({ code = 'local t = {} for i = 1, 500 do t[i] = i end return t' })
  eq(json.len(list.values[1]), 101, '100 items and a marker')
  assert(list.values[1][101]:find('400 more', 1, true))
  local huge = run({ code = 'local t = {} for i = 1, 60 do t[i] = string.rep("x", 3000) end return t' })
  eq(huge.truncated, true)
  local nan = run({ code = 'return 0/0, 1/0, -1/0, 2^53, 10 // 3, 7 / 2' })
  eq(nan.values[1], 'nan')
  eq(nan.values[2], 'inf')
  eq(nan.values[3], '-inf')
  eq(nan.values[5], 3)
  eq(nan.values[6], 3.5)
  eq(run({ code = 'return coroutine.create(function() end)' }).values[1], 'thread: suspended')
  eq(run({ code = 'return "bad \255 bytes"' }).values[1], 'bad ? bytes')
  local many = run({ code = 'return 1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19,20,21,22,23,24,25,26,27,28,29,30,31,32,33,34' })
  eq(many.count, 34)
  eq(json.len(many.values), 32)
  eq(many.truncated, true)
  server.env.DoesEntityExist = function(n) return n == 4242 end
  server.env.GetEntityType = function() return 2 end
  server.env.GetEntityModel = function() return 1234 end
  server.env.GetEntityCoords = function() return server.env.vector3(1, 2, 3) end
  local entity = run({ code = 'return 4242, { car = 4242 }, 7' })
  eq(entity.values[1], 4242, 'the value itself is unchanged')
  eq(#entity.entities, 2)
  eq(entity.entities[1].path, 'values[0]')
  eq(entity.entities[1].type, 'vehicle')
  eq(entity.entities[1].model, 1234)
  eq(entity.entities[2].path, 'values[1].car')
end

do -- parameter checks come back as invalid_argument
  eq(call({}).error.code, 'invalid_argument')
  eq(call({ code = 'x', timeoutMs = 5 }).error.code, 'invalid_argument')
end

print('PASS')
