-- A small FiveM runtime for tests, running real resource Lua under plain Lua 5.4.
--
--   local Mock = dofile('fivem_mock.lua')
--   local w = Mock.new{ convars = { lugo_token = string.rep('t', 40) } }
--   local server = w:server('garage', dir)            -- a resource on the server
--   local client = w:client(1, 'garage', dir)         -- the same resource on player 1
--   server:start(); w:advance(100)
--
-- What it models: one virtual clock and scheduler shared by every resource
-- (Wait, CreateThread, SetTimeout), per resource Lua environments, local events
-- and net events with the net safety rule and the `source` global, convars,
-- players and identifiers, resource states, the console and its listeners,
-- SetHttpHandler requests, and the export protocol of scheduler.lua. Natives a
-- test needs beyond these are added with rt:stub(name, fn) or rt.env.Name = fn.
-- Time only moves with w:advance(ms); nothing sleeps.

local Mock = {}
Mock.__index = Mock

local unpack, pack = table.unpack, table.pack

local function copy(value, seen)
  if type(value) ~= 'table' then return value end
  seen = seen or {}
  if seen[value] then return seen[value] end
  local out = {}
  seen[value] = out
  for k, v in next, value do out[copy(k, seen)] = copy(v, seen) end
  return out
end

local function quote(text) return "'" .. tostring(text):gsub("'", "'\\''") .. "'" end

local function listDir(pattern)
  local out = {}
  local handle = io.popen('ls -1 ' .. pattern .. ' 2>/dev/null')
  for line in handle:lines() do out[#out + 1] = line end
  handle:close()
  table.sort(out)
  return out
end

function Mock.new(opts)
  local w = setmetatable({
    now = 0, convars = {}, resources = {}, dirs = {}, meta = {}, players = {}, runtimes = {},
    ready = {}, timers = {}, timerSeq = 0, buses = { server = { runtimes = {} } }, console = {}, consoleListeners = {}, commandLog = {},
    commands = {}, netLog = {}, rejected = {}, hooks = {}, netDelay = 1, latentDelay = 20, steps = 0,
  }, Mock)
  for k, v in pairs(opts or {}) do w[k] = v end
  return w
end

-- Scheduler ------------------------------------------------------------------------

function Mock:report(rt, co, err)
  self:print('script:' .. rt.name, '^1SCRIPT ERROR: ' .. tostring(err) .. '^7\n' .. debug.traceback(co, nil, 0) .. '\n')
end

function Mock:step(th)
  if th.rt.stopped or th.dead then return end
  local args = th.args
  th.args = nil
  local result
  if args then
    result = pack(coroutine.resume(th.co, unpack(args, 1, args.n)))
  else
    result = pack(coroutine.resume(th.co))
  end
  if not result[1] then
    th.dead = true
    th.failed = result[2]
    self:report(th.rt, th.co, result[2])
  elseif coroutine.status(th.co) == 'dead' then
    th.dead = true
  elseif type(result[2]) == 'number' and result[2] > 0 then
    self.timerSeq = self.timerSeq + 1
    self.timers[#self.timers + 1] = { at = self.now + result[2], seq = self.timerSeq, th = th }
  else
    self.ready[#self.ready + 1] = th
  end
  return th
end

function Mock:spawn(rt, fn, ...)
  local th = { co = coroutine.create(fn), rt = rt, args = pack(...) }
  self.ready[#self.ready + 1] = th
  return th
end

function Mock:spawnNow(rt, fn, ...)
  local th = { co = coroutine.create(fn), rt = rt, args = pack(...) }
  self:step(th)
  return th
end

function Mock:later(ms, fn)
  self.timerSeq = self.timerSeq + 1
  local th = { co = coroutine.create(fn), rt = { name = 'mock' } }
  self.timers[#self.timers + 1] = { at = self.now + ms, seq = self.timerSeq, th = th }
end

-- run resumes every runnable thread until none is left at the current time.
function Mock:run()
  local passes = 0
  while #self.ready > 0 do
    passes = passes + 1
    if passes > 100000 then error('mock scheduler: runaway loop without a positive Wait', 0) end
    local batch = self.ready
    self.ready = {}
    for _, th in ipairs(batch) do self:step(th) end
  end
end

function Mock:advance(ms)
  local target = self.now + ms
  self:run()
  while true do
    local best
    for i, timer in ipairs(self.timers) do
      if timer.at <= target and (not best or timer.at < self.timers[best].at or (timer.at == self.timers[best].at and timer.seq < self.timers[best].seq)) then
        best = i
      end
    end
    if not best then break end
    local timer = table.remove(self.timers, best)
    self.now = math.max(self.now, timer.at)
    self.ready[#self.ready + 1] = timer.th
    self:run()
  end
  self.now = target
end

-- Console ---------------------------------------------------------------------------

function Mock:print(channel, message)
  self.console[#self.console + 1] = { channel = channel, message = message }
  if self.echo then io.stderr:write(channel, ': ', message) end
  for _, listener in ipairs(self.consoleListeners) do pcall(listener, channel, message) end
end

-- consoleText returns everything printed so far, for assertions.
function Mock:consoleText()
  local parts = {}
  for _, line in ipairs(self.console) do parts[#parts + 1] = line.message end
  return table.concat(parts)
end

-- Runtimes --------------------------------------------------------------------------

local function newEnv(w, rt)
  local env = setmetatable({}, { __index = _G })
  env._G = env
  rt.env = env

  env.IsDuplicityVersion = function() return rt.side == 'server' end
  env.GetCurrentResourceName = function() return rt.name end
  env.GetConvar = function(name, default)
    local value = w.convars[name]
    if value == nil then return default end
    return tostring(value)
  end
  env.GetGameTimer = function() return w.now end
  env.CreateThread = function(fn) return w:spawn(rt, fn) end
  env.Wait = function(ms) return coroutine.yield(ms or 0) end
  env.SetTimeout = function(ms, fn)
    return w:spawnNow(rt, function() coroutine.yield(ms); fn() end)
  end
  env.Citizen = { CreateThread = env.CreateThread, Wait = env.Wait, SetTimeout = env.SetTimeout }
  env.vector3 = function(x, y, z) return setmetatable({ x = x, y = y, z = z }, { __tostring = function() return 'vector3' end }) end
  env.json = {
    encode = function(...) return env.Lugo.json.encode(...) end,
    decode = function(...) return env.Lugo.json.decode(...) end,
  }
  env.print = function(...)
    local parts = pack(...)
    for i = 1, parts.n do parts[i] = tostring(parts[i]) end
    w:print('script:' .. rt.name, table.concat(parts, '\t') .. '\n')
  end

  -- Events: a handler table per resource, like scheduler.lua.
  env.AddEventHandler = function(name, fn)
    local entry = rt.handlers[name]
    if not entry then
      entry = { list = {} }
      rt.handlers[name] = entry
    end
    rt.eventKey = rt.eventKey + 1
    entry.list[#entry.list + 1] = { key = rt.eventKey, fn = fn }
    return { key = rt.eventKey, name = name }
  end
  env.RemoveEventHandler = function(handle)
    local entry = handle and rt.handlers[handle.name]
    if not entry then return end
    for i, item in ipairs(entry.list) do
      if item.key == handle.key then table.remove(entry.list, i) break end
    end
  end
  env.RegisterNetEvent = function(name, cb)
    local entry = rt.handlers[name]
    if not entry then
      entry = { list = {} }
      rt.handlers[name] = entry
    end
    entry.safe = true
    if cb then return env.AddEventHandler(name, cb) end
  end
  env.RegisterServerEvent = env.RegisterNetEvent
  env.TriggerEvent = function(name, ...)
    local previous = w.invoking
    w.invoking = rt.name
    w:deliverBus(rt.bus, name, copy(pack(...)), 'resource:' .. rt.name)
    w.invoking = previous
    return false
  end
  env.GetInvokingResource = function() return w.invoking end
  local function toServer(latent)
    return function(name, ...)
      local args = pack(...)
      if latent then args = pack(select(2, ...)) end
      w:send(rt, 'server', name, args, latent)
    end
  end
  local function toClient(latent)
    return function(name, target, ...)
      local args = pack(...)
      if latent then args = pack(select(2, ...)) end
      w:send(rt, target, name, args, latent)
    end
  end
  if rt.side == 'client' then
    env.TriggerServerEvent, env.TriggerLatentServerEvent = toServer(false), toServer(true)
  else
    env.TriggerClientEvent, env.TriggerLatentClientEvent = toClient(false), toClient(true)
  end

  env.exports = setmetatable({}, {
    __index = function(_, resource)
      return setmetatable({}, { __index = function(_, name)
        local setter
        env.TriggerEvent('__cfx_export_' .. resource .. '_' .. name, function(fn) setter = fn end)
        if not setter then error('No such export ' .. tostring(name) .. ' in resource ' .. resource, 2) end
        return function(_, ...)
          local result = pack(pcall(setter, ...))
          if not result[1] then
            error(('\n^5 An error occurred while calling export `%s` in resource `%s`:\n%s'):format(name, resource, tostring(result[2])), 2)
          end
          return unpack(result, 2, result.n)
        end
      end })
    end,
    __call = function(_, name, fn)
      env.AddEventHandler('__cfx_export_' .. rt.name .. '_' .. name, function(set) set(fn) end)
    end,
  })

  -- Natives
  env.SetHttpHandler = function(fn) rt.http = fn end
  env.RegisterConsoleListener = function(fn) w.consoleListeners[#w.consoleListeners + 1] = fn end
  env.GetResourceState = function(name) return w.resources[name] or 'missing' end
  env.GetNumResources = function()
    local n = 0
    for _ in pairs(w.resources) do n = n + 1 end
    return n
  end
  env.GetResourceByFindIndex = function(i)
    local names = {}
    for name in pairs(w.resources) do names[#names + 1] = name end
    table.sort(names)
    return names[i + 1]
  end
  env.GetResourceMetadata = function(name, key, index)
    local meta = w.meta[name]
    local value = meta and meta[key]
    if type(value) == 'table' then value = value[index + 1] end
    return value or ''
  end
  env.GetResourcePath = function(name) return w.dirs[name] or '' end
  env.StartResource = function(name) return w:startResource(name) end
  env.StopResource = function(name) return w:stopResource(name) end
  env.ExecuteCommand = function(command) w:execute(command) end
  env.RegisterCommand = function(name, fn) if rt.side == 'server' then w.commands[name] = { fn = fn, rt = rt } end end
  env.GetPlayers = function()
    local ids = {}
    for id in pairs(w.players) do ids[#ids + 1] = id end
    table.sort(ids)
    for i, id in ipairs(ids) do ids[i] = tostring(id) end
    return ids
  end
  env.GetPlayerName = function(id) local player = w.players[tonumber(id)] return player and (player.name or 'player ' .. id) end
  env.GetPlayerIdentifiers = function(id)
    local player = w.players[tonumber(id)]
    return player and copy(player.identifiers) or {}
  end
  return env
end

-- deliver mirrors the event routine of scheduler.lua.
function Mock:deliver(rt, name, args, eventSource)
  local entry = rt.handlers[name]
  if not entry or rt.stopped then return end
  local src = eventSource
  if eventSource:sub(1, 3) == 'net' then
    if not entry.safe then
      self.rejected[#self.rejected + 1] = { resource = rt.name, name = name }
      return
    end
    src = tonumber(eventSource:sub(5))
  elseif eventSource:sub(1, 12) == 'internal-net' then
    src = tonumber(eventSource:sub(14))
  end
  local last = rt.env.source
  rt.env.source = src
  local handlers = {}
  for i, item in ipairs(entry.list) do handlers[i] = item.fn end
  for _, fn in ipairs(handlers) do
    self:spawnNow(rt, function() fn(unpack(args, 1, args.n)) end)
  end
  rt.env.source = last
end

function Mock:deliverBus(bus, name, args, eventSource)
  for _, rt in ipairs(bus.runtimes) do self:deliver(rt, name, copy(args), eventSource) end
end

-- send models a net event. target is 'server', a player id, or -1 for everyone.
function Mock:send(rt, target, name, args, latent)
  local record = { from = rt.name, side = rt.side, name = name, target = target, latent = latent or false, args = copy(args) }
  self.netLog[#self.netLog + 1] = record
  local delay = latent and self.latentDelay or self.netDelay
  if rt.side == 'client' then
    self:later(delay, function() self:deliverBus(self.buses.server, name, args, 'net:' .. rt.player) end)
    return
  end
  local targets = {}
  if target == -1 then
    for id in pairs(self.players) do targets[#targets + 1] = id end
  else
    targets[1] = tonumber(target)
  end
  for _, id in ipairs(targets) do
    local bus = self.buses['client:' .. id]
    if bus then
      self:later(delay, function() self:deliverBus(bus, name, args, 'net:0') end)
    end
  end
end

function Mock:bus(name)
  self.buses = self.buses or {}
  local bus = self.buses[name]
  if not bus then
    bus = { runtimes = {} }
    self.buses[name] = bus
  end
  return bus
end

local function newRuntime(w, side, name, dir, player)
  local rt = {
    w = w, side = side, name = name, player = player, handlers = {}, eventKey = 10,
    bus = w:bus(side == 'server' and 'server' or ('client:' .. player)),
  }
  w.dirs[name] = dir or w.dirs[name]
  newEnv(w, rt)
  rt.bus.runtimes[#rt.bus.runtimes + 1] = rt
  w.runtimes[#w.runtimes + 1] = rt
  setmetatable(rt, { __index = Mock.Runtime })
  return rt
end

function Mock:server(name, dir) return newRuntime(self, 'server', name, dir) end

function Mock:client(player, name, dir) return newRuntime(self, 'client', name, dir, player) end

-- Resource runtimes ------------------------------------------------------------------

Mock.Runtime = {}

-- stub defines or replaces a native in the resource environment.
function Mock.Runtime:stub(name, fn) self.env[name] = fn end

local function parseManifest(path)
  local manifest = { shared = {}, server = {}, client = {}, meta = {} }
  local function add(list) return function(value)
    if type(value) == 'table' then
      for _, item in ipairs(value) do list[#list + 1] = item end
    else
      list[#list + 1] = value
    end
  end end
  local env = setmetatable({
    shared_script = add(manifest.shared), shared_scripts = add(manifest.shared),
    server_script = add(manifest.server), server_scripts = add(manifest.server),
    client_script = add(manifest.client), client_scripts = add(manifest.client),
  }, { __index = function(_, key)
    return function(value) manifest.meta[key] = value end
  end })
  local chunk, err = loadfile(path, 't', env)
  if not chunk then error(err, 0) end
  chunk()
  return manifest
end

function Mock:loadFile(rt, path, chunkname)
  local chunk, err = loadfile(path, 't', rt.env)
  if not chunk then error(err, 0) end
  local th = self:spawnNow(rt, chunk)
  if th.failed then error('loading ' .. chunkname .. ': ' .. tostring(th.failed), 0) end
end

-- start loads the scripts of the manifest, shared ones first, and raises the
-- start events. A script error while loading is raised to the test.
function Mock.Runtime:start()
  local w, dir = self.w, self.w.dirs[self.name]
  local manifest = parseManifest(dir .. '/fxmanifest.lua')
  if self.side == 'server' then
    w.meta[self.name] = manifest.meta
    w.resources[self.name] = 'starting'
  end
  local list = {}
  for _, item in ipairs(manifest.shared) do list[#list + 1] = item end
  for _, item in ipairs(manifest[self.side]) do list[#list + 1] = item end
  self.stopped = false
  for _, spec in ipairs(list) do
    local root, relative = dir, spec
    local other, rest = spec:match('^@([^/]+)/(.+)$')
    if other then root, relative = w.dirs[other] or error('unknown resource ' .. other), rest end
    local paths = { root .. '/' .. relative }
    if relative:find('*', 1, true) then paths = listDir(quote(root) .. '/' .. relative) end
    for _, path in ipairs(paths) do w:loadFile(self, path, self.name .. '/' .. relative) end
  end
  if self.side == 'server' then w.resources[self.name] = 'started' end
  w:deliverBus(self.bus, 'onResourceStart', pack(self.name), 'resource:' .. self.name)
  w:run()
end

function Mock.Runtime:stop()
  local w = self.w
  w:deliverBus(self.bus, 'onResourceStop', pack(self.name), 'resource:' .. self.name)
  w:run()
  self.stopped = true
  self.http = nil
  self.handlers = {}
  for i, rt in ipairs(self.bus.runtimes) do
    if rt == self then table.remove(self.bus.runtimes, i) break end
  end
  if self.side == 'server' then w.resources[self.name] = 'stopped' end
end

-- State changes of server resources: StartResource, the commands, restarts. A
-- resource whose directory is known is loaded again from its manifest.
function Mock:startResource(name)
  if self.resources[name] == nil or self.resources[name] == 'started' then return false end
  local rt = self.serverRuntimes and self.serverRuntimes[name]
  if rt then
    local fresh = newRuntime(self, 'server', name, self.dirs[name])
    self.serverRuntimes[name] = fresh
    if self.hooks.beforeStart then self.hooks.beforeStart(fresh) end
    fresh:start()
  else
    self.resources[name] = 'started'
    self:deliverBus(self:bus('server'), 'onResourceStart', pack(name), 'resource:' .. name)
  end
  return true
end

function Mock:stopResource(name)
  if self.resources[name] ~= 'started' then return false end
  local rt = self.serverRuntimes and self.serverRuntimes[name]
  if rt then
    rt:stop()
  else
    self:deliverBus(self:bus('server'), 'onResourceStop', pack(name), 'resource:' .. name)
    self.resources[name] = 'stopped'
  end
  return true
end

-- manage makes a server runtime restartable by the commands and StartResource.
function Mock:manage(rt)
  self.serverRuntimes = self.serverRuntimes or {}
  self.serverRuntimes[rt.name] = rt
  self.resources[rt.name] = self.resources[rt.name] or 'stopped'
end

function Mock:execute(command)
  self.commandLog[#self.commandLog + 1] = command
  local verb, name = command:match('^(%S+)%s*(.-)%s*$')
  if self.hooks.command and self.hooks.command(command) then return end
  if verb == 'refresh' then
    if self.hooks.refresh then self.hooks.refresh() end
  elseif verb == 'start' or verb == 'stop' or verb == 'restart' or verb == 'ensure' then
    if self.resources[name] == nil then
      self:print('citizen-server-impl', "Couldn't find resource " .. name .. '.\n')
    elseif verb == 'start' then
      self:startResource(name)
    elseif verb == 'stop' then
      self:stopResource(name)
    else
      self:stopResource(name)
      self:startResource(name)
    end
  else
    local registered = self.commands[verb]
    if registered then
      local args = {}
      for word in name:gmatch('%S+') do args[#args + 1] = word end
      self:spawnNow(registered.rt, registered.fn, 0, args, command)
    end
  end
end

-- Players ----------------------------------------------------------------------------

function Mock:addPlayer(id, identifiers)
  self.players[id] = { identifiers = identifiers }
end

function Mock:dropPlayer(id)
  self:deliverBus(self:bus('server'), 'playerDropped', pack('left'), 'internal-net:' .. id)
  self.players[id] = nil
  local bus = self.buses['client:' .. id]
  if bus then
    for _, rt in ipairs(bus.runtimes) do rt.stopped = true end
    bus.runtimes = {}
  end
  self:run()
end

-- startCompanion starts lugo_companion on the server and, for each player, on a
-- client. opts.players is a list of { id =, identifiers = {...} }.
function Mock:startCompanion(opts)
  opts = opts or {}
  local dir = RESOURCE_DIR
  self.convars.lugo_token = opts.token or self.convars.lugo_token or string.rep('t', 40)
  local declared = {}
  for _, player in ipairs(opts.players or {}) do declared[#declared + 1] = player.identifiers[1] end
  if opts.clients ~= false then self.convars.lugo_clients = opts.clients or table.concat(declared, ',') end
  local server = self:server('lugo_companion', dir)
  self:manage(server)
  self.hooks.beforeStart = opts.beforeStart
  server:start()
  local clients = {}
  for _, player in ipairs(opts.players or {}) do
    self:addPlayer(player.id, player.identifiers)
    local client = self:client(player.id, 'lugo_companion', dir)
    client:start()
    clients[player.id] = client
  end
  self:advance(0)
  return server, clients
end

-- HTTP ---------------------------------------------------------------------------------

-- http sends one request to the resource named by the first path segment and
-- returns a response collector: status, headers, body, done.
function Mock:http(request)
  local resource, rest = request.path:match('^/([^/]+)(.*)$')
  local resp = { done = false, headers = {} }
  local target
  for _, rt in ipairs(self:bus('server').runtimes) do
    if rt.name == resource and rt.http then target = rt end
  end
  if not target then
    resp.status, resp.body, resp.done = 404, 'Not found.', true
    resp.headers['Content-Type'] = 'text/plain; charset=utf-8'
    return resp
  end
  local req = {
    method = request.method or 'GET', path = rest == '' and '/' or rest, headers = request.headers or {},
    address = request.address or '127.0.0.1',
  }
  function req.setDataHandler(cb)
    self:later(0, function() cb(request.body or '') end)
  end
  function req.setCancelHandler(cb) resp.cancel = cb end
  local res = {}
  function res.writeHead(status, headers)
    resp.status = status
    for k, v in pairs(headers or {}) do resp.headers[k] = v end
  end
  function res.write(text) resp.body = (resp.body or '') .. text end
  function res.send(text)
    resp.body = (resp.body or '') .. (text or '')
    resp.done = true
  end
  self:spawnNow(target, function() target.http(req, res) end)
  return resp
end

-- await advances time until the response is complete, at most limit ms.
function Mock:await(resp, limit)
  local waited = 0
  self:run()
  while not resp.done and waited < (limit or 60000) do
    self:advance(10)
    waited = waited + 10
  end
  return resp
end

-- call performs an authenticated /v1/call and returns the decoded answer.
function Mock:call(method, params, opts)
  opts = opts or {}
  local rt = self:bus('server').runtimes[1]
  for _, candidate in ipairs(self:bus('server').runtimes) do
    if candidate.name == 'lugo_companion' then rt = candidate end
  end
  local json = rt.env.Lugo.json
  local body = json.encode({ id = opts.id or 'test', method = method, client = opts.client, params = params or json.object({}), timeoutMs = opts.timeoutMs })
  local resp = self:await(self:http({
    method = 'POST', path = '/lugo_companion/v1/call', body = body,
    headers = { Authorization = 'Bearer ' .. (opts.token or self.convars.lugo_token) },
  }), opts.limit)
  if resp.status ~= 200 then return nil, resp end
  return json.decode(resp.body), resp
end

-- resource writes a resource directory under root and returns its path. files
-- maps relative paths to contents; fxmanifest.lua is yours to provide.
function Mock.resource(root, name, files)
  local dir = root .. '/' .. name
  for path, content in pairs(files) do
    local full = dir .. '/' .. path
    os.execute('mkdir -p ' .. quote(full:match('^(.*)/[^/]*$')))
    local handle = assert(io.open(full, 'wb'))
    handle:write(content)
    handle:close()
  end
  return dir
end

-- eq compares two values deeply and raises a readable error.
function Mock.eq(actual, expected, message)
  local function same(a, b)
    if type(a) ~= type(b) then return false end
    if type(a) ~= 'table' then return a == b end
    for k, v in pairs(a) do if not same(v, b[k]) then return false end end
    for k in pairs(b) do if a[k] == nil then return false end end
    return true
  end
  if not same(actual, expected) then
    local function show(v)
      if type(v) ~= 'table' then return tostring(v) end
      local parts = {}
      for k, x in pairs(v) do parts[#parts + 1] = tostring(k) .. '=' .. show(x) end
      table.sort(parts)
      return '{' .. table.concat(parts, ',') .. '}'
    end
    error((message or 'values differ') .. ': got ' .. show(actual) .. ', want ' .. show(expected), 2)
  end
end

-- hex helpers shared by the line protocol driver.
function Mock.hex(text) return (text:gsub('.', function(c) return string.format('%02x', c:byte()) end)) end
function Mock.unhex(text) return (text:gsub('%x%x', function(h) return string.char(tonumber(h, 16)) end)) end

return Mock
