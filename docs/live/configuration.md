# Live control configuration

The [guided installation](guide.md#let-the-agent-install-it) writes this file for
you, at `.lugo/live.json` in your home directory. Live control is off until that
file exists and lists the open workspace.

To use another file, name it in the environment variable `LUGO_LIVE_CONFIG`. In
VS Code, set the machine-scoped setting `lugo.live.config` instead: the extension
passes it to the MCP process. The value `off` disables live control and its
installation. A workspace can neither set that setting nor ship the file, because
the file lets an agent start programs and control a server.

The file is strict: unknown fields, a second JSON value and every rule below
are errors. When it is invalid, the static Lugo tools keep working and a single
tool, `lugo_live_status`, returns the reason.

Relative paths in the file are used as written, so prefer absolute ones.
`scenarioDir` is the exception: it is relative to the workspace.

## Complete example

```json
{
  "environment": "development",
  "server": {
    "provider": "pterodactyl",
    "address": "127.0.0.1:30120",
    "pterodactyl": {
      "url": "https://panel.example.test",
      "serverId": "1a2b3c4d",
      "apiKey": { "env": "LUGO_PTERODACTYL_KEY" }
    }
  },
  "companion": {
    "token": { "file": "C:\\Users\\me\\.lugo\\companion.token" }
  },
  "clients": [
    { "name": "me", "identifier": "license:0123456789abcdef0123456789abcdef01234567" },
    {
      "name": "second",
      "identifier": "license:fedcba9876543210fedcba9876543210fedcba98",
      "agent": {
        "url": "http://127.0.0.1:7979",
        "token": { "env": "LUGO_LIVE_AGENT_TOKEN" }
      }
    }
  ],
  "limits": {
    "maxActions": 2000,
    "maxRestarts": 30,
    "maxMinutes": 240,
    "actionTimeoutSec": 60
  },
  "dataDir": "C:\\Users\\me\\AppData\\Local\\lugo-live",
  "scenarioDir": ".lugo/scenarios"
}
```

The other two server providers replace the `pterodactyl` block:

```json
{ "provider": "txadmin", "address": "127.0.0.1:30120",
  "txadmin": { "url": "http://127.0.0.1:40120", "username": "lugo", "password": { "env": "LUGO_TXADMIN_PASSWORD" } } }
```

```json
{ "provider": "process", "address": "127.0.0.1:30120",
  "process": { "command": "C:\\fxserver\\FXServer.exe", "args": ["+exec", "server.cfg"], "dir": "C:\\fxserver\\data" } }
```

## Fields

### Top level

| Field | Type | Default | Meaning |
| --- | --- | --- | --- |
| `environment` | string, required | | Must be `"development"`. It is your statement that everything listed in the file may be controlled by an agent. Any other value is refused. |
| `workspaces` | array of strings | every workspace | Absolute directories where live control is active, subdirectories included. The guided installation always fills it. |
| `server` | object | | How the FXServer process is controlled. |
| `companion` | object | | Where the `lugo_companion` resource answers and its token. |
| `clients` | array | `[]` | Declared testers. The first one is the default. |
| `limits` | object | see below | Bounds of one agent task. |
| `tools` | array of strings | all | Which actions become MCP tools, by feature (`"player"`) or action (`"server.command"`). Live control has more than 120 actions and some MCP clients accept far fewer. `live.*` is always exposed and scenarios can use every action. |
| `dataDir` | string | `lugo-live` in the user cache directory | Where captures, videos, snapshots and reports are written. Created for the current user only. |
| `scenarioDir` | string | `.lugo/scenarios` | Where scenarios are stored, relative to the workspace. It must not leave the workspace. |

### `server`

| Field | Type | Meaning |
| --- | --- | --- |
| `provider` | `"pterodactyl"`, `"txadmin"`, `"process"` or empty | Pterodactyl also covers Pelican. Empty means the process is not controlled: only the companion and the game are available. |
| `address` | string | Game endpoint such as `127.0.0.1:30120`. It is used to check that the server answers, and to derive `companion.url` when that is empty and the server is local. |
| `pterodactyl` | object | Required when the provider is `pterodactyl`. |
| `txadmin` | object | Required when the provider is `txadmin`. |
| `process` | object | Required when the provider is `process`. |

`server.pterodactyl`

| Field | Meaning |
| --- | --- |
| `url` | Panel URL. |
| `serverId` | Server identifier shown by the panel (the short identifier). |
| `apiKey` | Secret of a client API key that may use this server. |

`server.txadmin`

| Field | Meaning |
| --- | --- |
| `url` | txAdmin URL, usually `http://127.0.0.1:40120` through a tunnel. |
| `username`, `password` | A txAdmin account. `password` is a secret. Give it only the permissions live control needs. |

`server.process` starts a local FXServer directly, without a shell.

| Field | Meaning |
| --- | --- |
| `command` | Executable to start. Required. |
| `args` | Arguments, passed as is. |
| `dir` | Working directory. |

### `companion`

| Field | Meaning |
| --- | --- |
| `url` | Base URL of the companion. Defaults to `http://<server.address>/lugo_companion` when the server is on this computer. A remote server has no default. |
| `token` | Secret holding the value of the server convar `lugo_token`, at least 32 characters. |

### `clients[]`

| Field | Meaning |
| --- | --- |
| `name` | Unique name used by the `client` argument of actions. Required. |
| `identifier` | FiveM identifier such as `license:...`. Only declared identifiers can be observed or controlled. Without any client, the agent can still start, connect and close the game of this computer, so that you can join once and read your identifier with `lugo_players`. `lugo_live_status` reports client names only. Required. |
| `game` | How to start the game. Empty uses the `fivem://` protocol handler. |
| `devToolsUrl` | CEF remote debugging address of the game. Default `http://127.0.0.1:13172`. |
| `consoleAddress` | FiveM DevCon address. Default `127.0.0.1:29200`. |
| `agent` | Set when this game runs on another computer where `lugo --live-agent` listens. `url` and `token` as below. |

`clients[].agent`: `url` is the agent address and `token` a secret holding the
value of `LUGO_LIVE_AGENT_TOKEN` of that computer.

### `limits`

A value of zero or less selects the default. The task budget starts when Lugo
starts and ends with a stop; it is a safety net against a runaway agent, not a
quota.

| Field | Default | Meaning |
| --- | --- | --- |
| `maxActions` | 2000 | Actions that change something. Read-only actions and `live_stop` are not counted and never refused. |
| `maxRestarts` | 30 | Server restarts and similar. |
| `maxMinutes` | 240 | Duration of the task. |
| `actionTimeoutSec` | 60 | Default deadline of one action. An action may set a longer one. |

## Secrets

A secret is an object with exactly one of:

- `{ "env": "NAME" }`: the value of an environment variable of the Lugo process.
- `{ "file": "path" }`: the content of a file, trimmed.

Secrets never go into the configuration file itself, error messages or the
timeline. Prefer `file` with a file only you can read: environment variables
reach every child process.

## Rules for endpoints

Every URL (`companion.url`, the provider URL, `clients[].agent.url`) must be
absolute, carry no user name or password, and use `https`. Plain `http` is only
accepted for `localhost`, `127.0.0.0/8` and `::1`, because every request
carries a credential. To reach a remote server, forward its ports to the
loopback with an SSH tunnel (see the [guide](guide.md)).

## Second computer

`lugo --live-agent --listen 127.0.0.1:7979` reads its own `LUGO_LIVE_CONFIG` on
that computer, and the token from `LUGO_LIVE_AGENT_TOKEN` (at least 32
characters). It serves only the actions that run where the game runs. It
listens on a loopback address unless `--tls-cert` and `--tls-key` are both
given, and refuses to start otherwise. The agent's configuration declares the
local tester as its first client; the name the main computer uses does not have
to match.
