-- Lugo companion: code shared by the server and the client.
-- Plain Lua 5.4 only: no FiveM syntax extensions.

Lugo = Lugo or {}
local Lugo = Lugo

Lugo.isServer = IsDuplicityVersion()
Lugo.resource = GetCurrentResourceName()
Lugo.methods = {}

local type, pairs, next, tostring, tonumber, select = type, pairs, next, tostring, tonumber, select
local mtype = math.type
local concat, sort = table.concat, table.sort
local format = string.format

-- JSON ----------------------------------------------------------------------
-- Own codec: the engine one differs between sides and cannot be told to emit
-- {} for an empty table, to bound its output, or to survive cycles.

local json = {}
Lugo.json = json

local rawMarker = {}
local objectMarker = setmetatable({}, { __mode = 'k' })
local lengths = setmetatable({}, { __mode = 'k' })

-- json.raw wraps text that is already valid JSON so the encoder copies it.
function json.raw(text) return setmetatable({ text = text }, rawMarker) end

-- json.object makes an empty table encode as {} instead of [].
function json.object(t)
  objectMarker[t] = true
  return t
end

-- json.len is the length of a decoded array, counting trailing nulls.
function json.len(t) return lengths[t] or #t end

local ESC = { ['"'] = '\\"', ['\\'] = '\\\\', ['\n'] = '\\n', ['\r'] = '\\r', ['\t'] = '\\t', ['\b'] = '\\b', ['\f'] = '\\f' }

local function quote(s, limit)
  if #s > limit then s = s:sub(1, limit) .. '...' end
  local ok, bad = utf8.len(s)
  while not ok do
    s = s:sub(1, bad - 1) .. '?' .. s:sub(bad + 1)
    ok, bad = utf8.len(s)
  end
  return '"' .. s:gsub('[%c"\\]', function(c) return ESC[c] or format('\\u%04x', c:byte()) end) .. '"'
end

local DEFAULTS = { maxBytes = 1 << 20, maxDepth = 24, maxItems = 5000, maxString = 1 << 16 }

local function encodeValue(v, out, state, depth)
  local kind = type(v)
  if kind == 'string' then
    out[#out + 1] = quote(v, state.maxString)
  elseif kind == 'number' then
    if v ~= v or v == math.huge or v == -math.huge then
      out[#out + 1] = 'null'
    elseif mtype(v) == 'integer' then
      out[#out + 1] = format('%d', v)
    else
      out[#out + 1] = format('%.15g', v)
    end
  elseif kind == 'boolean' then
    out[#out + 1] = v and 'true' or 'false'
  elseif kind == 'nil' then
    out[#out + 1] = 'null'
  elseif kind == 'vector3' or kind == 'vector2' or kind == 'vector4' or kind == 'quat' then
    local ok, x, y, z, w = pcall(function() return v.x, v.y, v.z, v.w end)
    if ok then
      out[#out + 1] = format('{"x":%.15g,"y":%.15g%s%s}', x or 0, y or 0, z and format(',"z":%.15g', z) or '', w and format(',"w":%.15g', w) or '')
    else
      out[#out + 1] = 'null'
    end
  elseif kind == 'table' then
    if getmetatable(v) == rawMarker then
      out[#out + 1] = v.text
    elseif depth >= state.maxDepth then
      out[#out + 1] = '"<depth>"'
    elseif state.seen[v] then
      out[#out + 1] = '"<cycle>"'
    else
      state.seen[v] = true
      local count, maxIndex, isObject = 0, 0, objectMarker[v] == true
      for k in next, v do
        count = count + 1
        if mtype(k) == 'integer' and k > 0 then
          if k > maxIndex then maxIndex = k end
        else
          isObject = true
        end
      end
      if count > state.maxItems then count = state.maxItems end
      if count == 0 then
        out[#out + 1] = isObject and '{}' or '[]'
      elseif not isObject and maxIndex <= count + 64 then
        out[#out + 1] = '['
        local last = maxIndex < state.maxItems and maxIndex or state.maxItems
        for i = 1, last do
          if i > 1 then out[#out + 1] = ',' end
          encodeValue(v[i], out, state, depth + 1)
        end
        out[#out + 1] = ']'
      else
        local keys, n = {}, 0
        for k in next, v do
          n = n + 1
          if n > state.maxItems then break end
          keys[n] = k
        end
        local names = {}
        for i = 1, n do names[i] = tostring(keys[i]) end
        local order = {}
        for i = 1, n do order[i] = i end
        sort(order, function(a, b) return names[a] < names[b] end)
        out[#out + 1] = '{'
        for j = 1, n do
          if j > 1 then out[#out + 1] = ',' end
          out[#out + 1] = quote(names[order[j]], 256)
          out[#out + 1] = ':'
          encodeValue(v[keys[order[j]]], out, state, depth + 1)
        end
        out[#out + 1] = '}'
      end
      state.seen[v] = nil
    end
  else
    out[#out + 1] = quote('<' .. kind .. '>', 64)
  end
  state.bytes = state.bytes + #out[#out]
  if state.bytes > state.maxBytes then error(state, 0) end
end

-- json.encode never raises. It returns nil, 'too_large' when the output would
-- exceed opts.maxBytes. Functions, userdata, cycles and NaN become markers or
-- null, vectors become objects.
function json.encode(value, opts)
  local state = { seen = {}, bytes = 0 }
  for k, d in pairs(DEFAULTS) do state[k] = opts and opts[k] or d end
  local out = {}
  local ok, err = pcall(encodeValue, value, out, state, 0)
  if not ok then
    if err == state then return nil, 'too_large' end
    return nil, 'unencodable'
  end
  return concat(out)
end

local function skip(s, i)
  return s:find('[^ \t\r\n]', i) or #s + 1
end

local decodeValue

local function decodeString(s, i)
  local out, n = {}, 0
  local pos = i + 1
  while true do
    local stop = s:find('["\\]', pos)
    if not stop then error('unterminated string', 0) end
    if stop > pos then n = n + 1; out[n] = s:sub(pos, stop - 1) end
    if s:byte(stop) == 34 then return concat(out), stop + 1 end
    local c = s:sub(stop + 1, stop + 1)
    local simple = { b = '\b', f = '\f', n = '\n', r = '\r', t = '\t', ['"'] = '"', ['\\'] = '\\', ['/'] = '/' }
    if simple[c] then
      n = n + 1; out[n] = simple[c]; pos = stop + 2
    elseif c == 'u' then
      local hex = s:match('^%x%x%x%x', stop + 2)
      if not hex then error('bad unicode escape', 0) end
      local code = tonumber(hex, 16)
      pos = stop + 6
      if code >= 0xD800 and code < 0xDC00 then
        local low = s:match('^\\u(%x%x%x%x)', pos)
        low = low and tonumber(low, 16)
        if low and low >= 0xDC00 and low < 0xE000 then
          code = 0x10000 + ((code - 0xD800) << 10) + (low - 0xDC00)
          pos = pos + 6
        else
          code = 0xFFFD
        end
      elseif code >= 0xDC00 and code < 0xE000 then
        code = 0xFFFD
      end
      n = n + 1; out[n] = utf8.char(code)
    else
      error('bad escape', 0)
    end
  end
end

function decodeValue(s, i, depth)
  if depth > 32 then error('too deep', 0) end
  i = skip(s, i)
  local c = s:sub(i, i)
  if c == '{' then
    local t = {}
    i = skip(s, i + 1)
    if s:sub(i, i) == '}' then return json.object(t), i + 1 end
    while true do
      if s:sub(i, i) ~= '"' then error('object key expected', 0) end
      local key
      key, i = decodeString(s, i)
      i = skip(s, i)
      if s:sub(i, i) ~= ':' then error("':' expected", 0) end
      local value
      value, i = decodeValue(s, i + 1, depth + 1)
      t[key] = value
      i = skip(s, i)
      local d = s:sub(i, i)
      if d == '}' then return t, i + 1 end
      if d ~= ',' then error("',' or '}' expected", 0) end
      i = skip(s, i + 1)
    end
  elseif c == '[' then
    local t, n = {}, 0
    i = skip(s, i + 1)
    if s:sub(i, i) == ']' then return t, i + 1 end
    while true do
      local value
      value, i = decodeValue(s, i, depth + 1)
      n = n + 1
      t[n] = value
      i = skip(s, i)
      local d = s:sub(i, i)
      if d == ']' then lengths[t] = n; return t, i + 1 end
      if d ~= ',' then error("',' or ']' expected", 0) end
      i = i + 1
    end
  elseif c == '"' then
    return decodeString(s, i)
  elseif s:sub(i, i + 3) == 'true' then
    return true, i + 4
  elseif s:sub(i, i + 4) == 'false' then
    return false, i + 5
  elseif s:sub(i, i + 3) == 'null' then
    return nil, i + 4
  end
  local number = s:match('^-?%d+%.?%d*[eE]?[+-]?%d*', i)
  if not number or number == '' or number == '-' then error('unexpected character at ' .. i, 0) end
  local value = tonumber(number)
  if not value then error('bad number at ' .. i, 0) end
  return value, i + #number
end

-- json.decode returns the value, or nil and a message. null decodes to nil, so
-- check the second result to tell a failure from a JSON null.
function json.decode(text)
  if type(text) ~= 'string' then return nil, 'text expected' end
  local ok, value, stop = pcall(decodeValue, text, 1, 0)
  if not ok then return nil, tostring(value) end
  if skip(text, stop) <= #text then return nil, 'trailing data' end
  return value
end

-- Failures and parameter checks -----------------------------------------------

-- Lugo.fail aborts the running method with a stable error code.
function Lugo.fail(code, message)
  error({ lugoError = true, code = code, message = tostring(message) }, 0)
end

local function invalid(key, expected)
  Lugo.fail('invalid_argument', format('%s must be %s', key, expected))
end

local check = {}
Lugo.check = check

-- Every check takes the extra arguments after its fixed ones as the default:
-- present (even nil) makes the parameter optional.
local function pick(params, key, ...)
  local value = params[key]
  if value == nil and select('#', ...) == 0 then invalid(key, 'set') end
  return value
end

function check.number(params, key, min, max, ...)
  local value = pick(params, key, ...)
  if value == nil then return (...) end
  if type(value) ~= 'number' or value ~= value then invalid(key, 'a number') end
  if (min and value < min) or (max and value > max) then
    invalid(key, format('a number between %s and %s', tostring(min or '-inf'), tostring(max or 'inf')))
  end
  return value
end

function check.string(params, key, ...)
  local value = pick(params, key, ...)
  if value == nil then return (...) end
  if type(value) ~= 'string' then invalid(key, 'a string') end
  return value
end

function check.boolean(params, key, ...)
  local value = pick(params, key, ...)
  if value == nil then return (...) end
  if type(value) ~= 'boolean' then invalid(key, 'a boolean') end
  return value
end

function check.table(params, key, ...)
  local value = pick(params, key, ...)
  if value == nil then return (...) end
  if type(value) ~= 'table' then invalid(key, 'an object or an array') end
  return value
end

-- vector3 accepts {x=,y=,z=} or [x,y,z].
function check.vector3(params, key, ...)
  local value = pick(params, key, ...)
  if value == nil then return (...) end
  local x, y, z
  if type(value) == 'table' then
    x, y, z = value.x or value[1], value.y or value[2], value.z or value[3]
  end
  if type(x) ~= 'number' or type(y) ~= 'number' or type(z) ~= 'number' then invalid(key, 'a vector {x,y,z}') end
  return vector3 and vector3(x, y, z) or { x = x, y = y, z = z }
end

-- Methods ---------------------------------------------------------------------

function Lugo.method(name, fn)
  if type(name) ~= 'string' or not name:match('^[%w_]+%.[%w_.]+$') or type(fn) ~= 'function' then
    error('Lugo.method: invalid method ' .. tostring(name), 2)
  end
  if Lugo.methods[name] then error('Lugo.method: duplicate method ' .. name, 2) end
  Lugo.methods[name] = fn
end

local stopHooks = {}

-- Hooks stay registered, and registering the same function twice is a no-op,
-- so a hook that registers itself again cannot pile up.
function Lugo.onStop(fn)
  for _, hook in ipairs(stopHooks) do
    if hook == fn then return end
  end
  stopHooks[#stopHooks + 1] = fn
end

-- Stopping twice (resource stop, then lugo:stop) is harmless.
function Lugo.stop()
  local hooks = table.move(stopHooks, 1, #stopHooks, 1, {})
  for _, hook in ipairs(hooks) do pcall(hook) end
end

AddEventHandler('onResourceStop', function(name)
  if name == Lugo.resource then Lugo.stop() end
end)

-- Event listeners ---------------------------------------------------------------
-- Records receptions of named events for the timeline. RegisterNetEvent only
-- affects this resource's own handlers: it does not let the network trigger
-- anything in another resource.

local MAX_LISTENERS = 64
local listeners = {}
local listenerCount = 0

local function stopListening(name)
  local entry = listeners[name]
  if entry then
    RemoveEventHandler(entry.handle)
    listeners[name] = nil
    listenerCount = listenerCount - 1
  end
end

function Lugo.listen(name, ttlMs)
  local entry = listeners[name]
  if not entry then
    if listenerCount >= MAX_LISTENERS then
      Lugo.fail('invalid_argument', format('at most %d events can be listened to at once', MAX_LISTENERS))
    end
    RegisterNetEvent(name)
    entry = {}
    entry.handle = AddEventHandler(name, function(...)
      local count, from = select('#', ...), source
      local args = {}
      for i = 1, count < 16 and count or 16 do args[i] = (select(i, ...)) end
      Lugo.record({
        kind = 'event', name = name, text = 'received ' .. name,
        data = { source = type(from) == 'number' and from or nil, argCount = count, args = Lugo.snapshot(args) },
      })
    end)
    listeners[name] = entry
    listenerCount = listenerCount + 1
  end
  entry.expires = GetGameTimer() + ttlMs
  SetTimeout(ttlMs + 50, function()
    if listeners[name] == entry and GetGameTimer() >= entry.expires then stopListening(name) end
  end)
end

function Lugo.listening()
  local now, list = GetGameTimer(), {}
  for name, entry in pairs(listeners) do list[#list + 1] = { name = name, expiresInMs = entry.expires - now } end
  sort(list, function(a, b) return a.name < b.name end)
  return list
end

Lugo.onStop(function()
  for name in pairs(listeners) do stopListening(name) end
end)

-- snapshot returns a small JSON-safe copy of arbitrary game data.
function Lugo.snapshot(value)
  local text = json.encode(value, { maxBytes = 4096, maxDepth = 4, maxItems = 20, maxString = 256 })
  return text and json.raw(text) or json.raw('"<too large>"')
end

-- Trace records ---------------------------------------------------------------
-- trace.lua, loaded by other resources, delivers batches with the local event
-- lugo:trace. It is never registered as a net event, so only code running on
-- this very machine can raise it.

local traced = {}
local traceReceived = 0

local function number(value) return type(value) == 'number' and value == value and value or nil end

local function textOf(value, limit)
  return type(value) == 'string' and value:sub(1, limit) or nil
end

local DIRECTION_TEXT = {
  send = 'sent', recv = 'handled', call = 'called', reply = 'answered', register = 'registered',
}

AddEventHandler('lugo:trace', function(batch, dropped)
  if type(source) ~= 'string' or type(batch) ~= 'table' then return end
  for i = 1, #batch > 100 and 100 or #batch do
    local r = batch[i]
    if type(r) == 'table' then
      local resource = textOf(r.r, 64) or '?'
      local name = textOf(r.n, 256) or ''
      local entry = traced[resource] or { records = 0 }
      entry.records, entry.lastAt = entry.records + 1, GetGameTimer()
      traced[resource] = entry
      traceReceived = traceReceived + 1
      local kind = r.k == 'sql' and 'sql' or 'event'
      local data = {
        trace = r.k, dir = textOf(r.d, 16), durationMs = number(r.ms), corr = number(r.c), source = r.s ~= nil and tostring(r.s) or nil,
        target = r.to ~= nil and tostring(r.to) or nil, net = r.net == true or nil, error = textOf(r.e, 1024), args = r.a ~= nil and Lugo.snapshot(r.a) or nil,
        dropped = i == 1 and number(dropped) or nil,
      }
      local text = format('%s %s %s', tostring(r.k), DIRECTION_TEXT[r.d] or tostring(r.d), name)
      if kind == 'sql' then text = textOf(r.q, 1024) or name end
      Lugo.record({ kind = kind, name = name, resource = resource, text = text, file = textOf(r.f, 256), line = number(r.l), data = data })
      if r.e then
        Lugo.record({ kind = 'error', name = name, resource = resource, text = textOf(r.e, 1024), file = textOf(r.f, 256), line = number(r.l), data = { stack = textOf(r.st, 2048) } })
      end
    end
  end
end)

AddEventHandler('lugo:trace:hello', function(resource, side)
  if type(source) == 'string' and type(resource) == 'string' then
    traced[resource:sub(1, 64)] = traced[resource:sub(1, 64)] or { records = 0 }
  end
end)

function Lugo.traceStatus()
  local list = {}
  for name, entry in pairs(traced) do list[#list + 1] = { resource = name, records = entry.records } end
  sort(list, function(a, b) return a.resource < b.resource end)
  return { received = traceReceived, resources = list }
end

-- Methods that work the same on both sides -----------------------------------------------

-- Lugo.eventName validates an event name taken from the parameters. The lugo:
-- namespace is the companion's own protocol and cannot be raised through it.
function Lugo.eventName(params, key)
  local name = check.string(params, key)
  if name == '' or #name > 128 or name:find('%c') then
    Lugo.fail('invalid_argument', key .. ' must be a printable name of at most 128 characters')
  end
  if name:sub(1, 5) == 'lugo:' then Lugo.fail('not_allowed', 'the lugo: events belong to the companion') end
  return name
end

-- Lugo.arguments returns the JSON array params.args as values and their count.
function Lugo.arguments(params)
  local args = check.table(params, 'args', {})
  local count = json.len(args)
  if count > 64 then Lugo.fail('invalid_argument', 'args holds at most 64 values') end
  return args, count
end

Lugo.method('event.listen', function(params)
  local names = check.table(params, 'names')
  local ttlSec = check.number(params, 'ttlSec', 1, 3600, 600)
  local count = json.len(names)
  if count == 0 then Lugo.fail('invalid_argument', 'names must list at least one event') end
  for i = 1, count do
    local name = names[i]
    if type(name) ~= 'string' or name == '' or #name > 128 or name:find('%c') or name:sub(1, 5) == 'lugo:' then
      Lugo.fail('invalid_argument', 'names[' .. i .. '] is not a valid event name')
    end
  end
  for i = 1, count do Lugo.listen(names[i], ttlSec * 1000) end
  return { listening = Lugo.listening() }
end)

Lugo.method('event.trace_status', function()
  return { listeners = Lugo.listening(), trace = Lugo.traceStatus() }
end)

Lugo.method('export.call', function(params)
  local resource = check.string(params, 'resource')
  local name = check.string(params, 'export')
  local args, count = Lugo.arguments(params)
  if GetResourceState(resource) ~= 'started' then
    Lugo.fail('not_found', format('resource %s is not started', resource))
  end
  local results = table.pack(pcall(function()
    local group = exports[resource]
    return group[name](group, table.unpack(args, 1, count))
  end))
  if not results[1] then
    local message = tostring(results[2])
    Lugo.fail(message:find('No such export', 1, true) and 'not_found' or 'failed', message:sub(1, 2048))
  end
  local values = {}
  for i = 2, results.n do values[i - 1] = results[i] end
  return { count = results.n - 1, values = values }
end)
