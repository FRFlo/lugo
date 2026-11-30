# Install Lugo for a coding agent

This guide is for the agent receiving the installation request. Install Lugo for the current workspace and the client the user is actually using. Work autonomously using the tools and permissions available to you; do not claim success for steps you could not perform or verify.

## 1. Inspect the environment

- Identify the current client, operating system, architecture and absolute workspace root. If the client is unclear, inspect the environment and available commands; ask only if it remains ambiguous.
- Check for an existing Lugo binary, extension and MCP/LSP configuration first. Reuse a working installation. Preserve unrelated servers, settings and user edits; do not add duplicate Lugo servers. Never overwrite a configuration file wholesale.
- Prefer workspace-local configuration when the client supports it. Use an absolute binary path. Without a workspace argument, Lugo uses the server process's working directory; confirm the client starts it in the intended project. Otherwise configure its working directory or pass an absolute workspace argument. Explain the scope of global configuration.
- Lugo enables redacted telemetry by default. Preserve existing telemetry choices; do not silently change them. The user can opt out with `LUGO_TELEMETRY=false` or, in the extension, `lugo.telemetry.enabled`. See the [telemetry details](https://github.com/FRFlo/lugo/blob/master/docs/configuration.md#telemetry-and-local-tracing).

## 2. Install Lugo

For VS Code-compatible clients, first check whether the [Lugo extension](https://marketplace.visualstudio.com/items?itemName=FRFlo.lugo-vscode-fivem-enhanced) can be installed and activated in the current client. Its ID is `FRFlo.lugo-vscode-fivem-enhanced`; it bundles the server and provides the Lua LSP. It also registers MCP servers for workspace folders in VS Code and Cursor versions exposing the MCP extension API. Enable Lugo's tools if the client requires it. Do not register a second MCP server if the extension already provides a working one.

For a standalone client, or if the extension cannot provide MCP, install the binary:

1. Inspect the latest [GitHub release](https://github.com/FRFlo/lugo/releases/latest), select the asset matching the OS and architecture, and download it into a persistent user-owned location. Release assets are named `lugo_<version>_<os>_<arch>` (`.exe` on Windows); supported OS values are `linux`, `darwin` and `windows`, and architectures are `amd64` and `arm64`. Do not substitute `x64` for `amd64` in release asset names.
2. On Unix, make the downloaded file executable. Use its absolute path in client configuration. Do not use a temporary directory or assume it is on `PATH`.
3. If no compatible release asset exists, follow the [source build instructions](https://github.com/FRFlo/lugo/blob/master/CONTRIBUTING.md#building-from-source). The native stub generation step matters for FiveM projects. Report missing build prerequisites or unavailable network access rather than pretending installation succeeded.

## 3. Configure MCP

The standalone command is `ABSOLUTE_PATH_TO_LUGO --mcp [WORKSPACE_ROOT]`, over stdio. The optional workspace root defaults to the server process's working directory, which the client controls. Pass the command and arguments separately, not as one shell string. Lugo MCP includes guarded file mutations as well as read tools. Its [MCP guide](https://github.com/FRFlo/lugo/blob/master/docs/mcp.md) describes their behavior.

Choose the instructions for the actual client, checking its current documentation or built-in help when necessary:

- **Codex:** register `codex mcp add lugo -- /absolute/path/to/lugo --mcp`. Codex supports a `cwd` field in `[mcp_servers.lugo]` if the server must start in a particular directory; alternatively pass the workspace as an argument. Inspect `codex mcp --help` and existing entries first. Configuration may be shared across projects, so preserve existing entries and report the scope.
- **Claude Code:** use the project-scoped CLI registration, e.g. `claude mcp add --scope project --transport stdio lugo -- /absolute/path/to/lugo --mcp`, from the workspace. Verify the resulting root; pass an explicit workspace path if the server starts elsewhere. Inspect `claude mcp --help` and existing entries first. Project configuration may be shared through version control; do not commit machine-specific paths without the user's request. If sharing would expose local paths, use an appropriate local scope instead and report it.
- **Cursor:** prefer the extension-provided MCP server when available. Otherwise use Cursor's documented MCP configuration and add a stdio entry, preserving existing entries. Verify the resulting root and pass an explicit path if necessary. Check whether the selected project or user configuration is shared before writing machine-specific paths.
- **Antigravity:** inspect the installed version's MCP settings and current official documentation; add a stdio server using the command and arguments above if supported. Do not assume Cursor's configuration file or extension API also applies to Antigravity.
- **Other clients:** use their documented stdio MCP registration mechanism with the same command and arguments. If MCP is unavailable, explain the limitation.

Do not silently replace a `lugo` entry that serves a different workspace. Use the client's documented project scope or a distinct name where supported. In multi-root workspaces, configure one server per root when needed; do not guess that a single root covers the others.

## 4. Configure LSP

The standalone Lugo binary without arguments speaks LSP over stdio. Associate it with Lua files using the current editor's supported LSP configuration, passing Lugo settings through `initializationOptions` where applicable. Avoid running two Lua language servers on the same files unless the user already chose that arrangement. The [Neovim example](https://github.com/FRFlo/lugo/blob/master/example.init.lua) shows a standalone configuration.

For VS Code, Cursor or another compatible editor, prefer the Lugo extension and verify that it is enabled for the current workspace. For Codex and Claude Code, an MCP connection does not itself install an LSP client: configure LSP only through a supported mechanism in the actual agent or its host editor. Check the client's current documentation for plugin or LSP support. If there is no supported or accessible LSP integration, leave MCP working and report what is missing rather than inventing configuration.

## 5. Verify and report

- Verify the binary exists and can be executed, or that the extension is installed and enabled. Do not run the bare LSP command as a shell health check: it waits for JSON-RPC input.
- Inspect the saved MCP registration using the client's listing command or configuration. If possible, connect and call the read-only `lugo_workspace_status` or `lugo_workspace` tool. Confirm the reported workspace root. A saved entry alone is not proof of a successful connection.
- Verify the LSP through the host client: confirm activation for a Lua file and, if possible, request diagnostics or hover. If you cannot observe the client, say the configuration is unverified.
- If the client must reload, restart or approve the server before tools appear, tell the user exactly what remains; do not claim the current session has loaded it. Report the binary or extension, workspace root, configuration scope, each verified result and any blockers. Avoid changing source files merely to test the setup.
