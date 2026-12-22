-- Resource, event, export and command methods.
local eq = Mock.eq
local TOKEN = string.rep('m', 40)

local w = Mock.new{ convars = { lugo_token = TOKEN } }
local server, clients = w:startCompanion{ players = { { id = 1, identifiers = { 'license:abc' } } } }
local c1 = clients[1]
local Lugo = server.env.Lugo
local json = Lugo.json
local ID = 'license:abc'

-- A real resource on both sides.
local dir = Mock.resource(TMP_DIR, 'garage', {
  ['fxmanifest.lua'] = "fx_version 'cerulean'\nversion '2'\nserver_script 'server.lua'\nclient_script 'client.lua'\n",
  ['server.lua'] = [[
    RegisterNetEvent('garage:buy', function(item) GotBuy = { item = item, source = source } end)
    AddEventHandler('garage:local', function(a, b) GotLocal = { a = a, b = b } end)
    exports('double', function(n) return n * 2, 'extra' end)
    exports('boom', function() error('export exploded') end)
    exports('nothing', function() end)
  ]],
  ['client.lua'] = [[
    RegisterNetEvent('garage:notify', function(msg) Notified = msg end)
    exports('where', function() return 'client side' end)
  ]],
})
local garage = w:server('garage', dir)
w:manage(garage)
local garageClient = w:client(1, 'garage', dir)
garage:start()
garageClient:start()
w:advance(10)

do -- resource.list
  local r = w:call('resource.list', { contains = 'gar' }).result
  eq(#r.resources, 1)
  eq(r.resources[1].name, 'garage')
  eq(r.resources[1].state, 'started')
  eq(r.resources[1].version, '2')
  eq(w:call('resource.list', { limit = 1 }).result.next, 1)
  eq(#w:call('resource.list', { state = 'stopped' }).result.resources, 0)
  eq(w:call('resource.list', { limit = 0 }).error.code, 'invalid_argument')
end

do -- stop, start, restart are confirmed
  local r = w:call('resource.stop', { name = 'garage' }).result
  eq(r.state, 'stopped')
  eq(r.confirmed, true)
  r = w:call('resource.start', { name = 'garage' }).result
  eq(r.state, 'started')
  eq(r.confirmed, true)
  r = w:call('resource.restart', { name = 'garage' }).result
  eq(r.confirmed, true, 'a restart is proven by a new start event')
  eq(r.previousState, 'started')
  r = w:call('resource.ensure', { name = 'garage' }).result
  eq(r.confirmed, true)
  eq(w:call('resource.start', { name = 'nope' }).error.code, 'not_found')
  eq(w:call('resource.start', { name = 'bad name; quit' }).error.code, 'invalid_argument')
  eq(w:call('resource.stop', { name = 'lugo_companion' }).error.code, 'not_allowed')
end

do -- a resource that fails to start is not reported as started, errors are returned
  local broken = Mock.resource(TMP_DIR, 'broken', {
    ['fxmanifest.lua'] = "server_script 'main.lua'",
    ['main.lua'] = "local t = nil\nprint(t.x)",
  })
  local rt = w:server('broken', broken)
  w:manage(rt)
  w.hooks.beforeStart = function() end
  -- the mock raises load errors to the caller: make the start fail softly
  local failing = rt.start
  rt.start = nil
  w.resources.broken = 'stopped'
  w.hooks.command = function(command)
    if command == 'ensure broken' then
      w:print('script:broken', '^1SCRIPT ERROR: @broken/main.lua:2: attempt to index a nil value (local \'t\')^7\n')
      w.resources.broken = 'stopped'
      return true
    end
  end
  local r = w:call('resource.ensure', { name = 'broken' }).result
  eq(r.confirmed, false)
  eq(r.state, 'stopped')
  eq(#r.errors, 1)
  eq(r.errors[1].resource, 'broken')
  w.hooks.command = nil
end

do -- refresh reports additions
  w.hooks.refresh = function() w.resources.fresh = 'stopped' end
  local r = w:call('resource.refresh').result
  eq(r.added, { 'fresh' })
  eq(r.removed, {})
  w.hooks.refresh = nil
end

do -- restarting the companion answers first, then comes back with a new boot
  local before = w:call('companion.status').result.boot
  local r = w:call('resource.restart', { name = 'lugo_companion' }).result
  eq(r.restarting, true)
  eq(r.boot, before)
  w:advance(1000)
  local after = w:call('companion.status').result.boot
  assert(after ~= before, 'new boot id')
  server = w.serverRuntimes.lugo_companion
  Lugo = server.env.Lugo
  json = Lugo.json
end

do -- events
  garage = w.serverRuntimes.garage
  local r = w:call('event.trigger', { direction = 'server', name = 'garage:local', args = { 1, json.object({ x = 2 }) } }).result
  eq(r.triggered, true)
  eq(garage.env.GotLocal.a, 1)
  eq(garage.env.GotLocal.b.x, 2)
  w:call('event.trigger', { direction = 'server', name = 'garage:local', args = json.decode('[null,"b"]') })
  eq(garage.env.GotLocal.a, nil)
  eq(garage.env.GotLocal.b, 'b')
  eq(w:call('event.trigger', { direction = 'server_to_client', name = 'garage:notify', args = { 'hello' }, identifier = ID }).result.triggered, true)
  w:advance(50)
  eq(garageClient.env.Notified, 'hello')
  eq(w:call('event.trigger', { direction = 'client_to_server', name = 'garage:buy', args = { 'car' } }, { client = ID }).result.triggered, true)
  w:advance(50)
  eq(garage.env.GotBuy, { item = 'car', source = 1 })
  eq(w:call('event.trigger', { direction = 'client', name = 'garage:notify', args = { 'local' } }, { client = ID }).result.triggered, true)
  eq(garageClient.env.Notified, 'local')
  eq(w:call('event.trigger', { direction = 'server', name = 'lugo:result' }).error.code, 'not_allowed')
  eq(w:call('event.trigger', { direction = 'client', name = 'x' }).error.code, 'invalid_argument')
  eq(w:call('event.trigger', { direction = 'server_to_client', name = 'x', identifier = 'license:nobody' }).error.code, 'unavailable')
end

do -- listening records receptions, including net ones
  local function entries()
    local resp = w:await(w:http({ method = 'GET', path = '/lugo_companion/v1/events?cursor=0&waitMs=0', headers = { Authorization = 'Bearer ' .. TOKEN } }))
    return json.decode(resp.body).entries
  end
  local r = w:call('event.listen', { names = { 'garage:reply', 'garage:seen' }, ttlSec = 5 })
  eq(#r.result.listening, 2)
  eq(w:call('event.listen', { names = { 'lugo:x' } }).error.code, 'invalid_argument')
  eq(w:call('event.listen', { names = {} }).error.code, 'invalid_argument')
  w:call('event.listen', { names = { 'garage:reply' } }, { client = ID })
  garageClient.env.TriggerServerEvent('garage:reply', 'ok', 42)
  garage.env.TriggerEvent('garage:seen', { 'a' })
  w:advance(300)
  local list = entries()
  local netEntry, localEntry
  for _, e in ipairs(list) do
    if e.name == 'garage:reply' then netEntry = e end
    if e.name == 'garage:seen' then localEntry = e end
  end
  eq(netEntry.kind, 'event')
  eq(netEntry.data.source, 1)
  eq(netEntry.data.args, { 'ok', 42 })
  eq(localEntry.data.source, nil)
  -- a client side reception is reported with the client
  garage.env.TriggerClientEvent('garage:reply', 1, 'to client')
  w:advance(300)
  local seen
  for _, e in ipairs(entries()) do if e.source == 'client' and e.name == 'garage:reply' then seen = e end end
  eq(seen.client, ID)
  -- the listener expires
  eq(#w:call('event.trace_status').result.listeners, 2)
  w:advance(6000)
  eq(#w:call('event.trace_status').result.listeners, 0)
  -- listening does not make anything else reachable from the network
  eq(#w.rejected, 0)
end

do -- exports
  local r = w:call('export.call', { resource = 'garage', export = 'double', args = { 21 } }).result
  eq(r.values, { 42, 'extra' })
  eq(r.count, 2)
  eq(w:call('export.call', { resource = 'garage', export = 'nothing' }).result.count, 0)
  local boom = w:call('export.call', { resource = 'garage', export = 'boom' })
  eq(boom.error.code, 'failed')
  assert(boom.error.message:find('export exploded', 1, true))
  eq(w:call('export.call', { resource = 'garage', export = 'missing' }).error.code, 'not_found')
  eq(w:call('export.call', { resource = 'nope', export = 'x' }).error.code, 'not_found')
  eq(w:call('export.call', { resource = 'garage', export = 'where' }, { client = ID }).result.values, { 'client side' })
end

do -- commands
  eq(w:call('server.command', { command = 'say hi' }).result.submitted, true)
  eq(w.commandLog[#w.commandLog], 'say hi')
  eq(w:call('server.command', { command = 'a\nb' }).error.code, 'invalid_argument')
  eq(w:call('command.run', { command = 'help' }, { client = ID }).result.submitted, true)
  eq(w:call('command.run', { command = '' }, { client = ID }).error.code, 'invalid_argument')
end

do -- lugo_players tells the console, and only the console, who is connected
  w.commands.lugo_players.fn(1, {}, 'lugo_players')
  w:run()
  eq(w:consoleText():find('lugo_players', 1, true), nil)
  w.commands.lugo_players.fn(0, {}, 'lugo_players')
  w:run()
  local line = w:consoleText():match('lugo_players: ([^\n]+)')
  local player = json.decode(line)
  eq(player.identifier, 'license:abc')
  eq(player.name, 'player 1')
end

print('PASS')
