-- Server side of the quality feature: profile file transfer and a health probe.
-- The profiler writes the file itself (console command "profiler saveJSON"),
-- this module only hands it back in bounded chunks because Lua cannot reach
-- the Go side's disk.

local PREFIX = 'lugo-profile-'
local MAX_CHUNK = 512 * 1024
local counter = 0

local function profileFile(params)
  local file = params.file
  if type(file) ~= 'string' or not file:match('^lugo%-profile%-[%w%-]+%.json$') then
    Lugo.fail('invalid_argument', 'file must be a name returned by quality.profile_target')
  end
  return file, GetResourcePath(GetCurrentResourceName()) .. '/' .. file
end

Lugo.method('quality.profile_target', function()
  counter = counter + 1
  local file = ('%s%d-%d.json'):format(PREFIX, os.time(), counter)
  return { file = file, path = GetResourcePath(GetCurrentResourceName()) .. '/' .. file }
end)

Lugo.method('quality.profile_stat', function(params)
  local _, path = profileFile(params)
  local handle = io.open(path, 'rb')
  if not handle then
    return { exists = false, size = 0 }
  end
  local size = handle:seek('end') or 0
  handle:close()
  return { exists = true, size = size }
end)

-- Returns at most length bytes from offset, shortened so that a multi-byte
-- UTF-8 character is never cut: the answer is JSON text.
Lugo.method('quality.profile_read', function(params)
  local _, path = profileFile(params)
  local offset = math.floor(tonumber(params.offset) or 0)
  local length = math.min(math.floor(tonumber(params.length) or MAX_CHUNK), MAX_CHUNK)
  if offset < 0 or length < 1 then
    Lugo.fail('invalid_argument', 'offset and length must be positive')
  end
  local handle = io.open(path, 'rb')
  if not handle then
    Lugo.fail('not_found', 'the profile file does not exist')
  end
  local size = handle:seek('end') or 0
  handle:seek('set', offset)
  local data = handle:read(length + 1) or ''
  handle:close()
  if #data > length then
    local following = data:byte(length + 1)
    data = data:sub(1, length)
    if following >= 0x80 and following < 0xC0 then
      local cut = #data
      while cut > 0 and data:byte(cut) >= 0x80 and data:byte(cut) < 0xC0 do
        cut = cut - 1
      end
      if cut > 1 then
        data = data:sub(1, cut - 1)
      end
    end
  end
  return { data = data, next = offset + #data, size = size, done = offset + #data >= size }
end)

Lugo.method('quality.profile_release', function(params)
  local file, path = profileFile(params)
  -- Removal needs write permission on the VFS and is refused on some setups:
  -- the caller reports a leftover file instead of pretending it was cleaned.
  local removed = os.remove(path) and true or false
  return { file = file, removed = removed }
end)

-- Cheap round trip that proves the server's script thread is still running.
Lugo.method('quality.ping', function()
  return { time = GetGameTimer(), players = #GetPlayers() }
end)
