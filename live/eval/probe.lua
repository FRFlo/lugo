-- eval.probe, eval.unprobe, eval.probes. Runs through the eval engine in the
-- resource that owns the function: a = { action = 'add'|'remove'|'list', path, condition, maxHits }.
local E, a = __lugo_eval, ...
local pack, unpack, traceback, getinfo = table.pack, table.unpack, debug.traceback, debug.getinfo
local MAX_PROBES = 16

local function fail(code, message) return { fail = { code = code, message = message } } end

if a.action == 'list' then
  local list = {}
  for path, p in pairs(E.probes) do
    list[#list + 1] = { path = path, hits = p.hits, maxHits = p.maxHits, condition = p.condition, conditionErrors = p.conditionErrors, ageMs = GetGameTimer() - p.since }
  end
  table.sort(list, function(x, y) return x.path < y.path end)
  return { probes = list }
end

if a.action == 'remove' then
  local p = E.probes[a.path]
  if not p then return fail('not_found', a.path .. ' is not probed') end
  return p.remove('removed')
end

local parent, key, original = E.resolve(a.path)
if not parent then return fail('not_found', key) end
if type(original) ~= 'function' then return fail('invalid_argument', a.path .. ' is a ' .. type(original) .. ', not a function') end
if E.probes[a.path] then return fail('invalid_argument', a.path .. ' is already probed: call eval.unprobe first') end
local count = 0
for _ in pairs(E.probes) do count = count + 1 end
if count >= MAX_PROBES then return fail('invalid_argument', 'at most ' .. MAX_PROBES .. ' probes at once') end

-- The condition sees the call as args (with args.n) and nothing else of the call.
local conditionEnv = setmetatable({}, { __index = _G })
local condition
if a.condition then
  local err
  condition, err = load('return ' .. a.condition, '=condition', 't', conditionEnv)
  if not condition then return fail('invalid_argument', 'condition: ' .. err) end
end

local resource = GetCurrentResourceName()
local probe = { hits = 0, maxHits = a.maxHits or 50, condition = a.condition, conditionErrors = 0, since = GetGameTimer() }
local wrapper, restore

local function handler(e) return { e = e, stack = traceback('', 2) } end

local function record(path, hit, args, started, caller, outcome)
  local ms = GetGameTimer() - started
  local argsText = E.encList(args, { bytes = 1200, depth = 3, items = 10, str = 200 })
  local data = { '{"hit":', hit, ',"durationMs":', ms, ',"args":', argsText }
  local text = path .. '(' .. argsText:sub(2, -2):sub(1, 160) .. ')'
  if outcome[1] then
    local returns = E.encList({ n = outcome.n - 1, unpack(outcome, 2, outcome.n) }, { bytes = 1200, depth = 3, items = 10, str = 200 })
    data[#data + 1] = ',"returns":' .. returns
    text = text .. ' -> ' .. returns:sub(2, -2):sub(1, 120)
  else
    local failure = outcome[2]
    data[#data + 1] = ',"error":' .. E.enc(failure.e, { bytes = 600, depth = 2, items = 5, str = 400 }) .. ',"stack":' .. E.enc(failure.stack:sub(1, 600))
    text = text .. ' raised ' .. tostring(failure.e):sub(1, 120)
  end
  data[#data + 1] = '}'
  E.emit({ kind = 'probe', name = path, resource = resource, text = text .. ' (' .. ms .. ' ms)', file = caller and caller.file, line = caller and caller.line, data = table.concat(data) })
end

function probe.remove(reason)
  if probe.dead then return { removed = false } end
  probe.dead = true
  E.probes[a.path] = nil
  local restored = restore()
  return { removed = true, restored = restored, hits = probe.hits, reason = reason, note = not restored and 'the function was replaced after the probe, so it was left alone and the probe now only passes calls through' or nil }
end

-- The wrapper passes arguments, results (nils included), yields and errors of
-- the original through. Its own frame is the only difference a stack shows.
function wrapper(...)
  if probe.dead then return original(...) end
  local args = pack(...)
  if condition then
    conditionEnv.args = args
    local ok, matched = pcall(condition)
    if not ok then probe.conditionErrors = probe.conditionErrors + 1 end
    if not (ok and matched) then return original(...) end
  end
  probe.hits = probe.hits + 1
  local hit = probe.hits
  local info = getinfo(2, 'Sl')
  local caller = info and info.source:sub(1, 1) == '@' and { file = info.source:sub(2), line = info.currentline } or nil
  local started = GetGameTimer()
  local outcome = pack(xpcall(original, handler, ...))
  record(a.path, hit, args, started, caller, outcome)
  if hit >= probe.maxHits then probe.remove('maxHits reached') end
  if outcome[1] then return unpack(outcome, 2, outcome.n) end
  error(outcome[2].e, 0)
end

local ok, _, undo = pcall(E.swap, parent, key, wrapper)
if not ok then return fail('failed', 'cannot replace ' .. a.path .. ': ' .. tostring(_)) end
restore = undo
E.probes[a.path] = probe
return { path = a.path, maxHits = probe.maxHits, condition = probe.condition, defined = E.where(original) }
