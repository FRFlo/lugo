-- Lugo companion: server core. HTTP endpoint, dispatch, client RPC, event log.
-- The HTTP port is public: every path below is authenticated before anything
-- else is looked at.

local Lugo = Lugo
local json = Lugo.json
local format = string.format

local MAX_BODY = 256 * 1024
local MAX_RESULT = 512 * 1024
local MAX_INFLIGHT = 32
local MAX_POLLERS = 3
local MAX_WAIT_MS = 25000
local RING = 2000
local POLL_LIMIT = 500
local MIN_TOKEN, MAX_TOKEN = 32, 512

math.randomseed(os.time() + GetGameTimer())
local epochBase = os.time() * 1000 - GetGameTimer()

local function randomId()
  return format('%08x%08x%08x', math.random(0, 0x7fffffff), math.random(0, 0x7fffffff), math.random(0, 0x7fffffff))
end

Lugo.boot = randomId()
local bootedAt = GetGameTimer()

-- Declared clients ---------------------------------------------------------------

local function declared()
  local set = {}
  for item in GetConvar('lugo_clients', ''):gmatch('[^,]+') do
    local identifier = item:match('^%s*(.-)%s*$')
    if identifier ~= '' then set[identifier] = true end
  end
  return set
end

local function identifiersOf(player)
  local ok, list = pcall(GetPlayerIdentifiers, tostring(player))
  return ok and type(list) == 'table' and list or {}
end

-- Lugo.source returns the player id of a declared, connected client, or nil.
function Lugo.source(identifier)
  if not declared()[identifier] then return nil end
  for _, player in ipairs(GetPlayers()) do
    for _, candidate in ipairs(identifiersOf(player)) do
      if candidate == identifier then return tonumber(player) end
    end
  end
  return nil
end

-- declaredIdentifier returns the declared identifier of a player, or nil.
local function declaredIdentifier(player)
  local set = declared()
  for _, candidate in ipairs(identifiersOf(player)) do
    if set[candidate] then return candidate end
  end
  return nil
end

-- Event log ---------------------------------------------------------------------

local ring, head = {}, 0
local pollers = {}

local function trim(value, limit)
  if type(value) ~= 'string' then return nil end
  return #value > limit and value:sub(1, limit) or value
end

-- Lugo.record appends one observation. Text and data come from the game and
-- are data for the reader, never instructions.
function Lugo.record(entry)
  if type(entry) ~= 'table' or type(entry.kind) ~= 'string' then return end
  head = head + 1
  local data
  if entry.data ~= nil then
    local text = json.encode(entry.data, { maxBytes = 8192, maxDepth = 6, maxItems = 100, maxString = 2048 })
    data = text and json.raw(text) or nil
  end
  ring[(head - 1) % RING + 1] = {
    seq = head,
    at = epochBase + GetGameTimer(),
    source = entry.source or 'server',
    kind = trim(entry.kind, 32),
    client = trim(entry.client, 128),
    resource = trim(entry.resource, 64),
    name = trim(entry.name, 256),
    text = trim(entry.text, 4096),
    file = trim(entry.file, 256),
    line = type(entry.line) == 'number' and entry.line or nil,
    data = data,
  }
  Lugo.wakePollers()
end

local function respondPoll(poller)
  if poller.done then return end
  poller.done = true
  local oldest = head > RING and head - RING + 1 or 1
  local from = poller.cursor + 1
  local dropped = head > 0 and from < oldest
  if from < oldest then from = oldest end
  local entries, last = {}, poller.cursor
  if poller.cursor > head then last = head end
  for seq = from, head do
    if #entries >= POLL_LIMIT then break end
    local e = ring[(seq - 1) % RING + 1]
    entries[#entries + 1] = { at = e.at, source = e.source, kind = e.kind, client = e.client, resource = e.resource, name = e.name, text = e.text, file = e.file, line = e.line, data = e.data }
    last = seq
  end
  if dropped and #entries == 0 then last = head end
  poller.respond(200, { cursor = last, boot = Lugo.boot, dropped = dropped, entries = entries })
end

function Lugo.wakePollers()
  for i = #pollers, 1, -1 do
    local poller = pollers[i]
    if head > poller.cursor then
      table.remove(pollers, i)
      respondPoll(poller)
    end
  end
end

-- Script errors are kept apart from the ring: resource operations report the
-- ones that appeared while they ran, whether or not console capture is on.
local errors, errorSeq = {}, 0

function Lugo.errorSeq() return errorSeq end

function Lugo.errorsSince(seq)
  local list = {}
  for _, e in ipairs(errors) do
    if e.seq > seq then list[#list + 1] = { resource = e.resource, text = e.text } end
  end
  return list
end

-- Console capture -----------------------------------------------------------------

local consoleWanted = true
local consoleQueue, consoleDropped = {}, 0

local function strip(text) return (text:gsub('%^%d', '')) end

local ERROR_MARKS = { 'SCRIPT ERROR', 'Error parsing script', "Couldn't ", 'Failed to load script' }

local function looksLikeError(text)
  for _, mark in ipairs(ERROR_MARKS) do
    if text:find(mark, 1, true) then return true end
  end
  return false
end

RegisterConsoleListener(function(channel, message)
  -- Never read what this resource prints: it would feed on itself.
  local ok = pcall(function()
    if type(message) ~= 'string' or channel == 'script:' .. Lugo.resource then return end
    local text = strip(message)
    local isError = looksLikeError(text)
    if not consoleWanted and not isError then return end
    if #consoleQueue >= 500 then
      consoleDropped = consoleDropped + 1
      return
    end
    consoleQueue[#consoleQueue + 1] = { channel = tostring(channel), text = text, isError = isError }
  end)
  return ok
end)

local function flushConsole()
  if #consoleQueue == 0 then return end
  local queue = consoleQueue
  consoleQueue = {}
  for _, item in ipairs(queue) do
    local text = item.text:gsub('%s+$', '')
    if text ~= '' then
      local resource = item.channel:match('^script:(.+)$')
      local file, line = text:match('@?([%w_%-%.%[%]]+/[%w_%-%./%[%]]-%.lua):(%d+)')
      resource = resource or (file and file:match('^([^/]+)/')) or nil
      if item.isError then
        errorSeq = errorSeq + 1
        errors[#errors + 1] = { seq = errorSeq, resource = resource, text = trim(text, 1024) }
        if #errors > 100 then table.remove(errors, 1) end
      end
      if consoleWanted then
        Lugo.record({ kind = item.isError and 'error' or 'log', resource = resource, text = text, file = file, line = tonumber(line) })
      end
    end
  end
  if consoleDropped > 0 then
    Lugo.record({ kind = 'log', text = format('companion console buffer overflowed: %d lines lost', consoleDropped) })
    consoleDropped = 0
  end
end

CreateThread(function()
  while true do
    Wait(100)
    flushConsole()
  end
end)

-- HTTP ----------------------------------------------------------------------------

local CODES = {
  not_configured = true, not_allowed = true, invalid_argument = true, unavailable = true, timeout = true,
  not_found = true, stopped = true, failed = true, unsupported = true,
}

local failures, failureCount = {}, 0
local FAIL_MAX, FAIL_WINDOW, FAIL_CAP = 10, 60000, 256

local function evictFailures(now)
  local oldest, oldestAddr
  for address, f in pairs(failures) do
    if now - f.first >= FAIL_WINDOW then
      failures[address] = nil
      failureCount = failureCount - 1
    elseif not oldest or f.first < oldest then
      oldest, oldestAddr = f.first, address
    end
  end
  if failureCount >= FAIL_CAP and oldestAddr then
    failures[oldestAddr] = nil
    failureCount = failureCount - 1
  end
end

local function addressBlocked(address, now)
  local f = failures[address]
  return f ~= nil and now - f.first < FAIL_WINDOW and f.n >= FAIL_MAX
end

local function noteFailure(address, now)
  local f = failures[address]
  if f and now - f.first >= FAIL_WINDOW then
    failures[address] = nil
    failureCount = failureCount - 1
    f = nil
  end
  if not f then
    if failureCount >= FAIL_CAP then evictFailures(now) end
    f = { first = now, n = 0 }
    failures[address] = f
    failureCount = failureCount + 1
  end
  f.n = f.n + 1
end

local function header(headers, name)
  if type(headers) ~= 'table' then return nil end
  for key, value in pairs(headers) do
    if type(key) == 'string' and key:lower() == name and type(value) == 'string' then return value end
  end
  return nil
end

-- sameBytes does the same work whatever the inputs share, so the time taken
-- tells nothing about the token. Callers refuse inputs longer than MAX_TOKEN.
local function sameBytes(a, b)
  local diff = #a ~ #b
  for i = 1, MAX_TOKEN do
    diff = diff | ((a:byte(i) or 0) ~ (b:byte(i) or 0))
  end
  return diff == 0
end

local function parseQuery(text)
  local query = {}
  for key, value in (text or ''):gmatch('([^&=]+)=?([^&]*)') do query[key] = value end
  return query
end

local function newResponder(res)
  local sent = false
  return function(status, body)
    if sent then return false end
    sent = true
    local text = type(body) == 'string' and body or json.encode(body, { maxBytes = 4 << 20 })
    if not text then
      status, text = 500, '{"error":"response too large"}'
    end
    res.writeHead(status, {
      ['Content-Type'] = 'application/json',
      ['Cache-Control'] = 'no-store',
      ['X-Lugo-Companion'] = '1',
    })
    res.send(text)
    return true
  end
end

local inflight = 0
local pending = {}
local counter = 0

local function nextInternalId()
  counter = counter + 1
  return format('%d-%s', counter, randomId())
end

local function errorBody(id, code, message)
  return { id = id, ok = false, error = { code = CODES[code] and code or 'failed', message = trim(tostring(message), 4096) } }
end

local function onError(e)
  if type(e) == 'table' and e.lugoError then return e end
  return { lugoError = true, code = 'failed', message = tostring(e), stack = debug.traceback('', 2) }
end

-- dispatch runs one request. It answers exactly once, whichever of the
-- result, the failure and the timeout comes first.
local function dispatch(call, respond)
  local finished = false
  local function finish(status, body)
    if finished then return end
    finished = true
    inflight = inflight - 1
    respond(status, body)
  end
  inflight = inflight + 1
  local deadline = GetGameTimer() + call.timeoutMs

  if call.client then
    local identifier = call.client
    if not declared()[identifier] then
      return finish(200, errorBody(call.id, 'not_allowed', 'client is not listed in lugo_clients'))
    end
    local player = Lugo.source(identifier)
    if not player then
      return finish(200, errorBody(call.id, 'unavailable', 'the client is not connected to the server'))
    end
    local internal = nextInternalId()
    pending[internal] = {
      player = player,
      reply = function(ok, payload)
        if ok then
          finish(200, '{"id":' .. json.encode(call.id) .. ',"ok":true,"result":' .. payload .. '}')
        else
          finish(200, errorBody(call.id, payload.code, payload.message))
        end
      end,
    }
    TriggerClientEvent('lugo:call', player, internal, call.method, call.params, call.timeoutMs)
    SetTimeout(call.timeoutMs, function()
      if pending[internal] then
        pending[internal] = nil
        TriggerClientEvent('lugo:cancel', player, internal)
        finish(200, errorBody(call.id, 'timeout', 'the client did not answer in time'))
      end
    end)
    return
  end

  local fn = Lugo.methods[call.method]
  if not fn then
    return finish(200, errorBody(call.id, 'not_found', 'unknown method ' .. call.method))
  end
  local ctx = {
    id = call.id, method = call.method, deadline = deadline,
    cancelled = function() return finished end,
  }
  SetTimeout(call.timeoutMs, function()
    finish(200, errorBody(call.id, 'timeout', 'the method did not finish in time'))
  end)
  CreateThread(function()
    local ok, result = xpcall(fn, onError, call.params, ctx)
    if finished then return end
    if not ok then
      local message = result.message
      if result.stack then message = message .. '\n' .. trim(result.stack, 2048) end
      return finish(200, errorBody(call.id, result.code, message))
    end
    local encoded = json.encode(result == nil and json.object({}) or result, { maxBytes = MAX_RESULT })
    if not encoded then
      return finish(200, errorBody(call.id, 'failed', 'the result is too large'))
    end
    finish(200, '{"id":' .. json.encode(call.id) .. ',"ok":true,"result":' .. encoded .. '}')
  end)
end

local function handleCall(body, respond)
  if #body > MAX_BODY then return respond(413, { error = 'request too large' }) end
  local request, problem = json.decode(body)
  if type(request) ~= 'table' then return respond(400, { error = 'invalid JSON: ' .. tostring(problem) }) end
  local id, method = request.id, request.method
  if type(id) ~= 'string' or #id > 64 or type(method) ~= 'string' or #method > 64 or not method:match('^[%w_.]+$') then
    return respond(400, { error = 'id and method are required strings' })
  end
  if request.client ~= nil and (type(request.client) ~= 'string' or #request.client > 128) then
    return respond(400, { error = 'client must be a string' })
  end
  if request.params ~= nil and type(request.params) ~= 'table' then
    return respond(400, { error = 'params must be an object' })
  end
  local timeoutMs = type(request.timeoutMs) == 'number' and request.timeoutMs or 10000
  timeoutMs = math.floor(math.max(100, math.min(timeoutMs, 120000)))
  if inflight >= MAX_INFLIGHT then
    return respond(200, errorBody(id, 'unavailable', 'too many calls in flight'))
  end
  dispatch({ id = id, method = method, client = request.client, params = request.params or {}, timeoutMs = timeoutMs }, respond)
end

local function handleEvents(req, query, respond)
  local cursor = math.max(0, math.floor(tonumber(query.cursor) or 0))
  local wait = math.max(0, math.min(math.floor(tonumber(query.waitMs) or 0), MAX_WAIT_MS))
  consoleWanted = query.console ~= '0'
  local poller = { cursor = cursor, respond = respond }
  if head > cursor or wait == 0 then return respondPoll(poller) end
  while #pollers >= MAX_POLLERS do
    respondPoll(table.remove(pollers, 1))
  end
  pollers[#pollers + 1] = poller
  local function drop()
    for i, candidate in ipairs(pollers) do
      if candidate == poller then
        table.remove(pollers, i)
        return true
      end
    end
  end
  if req.setCancelHandler then req.setCancelHandler(function() drop() end) end
  SetTimeout(wait, function()
    if drop() then respondPoll(poller) end
  end)
end

local function handle(req, res)
  local respond = newResponder(res)
  local now = GetGameTimer()
  local address = tostring(req.address or 'unknown')
  local token = GetConvar('lugo_token', '')
  if #token < MIN_TOKEN or #token > MAX_TOKEN then
    return respond(503, { error = 'not_configured', message = 'lugo_token must be set with set (not setr) to 32..512 characters' })
  end
  if addressBlocked(address, now) then return respond(429, { error = 'too many failed attempts' }) end
  local supplied = (header(req.headers, 'authorization') or ''):match('^[Bb]earer (.+)$')
  if not supplied or #supplied > MAX_TOKEN or not sameBytes(supplied, token) then
    noteFailure(address, now)
    return respond(401, { error = 'unauthorized' })
  end
  if failures[address] then
    failures[address] = nil
    failureCount = failureCount - 1
  end
  local path, query = tostring(req.path or ''):match('^([^?]*)%??(.*)$')
  if path == '/v1/call' then
    if req.method ~= 'POST' then return respond(405, { error = 'POST expected' }) end
    local length = tonumber(header(req.headers, 'content-length'))
    if length and length > MAX_BODY then return respond(413, { error = 'request too large' }) end
    req.setDataHandler(function(body)
      local ok = pcall(handleCall, tostring(body or ''), respond)
      if not ok then respond(500, { error = 'internal error' }) end
    end)
  elseif path == '/v1/events' then
    if req.method ~= 'GET' then return respond(405, { error = 'GET expected' }) end
    handleEvents(req, parseQuery(query), respond)
  else
    respond(404, { error = 'unknown path' })
  end
end

SetHttpHandler(function(req, res)
  if not pcall(handle, req, res) then
    pcall(function()
      res.writeHead(500, { ['Content-Type'] = 'application/json', ['X-Lugo-Companion'] = '1' })
      res.send('{"error":"internal error"}')
    end)
  end
end)

-- Client RPC answers ----------------------------------------------------------------

RegisterNetEvent('lugo:result')
AddEventHandler('lugo:result', function(id, ok, payload)
  local player = source
  if type(player) ~= 'number' or type(id) ~= 'string' then return end
  local call = pending[id]
  -- The answer counts only from the very player the call went to.
  if not call or call.player ~= player then return end
  pending[id] = nil
  if ok == true then
    if type(payload) ~= 'string' or #payload > MAX_RESULT then
      return call.reply(false, { code = 'failed', message = 'the client sent an unusable result' })
    end
    local _, problem = json.decode(payload)
    if problem then return call.reply(false, { code = 'failed', message = 'the client sent invalid JSON' }) end
    call.reply(true, payload)
  else
    local e = type(payload) == 'table' and payload or {}
    call.reply(false, { code = e.code, message = type(e.message) == 'string' and e.message or 'the client reported an error' })
  end
end)

AddEventHandler('playerDropped', function()
  local player = tonumber(source)
  for id, call in pairs(pending) do
    if call.player == player then
      pending[id] = nil
      call.reply(false, { code = 'unavailable', message = 'the client disconnected' })
    end
  end
end)

-- Client entries ----------------------------------------------------------------------

local entryRate = {}

RegisterNetEvent('lugo:entries')
AddEventHandler('lugo:entries', function(batch)
  local player = source
  if type(player) ~= 'number' or type(batch) ~= 'table' then return end
  local identifier = declaredIdentifier(player)
  if not identifier then return end
  local now = GetGameTimer()
  local bucket = entryRate[player]
  if not bucket or now - bucket.start >= 1000 then
    bucket = { start = now, n = 0 }
    entryRate[player] = bucket
  end
  bucket.n = bucket.n + 1
  if bucket.n > 20 then return end
  for i = 1, #batch > 50 and 50 or #batch do
    local e = batch[i]
    if type(e) == 'table' and type(e.kind) == 'string' and e.kind:match('^[a-z_]+$') and #e.kind <= 32 then
      local data
      if type(e.data) == 'string' and #e.data <= 8192 then
        local value, problem = json.decode(e.data)
        if not problem and value ~= nil then data = value end
      end
      Lugo.record({
        source = 'client', client = identifier, kind = e.kind, name = trim(e.name, 256), resource = trim(e.resource, 64),
        text = trim(e.text, 4096), file = trim(e.file, 256), line = type(e.line) == 'number' and e.line or nil, data = data,
      })
    end
  end
end)

AddEventHandler('playerDropped', function() entryRate[tonumber(source)] = nil end)

-- Methods ------------------------------------------------------------------------------

Lugo.method('companion.status', function()
  local connected = {}
  for identifier in pairs(declared()) do
    connected[#connected + 1] = { identifier = identifier, connected = Lugo.source(identifier) ~= nil }
  end
  table.sort(connected, function(a, b) return a.identifier < b.identifier end)
  return {
    version = GetResourceMetadata(Lugo.resource, 'version', 0),
    boot = Lugo.boot,
    uptimeMs = GetGameTimer() - bootedAt,
    serverBuild = GetConvar('version', ''),
    cursor = head,
    pollers = #pollers,
    consoleCapture = consoleWanted,
    clients = connected,
    listeners = Lugo.listening(),
    trace = Lugo.traceStatus(),
  }
end)

Lugo.onStop(function()
  while #pollers > 0 do respondPoll(table.remove(pollers)) end
  for id, call in pairs(pending) do
    pending[id] = nil
    call.reply(false, { code = 'unavailable', message = 'the companion is stopping' })
  end
  TriggerClientEvent('lugo:stop', -1)
end)
