-- Runs the companion's fixture modules against mocked FiveM globals, framework
-- exports and oxmysql. Usage: lua lua_test.lua <server modules directory>

local dir = assert(arg[1], 'server modules directory expected')

-- Harness ---------------------------------------------------------------------

local methods, records = {}, {}
local objects = setmetatable({}, { __mode = 'k' })
Lugo = {
  method = function(name, fn) methods[name] = fn end,
  fail = function(code, message) error({ lugoError = true, code = code, message = message }, 0) end,
  record = function(entry) records[#records + 1] = entry end,
  json = { object = function(t) objects[t] = true; return t end },
}
local connected = { ['license:abc'] = 7 }
function Lugo.source(identifier) return connected[identifier] end

local started, metadata, mods = {}, {}, {}
function GetResourceState(name) return started[name] and 'started' or 'stopped' end
function GetResourceMetadata(name) return metadata[name] end
function GetCurrentResourceName() return 'lugo_companion' end
exports = setmetatable({}, { __index = function(_, resource)
  return setmetatable({}, { __index = function(_, fn)
    return function(_, ...)
      local impl = mods[resource] and mods[resource][fn]
      if not impl then error(('no export %s:%s'):format(resource, fn), 0) end
      return impl(...)
    end
  end })
end })
local promises = {}
promise = { new = function()
  local p = {}
  function p:resolve(v) self.done, self.value = true, v end
  function p:reject(e) self.done, self.err = true, e end
  return p
end }
Citizen = { Await = function(p)
  assert(p.done, 'the mock answers synchronously')
  if p.err then error(p.err, 0) end
  return p.value
end }
local handlers = {}
function AddEventHandler(name, fn) handlers[name] = fn; return name end
function RemoveEventHandler(name) handlers[name] = nil end

for _, file in ipairs({ 'db_guard', 'db', 'framework', 'fixture' }) do dofile(dir .. '/' .. file .. '.lua') end

local failures, total = {}, 0
local function check(ok, label)
  total = total + 1
  if not ok then failures[#failures + 1] = label end
end
local function eq(got, want, label)
  check(got == want, ('%s: got %s, want %s'):format(label, tostring(got), tostring(want)))
end
local function failure(fn, ...)
  local ok, err = pcall(fn, ...)
  if ok then return nil end
  return type(err) == 'table' and err.code or err, err.message
end
local function expectFail(code, label, fn, ...)
  local got, message = failure(fn, ...)
  check(got == code, ('%s: expected code %s, got %s (%s)'):format(label, code, tostring(got), tostring(message)))
end
local function call(name, params) return methods[name](params or {}, { cancelled = function() return false end }) end

-- SQL guard -------------------------------------------------------------------

local G = LugoFixture
local read = {
  { 'SELECT * FROM users WHERE id = ?', { 1 } },
  { 'select 1;' }, { 'SELECT 1 ;  ' }, { 'SHOW TABLES' }, { 'DESCRIBE users' }, { 'DESC users' }, { 'EXPLAIN SELECT 1' },
  { "SELECT 'a;b -- c # d /* e */' AS x" }, { "SELECT 'it''s'" }, { 'SELECT `into`, `for` FROM `lock`' },
  { 'SELECT `a``;DROP`' }, { 'SELECT "double" AS x' }, { 'SELECT\n1\r\n,\t2' },
  { "SELECT * FROM t WHERE a = ? AND b LIKE ?", { 'x', '%y%' } },
  { 'SELECT * FROM information_schema.TABLES' }, { 'SELECT 1e5, 0x41, 1.5' },
}
for _, case in ipairs(read) do
  eq(failure(G.guard, 'read', case[1], case[2]), nil, 'read accepted ' .. case[1])
end
eq((G.guard('read', 'select 1 ;  ')), 'select 1', 'trailing semicolon is cut')

local refusedRead = {
  'SELECT 1; DROP TABLE x', 'SELECT 1;;', 'SELECT 1;\nDROP TABLE x', 'SELECT 1\n;\tDELETE FROM x', ';SELECT 1',
  'SELECT 1 -- x', 'SELECT 1--1', 'SELECT 1 # x', 'SELECT /* x */ 1', 'SELECT /*!50000 1 */', 'SELECT 1 /*', '/**/SELECT 1',
  "SELECT * INTO OUTFILE '/tmp/x' FROM t", "SELECT * FROM t INTO DUMPFILE '/tmp/x'", 'SELECT 1 INTO @a',
  'select * from t into outfile "/tmp/x"', 'SELECT * FROM t FOR UPDATE', 'SELECT * FROM t FOR SHARE',
  'SELECT * FROM t LOCK IN SHARE MODE', 'SELECT * FROM t lock in share mode',
  "SELECT LOAD_FILE('/etc/passwd')", 'SELECT SLEEP(100)', 'SELECT benchmark(10000000, MD5(1))', "SELECT GET_LOCK('a', 100)",
  "SELECT 'a\\'; DROP TABLE x; --'", "SELECT 'a\\\\'", 'SELECT @a := 1', 'SELECT @a:=1',
  'UPDATE t SET a = 1', 'DELETE FROM t', "INSERT INTO t VALUES (1)", 'DROP TABLE t', 'WITH x AS (SELECT 1) DELETE FROM t',
  '(SELECT 1)', 'SET GLOBAL x = 1', 'CALL p()', 'LOAD DATA INFILE "x" INTO TABLE t', 'EXPLAIN ANALYZE SELECT 1',
  'SELECT * FROM mysql.user', 'SELECT * FROM `mysql`.`user`', 'SELECT * FROM MySQL.user',
  'SELECT 1\0; DROP TABLE x', 'SELECT 1\1', "SELECT '?'", "SELECT 'unterminated", 'SELECT `unterminated',
  '', '   ', ';', '-- only a comment', 'SELECT 1 FOR UPDATE NOWAIT', "SELECT 1 INTO OUTFILE 'x'",
}
for _, sql in ipairs(refusedRead) do
  check(failure(G.guard, 'read', sql) ~= nil, 'read refused: ' .. sql:gsub('%c', '?'))
end
expectFail('not_allowed', 'SELECT INTO is policy', G.guard, 'read', "SELECT 1 INTO OUTFILE 'x'")
expectFail('not_allowed', 'locking read is policy', G.guard, 'read', 'SELECT * FROM t FOR UPDATE')
expectFail('invalid_argument', 'stacked statements are malformed', G.guard, 'read', 'SELECT 1; SELECT 2')
expectFail('invalid_argument', 'too few parameters', G.guard, 'read', 'SELECT ?', {})
expectFail('invalid_argument', 'too many parameters', G.guard, 'read', 'SELECT 1', { 1 })
expectFail('invalid_argument', 'function parameter', G.guard, 'read', 'SELECT ?', { print })
expectFail('invalid_argument', 'table parameter', G.guard, 'read', 'SELECT ?', { {} })
expectFail('invalid_argument', 'keyed parameters', G.guard, 'read', 'SELECT :a', { a = 1 })
expectFail('invalid_argument', 'hole in parameters', G.guard, 'read', 'SELECT ?, ?', { [1] = 1, [3] = 3 })
expectFail('invalid_argument', 'nan parameter', G.guard, 'read', 'SELECT ?', { 0 / 0 })
expectFail('invalid_argument', 'oversized statement', G.guard, 'read', 'SELECT ' .. ('1,'):rep(11000) .. '1')

local write = {
  { 'INSERT INTO t (a) VALUES (?)', { 1 } }, { 'UPDATE t SET a = ? WHERE id = ?', { 1, 2 } }, { 'DELETE FROM t' },
  { 'CREATE TABLE x (a int)' }, { 'DROP TABLE x' }, { 'TRUNCATE TABLE t' }, { 'ALTER TABLE t ADD COLUMN b int' },
  { 'REPLACE INTO t (a) VALUES (1);' }, { 'UPDATE `user` SET `role` = 1' }, { 'RENAME TABLE a TO b' },
}
for _, case in ipairs(write) do eq(failure(G.guard, 'write', case[1], case[2]), nil, 'write accepted ' .. case[1]) end
local refusedWrite = {
  'DROP DATABASE x', 'drop schema x', 'CREATE DATABASE x', 'GRANT ALL ON *.* TO a', 'REVOKE ALL ON *.* FROM a', 'CREATE USER x',
  'ALTER USER x IDENTIFIED BY 1', 'DROP USER x', 'RENAME USER a TO b', 'SET PASSWORD = 1', 'SELECT 1', 'SHOW TABLES',
  "INSERT INTO t SELECT * FROM x INTO OUTFILE '/tmp/x'", 'LOAD DATA INFILE "x" INTO TABLE t', "SELECT LOAD_FILE('x')",
  'UPDATE mysql.user SET a = 1', 'DELETE FROM `mysql`.`user`', 'DROP TABLE sys.x', 'CREATE TRIGGER x', 'CREATE FUNCTION f',
  'CREATE PROCEDURE p', 'CREATE EVENT e', 'INSERT INTO t VALUES (1); DROP TABLE t', 'INSERT INTO t VALUES (1) -- x',
  'UPDATE t SET a = SLEEP(9)', 'UPDATE t SET a = 1 /* x */', 'ALTER INSTANCE ROTATE INNODB MASTER KEY', 'DROP TABLE information_schema.x',
}
for _, sql in ipairs(refusedWrite) do check(failure(G.guard, 'write', sql) ~= nil, 'write refused: ' .. sql) end

-- oxmysql mock ----------------------------------------------------------------

local queries, answers, txError = {}, {}, nil
local function ox(method)
  return function(sql, params, cb)
    queries[#queries + 1] = { method = method, sql = sql, params = params }
    if method == 'transaction' then
      if not txError then return cb(true) end
      handlers['oxmysql:transaction-error']({ message = txError })
      return cb(false)
    end
    for _, answer in ipairs(answers) do
      if sql:find(answer.pattern, 1, true) then
        if answer.err then return cb(nil, answer.err) end
        return cb(answer.result)
      end
    end
    cb(method == 'update' and 0 or {})
  end
end
mods.oxmysql = { query = ox('query'), update = ox('update'), scalar = ox('scalar'), transaction = ox('transaction') }
started.oxmysql = true

local function reset() queries, answers, txError = {}, {}, nil end
local function lastQuery(method)
  for i = #queries, 1, -1 do
    if queries[i].method == method then return queries[i] end
  end
end

local function schemaAnswers()
  answers = {
    { pattern = 'information_schema.TABLES', result = { { name = 'users', type = 'BASE TABLE', approx = 3 }, { name = 'v_users', type = 'VIEW', approx = 0 } } },
    { pattern = 'information_schema.COLUMNS', result = {
      { tbl = 'users', name = 'id', type = 'bigint(20)', kind = 'bigint', nullable = 'NO', ckey = 'PRI', extra = 'auto_increment' },
      { tbl = 'users', name = 'name', type = 'varchar(50)', kind = 'varchar', nullable = 'YES', ckey = '', dflt = nil, extra = '' },
      { tbl = 'users', name = 'skin', type = 'longblob', kind = 'longblob', nullable = 'YES', ckey = '', extra = '' },
      { tbl = 'users', name = 'cash', type = 'decimal(20,2)', kind = 'decimal', nullable = 'NO', ckey = '', extra = '' },
      { tbl = 'users', name = 'created', type = 'datetime(3)', kind = 'datetime', nullable = 'YES', ckey = '', extra = '' },
      { tbl = 'users', name = 'flags', type = 'bit(8)', kind = 'bit', nullable = 'YES', ckey = '', extra = '' },
      { tbl = 'users', name = 'doc', type = 'json', kind = 'json', nullable = 'YES', ckey = '', extra = '' },
      { tbl = 'users', name = 'upper_name', type = 'varchar(50)', kind = 'varchar', nullable = 'YES', ckey = '', extra = 'VIRTUAL GENERATED' },
      { tbl = 'v_users', name = 'id', type = 'bigint', kind = 'bigint', nullable = 'NO', ckey = '', extra = '' },
    } },
    { pattern = 'information_schema.STATISTICS', result = {
      { tbl = 'users', idx = 'PRIMARY', nonunique = 0, col = 'id' }, { tbl = 'users', idx = 'by_name', nonunique = 1, col = 'name' },
    } },
    { pattern = 'SELECT DATABASE()', result = 'es' },
  }
end

-- db methods ------------------------------------------------------------------

started.oxmysql = false
expectFail('unavailable', 'oxmysql stopped', call, 'db.query', { sql = 'SELECT 1' })
started.oxmysql = true

reset()
answers = { { pattern = 'SELECT 1', result = { { a = 1 }, { a = 2 }, { a = 3 } } } }
local result = call('db.query', { sql = 'SELECT 1', maxRows = 2 })
eq(result.rowCount, 2, 'rows are limited')
eq(result.truncated, true, 'truncation is reported')
eq(result.totalRows, 3, 'total rows are reported')
eq(#queries, 1, 'one query was run')
answers = { { pattern = 'SELECT 1', err = 'ER_BAD: Query: SELECT 1\nsecret' } }
local code, message = failure(call, 'db.query', { sql = 'SELECT 1' })
eq(code, 'failed', 'database errors are failures')
check(message and not message:find('\n', 1, true), 'error text is one line')
reset()
expectFail('not_allowed', 'db.query refuses writes', call, 'db.query', { sql = 'DELETE FROM users' })
eq(#queries, 0, 'a refused statement never reaches the database')

answers = { { pattern = 'UPDATE users', result = 4 } }
eq(call('db.execute', { sql = 'UPDATE users SET a = ?', params = { 1 } }).affectedRows, 4, 'affected rows')
expectFail('not_allowed', 'db.execute refuses DROP DATABASE', call, 'db.execute', { sql = 'DROP DATABASE es' })

reset(); schemaAnswers()
local schema = call('db.schema', {})
eq(schema.database, 'es', 'database name')
eq(#schema.tables, 2, 'tables listed')
eq(schema.tables[1].primary[1], 'id', 'primary key')
eq(schema.tables[1].indexes[2].unique, false, 'secondary index')
eq(call('db.schema', { tables = { 'users' } }).tables[1].columns[3].dataType, 'longblob', 'column types')
expectFail('not_found', 'unknown table', call, 'db.schema', { tables = { 'nope' } })

-- the read page casts every column in SQL and orders by the primary key
reset(); schemaAnswers()
table.insert(answers, 1, { pattern = 'FROM `users`', result = {
  { id = '9007199254740993', name = 'Ann', skin = '00FF', cash = '12.50', created = '2024-01-01 10:00:00.123' },
  { id = '2', cash = '0.00' },
} })
local page = call('db.read', { table = 'users', limit = 5, where = { { column = 'name', value = 'Ann' }, { column = 'created' } } })
local select = lastQuery('query')
check(select.sql:find('HEX(`skin`) AS `skin`', 1, true), 'binary is read as hex')
check(select.sql:find('CAST(`id` AS CHAR) AS `id`', 1, true), 'bigint is read as text')
check(select.sql:find('CAST(`cash` AS CHAR)', 1, true), 'decimal is read as text')
check(select.sql:find('CAST(`created` AS CHAR)', 1, true), 'dates are read as text')
check(select.sql:find('CAST(CAST(`flags` AS UNSIGNED) AS CHAR)', 1, true), 'bit is read as text')
check(not select.sql:find('upper_name', 1, true), 'generated columns are skipped')
check(select.sql:find('WHERE `name` = ? AND `created` IS NULL ORDER BY `id` LIMIT ? OFFSET ?', 1, true), 'filter and order: ' .. select.sql)
eq(select.params[1], 'Ann', 'filter value is a parameter')
eq(select.params[2], 6, 'one extra row tells whether there is more')
eq(page.rows[1].id, '9007199254740993', 'bigint keeps every digit')
eq(page.rows[2].name, nil, 'NULL is an absent key')
eq(page.more, false, 'no more rows')
eq(objects[page.rows[1]], true, 'rows encode as objects')
expectFail('invalid_argument', 'unknown filter column', call, 'db.read', { table = 'users', where = { { column = 'x`; DROP TABLE users; --', value = 1 } } })
expectFail('invalid_argument', 'binary filter', call, 'db.read', { table = 'users', where = { { column = 'skin', value = 'x' } } })
expectFail('not_found', 'unknown table', call, 'db.read', { table = 'users`; DROP TABLE users; --' })
expectFail('unsupported', 'views are not copied', call, 'db.read', { table = 'v_users' })

-- restore: delete the scope in reverse order, then insert with NULL and casts
reset(); schemaAnswers()
call('db.stage', { id = 'r1', table = 'users', rows = {
  { id = '1', name = 'Ann', skin = '00FF', cash = '1.50', flags = '5', doc = '{"a":1}', created = '2024-01-01 10:00:00.123' },
  { id = '2', cash = '0.00' },
} })
local out = call('db.restore', { id = 'r1', tables = { { table = 'users', where = { { column = 'name', value = 'Ann' } } } } })
eq(out.statements, 2, 'one delete and one insert')
local tx = lastQuery('transaction')
eq(tx.sql[1][1], 'DELETE FROM `users` WHERE `name` = ?', 'scope is deleted')
eq(tx.sql[1][2][1], 'Ann', 'scope parameter')
local insert = tx.sql[2]
check(insert[1]:find('(`id`, `name`, `skin`, `cash`, `created`, `flags`, `doc`) VALUES', 1, true), 'insert columns: ' .. insert[1])
check(insert[1]:find('(?, ?, UNHEX(?), ?, ?, CAST(? AS UNSIGNED), CAST(? AS JSON)), (?, NULL, NULL, ?, NULL, NULL, NULL)', 1, true), 'insert values: ' .. insert[1])
eq(#insert[2], 9, 'NULLs are written in the statement, not as parameters')
eq(insert[2][3], '00FF', 'hex is a parameter')
expectFail('not_found', 'staged rows are used once', call, 'db.restore', { id = 'r1', tables = { { table = 'users' } } })
reset(); schemaAnswers(); txError = 'Duplicate entry'
call('db.stage', { id = 'r2', table = 'users', rows = {} })
local failed, why = failure(call, 'db.restore', { id = 'r2', tables = { { table = 'users' } } })
eq(failed, 'failed', 'a rolled back restore fails')
check(why:find('Duplicate entry', 1, true), 'rollback reason is reported')
check(handlers['oxmysql:transaction-error'] == nil, 'the error listener is removed')

-- frameworks ------------------------------------------------------------------

local function mockESX()
  local player = { identifier = 'char1:abc', metadata = { hunger = 50 }, money = { money = 100, bank = 500 }, items = { bread = 2 }, carry = true,
    job = { name = 'unemployed', label = 'Unemployed', grade = 0, grade_label = 'Unemployed', onDuty = false } }
  function player.getJob() return player.job end
  function player.getAccounts() return { { name = 'money', money = player.money.money }, { name = 'bank', money = player.money.bank } } end
  function player.getMeta() return player.metadata end
  function player.setAccountMoney(name, amount) if not player.money[name] then error('no account', 0) end player.money[name] = amount end
  function player.setJob(name, grade) if name ~= 'police' and name ~= 'unemployed' then return end player.job = { name = name, label = name, grade = grade, grade_label = 'G' .. grade } end
  function player.setMeta(key, value) player.metadata[key] = value end
  function player.getInventoryItem(name) return { name = name, count = player.items[name] or 0 } end
  function player.getInventory() local l = {} for n, c in pairs(player.items) do l[#l + 1] = { name = n, count = c, label = n } end return l end
  function player.canCarryItem() return player.carry end
  function player.addInventoryItem(name, count) player.items[name] = (player.items[name] or 0) + count return true end
  function player.removeInventoryItem(name, count)
    if (player.items[name] or 0) < count then return false end
    player.items[name] = player.items[name] - count
    return true
  end
  mods.es_extended = { getSharedObject = function() return {
    GetPlayerFromId = function(src) if src == 7 then return player end end,
    GetJobs = function() return { police = { label = 'Police', grades = { ['0'] = { name = 'cadet', label = 'Cadet' }, ['1'] = { name = 'officer', label = 'Officer' } } },
      unemployed = { label = 'Unemployed', grades = { ['0'] = { name = 'u', label = 'U' } } } } end,
  } end }
  started.es_extended = true
  metadata.es_extended = '1.16.3'
  return player
end

local ids = { identifier = 'license:abc' }
local function with(extra) local t = { identifier = 'license:abc' } for k, v in pairs(extra) do t[k] = v end return t end

expectFail('unsupported', 'no framework', call, 'framework.player', ids)
eq(call('framework.info', {}).framework, 'none', 'no framework detected')
started.ox_core = true
eq(call('framework.info', {}).framework, 'ox_core', 'ox_core is named but unsupported')
eq(call('framework.info', {}).supported, false, 'ox_core is not supported')
started.ox_core = false

local esx = mockESX()
local info = call('framework.info', { jobs = true })
eq(info.framework, 'es_extended', 'ESX detected')
eq(info.version, '1.16.3', 'ESX version')
eq(info.inventory, 'es_extended', 'native inventory')
eq(info.jobs[1].name, 'police', 'jobs are sorted')
eq(info.jobs[1].grades[2].grade, 1, 'grades are listed')
local who = call('framework.player', ids)
eq(who.characterId, 'char1:abc', 'character id')
eq(who.job.name, 'unemployed', 'job')
eq(who.accounts.bank, 500, 'accounts')
eq(who.inventory[1].name, 'bread', 'inventory')
expectFail('unavailable', 'unknown client', call, 'framework.player', { identifier = 'license:zzz' })
expectFail('invalid_argument', 'identifier is required', call, 'framework.player', {})

local gave = call('framework.give_item', with({ item = 'water', count = 3 }))
eq(gave.before, 0, 'give before')
eq(gave.after, 3, 'give after')
esx.carry = false
local code1, msg1 = failure(call, 'framework.give_item', with({ item = 'water', count = 3 }))
eq(code1, 'failed', 'a full inventory fails')
check(msg1:find('before 3, after 3', 1, true) and msg1:find('cannot carry', 1, true), 'full inventory is explained: ' .. tostring(msg1))
esx.carry = true
local removed = call('framework.remove_item', with({ item = 'water', count = 1 }))
eq(removed.after, 2, 'remove after')
expectFail('failed', 'removing too many', call, 'framework.remove_item', with({ item = 'water', count = 50 }))
eq(esx.items.water, 2, 'a failed removal changes nothing')

local money = call('framework.set_money', with({ account = 'bank', amount = 1234.5 }))
eq(money.before, 500, 'money before')
eq(money.after, 1234.5, 'money after')
expectFail('not_found', 'unknown account', call, 'framework.set_money', with({ account = 'gold', amount = 1 }))
expectFail('invalid_argument', 'negative money', call, 'framework.set_money', with({ account = 'bank', amount = -1 }))
local jobChange = call('framework.set_job', with({ job = 'police', grade = 1 }))
eq(jobChange.before.name, 'unemployed', 'job before')
eq(jobChange.after.grade, 1, 'job after')
expectFail('not_found', 'unknown job', call, 'framework.set_job', with({ job = 'nope', grade = 0 }))
local meta = call('framework.set_metadata', with({ key = 'hunger', value = 10 }))
eq(meta.before, 50, 'metadata before')
eq(meta.after, 10, 'metadata after')
local tableMeta = call('framework.set_metadata', with({ key = 'licences', value = { car = true } }))
eq(tableMeta.after.car, true, 'table metadata')
esx.setMeta = function() end
expectFail('failed', 'metadata that did not change', call, 'framework.set_metadata', with({ key = 'hunger', value = 99 }))

-- ox_inventory takes over when it runs
local oxItems = { bread = { name = 'bread', count = 1, slot = 1, label = 'Bread' } }
mods.ox_inventory = {
  GetItemCount = function(src, name) return oxItems[name] and oxItems[name].count or 0 end,
  GetInventoryItems = function() return oxItems end,
  AddItem = function(src, name, count)
    if name == 'brick' then return false, 'inventory_full' end
    oxItems[name] = oxItems[name] or { name = name, count = 0, slot = 2 }
    oxItems[name].count = oxItems[name].count + count
    return true
  end,
  RemoveItem = function(src, name, count)
    if not oxItems[name] or oxItems[name].count < count then return false, 'not_enough' end
    oxItems[name].count = oxItems[name].count - count
    return true
  end,
}
started.ox_inventory = true
metadata.ox_inventory = '2.48.2'
eq(call('framework.info', {}).inventory, 'ox_inventory', 'ox_inventory is preferred')
eq(call('framework.give_item', with({ item = 'bread', count = 2 })).after, 3, 'ox give')
local oxcode, oxmsg = failure(call, 'framework.give_item', with({ item = 'brick', count = 1 }))
eq(oxcode, 'failed', 'ox refuses')
check(oxmsg:find('inventory_full', 1, true), 'ox reason is reported')
eq(esx.items.bread, 2, 'the ESX inventory is not used')
started.ox_inventory = false

-- qb-core with qb-inventory
started.es_extended = false
local qbPlayer = { PlayerData = { citizenid = 'ABC123', money = { cash = 10, bank = 20 }, metadata = { hunger = 80 },
  job = { name = 'unemployed', label = 'Civ', onduty = true, grade = { level = 0, name = 'Free' } }, items = { { name = 'phone', amount = 1, slot = 1 } } } }
qbPlayer.Functions = {
  SetMoney = function(account, amount) if qbPlayer.PlayerData.money[account] then qbPlayer.PlayerData.money[account] = amount end end,
  SetJob = function(job, grade) if job == 'police' then qbPlayer.PlayerData.job = { name = job, label = 'LSPD', grade = { level = tonumber(grade), name = 'G' } } end end,
  SetMetaData = function(key, value) qbPlayer.PlayerData.metadata[key] = value end,
}
mods['qb-core'] = {
  GetPlayer = function(src) if src == 7 then return qbPlayer end end,
  GetCoreObject = function() return { Shared = { Jobs = { police = { label = 'LSPD', grades = { ['0'] = { name = 'Recruit' } } }, unemployed = { label = 'Civ', grades = { ['0'] = { name = 'Free' } } } } } } end,
}
mods['qb-inventory'] = {
  AddItem = function(src, item, amount)
    table.insert(qbPlayer.PlayerData.items, { name = item, amount = amount, slot = 2 })
    return true
  end,
  RemoveItem = function(src, item, amount)
    for i, entry in ipairs(qbPlayer.PlayerData.items) do
      if entry.name == item and entry.amount >= amount then entry.amount = entry.amount - amount return true end
    end
    return false
  end,
}
started['qb-core'], started['qb-inventory'] = true, true
metadata['qb-core'] = '1.3.0'
eq(call('framework.info', {}).framework, 'qb-core', 'qb-core detected')
eq(call('framework.info', {}).inventory, 'qb-inventory', 'qb-inventory detected')
eq(call('framework.player', ids).characterId, 'ABC123', 'citizen id')
eq(call('framework.player', ids).job.grade, 0, 'qb grade level')
eq(call('framework.give_item', with({ item = 'burger', count = 2 })).after, 2, 'qb give')
eq(call('framework.remove_item', with({ item = 'phone', count = 1 })).after, 0, 'qb remove')
eq(call('framework.set_money', with({ account = 'cash', amount = 77 })).after, 77, 'qb money')
eq(call('framework.set_job', with({ job = 'police', grade = 0 })).after.name, 'police', 'qb job')
eq(call('framework.set_metadata', with({ key = 'hunger', value = 5 })).after, 5, 'qb metadata')

-- qbx_core takes precedence over its qb-core bridge and needs ox_inventory
local qbxPlayer = { PlayerData = { citizenid = 'QBX1', money = { cash = 1 }, metadata = {}, job = { name = 'unemployed', label = 'Civ', onduty = true, grade = { level = 0, name = 'F' } } } }
mods.qbx_core = {
  GetPlayer = function(src) if src == 7 then return qbxPlayer end end,
  GetJobs = function() return { police = { label = 'LSPD', grades = { [0] = { name = 'R' }, [3] = { name = 'Sgt' } } } } end,
  SetJob = function(src, job, grade) qbxPlayer.PlayerData.job = { name = job, label = 'L', grade = { level = grade, name = 'x' } } end,
  SetMoney = function(src, account, amount) qbxPlayer.PlayerData.money[account] = amount end,
  SetMetadata = function(src, key, value) qbxPlayer.PlayerData.metadata[key] = value end,
}
started.qbx_core = true
eq(call('framework.info', { jobs = true }).framework, 'qbx_core', 'qbx before qb')
eq(call('framework.info', { jobs = true }).jobs[1].grades[2].grade, 3, 'qbx integer grades')
eq(call('framework.info', {}).inventory, 'none', 'qbx without ox_inventory has no inventory')
expectFail('unsupported', 'no inventory', call, 'framework.give_item', with({ item = 'x', count = 1 }))
eq(call('framework.set_job', with({ job = 'police', grade = 3 })).after.grade, 3, 'qbx job')
eq(call('framework.set_money', with({ account = 'cash', amount = 9 })).after, 9, 'qbx money')

-- fixtures --------------------------------------------------------------------

local state = { coords = { x = 1.5, y = 2.5, z = 3.5 }, health = 180, armour = 40, bucket = 0, vehicle = 0, plate = 'LUGO 01', seat = -1 }
function GetPlayerPed(src) return src == 7 and 100 or 0 end
function DoesEntityExist(e) return e == 100 or e == 200 end
function GetEntityCoords() return state.coords end
function GetEntityHeading() return 90.0 end
function GetEntityHealth() return state.health end
function GetPedArmour() return state.armour end
function GetPlayerRoutingBucket() return state.bucket end
function SetPlayerRoutingBucket(_, b) state.bucket = b end
function GetVehiclePedIsIn() return state.vehicle end
function GetPedInVehicleSeat(_, seat) return seat == state.seat and state.vehicle ~= 0 and 100 or 0 end
function NetworkGetNetworkIdFromEntity(e) return e + 1 end
function NetworkGetEntityFromNetworkId(id) return id - 1 end
function GetEntityModel() return 1234 end
function GetVehicleNumberPlateText() return state.plate end
function SetPedIntoVehicle(_, vehicle, seat) state.vehicle, state.seat = vehicle, seat end

started.qbx_core, started['qb-core'], started['qb-inventory'] = false, false, false
mockESX()
local snap = call('fixture.read', ids)
eq(snap.position.z, 3.5, 'position')
eq(snap.health, 180, 'health')
eq(snap.bucket, 0, 'bucket')
eq(snap.vehicle, nil, 'on foot')
eq(snap.framework.name, 'es_extended', 'framework state')
eq(snap.framework.inventory.bread, 2, 'inventory counts')
eq(objects[snap.framework.accounts], true, 'accounts encode as an object')
expectFail('unavailable', 'unknown client', call, 'fixture.read', { identifier = 'license:zzz' })

state.vehicle = 200
eq(call('fixture.read', ids).vehicle.netId, 201, 'vehicle net id')
eq(call('fixture.read', ids).vehicle.plate, 'LUGO 01', 'vehicle plate')
local inVehicle = call('fixture.read', ids)
state.vehicle = 0
local entered = call('fixture.apply', { identifier = 'license:abc', state = { vehicle = inVehicle.vehicle } })
eq(entered.vehicle, true, 'the ped is put back in its vehicle')
eq(state.vehicle, 200, 'vehicle entered')
state.plate = 'OTHER'
state.vehicle = 0
local missing = call('fixture.apply', { identifier = 'license:abc', state = { vehicle = inVehicle.vehicle } })
eq(missing.vehicle, false, 'a different vehicle is not entered')
state.plate = 'LUGO 01'

local captured = call('fixture.read', ids)
local current = mockESX()
current.items.bread = 5
current.items.water = 1
current.money.bank = 1
current.job = { name = 'police', label = 'Police', grade = 1, grade_label = 'x' }
local applied = call('fixture.apply', { identifier = 'license:abc', state = { bucket = 3, framework = captured.framework } })
eq(state.bucket, 3, 'bucket restored')
eq(current.items.bread, 2, 'surplus items removed')
eq(current.items.water, 0, 'unknown items removed')
eq(current.money.bank, 500, 'account restored')
eq(current.job.name, 'unemployed', 'job restored')
for _, s in ipairs(applied.steps) do check(s.ok, 'step ' .. s.step .. ' ok') end
local other = call('fixture.apply', { identifier = 'license:abc', state = { framework = { name = 'es_extended', characterId = 'someone else', job = { name = 'police', grade = 0 } } } })
eq(other.steps[1].ok, false, 'another character is left alone')
eq(current.job.name, 'unemployed', 'the other character was not touched')
local wrongFramework = call('fixture.apply', { identifier = 'license:abc', state = { framework = { name = 'qb-core' } } })
eq(wrongFramework.steps[1].ok, false, 'a different framework is reported')

if #failures > 0 then
  io.stderr:write(('%d of %d checks failed:\n  %s\n'):format(#failures, total, table.concat(failures, '\n  ')))
  os.exit(1)
end
print(('%d checks passed'):format(total))
