-- Lugo companion: client core. Runs the methods the server asks for and sends
-- observations back. It only answers the server: a request raised by another
-- client script on this machine (a local event) is ignored.

local Lugo = Lugo
local json = Lugo.json
local format = string.format

local MAX_RUNNING = 16
local INLINE_RESULT = 4096
local LATENT_BPS = 128 * 1024
local OUTBOX = 300
local BATCH = 50
-- The server drops a player above 128 KiB/s of net events (netEventSize). Four
-- flushes a second of this size leave most of that budget to the game scripts.
local BATCH_BYTES = 12 * 1024

local CODES = {
  not_configured = true, not_allowed = true, invalid_argument = true, unavailable = true, timeout = true,
  not_found = true, stopped = true, failed = true, unsupported = true,
}

-- Entries are batched: one reliable event per flush keeps us far below the
-- server's network event rate limit.
local outbox, lost = {}, 0

local function trim(value, limit)
  if value == nil then return nil end
  value = tostring(value)
  return #value > limit and value:sub(1, limit) or value
end

local function sizeOf(entry)
  return 64 + #(entry.text or '') + #(entry.data or '') + #(entry.name or '') + #(entry.file or '')
end

function Lugo.record(entry)
  if type(entry) ~= 'table' or type(entry.kind) ~= 'string' then return end
  if #outbox >= OUTBOX then
    table.remove(outbox, 1)
    lost = lost + 1
  end
  local data
  if entry.data ~= nil then
    data = json.encode(entry.data, { maxBytes = 4096, maxDepth = 5, maxItems = 50, maxString = 1024 })
  end
  outbox[#outbox + 1] = {
    kind = entry.kind, name = trim(entry.name, 256), resource = trim(entry.resource, 64), text = trim(entry.text, 4096),
    file = trim(entry.file, 256), line = entry.line, data = data,
  }
end

CreateThread(function()
  while true do
    Wait(250)
    if lost > 0 then
      outbox[#outbox + 1] = { kind = 'log', text = format('companion client buffer overflowed: %d entries lost', lost) }
      lost = 0
    end
    if #outbox > 0 then
      local batch, bytes = {}, 0
      while #outbox > 0 and #batch < BATCH do
        bytes = bytes + sizeOf(outbox[1])
        if #batch > 0 and bytes > BATCH_BYTES then break end
        batch[#batch + 1] = table.remove(outbox, 1)
      end
      TriggerServerEvent('lugo:entries', batch)
    end
  end
end)

-- Calls ---------------------------------------------------------------------------------

local running, runningCount = {}, 0

local function reply(id, ok, payload)
  if ok then
    local text = json.encode(payload == nil and json.object({}) or payload, { maxBytes = 512 * 1024 })
    if not text then return reply(id, false, { code = 'failed', message = 'the result is too large' }) end
    if #text > INLINE_RESULT then
      TriggerLatentServerEvent('lugo:result', LATENT_BPS, id, true, text)
    else
      TriggerServerEvent('lugo:result', id, true, text)
    end
  else
    TriggerServerEvent('lugo:result', id, false, payload)
  end
end

local function onError(e)
  if type(e) == 'table' and e.lugoError then return e end
  return { lugoError = true, code = 'failed', message = tostring(e), stack = debug.traceback('', 2) }
end

RegisterNetEvent('lugo:call')
AddEventHandler('lugo:call', function(id, method, params, timeoutMs)
  if type(source) ~= 'number' then return end
  if type(id) ~= 'string' or #id > 80 or type(method) ~= 'string' or #method > 64 then return end
  if runningCount >= MAX_RUNNING then
    return reply(id, false, { code = 'unavailable', message = 'too many client calls in flight' })
  end
  local fn = Lugo.methods[method]
  if not fn then
    return reply(id, false, { code = 'not_found', message = 'unknown client method ' .. method })
  end
  if type(params) ~= 'table' then params = {} end
  timeoutMs = type(timeoutMs) == 'number' and math.max(100, math.min(timeoutMs, 120000)) or 10000
  local state = { cancelled = false }
  running[id] = state
  runningCount = runningCount + 1
  local function done()
    if running[id] == state then
      running[id] = nil
      runningCount = runningCount - 1
    end
  end
  -- The server has already given up by then: stop quietly and send nothing.
  SetTimeout(timeoutMs + 500, function()
    state.cancelled = true
    done()
  end)
  local ctx = { id = id, method = method, cancelled = function() return state.cancelled end }
  CreateThread(function()
    local ok, result = xpcall(fn, onError, params, ctx)
    local live = running[id] == state and not state.cancelled
    done()
    if not live then return end
    if ok then
      reply(id, true, result)
    else
      local message = result.message
      if result.stack then message = message .. '\n' .. result.stack:sub(1, 2048) end
      reply(id, false, { code = CODES[result.code] and result.code or 'failed', message = message:sub(1, 4096) })
    end
  end)
end)

RegisterNetEvent('lugo:cancel')
AddEventHandler('lugo:cancel', function(id)
  if type(source) ~= 'number' or type(id) ~= 'string' then return end
  local state = running[id]
  if state then
    state.cancelled = true
    running[id] = nil
    runningCount = runningCount - 1
  end
end)

RegisterNetEvent('lugo:stop')
AddEventHandler('lugo:stop', function()
  if type(source) ~= 'number' then return end
  for _, state in pairs(running) do state.cancelled = true end
  running, runningCount = {}, 0
  Lugo.stop()
end)

Lugo.method('companion.status', function()
  return {
    version = GetResourceMetadata(Lugo.resource, 'version', 0),
    running = runningCount,
    listeners = Lugo.listening(),
    trace = Lugo.traceStatus(),
  }
end)
