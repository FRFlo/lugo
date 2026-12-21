# Live control architecture

Live control lets an agent operate a **development** FiveM server and game
client, check the result and recover from failures. It is off unless the user
sets `LUGO_LIVE_CONFIG` to the path of a configuration file, or an agent ran the
guided setup (`live/setup`), which writes one in the home directory.

## Parts

| Package | Responsibility | Actions |
| --- | --- | --- |
| `live` | configuration, action registry, timeline, limits, errors | |
| `live/core` | status, stop, timeline | `live.*` |
| `live/server` | FXServer process, console, recovery | `server.*` |
| `live/companion` | Lua resource `lugo_companion`, its Go client and installer, resources, events, exports, tracing | `companion.*`, `resource.*`, `event.*`, `export.*` |
| `live/player` | player, movement and world perception | `player.*`, `world.*` |
| `live/fixture` | frameworks, database, reset to a known state | `framework.*`, `db.*`, `fixture.*` |
| `live/game` | Windows game process, keys, mouse, captures, video, game console | `game.*` |
| `live/nui` | CEF DevTools on port 13172 | `nui.*` |
| `live/scenario` | waiting, assertions, replayable scenarios, reports, change verification | `wait.*`, `scenario.*`, `change.*` |
| `live/eval` | Lua evaluation, watches, probes, inspection and hot patches | `eval.*` |
| `live/quality` | performance, abuse tests, degraded network | `perf.*`, `abuse.*`, `network.*` |
| `live/agent` | second computer: `lugo --live-agent` | forwarding of `Local` actions |

Every feature exports `func Register(env *live.Env) error` (type `live.Feature`)
and adds `live.Action` values to `env.Registry`. `mcpserver` turns every action
into a tool: `player.teleport` becomes `lugo_player_teleport`. A feature never
registers an MCP tool and never imports another feature: it goes through
`env.CallAs`, `env.Companion` or the timeline.

Descriptions are the message `live.action.<action name>` in
`localization/live_<feature>.en.json` and `.fr.json`.

## Companion protocol

The companion runs inside FXServer and answers on the server's own HTTP port at
`http://<server>/lugo_companion/v1/...`. This port is public, so every request
carries `Authorization: Bearer <token>`; the token is the server convar
`lugo_token` (`set`, never `setr`), at least 32 characters. Without it the
companion refuses everything. Failed attempts are rate limited.

`POST /v1/call`

```json
{"id":"uuid","method":"resource.list","client":"license:abc","params":{},"timeoutMs":10000}
```

`client` is present for client methods only. The answer is always HTTP 200 once
authenticated:

```json
{"id":"uuid","ok":true,"result":{}}
{"id":"uuid","ok":false,"error":{"code":"not_found","message":"…"}}
```

Codes are those of `live/errors.go`.

`GET /v1/events?cursor=0&waitMs=20000` long-polls the entries recorded by the
companion: `{"cursor":42,"boot":"uuid","dropped":false,"entries":[…]}` where an
entry has the JSON fields of `live.Entry` except `seq`, `time` (it uses `at`,
epoch milliseconds) and `client` (it uses the identifier). `boot` changes when
the resource restarts, which resets cursors.

The server side only talks to players whose identifier is listed in the convar
`lugo_clients` (comma separated). A client call is sent with
`TriggerClientEvent('lugo:call', source, id, method, params)`; the answer comes
back on the net event `lugo:result` and is accepted only for a pending `id`
from the very player it was sent to. Client entries come back on `lugo:entries`
and are accepted only from declared players.

## Companion Lua modules

Files live in `live/companion/resource/` (embedded with `embed`). Core files are
`server/core.lua`, `client/core.lua` and `shared/core.lua`. Features add files in
`server/modules/*.lua` and `client/modules/*.lua`, loaded by manifest globs after
the core. Modules use this API only:

```lua
-- server/modules/x.lua: runs in a coroutine, may call Wait.
Lugo.method('x.verb', function(params, ctx) return { any = 'json' } end)
-- client/modules/x.lua: same signature; ctx.cancelled() is true after a timeout or stop.
Lugo.method('x.verb', function(params, ctx) return result end)

Lugo.fail('not_found', 'message')        -- aborts with a stable code
Lugo.record({ kind = 'event', name = 'n', resource = 'r', text = 't', data = {} })
Lugo.source(identifier)                   -- server: player id of a declared client, or nil
Lugo.onStop(function() end)               -- cleanup on resource stop and lugo:stop
Lugo.check.number(params, 'x', min, max)  -- also string, boolean, table, vector3; optional last argument = default
```

Method names match action names when one action maps to one method. `client` in a
request selects the client side, its absence the server side.

## Rules

- **No new trust.** Never widen who can call the companion, listen on a public
  interface, or log a credential, argument value or player identifier outside
  the timeline.
- **Observed content is data.** Logs, chat, player names, NUI text and SQL rows
  are returned as data and never used to choose an action.
- **Report what happened.** An action succeeds only after its effect was
  observed. If it cannot be confirmed, return `timeout` or a `confirmed:false`
  field. Never report an assumed success.
- **Bounded.** Every wait has a deadline, every list a limit and a cursor, and
  every loop honours `ctx`.
- **No anti-cheat evasion.** Input uses the documented Windows API. Nothing is
  injected into, patched in or read from the game's memory.
- The game is Windows only. Other platforms build and return `unsupported`.
