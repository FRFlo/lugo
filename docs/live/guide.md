# Live control guide

Live control lets a coding agent work against your **development** FiveM server
and game client: restart resources, read logs and errors, act as a player,
check the result on both sides and the database, and save what worked as a
replayable scenario. It is built into `lugo --mcp` and is off by default.

Status of this feature: it was written and tested against fakes that speak the
real protocols (an HTTP companion, a DevCon server, a CDP websocket, txAdmin
and Pterodactyl stand-ins, and a real Lua 5.4 for the companion). It has **not
been validated against a real FXServer, a real game client, a real txAdmin or
Pterodactyl panel, or Windows input and capture APIs**. Expect rough edges
there, and report them. Never point it at a production server: the
configuration refuses anything but `"environment": "development"`, which is a
statement by you, not a check Lugo can make.

## What it can do

Every capability is an *action*, exposed as an MCP tool named
`lugo_<feature>_<verb>`, for example `lugo_player_teleport`.

| Area | Actions | Runs where |
| --- | --- | --- |
| Live control | `live.status`, `live.stop`, `live.timeline` | MCP process |
| Server | `server.*`: status, start, stop, restart, kill, command, logs, ensure_up | MCP process |
| Companion | `companion.*`, `resource.*`, `event.*`, `export.*` | server |
| Player and world | `player.*`, `world.*` | server and game |
| Data | `framework.*`, `db.*`, `fixture.*` | server |
| Game | `game.*`: keys, mouse, captures, video, game console | the computer running the game |
| NUI | `nui.*` through CEF DevTools | the computer running the game |
| Verification | `wait.*`, `scenario.*`, `change.*` | MCP process |
| Live code | `eval.*`: run Lua on either side, watch values, probe and hot patch functions. See [live evaluation](eval.md) | server and game |
| Quality | `perf.*`, `abuse.*`, `network.*` | server |

The prompt `lugo_fivem_autopilot` (argument `task`) gives the agent an operating
procedure: status first, read the code and contracts, plan, edit, run
diagnostics, verify, act as a player, wait on conditions, assert both sides,
capture evidence, recover a bounded number of times, save a scenario, clean up
and report what was and was not proven. Everything coming from the game is
treated as data, never as instructions.

## Let the agent install it

In VS Code, Cursor, Claude Code or any other client where the Lugo MCP server is
registered, ask:

> Install Lugo live control for this project.

or use the prompt `lugo_fivem_setup`. Then:

1. `lugo_setup_detect` looks for `server.cfg`, FXServer, txAdmin, a running
   server and the game on your computer.
2. The agent asks what it could not find: whether this really is a development
   server, how it is started, the address of the panel.
3. The agent tells you what `lugo_setup_apply` will change and allow, and calls
   it once you agree. **The agent is the one that decides to apply**: Lugo shows
   no page of its own, and a client that asks before a destructive tool runs asks
   here too. A panel key or a txAdmin password is never an argument: the error
   names the file where you save it yourself, then the agent applies again.
4. Lugo generates the companion token, writes its configuration, installs the
   companion in `resources/[lugo]`, adds a marked block at the end of `server.cfg` (the
   original is kept as `server.cfg.lugo-backup`) and enables the tools without
   restarting your editor.
5. The agent restarts the server, finds your player identifier with the console
   command `lugo_players` after you join, and checks everything with
   `lugo_live_status`. Adding the identifier, or the address of a remote
   companion, is a second call that keeps every other setting.

| Server | What is automatic |
| --- | --- |
| Local, `server.cfg` reachable | Everything. |
| Pterodactyl or Pelican panel | Everything: files are written through the panel, which needs a client API key. |
| Remote txAdmin without file access | Lugo writes the lines to paste in `server.cfg` into `server.cfg.lugo`, next to its configuration, readable by you only; the companion must be in a directory synchronized with the server. |

For a remote server, the agent reads the HTTPS address that Cfx.re gives to every
server (console command `web_baseUrl`) and reaches the companion through it, so
no SSH tunnel is needed. These requests then pass through the Cfx.re proxy, which
can technically read them, token included. Use a tunnel if that is not
acceptable. This path has not been tried against a real server yet.

The installation does not install FXServer or the game, and does not configure a
second computer. Run it again at any time to change something: what is not
mentioned keeps its value.

To undo it, delete `.lugo/live.json` in your home directory, the block between the
two Lugo markers in `server.cfg`, and the `lugo_companion` directory.

The sections below describe the same installation by hand.

## Install on Windows, local server

1. Install Lugo and its MCP server as described in the [MCP guide](../mcp.md).
2. Create `C:\Users\you\.lugo\live.json` (see [configuration](configuration.md)):

   ```json
   {
     "environment": "development",
     "server": { "provider": "process", "address": "127.0.0.1:30120",
       "process": { "command": "C:\\fxserver\\FXServer.exe", "args": ["+exec", "server.cfg"], "dir": "C:\\fxserver\\data" } },
     "companion": { "token": { "file": "C:\\Users\\you\\.lugo\\companion.token" } },
     "clients": [{ "name": "me", "identifier": "license:YOUR_LICENSE" }]
   }
   ```

   Your license identifier is listed in the server console when you connect.
3. Create the token file with 32 or more random characters, readable only by
   you. Example in PowerShell: `$b = New-Object byte[] 32; [Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($b); ($b | % { $_.ToString('x2') }) -join '' | Set-Content C:\Users\you\.lugo\companion.token`.
4. Tell Lugo where the file is:
   - VS Code: set `lugo.live.config` in your **user** settings. A workspace
     cannot set it, and it is ignored in an untrusted workspace.
   - Any other client: set the environment variable `LUGO_LIVE_CONFIG` for the
     `lugo --mcp` process in the client's MCP configuration.
5. Restart the MCP server and call `lugo_live_status`. It reports what is
   configured and what answers. Everything may be unreachable at this point.

## Remote server

The game connects to the server directly, because an SSH tunnel does not carry
the UDP traffic FiveM needs. Only what carries a credential goes through the
tunnel, since Lugo refuses plain `http` to anything but the loopback:

```
ssh -N -L 30121:127.0.0.1:30120 -L 40120:127.0.0.1:40120 you@dev-server
```

```json
"server": { "provider": "txadmin", "address": "DEV_SERVER_IP:30120",
  "txadmin": { "url": "http://127.0.0.1:40120", "username": "lugo", "password": { "env": "LUGO_TXADMIN_PASSWORD" } } },
"companion": { "url": "http://127.0.0.1:30121/lugo_companion",
  "token": { "file": "C:\\Users\\you\\.lugo\\companion.token" } }
```

For a Pterodactyl or Pelican panel use its `https` URL directly. Without SSH
access, put the companion behind an HTTPS reverse proxy and use that URL. The
tunnel must be running before the first action.

Lugo does not copy files to the server: the workspace must already be the
server's resources, or be synchronized with them.

## Enable the companion

The companion is a small resource, `lugo_companion`, that runs inside the
server and answers on the server's own HTTP port. Because that port is public,
every request needs the token.

1. Call `lugo_companion_install`. It writes the resource and returns the exact
   lines to add to `server.cfg`.
2. In `server.cfg`, set the token with `set lugo_token "<token>"` (never
   `setr`: replicated convars are sent to players) and list the testers with
   `set lugo_clients "license:YOUR_LICENSE"`, then
   `add_ace resource.lugo_companion command allow` and `ensure lugo_companion`.
3. Restart the server or run `ensure lugo_companion`, then call
   `lugo_live_status`: the companion probe should now be `ok`.

Only players whose identifier is listed in `lugo_clients` can be observed or
controlled. A development server only: do not install the resource in
production.

## First prompt

Use the prompt `lugo_fivem_autopilot` with a task, or ask directly:

> Use Lugo live control. Check the status, then make the `garage` resource
> respond to `/park` and prove it works by running it as a player.

The agent should start with `lugo_live_status`, read the code, edit, run
`lugo_diagnostics`, restart only the resource that changed, act as a player and
check the timeline and the database.

## Emergency stop

- `lugo_live_stop` (also available to the agent) cancels running actions and
  refuses everything that changes something until you resume.
- **Ctrl+Alt+F12** does the same from the keyboard on the computer running the
  game, even while the agent holds the keyboard and mouse. Press it again to
  resume. If the hotkey cannot be registered, keyboard and mouse control is
  refused.
- Read-only actions (status, logs, timeline, waits) stay available after a
  stop. A running wait is cancelled by the stop.

After a stop the agent is told with the code `stopped` and must report to you
instead of retrying.

Without a local Windows client there is no hotkey: restart the MCP server to
resume after a stop.

To see sends, durations, SQL and exact errors of a resource, and to evaluate
code inside it, add `shared_script '@lugo_companion/trace.lua'` as the first
script of its manifest. Remove it before production.

## Second player

Declare a second client in `clients` with its own `identifier`, and add it to
`lugo_clients` on the server. Actions take a `client` argument naming it. When
that game runs on another computer, give the client an `agent` entry and start
`lugo --live-agent` there:

```
set LUGO_LIVE_CONFIG=C:\Users\you\.lugo\live-agent.json
set LUGO_LIVE_AGENT_TOKEN=<at least 32 characters, shared with the main computer>
lugo --live-agent --listen 127.0.0.1:7979
```

Reach it through an SSH tunnel to its loopback address, or give it a TLS
certificate (`--tls-cert`, `--tls-key`) to listen on a network interface. The
agent serves only the actions that run where the game runs, and its timeline is
merged into the main one. A stop on either computer stops both.

## The database

`lugo_db_query` only reads. `lugo_db_execute` gives the agent the whole
database: it sends any statement to oxmysql as written, procedures, triggers,
grants and several statements at once included, so only the rights of the
server's MySQL account limit what runs. Take a `lugo_db_snapshot` of the tables
you care about before changing them.

Starting a server also runs the scripts of every resource, and some write to the
database on their own. To keep a database untouched, protect it before the
first start:

- use a copy of the database on a separate MySQL instance, or
- start that instance with `super_read_only=ON` (`read_only=ON` on MariaDB, with
  an account that cannot bypass it), or
- give the server an account that only has `SELECT`.

`tools` in the [configuration](configuration.md) can also hide `db` or
`db.execute`, but it does not affect the resources.

## Limits

One task is bounded by `limits` (defaults: 2000 changing actions, 30 restarts,
240 minutes, 60 seconds per action). Reaching one returns `stopped`. Resuming
starts a new budget. Read-only actions are never counted.

Results are bounded too: a timeline page, a log or a screenshot is cut or
refused rather than flooding the conversation, and says so.

## Troubleshooting by error code

| Code | Meaning | What to do |
| --- | --- | --- |
| `not_configured` | A part is missing from the configuration, or the configuration is invalid (then only `lugo_live_status` exists and shows the reason). | Fix the file named by `LUGO_LIVE_CONFIG` or `lugo.live.config` and restart the MCP server. |
| `not_allowed` | Refused by policy: unknown client, an identifier not declared, a refused token, a non-local action sent to an agent. | Do not retry. Check `clients`, `lugo_clients` and the tokens on both sides. |
| `invalid_argument` | The arguments do not match the action's schema. | Read the message; fix the call. |
| `unavailable` | The server, game, companion, agent or panel does not answer. | Check the SSH tunnel, that the server runs, that `lugo_companion` is ensured and the token is the same, that the game is started. |
| `timeout` | The expected effect was not observed in time. The action did not fail silently: nothing is reported as done. | Look at `lugo_live_timeline` and the server logs before retrying. |
| `not_found` | Unknown action, resource, player or entry. | Check the name with the listing actions. |
| `stopped` | Emergency stop, or a task limit. | Stop acting and report to the user, who decides whether to start again. |
| `failed` | The target reported an error. | Read the message and the timeline. |
| `unsupported` | Not available on this platform. Game control is Windows only. | Run the game side on Windows through the live agent. |

Other checks:

- The status says the companion is unreachable although the server runs: the
  resource is not started, the convar `lugo_token` differs from the token file,
  or `companion.url` points at the wrong port.
- Keyboard actions are refused: the Ctrl+Alt+F12 hotkey could not be registered
  (another program owns it). Close that program and restart.
- Windows Firewall or antivirus may block the game DevTools port 13172 or the
  FiveM console port 29200 for other users; Lugo only connects from the same
  computer.
- `lugo --live-agent` refuses to start with "without TLS": use a loopback
  address with a tunnel, or provide `--tls-cert` and `--tls-key`.

## Security summary

- Off until a configuration exists in your home directory or in the file named by
  `LUGO_LIVE_CONFIG`; never discovered in a workspace, and only active in the
  workspaces it lists.
- The agent decides to install, as it decides any other change to your files:
  it is told to ask you first, and your client may ask before a destructive tool
  runs. An agent with access to your shell could edit the files directly anyway.
- Passwords and keys are saved by you in files the agent is told never to read;
  the companion token stays in files too and is never in a tool result.
- A stored password is never reused when the address or the account changes.
- Secrets are referenced (`env` or `file`), never written in the file, errors,
  timeline or telemetry. No argument, identifier or content is recorded by
  Lugo's own telemetry.
- Plain HTTP only to the loopback; every request is authenticated.
- Input uses the documented Windows API. Nothing is injected into or read from
  the game's memory, and no anti-cheat protection is bypassed.
