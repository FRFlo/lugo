# Running code, probes and patches

Package `live/eval` lets an agent run Lua directly in the development server and in
a declared game client, watch values, record calls of a function, and replace a
function without restarting its resource. Nothing here widens who can reach the
companion: the bearer token already grants the full console. It is a way in, not a
sandbox, so use it on a development server only.

| Action | Purpose |
| --- | --- |
| `eval.lua` | Run an expression or a chunk. |
| `eval.file` | Run a workspace `.lua` file. |
| `eval.watch`, `eval.unwatch`, `eval.watches` | Evaluate on a timer, record changes only. |
| `eval.probe`, `eval.unprobe`, `eval.probes` | Record the calls of a function. |
| `eval.inspect` | Look at a value, a function and its upvalues, or the globals a resource defined. |
| `eval.patch`, `eval.unpatch`, `eval.patches` | Replace a function in memory. |

Every action takes `side` (`server`, the default, or `client`), `client` (a declared
client name) and `resource`. Without `resource` the code runs in `lugo_companion`
itself. Any other resource must load the trace file as the first line of its
`fxmanifest.lua`, which is how Lugo is allowed to run code there, on both sides:

```lua
shared_script '@lugo_companion/trace.lua'
```

Otherwise the answer is `unsupported` and says so. Probes, patches and listings
require `resource`. Every run is recorded in the timeline (source `agent`, kind
`action`, name of the action, the side, resource, session, the first 200 characters
of the code and the outcome); argument values are not.

## eval.lua

The code is tried as `return <code>`, then as a chunk, so `1 + 2`, `Garage.count` and
`local x = f(); return x, 'ok'` all work. `args` (a JSON array) is `...`, nulls
included. The code runs in its own thread, so `Wait`, exports, callbacks and natives
work. `print` is captured instead of reaching the console. Values are returned as
JSON with bounded depth, item count and size: vectors become `{x,y,z}`, functions
`"function: file:line"`, cycles `"<cycle>"`, and integers that are live entities are
listed in `entities` with type, model and coordinates.

`session` names an environment that persists between calls: globals you assign stay,
locals do not, and reads fall back to the resource's own globals. Without a session
every call starts clean. Use `_G.name = value` to change a real global.

```json
{"code": "local n = (n or 0) + 1; hits = (hits or 0) + n; return hits, ...", "args": [10, null], "session": "dev"}
```
```json
{"ok": true, "count": 3, "values": [1, 10, null], "output": "", "durationMs": 0}
```

A failing script is an outcome, not a failed call: `ok: false` with
`error {kind, message, at, line, stack}` and the output printed so far. `kind` is
`compile`, `runtime`, `aborted`, `timeout` or `cancelled`.

**Runaway code.** A loop that never waits would freeze the thread and every timer.
The code therefore runs with a `debug.sethook` count hook (checked every 1000 VM
instructions, `debug` is part of FiveM's Lua libraries) that raises an error once
`timeoutMs` (default 5000, at most 100000) has passed: `kind: "aborted"`. Limits:
only an error can stop a loop, so code that catches every error inside its own endless
loop keeps running; a native or a C function that does not return (a huge
`string.rep`) cannot be interrupted; and threads the code starts itself with
`CreateThread` are not covered. Code that is merely waiting is reported as `timeout`
and stopped the next time it runs.

## eval.file

```json
{"path": "garage/tests/spawn.lua", "side": "client", "resource": "garage"}
```
The path is workspace-relative, a `.lua` file of at most 100000 bytes, resolved
without leaving the workspace (symbolic links that lead out are refused). The file
is the chunk name, so `error.at` reads `garage/tests/spawn.lua:12`.

## eval.watch, eval.unwatch, eval.watches

```json
{"name": "cash", "code": "exports.qbx_core:GetPlayer(1).PlayerData.money.cash", "intervalMs": 500, "durationMs": 60000}
```
The first evaluation must succeed. Afterwards a timeline entry (kind `state`, name
`watch:cash`, the observed side as source) is recorded only when the value changes,
with `values` and `previous`; a target that goes down is reported once. Eight watches
at most. They end with `eval.unwatch`, `durationMs`, `live.stop` or the end of the
session. Read the changes with `live.timeline` or `wait.entry` on name `watch:cash`.

## eval.probe, eval.unprobe, eval.probes

```json
{"resource": "garage", "path": "Garage.spawnVehicle", "condition": "args[1] == 'adder'", "maxHits": 20}
```
Wraps the function reachable at `path` (from the resource's globals) and records
each matching call as a timeline entry of kind `probe`: arguments, returns,
`durationMs`, the error and its stack, and the caller's `file` and `line`. Arguments,
returns, yields and errors pass through unchanged, `nil`s included; the only visible
difference is one extra frame in a stack trace. After `maxHits` recorded calls
(default 50) the probe removes itself. `eval.unprobe` puts the original back only if
nobody replaced the function since; otherwise it answers `restored: false` and leaves
it. Sixteen probes at most.

## eval.inspect

```json
{"resource": "garage", "path": "Garage.spawnVehicle"}
```
Returns for a table its type, count, bounded keys and metatable; for a function its
`at` (`file:line`), parameter count and each upvalue with its name and value; for
anything else its value. `{"resource": "garage", "globals": true}` lists the globals
the resource defined itself, leaving out standard Lua, the FiveM runtime and natives.

## eval.patch, eval.unpatch, eval.patches

```json
{"resource": "garage", "path": "Garage.spawnVehicle", "source": "function(model, plate) spawned = spawned + 1; return spawned, model end"}
```
`source` is one function expression. The old function's upvalue names are declared as
locals around it, and each one the new code uses is joined with `debug.upvaluejoin`
to the old function's variable, so a file-level `local spawned` keeps its state. The
answer lists `joined`, `unusedUpvalues` and, if `upvaluejoin` is missing, `lostUpvalues`.

The file on disk is not changed, and restarting the resource drops the patch. Only
calls that go through the path see the new function: code that kept the old one in a
variable (a handler registered earlier, `local f = Garage.spawnVehicle`) still runs
the old one. `eval.unpatch` restores the original under the same "unless replaced
since" rule as probes. Stopping the companion removes every probe and patch.

## How it works

One companion method, `eval.run`, carries everything. Lugo sends the engine
(`live/eval/engine.lua`) with the first call after the companion starts, and the
companion answers `engine_missing` when it does not have it. For another resource the
companion raises the local event `lugo:trace:eval` and the trace file of that
resource runs the engine there; probes, patches and inspections are small Lua helpers
(`probe.lua`, `patch.lua`, `inspect.lua`) sent as code through the same mechanism.
The result comes back through the local event `lugo:eval:answer`, because the
standard trace answer is cut to a few hundred characters per value. The companion
modules `server/modules/eval.lua` and `client/modules/eval.lua` are identical, since
the manifest loads only those two directories; a test keeps them so.
