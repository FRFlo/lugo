-- Framework adapters. Each one answers the same small interface; every change is
-- read back and the method fails when the value is not what was asked for.
--
--   player(src)                    -> handle or nil
--   read(p)                        -> { characterId, job, accounts, metadata }
--   setMoney / setJob / setMeta    -> (src, p, ...)
--   jobs()                         -> { [name] = { label, grades = { {grade, name, label} } } }
--   native                         -> inventory the framework ships, or nil
-- An inventory is { name, count(src, p, item), list(src, p), add(src, p, item, n, meta), remove(src, p, item, n) }.
LugoFixture = LugoFixture or {}
local F = LugoFixture

local function started(resource) return GetResourceState(resource) == 'started' end

local function number(value) return tonumber(value) or 0 end

local function sortedGrades(grades)
  local list = {}
  for key, grade in pairs(grades or {}) do
    list[#list + 1] = { grade = tonumber(key) or 0, name = grade.name, label = grade.label }
  end
  table.sort(list, function(a, b) return a.grade < b.grade end)
  return list
end

local function jobTable(jobs)
  local result = {}
  for name, job in pairs(jobs or {}) do result[name] = { label = job.label, grades = sortedGrades(job.grades) } end
  return result
end

local ox = {
  name = 'ox_inventory',
  count = function(src, _, item) return number(exports.ox_inventory:GetItemCount(src, item)) end,
  list = function(src)
    local list = {}
    for _, slot in pairs(exports.ox_inventory:GetInventoryItems(src) or {}) do
      if slot.name and number(slot.count) > 0 then
        list[#list + 1] = { name = slot.name, label = slot.label, count = slot.count, slot = slot.slot }
      end
    end
    return list
  end,
  add = function(src, _, item, count, metadata)
    local ok, response = exports.ox_inventory:AddItem(src, item, count, metadata)
    return ok and true or false, ok and nil or tostring(response)
  end,
  remove = function(src, _, item, count)
    local ok, response = exports.ox_inventory:RemoveItem(src, item, count)
    return ok and true or false, ok and nil or tostring(response)
  end,
}

local esx = { name = 'es_extended', resource = 'es_extended' }
local function esxObject() return exports.es_extended:getSharedObject() end
function esx.player(src) return esxObject().GetPlayerFromId(src) end
function esx.read(p)
  local job = p.getJob()
  local accounts = {}
  for _, account in ipairs(p.getAccounts()) do accounts[account.name] = account.money end
  return {
    characterId = p.identifier,
    job = { name = job.name, label = job.label, grade = job.grade, gradeLabel = job.grade_label, onDuty = job.onDuty },
    accounts = Lugo.json.object(accounts),
    metadata = Lugo.json.object(p.getMeta and p.getMeta() or p.metadata or {}),
  }
end
function esx.setMoney(_, p, account, amount) p.setAccountMoney(account, amount, 'lugo') end
function esx.setJob(_, p, job, grade) p.setJob(job, grade) end
function esx.setMeta(_, p, key, value) p.setMeta(key, value) end
function esx.jobs() return jobTable(esxObject().GetJobs()) end
esx.native = {
  name = 'es_extended',
  count = function(_, p, item)
    local entry = p.getInventoryItem(item)
    return entry and number(entry.count) or 0
  end,
  list = function(_, p)
    local list = {}
    for _, entry in ipairs(p.getInventory()) do
      if number(entry.count) > 0 then list[#list + 1] = { name = entry.name, label = entry.label, count = entry.count } end
    end
    return list
  end,
  add = function(_, p, item, count)
    if not p.canCarryItem(item, count) then return false, 'the player cannot carry that much' end
    return p.addInventoryItem(item, count) and true or false
  end,
  remove = function(_, p, item, count) return p.removeInventoryItem(item, count) and true or false end,
}

local function qbRead(p)
  local data = p.PlayerData
  local job = data.job or {}
  local grade = job.grade or {}
  return {
    characterId = data.citizenid,
    job = { name = job.name, label = job.label, grade = tonumber(grade.level) or 0, gradeLabel = grade.name, onDuty = job.onduty },
    accounts = Lugo.json.object(data.money or {}),
    metadata = Lugo.json.object(data.metadata or {}),
  }
end

local qb = { name = 'qb-core', resource = 'qb-core', read = qbRead }
function qb.player(src) return exports['qb-core']:GetPlayer(src) end
function qb.setMoney(_, p, account, amount) p.Functions.SetMoney(account, amount, 'lugo') end
function qb.setJob(_, p, job, grade) p.Functions.SetJob(job, tostring(grade)) end
function qb.setMeta(_, p, key, value) p.Functions.SetMetaData(key, value) end
function qb.jobs() return jobTable(exports['qb-core']:GetCoreObject().Shared.Jobs) end
do
  local function qbItems(p)
    local list = {}
    for _, item in pairs(p.PlayerData.items or {}) do
      if item.name and number(item.amount) > 0 then list[#list + 1] = { name = item.name, label = item.label, count = item.amount, slot = item.slot } end
    end
    return list
  end
  local function total(p, name)
    local count = 0
    for _, item in ipairs(qbItems(p)) do
      if item.name == name then count = count + item.count end
    end
    return count
  end
  -- Recent qb-core moved items to qb-inventory; older ones keep Player.Functions.AddItem.
  qb.native = {
    name = 'qb-inventory',
    count = function(_, p, item) return total(p, item) end,
    list = function(_, p) return qbItems(p) end,
    add = function(src, p, item, count, metadata)
      if p.Functions.AddItem then return p.Functions.AddItem(item, count, nil, metadata) and true or false end
      return exports['qb-inventory']:AddItem(src, item, count, nil, metadata, 'lugo') and true or false
    end,
    remove = function(src, p, item, count)
      if p.Functions.RemoveItem then return p.Functions.RemoveItem(item, count) and true or false end
      return exports['qb-inventory']:RemoveItem(src, item, count, nil, 'lugo') and true or false
    end,
  }
end

local qbx = { name = 'qbx_core', resource = 'qbx_core', read = qbRead }
function qbx.player(src) return exports.qbx_core:GetPlayer(src) end
function qbx.setMoney(src, _, account, amount) exports.qbx_core:SetMoney(src, account, amount, 'lugo') end
function qbx.setJob(src, _, job, grade) exports.qbx_core:SetJob(src, job, tonumber(grade)) end
function qbx.setMeta(src, _, key, value) exports.qbx_core:SetMetadata(src, key, value) end
function qbx.jobs() return jobTable(exports.qbx_core:GetJobs()) end

local order = { qbx, qb, esx }

-- F.framework returns the running adapter, or nil. The qbx bridge also provides
-- qb-core, hence the order.
function F.framework()
  for _, adapter in ipairs(order) do
    if started(adapter.resource) then return adapter end
  end
end

-- F.inventory prefers ox_inventory, which every framework can run on.
function F.inventory(adapter)
  if started('ox_inventory') then return ox end
  return adapter and adapter.native
end

local function requireFramework()
  local adapter = F.framework()
  if not adapter then Lugo.fail('unsupported', 'no supported framework is running (es_extended, qb-core or qbx_core)') end
  return adapter
end

-- F.target resolves the declared player and its framework handle.
function F.target(params)
  local adapter = requireFramework()
  local identifier = F.str(params, 'identifier')
  local src = Lugo.source(identifier)
  if not src then Lugo.fail('unavailable', 'the client is not connected') end
  local p = adapter.player(src)
  if not p then Lugo.fail('unavailable', 'the player is connected but has no loaded character in ' .. adapter.name) end
  return adapter, src, p
end

local function inventoryCounts(inventory, src, p)
  local counts = Lugo.json.object({})
  for _, item in ipairs(inventory.list(src, p)) do counts[item.name] = (counts[item.name] or 0) + number(item.count) end
  return counts
end

-- F.state is what fixtures capture and compare: no metadata, which frameworks
-- fill with timers.
function F.state(adapter, src, p)
  local read = adapter.read(p)
  local state = { name = adapter.name, characterId = read.characterId, job = read.job, accounts = read.accounts }
  local inventory = F.inventory(adapter)
  if inventory then state.inventory = inventoryCounts(inventory, src, p) end
  return state
end

local function capture(label, fn)
  local ok, err = pcall(fn)
  if not ok then Lugo.fail('failed', label .. ' raised an error: ' .. tostring(type(err) == 'table' and err.message or err):sub(1, 300)) end
end

Lugo.method('framework.info', function(params)
  local adapter = F.framework()
  local result = { framework = adapter and adapter.name or 'none', supported = adapter ~= nil, inventory = 'none' }
  if adapter then
    result.version = GetResourceMetadata(adapter.resource, 'version', 0)
    local inventory = F.inventory(adapter)
    if inventory then
      result.inventory = inventory.name
      result.inventoryVersion = GetResourceMetadata(inventory.name, 'version', 0)
    end
    if params.jobs == true then
      local jobs = {}
      for name, job in pairs(adapter.jobs()) do jobs[#jobs + 1] = { name = name, label = job.label, grades = job.grades } end
      table.sort(jobs, function(a, b) return a.name < b.name end)
      result.jobsTotal = #jobs
      while #jobs > 100 do jobs[#jobs] = nil end
      result.jobs = jobs
    end
  elseif started('ox_core') then
    result.framework = 'ox_core'
  end
  return result
end)

Lugo.method('framework.player', function(params)
  local adapter, src, p = F.target(params)
  local read = adapter.read(p)
  local inventory = F.inventory(adapter)
  local result = {
    framework = adapter.name, characterId = read.characterId, job = read.job,
    accounts = read.accounts, metadata = read.metadata, inventoryName = inventory and inventory.name or 'none',
  }
  if inventory then
    local items = inventory.list(src, p)
    result.itemsTotal = #items
    while #items > 200 do items[#items] = nil end
    result.inventory = items
  end
  return result
end)

local function itemChange(params, sign)
  local adapter, src, p = F.target(params)
  local inventory = F.inventory(adapter)
  if not inventory then Lugo.fail('unsupported', 'this framework has no inventory without ox_inventory') end
  local item, count = F.str(params, 'item'), F.int(params, 'count', 1, 100000)
  local metadata = sign > 0 and params.metadata or nil
  if metadata ~= nil and type(metadata) ~= 'table' then Lugo.fail('invalid_argument', 'metadata must be an object') end
  local before = inventory.count(src, p, item)
  local ok, reason
  capture(sign > 0 and 'give_item' or 'remove_item', function()
    ok, reason = (sign > 0 and inventory.add or inventory.remove)(src, p, item, count, metadata)
  end)
  local after = inventory.count(src, adapter.player(src) or p, item)
  if after ~= before + sign * count then
    Lugo.fail('failed', ('%s did not change by %d (before %d, after %d)%s'):format(item, sign * count, before, after,
      reason and (': ' .. reason) or (ok == false and '; the inventory refused it, possibly because it is full or the item does not exist' or '')))
  end
  return { item = item, before = before, after = after, inventory = inventory.name }
end

Lugo.method('framework.give_item', function(params) return itemChange(params, 1) end)
Lugo.method('framework.remove_item', function(params) return itemChange(params, -1) end)

Lugo.method('framework.set_money', function(params)
  local adapter, src, p = F.target(params)
  local account, amount = F.str(params, 'account'), params.amount
  if type(amount) ~= 'number' or amount ~= amount or amount < 0 or amount == math.huge then
    Lugo.fail('invalid_argument', 'amount must be a finite number of at least 0')
  end
  local before = adapter.read(p).accounts[account]
  if before == nil then Lugo.fail('not_found', ('account %s does not exist for this player'):format(account)) end
  capture('set_money', function() adapter.setMoney(src, p, account, amount) end)
  local after = adapter.read(adapter.player(src) or p).accounts[account]
  if type(after) ~= 'number' or math.abs(after - amount) > 1e-6 then
    Lugo.fail('failed', ('account %s is %s after the change instead of %s (before %s)'):format(account, tostring(after), tostring(amount), tostring(before)))
  end
  return { account = account, before = before, after = after }
end)

Lugo.method('framework.set_job', function(params)
  local adapter, src, p = F.target(params)
  local job, grade = F.str(params, 'job'), F.int(params, 'grade', 0, 1000, 0)
  if not adapter.jobs()[job] then Lugo.fail('not_found', ('job %s does not exist; framework.info with jobs lists them'):format(job)) end
  local before = adapter.read(p).job
  capture('set_job', function() adapter.setJob(src, p, job, grade) end)
  local after = adapter.read(adapter.player(src) or p).job
  if after.name ~= job or number(after.grade) ~= grade then
    Lugo.fail('failed', ('the job is %s grade %s after the change instead of %s grade %d; the grade may not exist'):format(tostring(after.name), tostring(after.grade), job, grade))
  end
  return { before = before, after = after }
end)

local function same(a, b)
  if type(a) ~= type(b) then return false end
  if type(a) ~= 'table' then return a == b end
  for key, value in pairs(a) do
    if not same(value, b[key]) then return false end
  end
  for key in pairs(b) do
    if a[key] == nil then return false end
  end
  return true
end

Lugo.method('framework.set_metadata', function(params)
  local adapter, src, p = F.target(params)
  local key, value = F.str(params, 'key'), params.value
  if value == nil then Lugo.fail('invalid_argument', 'value is required') end
  local before = adapter.read(p).metadata[key]
  capture('set_metadata', function() adapter.setMeta(src, p, key, value) end)
  local after = adapter.read(adapter.player(src) or p).metadata[key]
  if not same(after, value) then
    Lugo.fail('failed', ('metadata %s did not take the requested value in %s'):format(key, adapter.name))
  end
  return { key = key, before = before, after = after }
end)
