-- Lugo eval engine. Plain Lua 5.4. Lugo ships this text with the first call:
-- lugo_companion loads it, and a traced resource receives it through
-- lugo:trace:eval, so the same code runs everywhere and Go owns the only copy.
-- It never depends on the companion: E.attach(Lugo) adds the companion-only part.

local E = { version = 1, sessions = {}, probes = {}, patches = {} }

local type, tostring, tonumber, pairs, ipairs, next, select = type, tostring, tonumber, pairs, ipairs, next, select
local pcall, xpcall, rawget, rawset, getmetatable, setmetatable, error, load = pcall, xpcall, rawget, rawset, getmetatable, setmetatable, error, load
local mtype = math.type
local format, concat, sort, unpack, pack = string.format, table.concat, table.sort, table.unpack, table.pack
local getinfo, traceback = debug.getinfo, debug.traceback
local rawprint = print

local function now() return GetGameTimer() end

-- JSON ------------------------------------------------------------------------
-- Own encoder: it keeps nil values of a list, and bounds depth, items and bytes
-- so that whatever a script returns can be answered.

local ESC = { ['"'] = '\\"', ['\\'] = '\\\\', ['\n'] = '\\n', ['\r'] = '\\r', ['\t'] = '\\t' }

local function quote(s, limit)
  local cut = #s > limit
  if cut then s = s:sub(1, limit) end
  local ok, bad = utf8.len(s)
  while not ok do
    s = s:sub(1, bad - 1) .. '?' .. s:sub(bad + 1)
    ok, bad = utf8.len(s)
  end
  s = s:gsub('[%c"\\]', function(c) return ESC[c] or format('\\u%04x', c:byte()) end)
  return '"' .. s .. (cut and '...' or '') .. '"'
end

-- E.where names where a function was defined: "file:line", or "builtin".
function E.where(fn)
  local info = getinfo(fn, 'S')
  if not info or info.what == 'C' then return 'builtin' end
  local source = info.source
  if source:sub(1, 1) == '@' or source:sub(1, 1) == '=' then source = source:sub(2) else source = info.short_src end
  return source .. ':' .. info.linedefined
end

local VECTORS = { vector2 = true, vector3 = true, vector4 = true, quat = true }
local encode

local function put(out, st, text)
  out[#out + 1] = text
  st.bytes = st.bytes + #text
end

local function encodeTable(v, out, st, depth)
  if st.seen[v] then return put(out, st, '"<cycle>"') end
  local n, count, array = #v, 0, true
  local keys = {}
  for k in next, v do
    count = count + 1
    if array and (mtype(k) ~= 'integer' or k < 1 or k > n) then array = false end
    if count <= 2000 then keys[count] = k end
  end
  if count == 0 then return put(out, st, '[]') end
  if depth >= st.depth then return put(out, st, quote(format('<table, %d entries>', count), 64)) end
  st.seen[v] = true
  if array and count == n then
    put(out, st, '[')
    for i = 1, n < st.items and n or st.items do
      if i > 1 then put(out, st, ',') end
      encode(v[i], out, st, depth + 1)
    end
    if n > st.items then put(out, st, format(',"<%d more>"', n - st.items)) end
    put(out, st, ']')
  else
    local names = {}
    for i, k in ipairs(keys) do names[i] = { tostring(k), k } end
    sort(names, function(a, b) return a[1] < b[1] end)
    put(out, st, '{')
    for i = 1, #names < st.items and #names or st.items do
      if i > 1 then put(out, st, ',') end
      put(out, st, quote(names[i][1], 128) .. ':')
      encode(v[names[i][2]], out, st, depth + 1)
    end
    if count > st.items then put(out, st, format(',"...":"%d more"', count - st.items)) end
    put(out, st, '}')
  end
  st.seen[v] = nil
end

function encode(v, out, st, depth)
  if st.bytes > st.max then
    st.cut = true
    return put(out, st, '"<truncated>"')
  end
  local kind = type(v)
  if kind == 'nil' then
    put(out, st, 'null')
  elseif kind == 'boolean' then
    put(out, st, v and 'true' or 'false')
  elseif kind == 'number' then
    if v ~= v then
      put(out, st, '"nan"')
    elseif v == math.huge or v == -math.huge then
      put(out, st, v > 0 and '"inf"' or '"-inf"')
    elseif mtype(v) == 'integer' then
      put(out, st, format('%d', v))
    else
      put(out, st, format('%.14g', v))
    end
  elseif kind == 'string' then
    put(out, st, quote(v, st.str))
  elseif kind == 'table' then
    encodeTable(v, out, st, depth)
  elseif kind == 'function' then
    put(out, st, quote('function: ' .. E.where(v), 300))
  elseif kind == 'thread' then
    put(out, st, quote('thread: ' .. coroutine.status(v), 64))
  elseif VECTORS[kind] then
    local ok, x, y, z, w = pcall(function() return v.x, v.y, v.z, v.w end)
    if ok then
      put(out, st, format('{"x":%.14g,"y":%.14g%s%s}', x or 0, y or 0, z and format(',"z":%.14g', z) or '', w and format(',"w":%.14g', w) or ''))
    else
      put(out, st, '"<vector>"')
    end
  else
    put(out, st, quote('<' .. kind .. '>', 64))
  end
end

local function newState(opts)
  opts = opts or {}
  return { bytes = 0, max = opts.bytes or 65536, depth = opts.depth or 6, items = opts.items or 100, str = opts.str or 4000, seen = {} }
end

-- E.enc encodes one value. opts: bytes, depth, items, str.
function E.enc(value, opts)
  local out, st = {}, newState(opts)
  encode(value, out, st, 0)
  return concat(out), st.cut
end

-- E.encList encodes packed values (table.pack) as a JSON array, nils included.
function E.encList(packed, opts)
  local out, st = { '[' }, newState(opts)
  for i = 1, packed.n do
    if i > 1 then out[#out + 1] = ',' end
    encode(packed[i], out, st, 0)
  end
  out[#out + 1] = ']'
  return concat(out), st.cut
end

-- Entities --------------------------------------------------------------------
-- A handle is a plain number, so the game is asked: the answer is a note next
-- to the values, never a change of them.

local ENTITY_TYPES = { 'ped', 'vehicle', 'object' }

local function entityNote(v, path)
  -- Natives load on first use through a metamethod of the globals: index, never rawget.
  local exists = _G.DoesEntityExist
  if not exists or mtype(v) ~= 'integer' or v < 1 then return nil end
  local ok, yes = pcall(exists, v)
  if not ok or not yes then return nil end
  local function ask(name, ...)
    local fn = _G[name]
    if fn then
      local done, value = pcall(fn, ...)
      if done then return value end
    end
  end
  return { path = path, entity = v, type = ENTITY_TYPES[ask('GetEntityType', v)], model = ask('GetEntityModel', v), coords = ask('GetEntityCoords', v) }
end

local function entities(values)
  local notes = {}
  local function check(v, path)
    if #notes < 20 then notes[#notes + 1] = entityNote(v, path) end
  end
  for i = 1, values.n do
    local v = values[i]
    local path = 'values[' .. (i - 1) .. ']'
    check(v, path)
    if type(v) == 'table' then
      local seen = 0
      for k, child in next, v do
        seen = seen + 1
        if seen > 20 then break end
        check(child, path .. (type(k) == 'string' and '.' .. k or '[' .. tostring(k) .. ']'))
      end
    end
  end
  return notes
end

-- Paths -------------------------------------------------------------------------

-- E.resolve walks "Garage.items.spawn" from the globals. It returns the
-- parent table, the key and the value, or nil and a reason.
function E.resolve(path)
  if type(path) ~= 'string' or path == '' or #path > 200 or path:find('[^%w_%.%-]') then
    return nil, 'path must be names separated by dots, for example Garage.spawnVehicle'
  end
  local parent, key, value = nil, nil, _G
  for segment in path:gmatch('[^.]+') do
    if type(value) ~= 'table' then return nil, format('%s is a %s, it has no fields', key or '_G', type(value)) end
    local ok, found, name = pcall(function()
      local item = value[segment]
      if item == nil and tonumber(segment) then return value[tonumber(segment)], tonumber(segment) end
      return item, segment
    end)
    if not ok or found == nil then return nil, format('%s is not defined', path) end
    parent, key, value = value, name, found
  end
  if parent == nil then return nil, 'path must name something below the globals' end
  return parent, key, value
end

-- E.swap puts new at parent[key]. The returned function puts the old value back
-- only if nobody replaced new since, and says whether it did.
function E.swap(parent, key, new)
  local own = rawget(parent, key) ~= nil
  local old = parent[key]
  parent[key] = new
  return old, function()
    if parent[key] ~= new then return false end
    if own then parent[key] = old else parent[key] = nil end
    return true
  end
end

-- E.emit hands one observation to lugo_companion, which puts it in the timeline.
function E.emit(record)
  TriggerEvent('lugo:eval:record', record)
end

-- Running code ----------------------------------------------------------------------

local MAX_SESSIONS, MAX_VALUES = 16, 32

local function sessionEnv(spec)
  local name = spec.session
  if not name then return setmetatable({}, { __index = _G }) end
  if spec.reset then E.sessions[name] = nil end
  local env = E.sessions[name]
  if not env then
    local count = 0
    for _ in pairs(E.sessions) do count = count + 1 end
    if count >= MAX_SESSIONS then return nil end
    env = setmetatable({}, { __index = _G })
    E.sessions[name] = env
  end
  return env
end

local function cleanStack(text)
  text = text:gsub('^\n?stack traceback:\n?', ''):gsub('\t', '  ')
  local stop = text:find("\n[^\n]*in function 'xpcall'")
  if stop then text = text:sub(1, stop - 1) end
  return text:sub(1, 2048)
end

local function errorBody(kind, e, chunk, stack)
  local message, value = e, ''
  if type(e) ~= 'string' then
    message = select(2, pcall(tostring, e))
    value = ',"value":' .. E.enc(e, { bytes = 2000, depth = 3, items = 20 })
  end
  message = tostring(message)
  local file, line = message:match('^([^\n]-):(%d+): ')
  local at = file and format(',"at":%s', quote(file .. ':' .. line, 300)) or ''
  -- Lua shortens a long chunk name to "...tail" in messages.
  local name = chunk:sub(2)
  if file and (file == name or file:sub(1, 3) == '...' and name:sub(-(#file - 3)) == file:sub(4)) then at = at .. ',"line":' .. line end
  return format('"error":{"kind":"%s","message":%s%s%s%s}', kind, quote(message, 2000), at, value,
    stack and ',"stack":' .. quote(cleanStack(stack), 2048) or '')
end

-- E.run runs spec.code and returns the JSON text of the outcome. spec: code,
-- args and argc (the values of ...), session, reset, timeoutMs, chunk (the
-- chunk name, "=eval" by default), file (a chunk, never an expression) and
-- cancelled (a function). It may Wait.
function E.run(spec)
  local started = now()
  local timeout = spec.timeoutMs or 5000
  local deadline = started + timeout
  local lines, size, cut, finished = {}, 0, false, false
  local chunk = spec.chunk or '=eval'

  local function capture(...)
    if finished then return rawprint(...) end
    local parts = {}
    for i = 1, select('#', ...) do
      local ok, text = pcall(tostring, (select(i, ...)))
      parts[i] = ok and text or '<unprintable>'
    end
    local line = concat(parts, '\t')
    if #lines >= 500 or size + #line > 65536 then
      cut = true
      return
    end
    lines[#lines + 1] = line
    size = size + #line + 1
  end

  local function report(ok, body)
    finished = true
    return format('{"ok":%s,%s,"output":%s,"outputTruncated":%s,"durationMs":%d}', tostring(ok), body, quote(concat(lines, '\n'), 65536), tostring(cut), now() - started)
  end

  local session = sessionEnv(spec)
  if not session then return report(false, errorBody('runtime', format('too many sessions (at most %d): reuse one or pass reset', MAX_SESSIONS), chunk)) end
  -- print is private to this call; every other global is the session's, then the resource's.
  local env = setmetatable({ print = capture }, { __index = session, __newindex = session })
  local fn, err
  if not spec.file then fn = load('return ' .. spec.code, chunk, 't', env) end
  if not fn then fn, err = load(spec.code, chunk, 't', env) end
  if not fn then return report(false, errorBody('compile', err, chunk)) end

  local result, abort
  -- A loop that never waits would freeze the thread and every timer with it: a
  -- count hook is the only way to interrupt it.
  local function hook()
    if abort or now() >= deadline then
      error(abort or format('aborted: still running after %d ms without waiting', timeout), 0)
    end
  end
  local function handler(e) return { e = e, stack = traceback('', 2) } end
  CreateThread(function()
    debug.sethook(hook, '', 1000)
    result = pack(xpcall(fn, handler, unpack(spec.args or {}, 1, spec.argc or 0)))
    debug.sethook()
  end)
  while not result do
    if spec.cancelled and spec.cancelled() then
      abort = 'aborted: the call was cancelled'
      return report(false, errorBody('cancelled', 'the call was cancelled before the code finished; it is stopped the next time it runs', chunk))
    end
    if now() >= deadline then
      abort = format('aborted: still running after %d ms', timeout)
      return report(false, errorBody('timeout', format('still running after %d ms; it is stopped the next time it runs', timeout), chunk))
    end
    Wait(1)
  end

  if not result[1] then
    local failure = result[2]
    local aborted = type(failure.e) == 'string' and failure.e:sub(1, 8) == 'aborted:'
    return report(false, errorBody(aborted and 'aborted' or 'runtime', failure.e, chunk, failure.stack))
  end
  local values = { n = result.n - 1 }
  for i = 2, result.n do values[i - 1] = result[i] end
  local shown = values.n > MAX_VALUES and { n = MAX_VALUES, unpack(values, 1, MAX_VALUES) } or values
  local text, truncated = E.encList(shown)
  local body = format('"count":%d,"values":%s', values.n, text)
  if truncated or shown.n < values.n then body = body .. ',"truncated":true' end
  local notes = entities(shown)
  if #notes > 0 then body = body .. ',"entities":' .. E.enc(notes, { depth = 4 }) end
  return report(true, body)
end

-- Cleanup -----------------------------------------------------------------------------

-- E.cleanup undoes every probe and patch. Sessions go too.
function E.cleanup()
  for _, set in ipairs({ E.probes, E.patches }) do
    for _, item in pairs(set) do pcall(item.remove, 'cleanup') end
  end
  E.sessions = {}
end

-- The companion side ---------------------------------------------------------------------
-- Only lugo_companion calls E.attach. A traced resource gets the engine through
-- lugo:trace:eval and answers E.run alone.

local host
local pending, injected, counter = {}, {}, 0

local TRACE_HINT = "Add shared_script '@lugo_companion/trace.lua' as the first line of the resource's fxmanifest.lua (it is loaded on the client too), then restart the resource."

local function literal(v)
  local kind = type(v)
  if kind == 'string' then return format('%q', v) end
  if kind == 'number' then
    if v ~= v then return '(0/0)' end
    if v == math.huge or v == -math.huge then return v > 0 and '(1/0)' or '(-1/0)' end
    return mtype(v) == 'integer' and format('%d', v) or format('%.17g', v)
  end
  if kind ~= 'table' then return tostring(v) end
  local parts, isArray = {}, true
  for k in next, v do
    if mtype(k) ~= 'integer' then isArray = false end
  end
  if isArray and next(v) ~= nil then
    for i = 1, host.json.len(v) do parts[i] = literal(v[i]) end
  else
    for k, item in next, v do parts[#parts + 1] = format('[%s]=%s', literal(k), literal(item)) end
  end
  return '{' .. concat(parts, ',') .. '}'
end

-- ask runs the code build(id) inside a traced resource and waits for the answer
-- of its trace file. Whatever the code wants to say beyond a short string goes
-- through lugo:eval:answer, because the trace answer is cut to a few hundred
-- characters per value.
local function ask(resource, build, timeoutMs, cancelled)
  counter = counter + 1
  local id = format('eval-%d-%08x', counter, math.random(0, 0x7fffffff))
  local entry = {}
  pending[id] = entry
  TriggerEvent('lugo:trace:eval', id, build(id), { resource = resource, timeoutMs = timeoutMs })
  local deadline = now() + timeoutMs
  while not entry.done and now() < deadline and not cancelled() do Wait(1) end
  pending[id] = nil
  if not entry.done then
    host.fail('unsupported', resource .. ' did not answer lugo:trace:eval in time. ' .. TRACE_HINT)
  end
  if not entry.ok then
    local e = entry.payload
    host.fail('failed', type(e) == 'table' and tostring(e.message or '') .. (e.stack and e.stack ~= '' and '\n' .. tostring(e.stack) or '') or tostring(e))
  end
  return entry
end

local function remote(resource, spec, cancelled)
  if GetResourceState(resource) ~= 'started' then host.fail('not_found', format('resource %s is not started', resource)) end
  local traced = false
  for _, item in ipairs(host.traceStatus().resources) do
    if item.resource == resource then traced = true end
  end
  if not traced then host.fail('unsupported', format('%s does not load the trace file on this side. %s', resource, TRACE_HINT)) end
  local function run(id)
    return format('local e = rawget(_G, "__lugo_eval") if not e or e.version ~= %d then return "!missing" end '
      .. 'TriggerEvent("lugo:eval:answer", %q, e.run(%s)) return true', E.version, id, literal(spec))
  end
  local entry = ask(resource, run, spec.timeoutMs + 1500, cancelled)
  if type(entry.payload) == 'table' and entry.payload[1] == '!missing' then
    ask(resource, function()
      return format('local f = assert(load(%q, "=lugo_eval", "t", _ENV)) local e = f() rawset(_G, "__lugo_eval", e) '
        .. 'AddEventHandler("onResourceStop", function(name) if name == "lugo_companion" then e.cleanup() end end) return true', E.source)
    end, 3000, cancelled)
    injected[resource] = true
    entry = ask(resource, run, spec.timeoutMs + 1500, cancelled)
  end
  local text = entry.text
  if type(text) ~= 'string' then host.fail('failed', resource .. ' sent no result') end
  local _, problem = host.json.decode(text)
  if problem then host.fail('failed', resource .. ' sent invalid JSON') end
  return text
end

-- E.call is the method eval.run. p holds the parameters of the request.
function E.call(p)
  local check = host.check
  local spec = {
    code = check.string(p, 'code'),
    session = check.string(p, 'session', nil),
    reset = check.boolean(p, 'reset', false),
    file = check.boolean(p, 'file', false),
    chunk = check.string(p, 'chunk', nil),
    timeoutMs = check.number(p, 'timeoutMs', 100, 110000, 5000),
    args = check.table(p, 'args', {}),
  }
  local resource = check.string(p, 'resource', host.resource)
  spec.argc = host.json.len(spec.args)
  if spec.argc > 64 then host.fail('invalid_argument', 'args holds at most 64 values') end
  if spec.session and not spec.session:match('^[%w_%-%.]+$') then host.fail('invalid_argument', 'session must be letters, digits, _ - or .') end
  if resource == host.resource then
    spec.cancelled = p.cancelled
    return E.run(spec)
  end
  return remote(resource, spec, p.cancelled)
end

-- E.attach connects the engine to the companion: host is the Lugo table and
-- source the engine text, kept to inject it into traced resources.
function E.attach(Lugo, source)
  if host then return end
  host, E.source = Lugo, source
  -- Local events only: nothing here is registered for the network.
  AddEventHandler('lugo:eval:record', function(record)
    if type(record) ~= 'table' or record.kind ~= 'probe' or type(record.data) ~= 'string' or #record.data > 4000 then return end
    local _, problem = Lugo.json.decode(record.data)
    if problem then return end
    local function text(value, limit) return type(value) == 'string' and value:sub(1, limit) or nil end
    Lugo.record({
      kind = 'probe', name = text(record.name, 256), resource = text(record.resource, 64), text = text(record.text, 1024),
      file = text(record.file, 256), line = type(record.line) == 'number' and record.line or nil, data = Lugo.json.raw(record.data),
    })
  end)
  AddEventHandler('lugo:trace:eval:result', function(id, resource, ok, payload)
    local entry = pending[id]
    if type(id) == 'string' and entry then
      entry.done, entry.ok, entry.payload = true, ok == true, payload
    end
  end)
  AddEventHandler('lugo:eval:answer', function(id, text)
    local entry = pending[id]
    if type(id) == 'string' and entry and type(text) == 'string' and #text <= 1048576 then entry.text = text end
  end)
  Lugo.onStop(function()
    E.cleanup()
    for resource in pairs(injected) do
      pcall(TriggerEvent, 'lugo:trace:eval', 'cleanup', 'if __lugo_eval then __lugo_eval.cleanup() end', { resource = resource })
    end
  end)
end

return E
