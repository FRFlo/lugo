-- Client RPC, client entries and who may talk to the companion.
local eq = Mock.eq
local TOKEN = string.rep('c', 40)

local function boot()
  local w = Mock.new{ convars = { lugo_token = TOKEN } }
  local server, clients = w:startCompanion{ players = {
    { id = 1, identifiers = { 'license:abc', 'ip:1.1.1.1' } },
    { id = 2, identifiers = { 'license:other' } },
  }, clients = 'license:abc' }
  return w, server, clients
end

local function lastNet(w, name)
  for i = #w.netLog, 1, -1 do
    if w.netLog[i].name == name then return w.netLog[i] end
  end
end

local w, server, clients = boot()
local Lugo = server.env.Lugo
local json = Lugo.json
local c1 = clients[1]

do -- a client method answers
  local called
  c1.env.Lugo.method('t.hello', function(params, ctx) called = params; return { hi = params.who } end)
  local answer = w:call('t.hello', { who = 'you' }, { client = 'license:abc' })
  eq(answer.ok, true)
  eq(answer.result, { hi = 'you' })
  eq(called.who, 'you')
end

do -- failures of a client method keep their code
  c1.env.Lugo.method('t.fail', function() c1.env.Lugo.fail('not_found', 'no vehicle') end)
  c1.env.Lugo.method('t.boom', function() error('kaboom') end)
  local failed = w:call('t.fail', {}, { client = 'license:abc' })
  eq(failed.error, { code = 'not_found', message = 'no vehicle' })
  local boom = w:call('t.boom', {}, { client = 'license:abc' })
  eq(boom.error.code, 'failed')
  assert(boom.error.message:find('kaboom', 1, true))
  eq(w:call('t.unknown', {}, { client = 'license:abc' }).error.code, 'not_found')
end

do -- who may be called
  eq(w:call('companion.status', {}, { client = 'license:other' }).error.code, 'not_allowed', 'a connected player that is not declared')
  w.convars.lugo_clients = 'license:abc,license:ghost'
  eq(w:call('companion.status', {}, { client = 'license:ghost' }).error.code, 'unavailable', 'declared but not connected')
  eq(Lugo.source('license:abc'), 1)
  eq(Lugo.source('license:ghost'), nil)
  eq(Lugo.source('license:other'), nil)
  w.convars.lugo_clients = 'license:abc'
end

do -- the answer counts only from the player the call was sent to
  local slow = c1.env.Lugo
  slow.method('t.wait', function(params, ctx) c1.env.Wait(1000); return { done = true } end)
  local body = json.encode({ id = 'w', method = 't.wait', client = 'license:abc', timeoutMs = 5000 })
  local resp = w:http({ method = 'POST', path = '/lugo_companion/v1/call', headers = { Authorization = 'Bearer ' .. TOKEN }, body = body })
  w:advance(100)
  local sent = lastNet(w, 'lugo:call')
  local id = sent.args[1]
  local stranger = clients[2]
  stranger.env.TriggerServerEvent('lugo:result', id, true, '{"forged":true}')
  w:advance(50)
  eq(resp.done, false, 'a result from another player is ignored')
  -- an unknown id is ignored as well
  c1.env.TriggerServerEvent('lugo:result', 'nope', true, '{}')
  w:advance(50)
  eq(resp.done, false)
  w:advance(1500)
  eq(resp.done, true)
  eq(json.decode(resp.body).result, { done = true })
  -- the same id cannot be answered twice
  c1.env.TriggerServerEvent('lugo:result', id, true, '{"again":true}')
  w:advance(50)
end

do -- a client result that is not JSON is refused
  c1.env.Lugo.method('t.garbage', function() return {} end)
  local body = json.encode({ id = 'g', method = 't.garbage', client = 'license:abc', timeoutMs = 3000 })
  c1.env.TriggerServerEvent = c1.env.TriggerServerEvent
  local original = c1.env.TriggerLatentServerEvent
  local resp = w:http({ method = 'POST', path = '/lugo_companion/v1/call', headers = { Authorization = 'Bearer ' .. TOKEN }, body = body })
  w:run()
  local id = lastNet(w, 'lugo:call').args[1]
  -- the real client answers first; a second answer is already ignored, so
  -- test the validation with a fresh call whose real answer is held back.
  w:await(resp)
  c1.env.Lugo.method('t.hold', function() c1.env.Wait(2000); return {} end)
  local held = w:http({ method = 'POST', path = '/lugo_companion/v1/call', headers = { Authorization = 'Bearer ' .. TOKEN },
    body = json.encode({ id = 'h', method = 't.hold', client = 'license:abc', timeoutMs = 5000 }) })
  w:advance(100)
  c1.env.TriggerServerEvent('lugo:result', lastNet(w, 'lugo:call').args[1], true, '{not json')
  w:advance(50)
  eq(held.done, true)
  eq(json.decode(held.body).error.code, 'failed')
end

do -- timeouts cancel the client
  local cancelledSeen
  c1.env.Lugo.method('t.forever', function(params, ctx)
    for _ = 1, 100 do
      if ctx.cancelled() then cancelledSeen = true return end
      c1.env.Wait(100)
    end
  end)
  local answer = w:call('t.forever', {}, { client = 'license:abc', timeoutMs = 400 })
  eq(answer.error.code, 'timeout')
  w:advance(300)
  assert(lastNet(w, 'lugo:cancel'), 'the client is told to stop')
  eq(cancelledSeen, true)
end

do -- a player leaving fails the pending call
  c1.env.Lugo.method('t.long', function() c1.env.Wait(5000); return {} end)
  local resp = w:http({ method = 'POST', path = '/lugo_companion/v1/call', headers = { Authorization = 'Bearer ' .. TOKEN },
    body = json.encode({ id = 'l', method = 't.long', client = 'license:abc', timeoutMs = 20000 }) })
  w:advance(100)
  w:dropPlayer(1)
  w:advance(50)
  eq(resp.done, true)
  eq(json.decode(resp.body).error.code, 'unavailable')
  w:addPlayer(1, { 'license:abc' })
  local back = w:client(1, 'lugo_companion', RESOURCE_DIR)
  back:start()
  clients[1] = back
  c1 = back
end

do -- large answers travel as latent events
  c1.env.Lugo.method('t.big', function() return { text = string.rep('x', 20000) } end)
  local answer = w:call('t.big', {}, { client = 'license:abc', timeoutMs = 20000 })
  eq(#answer.result.text, 20000)
  eq(lastNet(w, 'lugo:result').latent, true)
  c1.env.Lugo.method('t.small', function() return { text = 'x' } end)
  w:call('t.small', {}, { client = 'license:abc' })
  eq(lastNet(w, 'lugo:result').latent, false)
end

do -- the client only obeys the server, not another script on the machine
  local called = false
  c1.env.Lugo.method('t.local', function() called = true return {} end)
  c1.env.TriggerEvent('lugo:call', 'x', 't.local', {}, 1000)
  w:advance(100)
  eq(called, false)
end

do -- client entries
  local json = server.env.Lugo.json
  local function entries()
    local resp = w:await(w:http({ method = 'GET', path = '/lugo_companion/v1/events?cursor=0&waitMs=0', headers = { Authorization = 'Bearer ' .. TOKEN } }))
    return json.decode(resp.body).entries
  end
  local before = #entries()
  c1.env.Lugo.record({ kind = 'log', text = 'from the client', name = 'x', data = { a = 1 } })
  w:advance(500)
  local list = entries()
  eq(#list, before + 1)
  local e = list[#list]
  eq(e.source, 'client')
  eq(e.client, 'license:abc')
  eq(e.text, 'from the client')
  eq(e.data, { a = 1 })
  -- an undeclared player is ignored, and so is a forged batch
  clients[2].env.TriggerServerEvent('lugo:entries', { { kind = 'log', text = 'intruder' } })
  c1.env.TriggerServerEvent('lugo:entries', { { kind = 'BAD KIND', text = 'x' }, { kind = 'log', text = 'ok', data = '{broken' }, 'junk', { kind = 'log', text = string.rep('z', 10000) } })
  w:advance(500)
  list = entries()
  eq(#list, before + 3)
  eq(list[#list - 1].text, 'ok')
  eq(list[#list - 1].data, nil, 'invalid data is dropped')
  eq(#list[#list].text, 4096, 'text is bounded')
  -- rate limit
  for i = 1, 60 do c1.env.TriggerServerEvent('lugo:entries', { { kind = 'log', text = 'flood' .. i } }) end
  w:advance(500)
  assert(#entries() < before + 3 + 30, 'a flood is cut')
end

do -- a dense trace stays far below the 128 KiB/s at which the server drops a player
  w:advance(5000)
  local from = #w.netLog
  for i = 1, 300 do c1.env.Lugo.record({ kind = 'event', name = 'dense', text = string.rep('x', 6000) }) end
  w:advance(1000)
  local bytes, batches = 0, 0
  for i = from + 1, #w.netLog do
    if w.netLog[i].name == 'lugo:entries' then
      batches = batches + 1
      for _, e in ipairs(w.netLog[i].args[1]) do bytes = bytes + #(e.text or '') end
    end
  end
  assert(batches > 0 and bytes > 0, 'nothing was sent')
  assert(bytes <= 64 * 1024, 'sent ' .. bytes .. ' bytes in one second')
end

print('PASS')
