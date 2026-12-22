-- The opt-in full trace keeps the semantics of what it wraps.
local eq = Mock.eq
local TOKEN = string.rep('x', 40)

local w = Mock.new{ convars = { lugo_token = TOKEN } }
local server, clients = w:startCompanion{ players = { { id = 1, identifiers = { 'license:abc' } } } }
local json = server.env.Lugo.json

local MAIN = [[
  Log = {}
  AddEventHandler('t:sum', function(...) Log.args = table.pack(...); return 1 end)
  RegisterNetEvent('t:net', function(a) Log.net = { a = a, source = source } end)
  AddEventHandler('t:yield', function() Wait(200); Log.after = 'resumed' end)
  AddEventHandler('t:error', function() error('handler failed') end)
  RegisterCommand('tcmd', function(src, args, raw) Log.cmd = { src, args[1], raw } end)
  exports('twice', function(n) return n * 2, nil, 'last' end)
  exports('bad', function() error('export failed') end)
  Returned = table.pack(TriggerEvent('t:sum', 1, nil, 3, nil))
  if not IsDuplicityVersion() then
    Sent = { SendNUIMessage = pcall(SendNUIMessage, { type = 'open', n = 1 }) }
  end
]]

local function resource(name, withTrace)
  local manifest = (withTrace and "shared_script '@lugo_companion/trace.lua'\n" or '') .. "server_script 'main.lua'\nclient_script 'main.lua'\n"
  return Mock.resource(TMP_DIR, name, { ['fxmanifest.lua'] = manifest, ['main.lua'] = MAIN })
end

local function entries(cursor)
  local resp = w:await(w:http({ method = 'GET', path = '/lugo_companion/v1/events?cursor=' .. (cursor or 0) .. '&waitMs=0', headers = { Authorization = 'Bearer ' .. TOKEN } }))
  return json.decode(resp.body).entries
end

local function named(list, kind, name, extra)
  for _, e in ipairs(list) do
    if e.name == name and e.kind == kind and (not extra or extra(e)) then return e end
  end
end

w.resources.lugo_companion = 'started'
local plain = w:server('plain', resource('plain', false))
local traced = w:server('traced', resource('traced', true))
w:client(1, 'traced', w.dirs.traced)
-- the plain resource gets its own native for NUI on the client side only
plain:start()
traced:start()
local tc = w:client(1, 'traced2', resource('traced2', true))
tc:stub('SendNuiMessage', function() end)
tc:stub('RegisterNuiCallbackType', function() end)
tc:start()
w:advance(500)

local function compare(name)
  return { plain = plain.env[name], traced = traced.env[name] }
end

do -- same return values and same varargs, nils included
  eq(plain.env.Returned.n, traced.env.Returned.n, 'return arity')
end

do -- handlers see the same arguments and source, net events keep their net safety
  for _, rt in ipairs({ plain, traced }) do
    rt.env.TriggerEvent('t:sum', 1, nil, 3, nil)
    eq(rt.env.Log.args.n, 4)
    eq(rt.env.Log.args[3], 3)
    eq(rt.env.Log.args[2], nil)
  end
  local client = w.buses['client:1'].runtimes[1]
  client.env.TriggerServerEvent('t:net', 'x')
  w:advance(50)
  eq(traced.env.Log.net, { a = 'x', source = 1 })
  client.env.TriggerServerEvent('t:sum', 'denied')
  w:advance(50)
  assert(#w.rejected > 0, 'a non net event is still refused with the trace on')
end

do -- yields inside handlers still work
  traced.env.TriggerEvent('t:yield')
  eq(traced.env.Log.after, nil)
  w:advance(300)
  eq(traced.env.Log.after, 'resumed')
end

do -- exports and commands pass values through
  local a, b, c = traced.env.exports.traced:twice(21)
  eq(a, 42)
  eq(b, nil)
  eq(c, 'last')
  local ok, err = pcall(function() return traced.env.exports.traced:bad() end)
  eq(ok, false)
  assert(tostring(err):find('export failed', 1, true))
  w:execute('tcmd one')
  eq(traced.env.Log.cmd[2], 'one')
end

do -- errors still reach the engine untouched, and are traced with their stack
  local before = #w.console
  traced.env.TriggerEvent('t:error')
  plain.env.TriggerEvent('t:error')
  assert(w:consoleText():find('handler failed', 1, true), 'the engine saw the error')
  w:advance(1000)
  local list = entries()
  local e = named(list, 'error', 't:error')
  assert(e, 'the trace recorded the error')
  assert(e.text:find('handler failed', 1, true))
  assert(e.data.stack and #e.data.stack > 0, 'with a stack')
end

do -- records exist for sends, receptions, commands and exports
  w:advance(500)
  local list = entries()
  local send = named(list, 'event', 't:sum', function(e) return e.data.dir == 'send' and e.resource == 'traced' end)
  local recv = named(list, 'event', 't:sum', function(e) return e.data.dir == 'recv' and e.resource == 'traced' end)
  assert(send and recv, 'send and receive')
  eq(send.data.corr, recv.data.corr, 'a local send and its handler share a correlation id')
  assert(named(list, 'event', 'tcmd', function(e) return e.data.trace == 'command' end), 'command')
  assert(named(list, 'event', 'twice', function(e) return e.data.trace == 'export' end), 'export')
  local net = named(list, 'event', 't:net', function(e) return e.data.dir == 'recv' end)
  eq(net.data.source, '1')
  assert(not named(list, 'event', 't:sum', function(e) return e.resource == 'plain' end), 'untraced resources stay silent')
  assert(not named(list, 'event', 'lugo:trace'), 'the trace does not trace itself')
  eq(#w:call('event.trace_status').result.trace.resources, 1)
end

do -- the trace event cannot be raised from the network
  local client = w.buses['client:1'].runtimes[1]
  local before = #entries()
  client.env.TriggerServerEvent('lugo:trace', { { k = 'event', n = 'forged', r = 'x' } })
  w:advance(300)
  eq(#entries(), before)
  assert(#w.rejected > 0)
end

do -- the companion's own resource is never traced, and a stopped companion disables the trace
  w.resources.lugo_companion = 'stopped'
  local late = w:server('late', resource('late', true))
  late:start()
  eq(late.env.__lugo_trace, nil)
  w.resources.lugo_companion = 'started'
end

do -- sql wrapper keeps the calling convention
  local sqlRes = Mock.resource(TMP_DIR, 'sql', {
    ['fxmanifest.lua'] = "shared_script '@lugo_companion/trace.lua'\nserver_script 'lib.lua'\nserver_script 'use.lua'\n",
    ['lib.lua'] = [[
      MySQL = {}
      function MySQL.scalar(q, params, cb) if cb then cb(7) return end return 7 end
      MySQL.query = setmetatable({}, { __call = function(_, q, params, cb) cb({ { id = 1 } }) end })
      MySQL.query.await = function(q, params) return { { id = 1 }, { id = 2 } } end
    ]],
    ['use.lua'] = [[
      Rows = MySQL.query.await('SELECT * FROM t', {})
      MySQL.query('SELECT 1', {}, function(r) Cb = r end)
      Direct = MySQL.scalar('SELECT 2', {})
      AddEventHandler('noop', function() end)
    ]],
  })
  local rt = w:server('sql', sqlRes)
  rt:start()
  w:advance(500)
  eq(#rt.env.Rows, 2)
  eq(rt.env.Cb, { { id = 1 } })
  eq(rt.env.Direct, 7)
  local list = entries()
  local q = named(list, 'sql', 'query.await')
  assert(q, 'query.await recorded')
  eq(q.text, 'SELECT * FROM t')
  assert(named(list, 'sql', 'query'), 'callback style recorded')
end

do -- evaluation hook: only for lugo_companion, in the resource's own globals
  local results = {}
  traced.env.AddEventHandler('lugo:trace:eval:result', function(id, resourceName, ok, payload) results[id] = { resource = resourceName, ok = ok, payload = payload } end)
  server.env.TriggerEvent('lugo:trace:eval', 'r1', 'Log.after .. "!"', { resource = 'traced' })
  w:advance(50)
  -- the answer is a local event: collect it on the companion side
  local got
  server.env.AddEventHandler('lugo:trace:eval:result', function(id, resourceName, ok, payload) got = { id = id, resource = resourceName, ok = ok, payload = payload } end)
  server.env.TriggerEvent('lugo:trace:eval', 'r2', 'Log.after .. "!"', { resource = 'traced' })
  w:advance(50)
  eq(got.ok, true, got.payload and got.payload.message)
  eq(got.resource, 'traced')
  eq(got.payload[1], 'resumed!')
  server.env.TriggerEvent('lugo:trace:eval', 'r3', 'local x = 1; error("nope")', { resource = 'traced' })
  w:advance(50)
  eq(got.ok, false)
  assert(got.payload.message:find('nope', 1, true))
  assert(#got.payload.stack > 0)
  server.env.TriggerEvent('lugo:trace:eval', 'r4', 'this is not lua', { resource = 'traced' })
  w:advance(50)
  eq(got.ok, false)
  -- yields work
  server.env.TriggerEvent('lugo:trace:eval', 'r5', 'Wait(100) return 5', { resource = 'traced' })
  w:advance(300)
  eq(got.id, 'r5')
  eq(got.payload[1], 5)
  -- another resource asking is ignored
  got = nil
  plain.env.TriggerEvent('lugo:trace:eval', 'r6', '1', { resource = 'traced' })
  w:advance(50)
  eq(got, nil)
  -- and the network cannot ask
  local client = w.buses['client:1'].runtimes[1]
  client.env.TriggerServerEvent('lugo:trace:eval', 'r7', '1', { resource = 'traced' })
  w:advance(300)
  eq(got, nil)
end

print('PASS')
