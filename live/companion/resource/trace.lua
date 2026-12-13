-- Lugo companion: opt-in full trace.
--
-- Load it first in the manifest of the resource to observe:
--   shared_script '@lugo_companion/trace.lua'
-- It wraps the event, command, NUI, export and oxmysql entry points of that
-- resource without changing what they take, return, yield or raise, and hands
-- bounded records to lugo_companion with the local event lugo:trace. That
-- event is never registered as a net event, so the network cannot raise it.
-- Nothing is wrapped when lugo_companion is not started.

if rawget(_G, '__lugo_trace') then return end

local resource = GetCurrentResourceName()
if resource == 'lugo_companion' then return end
do
  local state = GetResourceState('lugo_companion')
  if state ~= 'started' and state ~= 'starting' then return end
end
rawset(_G, '__lugo_trace', true)

local isServer = IsDuplicityVersion()
local type, next, select, pcall, tostring, rawget = type, next, select, pcall, tostring, rawget
local getTimer = GetGameTimer
local setTimeout = SetTimeout
local getinfo = debug.getinfo
local running, status, close = coroutine.running, coroutine.status, coroutine.close
local sendLocal = TriggerEvent -- the original: delivery must not be traced

local MAX_BUFFER, MAX_PER_SECOND = 200, 400

-- Delivery -----------------------------------------------------------------------------

local buffer, count, dropped = {}, 0, 0
local scheduled = false
local windowStart, windowCount = 0, 0
local inflight, inflightCount, sweeping = {}, 0, false

local function flush()
  scheduled = false
  if count == 0 and dropped == 0 then return end
  local batch, lost = buffer, dropped
  buffer, count, dropped = {}, 0, 0
  sendLocal('lugo:trace', batch, lost)
end

local function emit(rec)
  local now = getTimer()
  if now - windowStart >= 1000 then windowStart, windowCount = now, 0 end
  windowCount = windowCount + 1
  if count >= MAX_BUFFER or windowCount > MAX_PER_SECOND then
    dropped = dropped + 1
  else
    rec.r, rec.t = resource, now
    count = count + 1
    buffer[count] = rec
  end
  if not scheduled then
    scheduled = true
    setTimeout(100, flush)
  end
end

-- Snapshots ------------------------------------------------------------------------------

local function snap(value, depth, seen)
  local kind = type(value)
  if kind == 'string' then
    return #value > 256 and value:sub(1, 256) .. '...' or value
  elseif kind == 'number' or kind == 'boolean' or kind == 'nil' then
    return value
  elseif kind == 'table' then
    if depth >= 3 or seen[value] then return '<table>' end
    seen[value] = true
    local out, n = {}, 0
    for k, v in next, value do
      n = n + 1
      if n > 16 then
        out['...'] = true
        break
      end
      local keyKind = type(k)
      if keyKind == 'string' or keyKind == 'number' then out[k] = snap(v, depth + 1, seen) end
    end
    seen[value] = nil
    return out
  elseif kind == 'function' then
    return '<function>'
  elseif kind == 'vector3' or kind == 'vector2' or kind == 'vector4' then
    local ok, x, y, z = pcall(function() return value.x, value.y, value.z end)
    return ok and { x = x, y = y, z = z } or '<vector>'
  end
  return '<' .. kind .. '>'
end

local function pack(skip, ...)
  local values = table.pack(...)
  local args = {}
  local ok = pcall(function()
    for i = skip + 1, values.n < skip + 16 and values.n or skip + 16 do args[i - skip] = snap(values[i], 0, {}) end
  end)
  if not ok then return '<unreadable>' end
  return args
end

local function functionLocation(fn)
  local info = getinfo(fn, 'S')
  if info and info.source and info.source:sub(1, 1) == '@' then return info.source:sub(2), info.linedefined end
end

local function callerLocation(level)
  local info = getinfo(level, 'Sl')
  if info and info.source and info.source:sub(1, 1) == '@' then return info.source:sub(2), info.currentline end
end

local function locationOf(message)
  return tostring(message):match('^@?([^:]+%.lua):(%d+):')
end

-- Running traced calls -----------------------------------------------------------------------
-- A coroutine that dies of an error is not unwound, so a to-be-closed variable
-- alone would never fire for it. Calls still running are remembered, and a
-- sweep reads the stack of the ones that died before closing them.

local function finish(entry, err)
  if not entry.done then
    entry.done = true
    if inflight[entry] then
      inflight[entry] = nil
      inflightCount = inflightCount - 1
    end
    local rec = entry.rec
    rec.ms = getTimer() - entry.start
    if err ~= nil then
      rec.e = tostring(err):sub(1, 1024)
      rec.st = entry.stack
      local file, line = locationOf(err)
      if file then rec.f, rec.l = rec.f or file, rec.l or tonumber(line) end
    end
    emit(rec)
  end
end

local function sweep()
  sweeping = false
  for entry in next, inflight do
    if status(entry.co) == 'dead' then
      local stack = debug.traceback(entry.co, nil, 0):sub(1, 2048)
      for other in next, inflight do
        if other.co == entry.co then other.stack = stack end
      end
      local _, err = close(entry.co) -- runs the pending close, which reports the error
      finish(entry, err == nil and 'the handler ended with an error' or err)
    end
  end
  if inflightCount > 0 and not sweeping then
    sweeping = true
    setTimeout(250, sweep)
  end
end

local closer = { __close = function(self, err) finish(self.entry, err) end }

-- invoke runs fn(...) as the traced call described by rec. Returns, varargs,
-- yields and errors of fn pass through untouched.
local function invoke(rec, fn, ...)
  local co, isMain = running()
  local entry = { rec = rec, start = getTimer(), co = co }
  if not isMain then
    inflight[entry] = true
    inflightCount = inflightCount + 1
    if not sweeping then
      sweeping = true
      setTimeout(250, sweep)
    end
  end
  local guard <close> = setmetatable({ entry = entry }, closer)
  return fn(...)
end

-- Wrappers ---------------------------------------------------------------------------------------

local ignoredNames = {
  gameEventTriggered = true, entityCreating = true, entityCreated = true, entityRemoved = true,
  populationPedCreating = true,
}

local function ignored(name)
  return type(name) ~= 'string' or ignoredNames[name] or name:sub(1, 5) == 'lugo:' or name:sub(1, 5) == '__cfx'
end

local correlation, activeCorrelation = 0, nil

-- sender wraps the Trigger* functions. skip is the number of extra leading
-- arguments (target, bandwidth); target tells whether the first of them is a player.
local function sender(original, skip, net, target)
  return function(name, ...)
    if ignored(name) then return original(name, ...) end
    correlation = correlation + 1
    local id = correlation
    local file, line = callerLocation(2)
    local rec = { k = 'event', d = 'send', n = name, net = net or nil, c = id, f = file, l = line, a = pack(skip, ...) }
    if target then rec.to = (...) end
    if net then return invoke(rec, original, name, ...) end
    -- Local handlers run before TriggerEvent returns: they can name this send.
    local previous = activeCorrelation
    activeCorrelation = id
    local guard <close> = setmetatable({}, { __close = function() activeCorrelation = previous end })
    return invoke(rec, original, name, ...)
  end
end

local function handler(name, fn)
  local file, line = functionLocation(fn)
  return function(...)
    local rec = { k = 'event', d = 'recv', n = name, s = source, c = activeCorrelation, f = file, l = line, a = pack(0, ...) }
    return invoke(rec, fn, ...)
  end
end

local function original(name) return rawget(_G, name) end

local origAddEventHandler = original('AddEventHandler')
function AddEventHandler(name, fn)
  if not ignored(name) and type(fn) == 'function' then fn = handler(name, fn) end
  return origAddEventHandler(name, fn)
end

local function registrar(name)
  local original = original(name)
  if not original then return end
  _G[name] = function(eventName, ...)
    if not ignored(eventName) then emit({ k = 'event', d = 'register', n = eventName, net = true }) end
    return original(eventName, ...)
  end
end
registrar('RegisterNetEvent')
if rawget(_G, 'RegisterServerEvent') then registrar('RegisterServerEvent') end

TriggerEvent = sender(original('TriggerEvent'), 0, false, false)
if isServer then
  if original('TriggerClientEvent') then TriggerClientEvent = sender(original('TriggerClientEvent'), 1, true, true) end
  if original('TriggerLatentClientEvent') then TriggerLatentClientEvent = sender(original('TriggerLatentClientEvent'), 2, true, true) end
else
  if original('TriggerServerEvent') then TriggerServerEvent = sender(original('TriggerServerEvent'), 0, true, false) end
  if original('TriggerLatentServerEvent') then TriggerLatentServerEvent = sender(original('TriggerLatentServerEvent'), 1, true, false) end
end

if original('RegisterCommand') then
  local origRegisterCommand = original('RegisterCommand')
  RegisterCommand = function(name, fn, ...)
    if type(fn) == 'function' then
      local file, line = functionLocation(fn)
      local inner = fn
      fn = function(player, args, raw)
        return invoke({ k = 'command', d = 'recv', n = tostring(name), s = player, a = pack(0, args, raw), f = file, l = line }, inner, player, args, raw)
      end
    end
    return origRegisterCommand(name, fn, ...)
  end
end

-- NUI (client only).
local function nuiCallback(name)
  local origRegister = original(name)
  if not origRegister then return end
  _G[name] = function(kind, fn, ...)
    if type(fn) == 'function' then
      local file, line = functionLocation(fn)
      local inner = fn
      fn = function(body, result)
        local rec = { k = 'nui', d = 'recv', n = tostring(kind), a = pack(0, body), f = file, l = line }
        if type(result) == 'function' then
          local reply = result
          result = function(...)
            emit({ k = 'nui', d = 'reply', n = tostring(kind), a = pack(0, ...) })
            return reply(...)
          end
        end
        return invoke(rec, inner, body, result)
      end
    end
    return origRegister(kind, fn, ...)
  end
end
nuiCallback('RegisterNUICallback')
nuiCallback('RegisterNuiCallback')

if original('SendNUIMessage') then
  local origSend = original('SendNUIMessage')
  SendNUIMessage = function(message, ...)
    local file, line = callerLocation(2)
    local label = type(message) == 'table' and (message.type or message.action) or ''
    return invoke({ k = 'nui', d = 'send', n = tostring(label), a = pack(0, message), f = file, l = line }, origSend, message, ...)
  end
end

-- Exports registered by this resource (calls into them are traced as handled).
do
  local meta = getmetatable(exports)
  local origCall = meta and meta.__call
  if origCall then
    pcall(function()
      meta.__call = function(self, name, fn, ...)
        if type(fn) == 'function' then
          local file, line = functionLocation(fn)
          local inner = fn
          fn = function(...)
            return invoke({ k = 'export', d = 'call', n = tostring(name), a = pack(0, ...), f = file, l = line }, inner, ...)
          end
        end
        return origCall(self, name, fn, ...)
      end
    end)
  end
end

-- oxmysql: the MySQL global is created by a library script that runs after
-- this file and fills the table afterwards. It is replaced, at assignment, by
-- a forwarding table that wraps the methods as they are read, so nothing
-- depends on when the library finishes.
local SQL_METHODS = { query = true, single = true, scalar = true, insert = true, update = true, prepare = true, rawExecute = true, transaction = true }

local function sqlCall(method, fn)
  return function(...)
    local query = (...)
    local last = select('#', ...)
    local callback = last > 0 and type((select(last, ...))) == 'function' and select(last, ...) or nil
    local rec = {
      k = 'sql', d = 'call', n = method, q = type(query) == 'string' and query:sub(1, 1024) or nil,
      a = pack(1, ...),
    }
    rec.f, rec.l = callerLocation(2)
    if callback then
      local started = getTimer()
      local args = table.pack(...)
      args[last] = function(...)
        rec.ms = getTimer() - started
        emit(rec)
        return callback(...)
      end
      return fn(table.unpack(args, 1, last))
    end
    return invoke(rec, fn, ...)
  end
end

local function sqlProxy(real)
  local cache = setmetatable({}, { __mode = 'k' })
  local function wrap(method, value)
    if cache[value] then return cache[value] end
    local wrapped
    if type(value) == 'function' then
      wrapped = sqlCall(method, value)
    else
      local meta = getmetatable(value)
      local origCall = meta and meta.__call
      local call = origCall and sqlCall(method, function(...) return origCall(value, ...) end)
      wrapped = setmetatable({}, {
        __call = call and function(_, ...) return call(...) end or nil,
        __index = function(_, key)
          local inner = value[key]
          if key == 'await' and type(inner) == 'function' then return wrap(method .. '.await', inner) end
          return inner
        end,
        __newindex = function(_, key, inner) value[key] = inner end,
      })
    end
    cache[value] = wrapped
    return wrapped
  end
  return setmetatable({}, {
    __index = function(_, key)
      local value = real[key]
      if SQL_METHODS[key] and (type(value) == 'function' or type(value) == 'table') then return wrap(key, value) end
      return value
    end,
    __newindex = function(_, key, value) real[key] = value end,
    __pairs = function() return next, real, nil end,
  })
end

local function installMySQL()
  local mysql = rawget(_G, 'MySQL')
  if type(mysql) == 'table' then rawset(_G, 'MySQL', sqlProxy(mysql)) end
end

if rawget(_G, 'MySQL') ~= nil then
  installMySQL()
else
  -- Hook the assignment of the global, unless something else already did.
  local meta = getmetatable(_G)
  if meta == nil then
    meta = {}
    setmetatable(_G, meta)
  end
  if meta.__newindex == nil then
    meta.__newindex = function(env, key, value)
      rawset(env, key, value)
      if key == 'MySQL' then
        meta.__newindex = nil
        installMySQL()
      end
    end
  end
end

-- Evaluation hook for lugo_companion: runs a chunk with this resource's own
-- globals. It is a local event, never a net event, and only answers when the
-- companion itself raised it, and names this resource in options.resource.
origAddEventHandler('lugo:trace:eval', function(requestId, code, options)
  if GetInvokingResource() ~= 'lugo_companion' or type(source) ~= 'string' then return end
  if type(requestId) ~= 'string' or type(code) ~= 'string' then return end
  -- The event reaches every traced resource: options.resource picks the one that answers.
  if type(options) ~= 'table' or options.resource ~= resource then return end
  CreateThread(function()
    local chunk, problem = load('return ' .. code, '=lugo_eval', 't', _G)
    if not chunk then chunk, problem = load(code, '=lugo_eval', 't', _G) end
    if not chunk then
      return sendLocal('lugo:trace:eval:result', requestId, resource, false, { message = tostring(problem), stack = '' })
    end
    local results = table.pack(xpcall(chunk, function(e)
      return { message = tostring(e), stack = debug.traceback('', 2):sub(1, 2048) }
    end))
    if not results[1] then
      return sendLocal('lugo:trace:eval:result', requestId, resource, false, results[2])
    end
    local values = { n = results.n - 1 }
    for i = 2, results.n < 18 and results.n or 17 do values[i - 1] = snap(results[i], 0, {}) end
    sendLocal('lugo:trace:eval:result', requestId, resource, true, values)
  end)
end)

-- Announce this resource so the companion lists it even before any record.
sendLocal('lugo:trace:hello', resource, isServer and 'server' or 'client')
