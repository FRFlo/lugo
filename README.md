![Lugo banner](banner.jpg)

# Lugo

[![Tests](https://github.com/FRFlo/lugo/actions/workflows/test.yml/badge.svg)](https://github.com/FRFlo/lugo/actions/workflows/test.yml)

Lugo is a Lua 5.4 language server written in Go, with workspace-wide analysis and dedicated FiveM support. Use it in an LSP-compatible editor, as an MCP server, or to run diagnostics in CI.

## Usage

Open a Lua project in an editor configured to use Lugo. Completion, hover, diagnostics, navigation and formatting are available as you work. In a FiveM workspace, Lugo detects resources from `fxmanifest.lua` or `__resource.lua` and uses their client, server and shared profiles.

To run diagnostics from a terminal, start with [**`example.ci.json`**](example.ci.json), adjust its workspace and settings, then run:

```sh
lugo --ci example.ci.json
```

Diagnostics are emitted as GitHub Actions annotations, for example `::warning file=...`. See [example.ci.yml](example.ci.yml) for a workflow. CI policy can filter diagnostic codes, set a failure severity and budgets, and write a SARIF report.

LSP clients select the message language through their initialization locale; the VS Code extension follows VS Code's display language. To select French for CI annotations and SARIF, add `"locale": "fr"` at the root of the CI configuration. Standalone MCP clients can set `LUGO_MCP_LOCALE=fr`; the VS Code integration passes its display language automatically. This environment variable also selects the CLI language and provides the CI fallback before its configuration is read; an explicit CI locale takes precedence. English is the default and the fallback for unsupported languages.

FiveM native documentation is generated from upstream metadata and remains in its original language.

For MCP clients, start one stdio server per workspace:

```sh
lugo --mcp
```

Without a path, Lugo uses the server process's current working directory. Pass `lugo --mcp /path/to/project` when the client starts servers elsewhere.

The extension also registers MCP servers for local workspace folders in VS Code and supported versions of Cursor. Enable the Lugo tools in your editor's MCP or agent settings. See the [MCP guide](docs/mcp.md) for tools, resources and edit safeguards.

## Install with an AI agent

Paste this into Codex, Claude Code, Cursor, Antigravity or another coding agent:

```text
Read https://raw.githubusercontent.com/FRFlo/lugo/master/docs/agent-setup.md and install Lugo MCP and LSP for this workspace following that guide.
```

The guide asks the agent to detect the client, preserve existing configuration and verify each available integration.

## Installation

- **VS Code:** install [Lugo from the VS Code Marketplace](https://marketplace.visualstudio.com/items?itemName=FRFlo.lugo-vscode-fivem-enhanced). The extension runs the bundled binary for your platform.
- **Other LSP clients:** download a standalone binary for Windows, Linux or macOS from [GitHub Releases](https://github.com/FRFlo/lugo/releases) and configure your client to launch it over stdio. Pass settings through `initializationOptions`; [example.init.lua](example.init.lua) shows a Neovim setup.
- **From source:** see the [build instructions](CONTRIBUTING.md#building-from-source), including generation of FiveM native stubs.

## Features

| Area | What Lugo provides |
| --- | --- |
| Editing | Completion, hover, signature help, inlay hints, semantic highlighting, formatting and refactoring |
| Navigation | Definitions, references, rename, symbols, call hierarchy and Code Lens |
| Analysis | LuaDoc, type inference, diagnostics, quick fixes and per-line or per-file diagnostic suppression |
| FiveM | Manifest-aware profiles, native metadata, cross-resource exports and events, resource contracts and diagnostics |
| Workspace | Incremental indexing, external libraries and a persistent syntax cache |
| Live control (optional, experimental) | Lets an MCP agent operate a development server and game client. See the [live control guide](docs/live/guide.md) |

For example, suppress a diagnostic on the next line with `---@diagnostic disable-next-line code`. The VS Code command palette also provides re-indexing, safe fixes and resource refresh commands; see the [configuration and commands reference](docs/configuration.md).

### FiveM

Manifest authoring: manifest files offer directive completion, hover and definition support. Runtime globals are selected for files matched by the resource manifest. Callable proxies & bridge metadata: imported exports and bridge callbacks provide hover and signature help. There is no separate FiveM setting for native bundle selection.

The settings `diagFiveMUnaccountedFile`, `diagFiveMUnknownExport` and `diagFiveMUnknownResource` control corresponding diagnostics in standalone clients and CI. See the [FiveM guide](docs/fivem.md) and [configuration reference](docs/configuration.md) for profile boundaries, event analysis and VS Code settings.

## Configuration

In VS Code, use the settings UI under **Extensions → Lugo LSP** or `settings.json`. Standalone clients pass `initializationOptions`; CI uses the `settings` object in its JSON configuration. Common options include external library paths, ignored files, known globals and individual diagnostics. See the [configuration reference](docs/configuration.md) and [example CI configuration](example.ci.json).

## Caveats

Lugo's static analysis cannot always determine runtime-created names or dynamically started FiveM resources. See the [FiveM guide](docs/fivem.md) for resource visibility and fallback behavior.

Telemetry and crash reporting are enabled by default and send redacted operational events to an EU PostHog endpoint. Set `LUGO_TELEMETRY=false` or disable `lugo.telemetry.enabled` in VS Code to opt out. Opting out cannot retract events already received. The [telemetry reference](docs/configuration.md#telemetry-and-local-tracing) describes local traces and other controls.

The persistent index cache is stored in `.lugo/index.sqlite` at each Git repository root, or in the workspace folder outside a repository. Indexing continues if the cache cannot be used; the cache does not reduce the memory occupied by the active index.

## Contributing

Build, test and repository-check instructions are in [CONTRIBUTING.md](CONTRIBUTING.md). The [test guide](tests/README.md) describes the end-to-end fixtures.

## License

[MIT](LICENSE).
