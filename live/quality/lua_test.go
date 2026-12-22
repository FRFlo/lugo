package quality

import (
	"strings"
	"testing"

	"github.com/FRFlo/lugo/live/companion/companiontest"
)

// The Lua modules run under the companion's fake FiveM runtime.
func TestLuaModules(t *testing.T) {
	out := companiontest.RunLua(t, `
local eq = Mock.eq
local w = Mock.new{ convars = { lugo_token = string.rep('s', 40) } }
local server, clients = w:startCompanion{ players = { { id = 1, identifiers = { 'license:abc' } } } }
server:stub('GetResourcePath', function() return TMP_DIR end)

local target = w:call('quality.profile_target').result
assert(target.file:match('^lugo%-profile%-[%w%-]+%.json$'), target.file)
eq(target.path, TMP_DIR .. '/' .. target.file)

eq(w:call('quality.profile_stat', { file = target.file }).result.exists, false, 'no file yet')

-- A multi-byte character must never be cut between two chunks.
local content = '{"a":"' .. string.rep('é', 50) .. '"}'
local handle = assert(io.open(target.path, 'wb'))
handle:write(content)
handle:close()
eq(w:call('quality.profile_stat', { file = target.file }).result.size, #content)

local got, offset = {}, 0
repeat
  local chunk = w:call('quality.profile_read', { file = target.file, offset = offset, length = 7 }).result
  assert(utf8.len(chunk.data), 'chunk is not valid UTF-8')
  got[#got + 1] = chunk.data
  offset = chunk.next
  assert(#chunk.data > 0, 'no progress')
until chunk.done
eq(table.concat(got), content)

for _, file in ipairs({ '../x.json', 'other.json', 'lugo-profile-1.txt', 5 }) do
  local answer = w:call('quality.profile_read', { file = file })
  eq(answer.ok, false, tostring(file))
  eq(answer.error.code, 'invalid_argument')
end
eq(w:call('quality.profile_read', { file = 'lugo-profile-0-0.json' }).error.code, 'not_found')
eq(w:call('quality.profile_release', { file = target.file }).ok, true)

eq(w:call('quality.ping').ok, true)

-- Client frame pacing: bad input is refused, a measure reports its figures.
local client = clients[1]
client:stub('GetFrameTime', function() return 0.0166 end)
-- The mock's clock only moves with advance: make each frame take 16 ms.
local clock = 0
client:stub('GetGameTimer', function() clock = clock + 16 return clock end)
local bad = w:call('quality.frames', { seconds = 0 }, { client = 'license:abc' })
eq(bad.ok, false)
local ok = w:call('quality.frames', { seconds = 1 }, { client = 'license:abc', limit = 5000 })
eq(ok.ok, true, 'frames')
assert(ok.result.frames > 0 and math.abs(ok.result.frameMs.avg - 16.6) < 0.01, 'frame figures')
print('PASS')
`)
	if !strings.Contains(out, "PASS") {
		t.Fatal(out)
	}
}
