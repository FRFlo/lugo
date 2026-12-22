-- Database access through oxmysql: the companion never opens a connection and
-- holds no credential. Table and column names come from the live schema and are
-- quoted; they are never taken from the request text.
LugoFixture = LugoFixture or {}
local F = LugoFixture

local maxPageRows = 1000
local maxResultBytes = 512 * 1024
local insertBatch = 100
local stageTTL = 600
local maxStagedRows = 300000

local function cut(message)
  message = tostring(message):gsub('%s+', ' ')
  return #message > 400 and message:sub(1, 400) .. '...' or message
end

local function oxmysql()
  if GetResourceState('oxmysql') ~= 'started' then
    Lugo.fail('unavailable', 'oxmysql is not started; the companion has no other database access')
  end
  return exports.oxmysql
end

-- await runs one oxmysql export and waits for its callback.
local function await(method, ...)
  local ox = oxmysql()
  local args = { ... }
  local p = promise.new()
  args[#args + 1] = function(result, err)
    if err then p:reject(err) else p:resolve(result) end
  end
  args[#args + 1] = GetCurrentResourceName()
  args[#args + 1] = true
  local ok, result = pcall(function()
    ox[method](ox, table.unpack(args, 1, #args))
    return Citizen.Await(p)
  end)
  if not ok then Lugo.fail('failed', 'database error: ' .. cut(result)) end
  return result
end

local function size(value, depth)
  local kind = type(value)
  if kind == 'string' then return #value + 2 end
  if kind ~= 'table' or (depth or 0) > 4 then return 8 end
  local total = 2
  for key, item in pairs(value) do total = total + size(key, 5) + size(item, (depth or 0) + 1) end
  return total
end

function F.str(params, key)
  local value = params[key]
  if type(value) ~= 'string' or value == '' then Lugo.fail('invalid_argument', key .. ' must be a non-empty string') end
  return value
end

function F.int(params, key, min, max, default)
  local value = params[key]
  if value == nil then value = default end
  if math.type(value) == 'float' and value == math.floor(value) then value = math.tointeger(value) end
  if math.type(value) ~= 'integer' or value < min or value > max then
    Lugo.fail('invalid_argument', ('%s must be an integer between %d and %d'):format(key, min, max))
  end
  return value
end

local function quote(name) return '`' .. name:gsub('`', '``') .. '`' end

local kinds = {}
for _, t in ipairs({ 'binary', 'varbinary', 'tinyblob', 'blob', 'mediumblob', 'longblob' }) do kinds[t] = 'hex' end
for _, t in ipairs({ 'tinyint', 'smallint', 'mediumint', 'int', 'integer', 'bigint', 'decimal', 'numeric',
  'float', 'double', 'real', 'year', 'date', 'time', 'datetime', 'timestamp' }) do kinds[t] = 'cast' end
for _, t in ipairs({ 'char', 'varchar', 'tinytext', 'text', 'mediumtext', 'longtext', 'enum', 'set' }) do kinds[t] = 'text' end
kinds.bit = 'bit'
kinds.json = 'json'

-- F.schema reads the live schema: name -> { type, columns, primary, indexes }.
function F.schema()
  local tables, list = {}, {}
  for _, row in ipairs(await('query', [[SELECT TABLE_NAME AS name, TABLE_TYPE AS type, TABLE_ROWS AS approx
    FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() ORDER BY TABLE_NAME]], {}) or {}) do
    local t = { name = row.name, type = row.type, rowsEstimate = tonumber(row.approx), columns = {}, primary = {}, indexes = {} }
    tables[t.name], list[#list + 1] = t, t
  end
  for _, row in ipairs(await('query', [[SELECT TABLE_NAME AS tbl, COLUMN_NAME AS name, COLUMN_TYPE AS type, DATA_TYPE AS kind,
    IS_NULLABLE AS nullable, COLUMN_KEY AS ckey, COLUMN_DEFAULT AS dflt, EXTRA AS extra
    FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() ORDER BY TABLE_NAME, ORDINAL_POSITION]], {}) or {}) do
    local t = tables[row.tbl]
    if t then
      t.columns[#t.columns + 1] = { name = row.name, type = row.type, dataType = tostring(row.kind):lower(),
        nullable = row.nullable == 'YES', key = row.ckey ~= '' and row.ckey or nil, default = row.dflt, extra = row.extra ~= '' and row.extra or nil }
    end
  end
  local byIndex = {}
  for _, row in ipairs(await('query', [[SELECT TABLE_NAME AS tbl, INDEX_NAME AS idx, NON_UNIQUE AS nonunique, COLUMN_NAME AS col
    FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = DATABASE() ORDER BY TABLE_NAME, INDEX_NAME, SEQ_IN_INDEX]], {}) or {}) do
    local t = tables[row.tbl]
    if t then
      local index = byIndex[row.tbl .. '\0' .. row.idx]
      if not index then
        index = { name = row.idx, unique = tonumber(row.nonunique) == 0, columns = {} }
        byIndex[row.tbl .. '\0' .. row.idx] = index
        t.indexes[#t.indexes + 1] = index
      end
      index.columns[#index.columns + 1] = row.col
      if row.idx == 'PRIMARY' then t.primary[#t.primary + 1] = row.col end
    end
  end
  return tables, list
end

Lugo.method('db.schema', function(params)
  local tables, list = F.schema()
  local wanted = params.tables
  local result = {}
  if wanted ~= nil then
    if type(wanted) ~= 'table' then Lugo.fail('invalid_argument', 'tables must be an array of names') end
    for _, name in ipairs(wanted) do
      if not tables[name] then Lugo.fail('not_found', ('table %s does not exist in the current database'):format(tostring(name))) end
      result[#result + 1] = tables[name]
    end
  else
    result = list
  end
  local truncated = #result > 300
  while #result > 300 do result[#result] = nil end
  local database = await('scalar', 'SELECT DATABASE()', {})
  return { database = database, tables = result, truncated = truncated }
end)

-- page keeps the first rows of a result, within the row and size limits.
local function page(result, limit)
  local rows, bytes, truncated = {}, 0, false
  for index, row in ipairs(result) do
    bytes = bytes + size(row)
    if index > limit or bytes > maxResultBytes then
      truncated = true
      break
    end
    rows[index] = type(row) == 'table' and Lugo.json.object(row) or row
  end
  return { rows = rows, rowCount = #rows, totalRows = #result, truncated = truncated }
end

Lugo.method('db.query', function(params)
  local sql, args = F.guard('read', F.str(params, 'sql'), params.params)
  local limit = F.int(params, 'maxRows', 1, maxPageRows, 200)
  local result = await('query', sql, args)
  if type(result) ~= 'table' then return { rows = {}, rowCount = 0, truncated = false } end
  return page(result, limit)
end)

-- db.execute sends the statement to oxmysql as it is: the user chose to give
-- the agent the whole database, so only the MySQL account limits it.
Lugo.method('db.execute', function(params)
  local sql = F.str(params, 'sql')
  local args = params.params
  if args ~= nil and type(args) ~= 'table' then Lugo.fail('invalid_argument', 'params must be an array') end
  local limit = F.int(params, 'maxRows', 1, maxPageRows, 200)
  local result = await('query', sql, args or {})
  Lugo.record({ kind = 'sql', name = 'db.execute', text = cut(sql:sub(1, 200)) })
  if type(result) == 'number' then return { affectedRows = result } end
  if type(result) ~= 'table' then return { affectedRows = 0 } end
  if result.affectedRows ~= nil then
    return { affectedRows = tonumber(result.affectedRows) or 0, insertId = tonumber(result.insertId), changedRows = tonumber(result.changedRows) }
  end
  return page(result, limit)
end)

-- table resolves a requested table against the live schema.
local function resolve(name)
  local tables = F.schema()
  local t = type(name) == 'string' and tables[name]
  if not t then Lugo.fail('not_found', ('table %s does not exist in the current database'):format(tostring(name))) end
  if t.type ~= 'BASE TABLE' then Lugo.fail('unsupported', ('%s is a view; only base tables can be snapshotted'):format(name)) end
  return t
end

-- usable lists the columns that can be copied, with how each one is cast so that
-- no precision is lost between the database and the snapshot file.
local function usable(t)
  local columns = {}
  for _, column in ipairs(t.columns) do
    local generated = column.extra and column.extra:upper():find('GENERATED', 1, true)
    if not generated then
      local kind = kinds[column.dataType]
      if not kind then
        Lugo.fail('unsupported', ('column %s.%s has type %s, which cannot be copied without loss'):format(t.name, column.name, column.type))
      end
      columns[#columns + 1] = { name = column.name, type = column.type, kind = kind }
    end
  end
  return columns
end

local function whereClause(columns, filters)
  if filters == nil then return '', {} end
  if type(filters) ~= 'table' then Lugo.fail('invalid_argument', 'where must be an array of {column, value}') end
  local byName = {}
  for _, column in ipairs(columns) do byName[column.name] = column end
  local parts, args = {}, {}
  for _, filter in ipairs(filters) do
    local column = type(filter) == 'table' and byName[filter.column]
    if not column then Lugo.fail('invalid_argument', ('where names an unknown column %s'):format(tostring(type(filter) == 'table' and filter.column))) end
    if column.kind ~= 'text' and column.kind ~= 'cast' then
      Lugo.fail('invalid_argument', ('column %s cannot be used in a filter'):format(column.name))
    end
    if filter.value == nil then
      parts[#parts + 1] = quote(column.name) .. ' IS NULL'
    else
      local kind = type(filter.value)
      if kind ~= 'string' and kind ~= 'number' and kind ~= 'boolean' then Lugo.fail('invalid_argument', 'where values are strings, numbers, booleans or null') end
      parts[#parts + 1] = quote(column.name) .. ' = ?'
      args[#args + 1] = filter.value
    end
  end
  if #parts == 0 then return '', args end
  return ' WHERE ' .. table.concat(parts, ' AND '), args
end

local reads = {
  hex = function(c) return 'HEX(' .. c .. ')' end,
  bit = function(c) return 'CAST(CAST(' .. c .. ' AS UNSIGNED) AS CHAR)' end,
  cast = function(c) return 'CAST(' .. c .. ' AS CHAR)' end,
  json = function(c) return 'CAST(' .. c .. ' AS CHAR)' end,
  text = function(c) return c end,
}
local writes = { hex = 'UNHEX(?)', bit = 'CAST(? AS UNSIGNED)', json = 'CAST(? AS JSON)' }

-- db.read returns one page of a table as text: every value is a string, and a
-- NULL is an absent key, so numbers, dates and binary data cross JSON intact.
Lugo.method('db.read', function(params)
  local t = resolve(params.table)
  local columns = usable(t)
  local where, args = whereClause(columns, params.where)
  local limit, offset = F.int(params, 'limit', 1, maxPageRows, 500), F.int(params, 'offset', 0, 2 ^ 31, 0)
  local select, names, order = {}, {}, {}
  for _, column in ipairs(columns) do
    local quoted = quote(column.name)
    select[#select + 1] = reads[column.kind](quoted) .. ' AS ' .. quoted
    names[#names + 1] = { name = column.name, type = column.type }
  end
  for _, name in ipairs(#t.primary > 0 and t.primary or {}) do order[#order + 1] = quote(name) end
  if #order == 0 then
    for _, column in ipairs(columns) do order[#order + 1] = quote(column.name) end
  end
  if #select == 0 then Lugo.fail('unsupported', t.name .. ' has no copyable column') end
  args[#args + 1], args[#args + 2] = limit + 1, offset
  local rows = await('query', ('SELECT %s FROM %s%s ORDER BY %s LIMIT ? OFFSET ?'):format(
    table.concat(select, ', '), quote(t.name), where, table.concat(order, ', ')), args) or {}
  local page, bytes = {}, 0
  for index = 1, math.min(#rows, limit) do
    local row = Lugo.json.object({})
    for key, value in pairs(rows[index]) do row[key] = tostring(value) end
    bytes = bytes + size(row)
    if bytes > maxResultBytes / 2 then
      if index == 1 then Lugo.fail('unsupported', ('a row of %s is too large to copy'):format(t.name)) end
      break
    end
    page[index] = row
  end
  local more = #page < #rows
  return { columns = names, rows = page, more = more }
end)

local staged = {}

-- db.stage keeps rows in memory until db.restore applies them in one transaction.
Lugo.method('db.stage', function(params)
  local id, rows = F.str(params, 'id'), params.rows
  local now = os.time()
  for key, item in pairs(staged) do
    if now - item.at > stageTTL then staged[key] = nil end
  end
  local item = staged[id] or { at = now, tables = {}, count = 0 }
  staged[id] = item
  if type(rows) ~= 'table' then Lugo.fail('invalid_argument', 'rows must be an array') end
  item.count = item.count + #rows
  if item.count > maxStagedRows then
    staged[id] = nil
    Lugo.fail('invalid_argument', 'the snapshot is too large to restore in one transaction')
  end
  local name = F.str(params, 'table')
  local list = item.tables[name] or {}
  item.tables[name] = list
  for _, row in ipairs(rows) do list[#list + 1] = row end
  return { staged = item.count }
end)

Lugo.method('db.unstage', function(params)
  staged[F.str(params, 'id')] = nil
  return {}
end)

local function transaction(queries)
  local message
  local handler = AddEventHandler('oxmysql:transaction-error', function(data)
    message = data and data.message
  end)
  local ok, result = pcall(await, 'transaction', queries, {})
  RemoveEventHandler(handler)
  if not ok then error(result, 0) end
  return result, message
end

-- db.restore replaces, in one transaction, the rows in scope with the staged
-- rows: delete the scope in reverse order, then insert in order.
Lugo.method('db.restore', function(params)
  local id = F.str(params, 'id')
  local item = staged[id]
  staged[id] = nil
  if not item then Lugo.fail('not_found', 'no staged rows for this restore; they expire after ten minutes') end
  if type(params.tables) ~= 'table' or #params.tables == 0 then Lugo.fail('invalid_argument', 'tables must list the scope') end
  local plans = {}
  for _, scope in ipairs(params.tables) do
    local t = resolve(scope.table)
    local columns = usable(t)
    local where, args = whereClause(columns, scope.where)
    plans[#plans + 1] = { t = t, columns = columns, where = where, args = args, rows = item.tables[t.name] or {} }
  end
  local queries = {}
  for index = #plans, 1, -1 do
    local plan = plans[index]
    queries[#queries + 1] = { 'DELETE FROM ' .. quote(plan.t.name) .. plan.where, plan.args }
  end
  for _, plan in ipairs(plans) do
    local names = {}
    for _, column in ipairs(plan.columns) do names[#names + 1] = quote(column.name) end
    for first = 1, #plan.rows, insertBatch do
      local groups, args = {}, {}
      for index = first, math.min(first + insertBatch - 1, #plan.rows) do
        local values, row = {}, plan.rows[index]
        for _, column in ipairs(plan.columns) do
          local value = row[column.name]
          if value == nil then
            values[#values + 1] = 'NULL'
          else
            values[#values + 1] = writes[column.kind] or '?'
            args[#args + 1] = tostring(value)
          end
        end
        groups[#groups + 1] = '(' .. table.concat(values, ', ') .. ')'
      end
      queries[#queries + 1] = { ('INSERT INTO %s (%s) VALUES %s'):format(quote(plan.t.name), table.concat(names, ', '), table.concat(groups, ', ')), args }
    end
  end
  local committed, message = transaction(queries)
  if committed ~= true then
    Lugo.fail('failed', 'the restore was rolled back: ' .. (message and cut(message) or 'see the server console'))
  end
  Lugo.record({ kind = 'sql', name = 'db.restore', text = ('restored %d tables'):format(#plans) })
  return { tables = #plans, statements = #queries }
end)
