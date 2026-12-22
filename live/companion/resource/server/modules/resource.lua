-- resource.*: list, refresh and change the state of server resources, and
-- confirm the outcome from GetResourceState and the script errors that appeared.

local Lugo = Lugo
local check = Lugo.check
local format = string.format

local starts = {}

AddEventHandler('onResourceStart', function(name)
  if type(name) == 'string' then starts[name] = (starts[name] or 0) + 1 end
end)

local function resourceName(params)
  local name = check.string(params, 'name')
  if #name > 64 or not name:match('^[%w_%-%.]+$') then
    Lugo.fail('invalid_argument', 'name is not a valid resource name')
  end
  return name
end

local function allNames()
  local names = {}
  for i = 0, GetNumResources() - 1 do names[#names + 1] = GetResourceByFindIndex(i) end
  table.sort(names)
  return names
end

local function meta(name, key)
  local value = GetResourceMetadata(name, key, 0)
  return value ~= '' and value or nil
end

Lugo.method('resource.list', function(params)
  local state = check.string(params, 'state', nil)
  local contains = check.string(params, 'contains', nil)
  local limit = check.number(params, 'limit', 1, 500, 200)
  local offset = check.number(params, 'offset', 0, nil, 0)
  local list, total = {}, 0
  for _, name in ipairs(allNames()) do
    local current = GetResourceState(name)
    if (not state or state == current) and (not contains or name:find(contains, 1, true)) then
      total = total + 1
      if total > offset and #list < limit then
        list[#list + 1] = {
          name = name, state = current, version = meta(name, 'version'), author = meta(name, 'author'),
          description = meta(name, 'description'), path = GetResourcePath(name),
        }
      end
    end
  end
  return { resources = list, total = total, next = offset + #list < total and offset + #list or nil }
end)

-- settle waits until the resource reaches the wanted state, or the call is
-- about to time out. It gives up early when the resource sits in a resting
-- state that is not the wanted one.
local function settle(name, wanted, ctx)
  local started = GetGameTimer()
  local limit = ctx.deadline - 700
  while not ctx.cancelled() do
    local state = GetResourceState(name)
    if wanted(state) then return state, true end
    local resting = state == 'stopped' or state == 'uninitialized' or state == 'missing'
    if GetGameTimer() >= limit or (resting and GetGameTimer() - started >= 1500) then return state, false end
    Wait(100)
  end
  return GetResourceState(name), false
end

local function errorsSince(seq)
  Wait(300)
  local list = Lugo.errorsSince(seq)
  while #list > 20 do table.remove(list, 1) end
  return list
end

local function operate(params, ctx, verb)
  local name = resourceName(params)
  local before = GetResourceState(name)
  if before == 'missing' or before == 'unknown' then
    Lugo.fail('not_found', format('resource %s does not exist; add its files and call resource.refresh', name))
  end
  if name == Lugo.resource then
    if verb == 'stop' then
      Lugo.fail('not_allowed', 'lugo_companion carries this very connection: it cannot be stopped from here')
    end
    -- The answer must leave before the resource goes down: the caller then
    -- waits for a new boot id.
    SetTimeout(500, function() ExecuteCommand('restart ' .. Lugo.resource) end)
    return { name = name, previousState = before, restarting = true, confirmed = false, boot = Lugo.boot, errors = {} }
  end
  local seq, startsBefore = Lugo.errorSeq(), starts[name] or 0
  local wanted
  if verb == 'stop' then
    wanted = function(state) return state == 'stopped' end
    if before ~= 'stopped' then StopResource(name) end
  else
    local started = function(state) return state == 'started' end
    if verb == 'start' then
      wanted = started
      if before ~= 'started' then StartResource(name) end
    else
      -- ensure and restart restart a running resource: a new start proves it.
      wanted = function(state) return started(state) and (starts[name] or 0) > startsBefore end
      ExecuteCommand(verb .. ' ' .. name)
    end
  end
  local state, confirmed = settle(name, wanted, ctx)
  return { name = name, previousState = before, state = state, confirmed = confirmed, errors = errorsSince(seq) }
end

for _, verb in ipairs({ 'start', 'stop', 'ensure', 'restart' }) do
  Lugo.method('resource.' .. verb, function(params, ctx) return operate(params, ctx, verb) end)
end

Lugo.method('resource.refresh', function(params, ctx)
  local seq = Lugo.errorSeq()
  local before = allNames()
  ExecuteCommand('refresh')
  local after
  repeat
    Wait(300)
    local last = after
    after = allNames()
    local stable = last and #last == #after
  until stable or ctx.cancelled() or GetGameTimer() >= ctx.deadline - 700
  local known, now = {}, {}
  for _, name in ipairs(before) do known[name] = true end
  for _, name in ipairs(after) do now[name] = true end
  local added, removed = {}, {}
  for _, name in ipairs(after) do if not known[name] then added[#added + 1] = name end end
  for _, name in ipairs(before) do if not now[name] then removed[#removed + 1] = name end end
  return { added = added, removed = removed, total = #after, errors = errorsSince(seq) }
end)
