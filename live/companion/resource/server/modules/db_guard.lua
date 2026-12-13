-- SQL guard. The companion is the trust boundary for the database, so a
-- statement it cannot tokenize without ambiguity is refused rather than
-- interpreted: no comments, no backslashes, one statement, values as parameters.
LugoFixture = LugoFixture or {}
local F = LugoFixture

local function set(list)
  local t = {}
  for _, word in ipairs(list) do t[word] = true end
  return t
end

local locks = { 'GET_LOCK', 'RELEASE_LOCK', 'RELEASE_ALL_LOCKS', 'IS_FREE_LOCK', 'IS_USED_LOCK' }
local function deny(list)
  local t = set(list)
  for _, word in ipairs({ 'OUTFILE', 'DUMPFILE', 'INFILE', 'LOAD_FILE', 'SLEEP', 'BENCHMARK',
    'WAIT_FOR_EXECUTED_GTID_SET', 'SOURCE_POS_WAIT', 'MASTER_POS_WAIT' }) do
    t[word] = true
  end
  for _, word in ipairs(locks) do t[word] = true end
  return t
end

local modes = {
  read = {
    first = set({ 'SELECT', 'SHOW', 'DESCRIBE', 'DESC', 'EXPLAIN' }),
    -- INTO covers OUTFILE, DUMPFILE and variables; FOR and LOCK cover locking
    -- reads; ANALYZE would make EXPLAIN execute its statement.
    deny = deny({ 'INTO', 'FOR', 'LOCK', 'SET', 'ANALYZE' }),
    schemas = set({ 'mysql' }),
    what = 'db.query only runs SELECT, SHOW, DESCRIBE or EXPLAIN; use db.execute to change data',
  },
  write = {
    first = set({ 'INSERT', 'REPLACE', 'UPDATE', 'DELETE', 'CREATE', 'ALTER', 'DROP', 'TRUNCATE', 'RENAME' }),
    deny = deny({ 'DATABASE', 'SCHEMA', 'GRANT', 'REVOKE', 'USER', 'ROLE', 'INSTANCE', 'SERVER',
      'TABLESPACE', 'PROCEDURE', 'FUNCTION', 'TRIGGER', 'EVENT', 'LOGFILE' }),
    schemas = set({ 'mysql', 'sys', 'information_schema', 'performance_schema' }),
    what = 'db.execute runs one INSERT, REPLACE, UPDATE, DELETE, CREATE, ALTER, DROP, TRUNCATE or RENAME statement',
  },
}

-- scan tokenizes sql. It returns the tokens (without a final semicolon) and the
-- number of placeholders, or nil and a reason.
function F.scan(sql)
  if type(sql) ~= 'string' or not sql:find('%S') then return nil, 'the statement is empty' end
  if #sql > 20000 then return nil, 'the statement is longer than 20000 bytes' end
  if sql:find('[\0-\8\11\12\14-\31\127\\]') then
    return nil, 'control characters and backslashes are not allowed; pass values as parameters'
  end
  local tokens, placeholders, i, n = {}, 0, 1, #sql
  while i <= n do
    local c = sql:sub(i, i)
    local two = sql:sub(i, i + 1)
    if c:find('%s') then
      i = i + 1
    elseif c == "'" or c == '"' or c == '`' then
      local parts, j = {}, i + 1
      while true do
        local k = sql:find(c, j, true)
        if not k then return nil, 'unterminated quoted text' end
        parts[#parts + 1] = sql:sub(j, k - 1)
        if sql:sub(k + 1, k + 1) ~= c then
          i = k + 1
          break
        end
        parts[#parts + 1] = c
        j = k + 2
      end
      local text = table.concat(parts)
      if text:find('?', 1, true) then
        return nil, 'a question mark inside text is ambiguous; pass the text as a parameter'
      end
      tokens[#tokens + 1] = { kind = c == '`' and 'ident' or 'string', text = text }
    elseif c == '#' or two == '--' or two == '/*' then
      return nil, 'comments are not allowed'
    elseif two == ':=' then
      return nil, 'variable assignment is not allowed'
    elseif c == '?' then
      placeholders = placeholders + 1
      tokens[#tokens + 1] = { kind = 'param', text = c }
      i = i + 1
    elseif c:find('[%a_$\128-\255]') then
      local word = sql:match('^[%w_$\128-\255]+', i)
      tokens[#tokens + 1] = { kind = 'word', text = word, upper = word:upper() }
      i = i + #word
    elseif c:find('%d') then
      local number = sql:match('^%d[%w_]*', i)
      tokens[#tokens + 1] = { kind = 'number', text = number }
      i = i + #number
    else
      tokens[#tokens + 1] = { kind = 'op', text = c }
      i = i + 1
    end
  end
  for index, token in ipairs(tokens) do
    if token.text == ';' and token.kind == 'op' and index ~= #tokens then
      return nil, 'only one statement is allowed'
    end
  end
  if tokens[#tokens] and tokens[#tokens].kind == 'op' and tokens[#tokens].text == ';' then
    tokens[#tokens] = nil
  end
  if #tokens == 0 then return nil, 'the statement is empty' end
  return tokens, placeholders
end

local function checkParams(params, placeholders)
  if params == nil then params = {} end
  if type(params) ~= 'table' then Lugo.fail('invalid_argument', 'params must be an array') end
  local count = 0
  for key, value in pairs(params) do
    count = count + 1
    local kind = type(value)
    if math.type(key) ~= 'integer' or key < 1 or key > #params then
      Lugo.fail('invalid_argument', 'params must be an array without null entries; write NULL in the statement instead')
    end
    if kind == 'number' then
      if value ~= value or value == math.huge or value == -math.huge then
        Lugo.fail('invalid_argument', 'params must be finite numbers')
      end
    elseif kind ~= 'string' and kind ~= 'boolean' then
      Lugo.fail('invalid_argument', 'params hold strings, numbers or booleans only')
    end
  end
  if count ~= #params or count ~= placeholders then
    Lugo.fail('invalid_argument', ('the statement has %d placeholders but %d parameters were given'):format(placeholders, count))
  end
  return params
end

-- F.guard validates sql for a mode ('read' or 'write') and returns the
-- statement to run and its parameters, or aborts with a stable code.
function F.guard(mode, sql, params)
  local policy = modes[mode]
  local tokens, placeholders = F.scan(sql)
  if not tokens then Lugo.fail('invalid_argument', placeholders) end
  local first = tokens[1]
  if first.kind ~= 'word' or not policy.first[first.upper] then
    Lugo.fail('not_allowed', policy.what)
  end
  for _, token in ipairs(tokens) do
    if token.kind == 'word' and policy.deny[token.upper] then
      Lugo.fail('not_allowed', ('%s is not allowed here; quote it with backticks if it is a name'):format(token.upper))
    end
    if (token.kind == 'word' or token.kind == 'ident') and policy.schemas[token.text:lower()] then
      Lugo.fail('not_allowed', ('the %s schema is not reachable'):format(token.text:lower()))
    end
  end
  local statement = sql:gsub('%s*;%s*$', '')
  return statement, checkParams(params, placeholders)
end
