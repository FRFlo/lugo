-- HTTP front door, dispatch, console capture and event log of the server core.
local eq = Mock.eq
local TOKEN = string.rep('s', 40)

local function boot(opts)
  local w = Mock.new{ convars = { lugo_token = TOKEN } }
  local server, clients = w:startCompanion(opts or { players = { { id = 1, identifiers = { 'license:abc', 'ip:1.1.1.1' } } } })
  return w, server, clients
end

local function request(w, method, path, token, body, address)
  local headers = {}
  if token then headers.Authorization = 'Bearer ' .. token end
  if body then headers['Content-Length'] = tostring(#body) end
  return w:await(w:http({ method = method, path = '/lugo_companion' .. path, headers = headers, body = body, address = address }))
end

do -- authentication
  local w = boot()
  eq(request(w, 'GET', '/v1/events', nil).status, 401, 'no token')
  eq(request(w, 'GET', '/v1/events', 'wrong').status, 401, 'wrong token')
  eq(request(w, 'GET', '/v1/events', TOKEN .. 'x').status, 401, 'longer token')
  eq(request(w, 'GET', '/v1/events', TOKEN:sub(1, 39)).status, 401, 'prefix of the token')
  eq(request(w, 'GET', '/v1/events', string.rep('a', 5000)).status, 401, 'huge token')
  eq(request(w, 'GET', '/v1/events?waitMs=0', TOKEN).status, 200, 'right token')
  eq(request(w, 'GET', '/v1/nothing', TOKEN).status, 404, 'unknown path')
  eq(request(w, 'GET', '/v1/call', TOKEN).status, 405, 'wrong method')
  eq(request(w, 'GET', '/v1/events?waitMs=0', TOKEN).headers['X-Lugo-Companion'], '1', 'marker header')
end

do -- refused when the token is unusable
  for _, token in ipairs({ '', 'short', string.rep('x', 31), string.rep('x', 600) }) do
    local w = boot()
    w.convars.lugo_token = token
    local resp = request(w, 'GET', '/v1/events?waitMs=0', TOKEN)
    eq(resp.status, 503, 'token of length ' .. #token)
    eq(request(w, 'GET', '/v1/events?waitMs=0', token).status, 503, 'even with the very same token')
    assert(not resp.body:find(TOKEN, 1, true))
  end
end

do -- failed attempts are rate limited per address, with bounded memory
  local w = boot()
  for i = 1, 10 do eq(request(w, 'GET', '/v1/events', 'bad', nil, '10.0.0.1').status, 401) end
  eq(request(w, 'GET', '/v1/events?waitMs=0', TOKEN, nil, '10.0.0.1').status, 429, 'blocked even with the right token')
  eq(request(w, 'GET', '/v1/events?waitMs=0', TOKEN, nil, '10.0.0.2').status, 200, 'another address is fine')
  w:advance(61000)
  eq(request(w, 'GET', '/v1/events?waitMs=0', TOKEN, nil, '10.0.0.1').status, 200, 'window expired')
  for i = 1, 2000 do request(w, 'GET', '/v1/events', 'bad', nil, '9.9.' .. (i // 256) .. '.' .. (i % 256)) end
  eq(request(w, 'GET', '/v1/events?waitMs=0', TOKEN, nil, '10.0.0.3').status, 200, 'still serving after a flood of addresses')
end

local function call(w, body, token)
  local resp = request(w, 'POST', '/v1/call', token or TOKEN, body)
  return resp
end

do -- body checks
  local w, server = boot()
  local json = server.env.Lugo.json
  eq(call(w, 'not json').status, 400)
  eq(call(w, '{"id":1,"method":"x.y"}').status, 400, 'id must be a string')
  eq(call(w, '{"id":"a","method":"x y"}').status, 400, 'method charset')
  eq(call(w, '{"id":"a","method":"x.y","params":[1]}').status, 200, 'array params are accepted as table')
  eq(call(w, string.rep(' ', 300 * 1024)).status, 413, 'body limit')
  local resp = w:await(w:http({ method = 'POST', path = '/lugo_companion/v1/call', headers = { Authorization = 'Bearer ' .. TOKEN, ['Content-Length'] = '999999' }, body = '' }))
  eq(resp.status, 413, 'declared length limit')
  local answer = json.decode(call(w, '{"id":"a","method":"nope.nothing"}').body)
  eq(answer.ok, false)
  eq(answer.error.code, 'not_found')
end

do -- dispatch: results, failures, timeouts, cancellation
  local w, server = boot()
  local Lugo = server.env.Lugo
  local json = Lugo.json
  local Wait, vector3 = server.env.Wait, server.env.vector3
  local cancelled
  Lugo.method('t.ok', function(params) return { echo = params.v, n = 1 } end)
  Lugo.method('t.fail', function() Lugo.fail('not_found', 'no such thing') end)
  Lugo.method('t.boom', function() error('boom') end)
  Lugo.method('t.badcode', function() Lugo.fail('whatever', 'x') end)
  Lugo.method('t.check', function(params) return { n = Lugo.check.number(params, 'n', 1, 5), s = Lugo.check.string(params, 's', 'dflt') } end)
  Lugo.method('t.slow', function(params, ctx)
    for _ = 1, 100 do
      if ctx.cancelled() then cancelled = true return end
      Wait(100)
    end
    return {}
  end)
  Lugo.method('t.nothing', function() end)
  Lugo.method('t.ugly', function()
    local cyc = { name = 'c' }
    cyc.self = cyc
    return { fn = print, nan = 0 / 0, inf = math.huge, vec = vector3(1, 2.5, 3), cyc = cyc, bad = '\xff\xfe', empty = {}, list = { 1, nil, 3 }, big = string.rep('é', 100000) }
  end)
  local function run(method, params, extra)
    local body = json.encode({ id = 'i1', method = method, params = params, timeoutMs = extra })
    return json.decode(call(w, body).body)
  end
  eq(run('t.ok', { v = 'x' }).result, { echo = 'x', n = 1 })
  eq(run('t.ok', { v = 'x' }).id, 'i1')
  local failed = run('t.fail')
  eq(failed.error, { code = 'not_found', message = 'no such thing' })
  local boom = run('t.boom')
  eq(boom.error.code, 'failed')
  assert(boom.error.message:find('boom', 1, true), boom.error.message)
  eq(run('t.badcode').error.code, 'failed', 'unknown codes become failed')
  eq(run('t.check', { n = 3 }).result, { n = 3, s = 'dflt' })
  eq(run('t.check', { n = 30 }).error.code, 'invalid_argument')
  eq(run('t.check', {}).error.code, 'invalid_argument')
  eq(run('t.check', { n = 'x' }).error.code, 'invalid_argument')
  eq(run('t.nothing').result, {})
  local slow = run('t.slow', {}, 300)
  eq(slow.error.code, "timeout", slow.error.message)
  w:advance(500)
  eq(cancelled, true, 'the method sees the cancellation')
  local ugly = call(w, json.encode({ id = 'u', method = 't.ugly' }))
  eq(ugly.status, 200)
  assert(#ugly.body < 600000, 'strings are bounded')
  local decoded = assert(json.decode(ugly.body))
  local r = decoded.result
  eq(r.fn, '<function>')
  eq(r.nan, nil, 'NaN becomes null')
  eq(r.inf, nil)
  eq(r.vec, { x = 1, y = 2.5, z = 3 })
  eq(r.cyc.self, '<cycle>')
  eq(r.bad, '??', 'invalid UTF-8 is replaced')
  eq(r.list[3], 3)
end

do -- the encoder alone
  local w, server = boot()
  local json = server.env.Lugo.json
  eq(json.encode({}), '[]')
  eq(json.encode(json.object({})), '{}')
  eq(json.encode({ a = { b = { c = {} } } }), '{"a":{"b":{"c":[]}}}')
  eq(json.encode('a"\n\0'), '"a\\"\\n\\u0000"')
  eq(json.encode({ 1, 2.5, true }), '[1,2.5,true]')
  eq(json.encode(0.1 + 0.2), '0.3')
  eq(json.encode(2 ^ 53), '9.00719925474099e+15')
  local deep = {}
  local node = deep
  for _ = 1, 100 do node.n = {}; node = node.n end
  assert(json.encode(deep), 'deep tables do not crash')
  assert(not json.encode(string.rep('x', 3000), { maxBytes = 100 }), 'too large is reported')
  local v, err = json.decode('{"a":[1,null,3],"b":"\\u00e9\\ud83d\\ude00"}')
  eq(v.a[3], 3)
  eq(json.len(v.a), 3)
  eq(v.b, 'é😀')
  assert(select(2, json.decode('{"a":')) ~= nil)
  assert(select(2, json.decode('[1] x')) ~= nil)
  assert(select(2, json.decode(string.rep('[', 100) .. string.rep(']', 100))) ~= nil, 'depth limit')
end

local function poll(w, query)
  return w:http({ method = 'GET', path = '/lugo_companion/v1/events' .. query, headers = { Authorization = 'Bearer ' .. TOKEN } })
end

do -- event log and long poll
  local w, server = boot()
  local Lugo = server.env.Lugo
  local json = Lugo.json
  local first = json.decode(w:await(poll(w, '?cursor=0&waitMs=0')).body)
  eq(first.entries, {})
  eq(first.boot, Lugo.boot)
  local pending = poll(w, '?cursor=' .. first.cursor .. '&waitMs=20000')
  w:run()
  eq(pending.done, false, 'the poll waits')
  Lugo.record({ kind = 'log', text = 'hello', data = { a = 1 } })
  w:run()
  eq(pending.done, true, 'a new entry wakes the poll')
  local answer = json.decode(pending.body)
  eq(answer.entries[1].text, 'hello')
  eq(answer.entries[1].source, 'server')
  eq(answer.entries[1].data, { a = 1 })
  assert(answer.entries[1].at > 1e12, 'epoch milliseconds')
  eq(answer.cursor, first.cursor + 1)
  local idle = poll(w, '?cursor=' .. answer.cursor .. '&waitMs=100000')
  w:advance(24000)
  eq(idle.done, false)
  w:advance(2000)
  eq(idle.done, true, 'waitMs is clamped to 25s')
  eq(json.decode(idle.body).entries, {})
  -- at most 3 pollers: the oldest is answered when a fourth arrives
  local polls = {}
  for i = 1, 4 do polls[i] = poll(w, '?cursor=999999&waitMs=20000'); w:run() end
  eq(polls[1].done, true)
  eq(polls[4].done, false)
  eq(json.decode(polls[1].body).cursor, answer.cursor)
  -- cancelled polls do not linger
  polls[4].cancel()
  polls[3].cancel()
  polls[2].cancel()
  local status = w:call('companion.status').result
  eq(status.pollers, 0)
end

do -- overflow reports dropped
  local w, server = boot()
  local Lugo = server.env.Lugo
  local json = Lugo.json
  for i = 1, 2500 do Lugo.record({ kind = 'log', text = 'n' .. i }) end
  local answer = json.decode(w:await(poll(w, '?cursor=0&waitMs=0')).body)
  eq(answer.dropped, true)
  eq(#answer.entries, 500, 'a page is bounded')
  eq(answer.entries[1].text, 'n501')
  local rest = json.decode(w:await(poll(w, '?cursor=2400&waitMs=0')).body)
  eq(rest.dropped, false)
  eq(#rest.entries, 100)
end

do -- console capture, errors, no feedback loop
  local w, server = boot()
  local Lugo = server.env.Lugo
  local json = Lugo.json
  local garage = w:server('garage', Mock.resource(TMP_DIR, 'garage', { ['fxmanifest.lua'] = "server_script 'a.lua'", ['a.lua'] = '' }))
  w:print('script:garage', 'plain line\n')
  w:print('script:garage', '^1SCRIPT ERROR: @garage/server/main.lua:12: attempt to index a nil value\nstack\n')
  w:print('script:lugo_companion', 'something we printed\n')
  w:advance(300)
  local entries = json.decode(w:await(poll(w, '?cursor=0&waitMs=0')).body).entries
  eq(#entries, 2)
  eq(entries[1].kind, 'log')
  eq(entries[2].kind, 'error')
  eq(entries[2].resource, 'garage')
  eq(entries[2].file, 'garage/server/main.lua')
  eq(entries[2].line, 12)
  assert(not entries[2].text:find('%^1'), 'colour codes are stripped')
  -- a poller passing console=0 switches the capture off, errors are still kept
  w:await(poll(w, '?cursor=0&waitMs=0&console=0'))
  w:print('script:garage', 'noise\n')
  w:print('script:garage', 'SCRIPT ERROR: again\n')
  w:advance(300)
  eq(Lugo.errorSeq(), 2)
  local after = json.decode(w:await(poll(w, '?cursor=2&waitMs=0&console=0')).body).entries
  eq(#after, 0)
  eq(#Lugo.errorsSince(1), 1)
  -- flooding stays bounded
  w:await(poll(w, '?cursor=0&waitMs=0'))
  for i = 1, 5000 do w:print('script:garage', 'line ' .. i .. '\n') end
  w:advance(300)
  local last = json.decode(w:await(poll(w, '?cursor=2&waitMs=0')).body)
  assert(#last.entries <= 500)
end

do -- a script error inside the companion cannot loop through the console
  local w, server = boot()
  local Lugo = server.env.Lugo
  local print = server.env.print
  Lugo.method('t.print', function() print('hello from the companion') return {} end)
  w:call('t.print')
  w:advance(500)
  local n = #w.console
  w:advance(2000)
  eq(#w.console, n, 'no further console traffic')
end

do -- stop answers waiting pollers and pending client calls
  local w, server = boot()
  local json = server.env.Lugo.json
  local pending = poll(w, '?cursor=0&waitMs=20000')
  w:run()
  server:stop()
  eq(pending.done, true)
end

print('PASS')
