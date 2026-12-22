-- eval.patch, eval.unpatch, eval.patches. a = { action = 'add'|'remove'|'list', path, source }.
local E, a = __lugo_eval, ...
local NOTE = 'The file on disk is unchanged: restarting the resource drops this patch. Callers that kept the old function in a variable keep running the old code.'

local function fail(code, message) return { fail = { code = code, message = message } } end

if a.action == 'list' then
  local list = {}
  for path, p in pairs(E.patches) do list[#list + 1] = { path = path, replaced = p.replaced, joined = p.joined, ageMs = GetGameTimer() - p.since } end
  table.sort(list, function(x, y) return x.path < y.path end)
  return { patches = list }
end

if a.action == 'remove' then
  local p = E.patches[a.path]
  if not p then return fail('not_found', a.path .. ' is not patched') end
  return p.remove('removed')
end

local parent, key, old = E.resolve(a.path)
if not parent then return fail('not_found', key) end
if type(old) ~= 'function' then return fail('invalid_argument', a.path .. ' is a ' .. type(old) .. ', not a function') end
if E.patches[a.path] then return fail('invalid_argument', a.path .. ' is already patched: call eval.unpatch first') end

-- The new function is compiled with the old one's upvalue names declared as
-- locals, so that it can be joined to the very same variables.
local names, index = {}, {}
local i = 1
while true do
  local name = debug.getupvalue(old, i)
  if not name then break end
  if name ~= '_ENV' and name:match('^[%a_][%w_]*$') and not index[name] then
    index[name] = i
    names[#names + 1] = name
  end
  i = i + 1
end
local prelude = #names > 0 and ('local ' .. table.concat(names, ', ') .. '; ') or ''
local chunk, err = load(prelude .. 'return ' .. a.source, '=patch:' .. a.path, 't', _G)
if not chunk then return fail('invalid_argument', 'source: ' .. err .. ' (it must be one function expression)') end
local ok, new = pcall(chunk)
if not ok or type(new) ~= 'function' then return fail('invalid_argument', 'source must be a function expression such as function(a, b) ... end') end

local joined, kept, lost = {}, {}, nil
if debug.upvaluejoin then
  local used = {}
  i = 1
  while true do
    local name = debug.getupvalue(new, i)
    if not name then break end
    if index[name] and not used[name] then
      debug.upvaluejoin(new, i, old, index[name])
      used[name] = true
      joined[#joined + 1] = name
    end
    i = i + 1
  end
  for _, name in ipairs(names) do
    if not used[name] then kept[#kept + 1] = name end
  end
else
  lost = names
end

local okSwap, _, undo = pcall(E.swap, parent, key, new)
if not okSwap then return fail('failed', 'cannot replace ' .. a.path .. ': ' .. tostring(_)) end
local patch = { since = GetGameTimer(), replaced = E.where(old), joined = joined }
function patch.remove(reason)
  if patch.dead then return { removed = false } end
  patch.dead = true
  E.patches[a.path] = nil
  local restored = undo()
  return { removed = true, restored = restored, reason = reason, note = not restored and 'the function was replaced after the patch, so it was left alone' or nil }
end
E.patches[a.path] = patch
return {
  path = a.path, replaced = patch.replaced, params = debug.getinfo(new, 'u').nparams, oldParams = debug.getinfo(old, 'u').nparams,
  joined = joined, unusedUpvalues = kept, lostUpvalues = lost, note = NOTE,
}
