-- eval.inspect. a = { path, globals, maxKeys }: one value by path, or the globals a resource defined itself.
local E, a = __lugo_eval, ...
local function fail(code, message) return { fail = { code = code, message = message } } end

-- Standard Lua and the FiveM runtime. Natives are skipped by their kind: C functions, citizen:/ scripts
-- and the chunks the native loader names after the native (@GetEntityCoords.lua).
local STANDARD = {}
for name in ([[_G _VERSION _ENV assert collectgarbage coroutine debug dofile error getmetatable io ipairs load loadfile math msgpack next os
  pairs pcall print rawequal rawget rawlen rawset require select setmetatable string table tonumber tostring type utf8 warn xpcall json
  Citizen exports source vector2 vector3 vector4 quat vec vec2 vec3 vec4 Wait CreateThread SetTimeout ClearTimeout AddEventHandler RemoveEventHandler
  RegisterNetEvent RegisterServerEvent TriggerEvent TriggerServerEvent TriggerClientEvent TriggerLatentServerEvent TriggerLatentClientEvent
  TriggerServerEventInternal TriggerClientEventInternal RegisterCommand promise lib module]]):gmatch('%S+') do STANDARD[name] = true end

local function describe(v)
  local kind = type(v)
  if kind == 'function' then return { type = kind, at = E.where(v) } end
  if kind == 'table' or kind == 'string' or kind == 'number' or kind == 'boolean' then
    return { type = kind, value = kind ~= 'table' and v or nil }
  end
  return { type = kind }
end

if a.globals then
  local list = {}
  for name, v in pairs(_G) do
    if type(name) == 'string' and not STANDARD[name] and name:sub(1, 6) ~= '__lugo' then
      local own = true
      if type(v) == 'function' then
        local info = debug.getinfo(v, 'S')
        own = info.what ~= 'C' and info.source:sub(1, 10) ~= '@citizen:/' and info.source ~= '@' .. name .. '.lua'
      end
      if own then
        local item = describe(v)
        item.name = name
        list[#list + 1] = item
      end
    end
  end
  table.sort(list, function(x, y) return x.name < y.name end)
  local limit = a.maxKeys or 100
  local total = #list
  for j = total, limit + 1, -1 do list[j] = nil end
  return { globals = list, total = total }
end

local parent, key, value = E.resolve(a.path)
if not parent then return fail('not_found', key) end
local info = { path = a.path, type = type(value) }

if type(value) == 'table' then
  local names, count = {}, 0
  for k in next, value do
    count = count + 1
    if count <= 5000 then names[#names + 1] = k end
  end
  table.sort(names, function(x, y) return tostring(x) < tostring(y) end)
  local limit = a.maxKeys or 100
  local keys = {}
  for j = 1, math.min(#names, limit) do
    local item = describe(value[names[j]])
    item.key = names[j]
    keys[j] = item
  end
  info.count, info.length, info.keys, info.moreKeys = count, #value, keys, count > limit and count - limit or nil
  local meta = getmetatable(value)
  if type(meta) == 'table' then
    local fields = {}
    for k, v in pairs(meta) do fields[#fields + 1] = { key = k, type = type(v), at = type(v) == 'function' and E.where(v) or nil } end
    table.sort(fields, function(x, y) return tostring(x.key) < tostring(y.key) end)
    info.metatable = fields
  end
elseif type(value) == 'function' then
  local d = debug.getinfo(value, 'Su')
  info.kind, info.at, info.lastLine, info.params, info.vararg = d.what == 'C' and 'builtin' or 'lua', E.where(value), d.lastlinedefined, d.nparams, d.isvararg
  local ups = {}
  for j = 1, 30 do
    local name, upvalue = debug.getupvalue(value, j)
    if not name then break end
    ups[#ups + 1] = { name = name, value = upvalue }
  end
  info.upvalues = ups
else
  info.value = value
end
return info
