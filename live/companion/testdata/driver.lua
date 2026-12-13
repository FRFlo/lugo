-- Line protocol driver: runs the mock world behind a pipe so that a Go test can
-- speak real HTTP to the Lua companion. Every field is hex encoded with a
-- leading "h" so that it is never empty.
--
--   in:  REQ id hMETHOD hPATH hADDRESS hHEADERS hBODY    (HEADERS is "k: v" lines)
--        ADV id ms                                        advance virtual time
--        EVAL id hCODE                                    run Lua, answer its string result
--   out: ACK id                                           the line was processed
--        RES id status hHEADERS hBODY                     a response completed
--        EVAL id hRESULT | EVAL id hERROR

Mock = dofile(TESTDATA_DIR .. '/fivem_mock.lua')
w = Mock.new{}
dofile(arg[1])

local hex, unhex = Mock.hex, Mock.unhex
local function field(text) return unhex((text:gsub('^h', ''))) end
local pending = {}

io.stdout:setvbuf('line')

local function flush()
  w:run()
  local done = {}
  for id, resp in pairs(pending) do
    if resp.done then done[#done + 1] = id end
  end
  table.sort(done)
  for _, id in ipairs(done) do
    local resp = pending[id]
    pending[id] = nil
    local headers = {}
    for k, v in pairs(resp.headers) do headers[#headers + 1] = k .. ': ' .. tostring(v) end
    io.stdout:write(string.format('RES %s %d h%s h%s\n', id, resp.status or 0, hex(table.concat(headers, '\n')), hex(resp.body or '')))
  end
end

io.stdout:write('READY\n')
for line in io.lines() do
  local op, id, a, b, c, d, e = line:match('^(%S+) (%S+) ?(%S*) ?(%S*) ?(%S*) ?(%S*) ?(%S*)$')
  if op == 'REQ' then
    local headers = {}
    for k, v in field(d):gmatch('([^\n:]+): ([^\n]*)') do headers[k] = v end
    pending[id] = w:http({ method = field(a), path = field(b), address = field(c), headers = headers, body = field(e) })
  elseif op == 'ADV' then
    w:advance(tonumber(a))
  elseif op == 'EVAL' then
    local chunk, err = load(field(a), '=eval', 't')
    local ok, result = false, err
    if chunk then ok, result = pcall(chunk) end
    flush()
    io.stdout:write(string.format('EVAL %s h%s\n', id, hex((ok and '' or 'error: ') .. tostring(result))))
  end
  flush()
  io.stdout:write('ACK ' .. id .. '\n')
end
