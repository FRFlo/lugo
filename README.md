![banner](banner.jpg)

[![Tests](https://github.com/FRFlo/lugo/actions/workflows/test.yml/badge.svg)](https://github.com/FRFlo/lugo/actions/workflows/test.yml)

A ridiculously fast, zero-allocation Lua 5.4 parser and Language Server (LSP) written in Go.

Lugo is built from the ground up for maximum performance. By iterating over source code using a flat-array/arena architecture (`[]Node`) and storing only byte offsets, it heavily eliminates pointer allocations, heap strings and garbage collection pressure.

[**Install from the VS Code Marketplace**](https://marketplace.visualstudio.com/items?itemName=FRFlo.lugo-vscode-fivem-enhanced)

## Why Lugo?

Most Lua language servers struggle when dropped into massive codebases (like game server environments or large modding frameworks). They consume gigabytes of RAM, take minutes to index and lag while typing.

**Lugo is different:**
* **Blistering Performance:** In real-world benchmarks on modern hardware, Lugo completely cold-indexes massive workspaces (including full AST generation, symbol resolution and publishing workspace-wide diagnostics) in a matter of seconds.
  ```text
  Starting workspace re-index...
  Indexing external library: /opt/lua-fivem-sdk
  Indexing workspace folder: file:///workspace/server/resources
  Indexing workspace folder: file:///workspace/server/framework-assets
  Indexing workspace folder: file:///workspace/server/legacy-assets
  Re-indexed workspace in 746.5286ms (indexed=3042, unchanged=0, failed=0)
  Published diagnostics for 3018 files in 720.1679ms
  Total time taken for 29668087 bytes: 1.4666965s
  ```
* **Incremental Warm Starts:** Lugo hashes your workspace files. If you trigger a re-index, it skips parsing unchanged files and reuses map memory pools (`clear()`), dropping warm re-indexes to a fraction of a second.

  Across restarts, Lugo caches parsed syntax trees, parser errors, and file-local semantic resolution in `.lugo/index.sqlite` at the Git repository root for each workspace folder, or inside the folder when it is not in a Git repository. Folders in the same repository share a cache, and nested Git repositories have separate caches; embedded and external libraries use the first folder's cache. File contents are checked before cached results are reused, while workspace-dependent and FiveM indexes are rebuilt for the current workspace. A schema or executable change discards the previous cache. If the database cannot be read or written, indexing proceeds normally. The cache does not currently reduce the memory occupied by the active index. Lugo creates `.lugo/.gitignore` for its database files if that file does not already exist.
* **Zero-Allocation Architecture:** The parser, lexer and symbol resolver are designed to never allocate heap strings during normal typing. Tight loops execute inside CPU registers, leveraging SIMD-accelerated byte scanning to maximize cache locality.
* **Microscopic Memory Footprint:** Lugo only stores flat arrays of integers. Only actively open files keep their source strings in memory, meaning Lugo can index thousands of files while consuming a fraction of the RAM used by traditional LSPs.
* **Dynamic by Design:** Instead of forcing strict typing on a dynamic language, Lugo embraces Lua. If you do `MySQL = this` in a local file, Lugo dynamically resolves all deep table fields (e.g., `MySQL.Await.Execute`) across your entire workspace in real-time.
* **Standalone Binary:** No NodeJS, no Java, no Lua runtimes. Just a single, blazingly fast compiled Go binary.

## Features & Capabilities

Lugo implements a comprehensive suite of modern Language Server Protocol features:

* **Intelligent Autocomplete:** Resilient, context-aware member access (`table.|`), locals, globals and keywords. Works even when the surrounding syntax tree is temporarily broken.
* **Semantic Tokens (Rich Highlighting):** Compiler-accurate syntax highlighting. Visually distinguishes locals from globals, properties from methods and identifies modifiers like `readonly` (`<const>`), `deprecated` and `defaultLibrary`.
* **Document Highlights:** Click or move your cursor over any variable or function to instantly highlight all read/write usages within the current file.
* **Smart Selection (Selection Range):** Press `Shift+Alt+RightArrow` to semantically expand your text selection based on the AST (Identifier -> Call Expression -> Statement -> Block -> Function -> File).
* **Go to Definition & Hover:** Instant cross-file jumps. Fully parses LuaDoc (`@param`, `@return`, `@field`, `@class`, `@alias`, `@type`, `@generic`, `@overload`, `@see`, `@deprecated`) and renders beautifully formatted function signatures.
* **Type hover details:** Inspect nested table fields, functions and LuaDoc types. In VS Code, use **+ More detail** and **− Less detail** to change the displayed depth, or enable `lugo.hover.expandTypes` to expand available details by default.
* **Hover Evaluation:** Lugo statically evaluates constant expressions (math, bitwise operations, string concatenation and logic) in real-time, displaying the computed result directly in the hover tooltip.
* **Advanced Type Inference:** Lazily evaluates and caches types. Supports control-flow type narrowing (e.g., `type(x) == "string"`), loop variable unpacking (`ipairs`/`pairs`), `require` module aliasing/exports and deep metatable resolution (understands `setmetatable` and `__index` inheritance).
* **Find References & Code Lens:** Find all usages of a symbol across your workspace. Automatically embeds clickable Code Lens reference counters directly above function definitions.
* **Format Alerts:** Automatically formats special comment tags (e.g., `NOTE:`, `TODO:`, `FIXME:`, `WARNING:`) with emojis and bold text in hover tooltips for better visibility.
* **Rename & Linked Editing Ranges:** Instantly rename symbols across your workspace. Supports Linked Editing for simultaneous, multi-cursor renaming of local variables as you type.
* **Call Hierarchy:** Visually explore a tree of incoming and outgoing function calls.
* **Document & Workspace Symbols:** Instant workspace-wide search (`Ctrl+T`) for fully qualified names (e.g., `OP.Math.Round`) and full VS Code "Outline" tree generation.
* **Signature Help & Inlay Hints:** Real-time active-parameter tooltips and inline parameter name hints with smart implicit `self` offset calculation. Automatically suppresses hints when the argument matches the parameter name to reduce visual noise.
* **Code Actions (Quick Fixes & Refactoring):** Fast automated fixes for common diagnostics (prefixing unused variables, adding `local`, fixing typos). Includes powerful **AST-aware refactorings**: invert conditions, recursively convert `if` chains to early returns, optimize `table.insert` to `t[#t+1]`, convert between dot/colon method signatures, merge nested `if` statements, split multiple assignments, swap `if`/`else` branches, remove redundant parentheses, convert `for i=1, #t` to `ipairs` and toggle between dot/bracket table indexing. Includes **bulk Safe Fixes** (via command palette) to automatically clean up unused variables, parameters and assignments across the current file or your entire workspace securely without breaking side-effects.
* **Diagnostic Suppression:** Disable specific diagnostics per-line or per-file using standard `---@diagnostic disable-line code` comments (with built-in Code Actions to instantly generate them).
* **Full Lua 5.4 Support:** Native parsing, type-inference and semantic highlighting for `<const>` and `<close>` attributes, `goto` statements and `::labels::`.
* **FiveM Profiles, Manifests & Runtime Metadata:** Native support for `fxmanifest.lua` and `__resource.lua`, profile-scoped runtime globals, export/resource validation, callable bridge signatures and manifest-aware diagnostics.
* **FiveM Event Intelligence:** Indexes `RegisterNetEvent`, `AddEventHandler`, `TriggerEvent`, `TriggerServerEvent` and `TriggerClientEvent` across resources. Events support completion, hover, go-to-definition, references, workspace symbols and Code Lens, with diagnostics for unknown events, invalid client/server direction, missing registrations and payload arity mismatches.
* **Cross-Resource Contracts:** Tracks resource dependencies, exports, convars, state bags and NUI callback/message names. It validates declarations and consumers across Lua and JavaScript assets while preserving resource/profile boundaries.
* **Native and Framework Metadata:** Generated FiveM native catalogs, runtime libraries, JSON/msgpack/GLM types, OAL-aware signatures, and optional ESX, QBCore and ox framework metadata are indexed without requiring a local FiveM installation.
* **File Watching:** Automatically synchronizes with workspace file creations, deletions and external changes in real-time.
* **Built-in Formatter:** A blazingly fast, AST-aware Lua formatter. Elegantly fixes whitespace, enforces indentation rules, strips trailing semicolons, expands minified code and optionally applies opinionated stylistic tweaks (like separating unrelated statements with blank lines).
* **Folding Ranges:** Accurately fold functions, tables, control flow blocks and multi-line strings/comments.
* **Embedded Standard Library:** Indexes Lua 5.4 standard library stubs from the embedded filesystem so runtime globals, functions and types are available for hover, completion and diagnostics without requiring workspace files.
* **Fast-Path Smart Ignores:** Automatically inherits VS Code's native `files.exclude` and `search.exclude` settings. Lugo pre-compiles these into high-speed prefix/suffix byte matchers, instantly skipping ignored directories without the overhead of regex.

### Advanced Diagnostics
Lugo performs workspace-wide analysis to catch bugs before runtime:
* **Undefined Globals:** Detects typos with wildcard ignore support (e.g., `N_0x*`) and provides quick-fixes to the closest known global.
* **Implicit Globals:** Warns when you forget the `local` keyword inside a function and provides a quick-fix to inject it.
* **Unused Variables:** Granular detection for unused locals, functions, parameters and loop variables.
* **Shadowing:** Warns when a local or loop variable shadows an outer scope or global, providing a clickable link to the shadowed definition.
* **Unreachable Code:** Detects dead code after `return`, `break` or `goto`, as well as statically unreachable `elseif` or `else` branches.
* **Constant Conditions:** Warns when a condition is statically known to be always true or always false.
* **Ambiguous Returns:** Catches Lua's infamous newline evaluation trap where expressions on the next line are accidentally returned.
* **Redundant Code:** Warns about empty blocks (`do end`), self-assignments, redundant parameters, redundant assignment values and redundant returns (with quick-fixes to remove them).
* **Sanity Checks:** Detects duplicate fields in table literals, unbalanced assignments, loop variable mutations and incorrect vararg (`...`) usage.
* **Type Checking:** Optionally catches strictly invalid operations like attempting to call a number or index a non-table.
* **Format String Validation:** Warns when `string.format` is called with an incorrect number of arguments.
* **Used Ignored Variables:** Warns when a variable conventionally marked as ignored (prefixed with `_`) is actually used in the code, offering a quick-fix to safely rename it.
* **Deprecation:** Warns when using symbols marked with `@deprecated`.
* **Banned Symbols:** Warns when using customized banned functions or properties (e.g., banning `print` to enforce a custom logger).
* **FiveM Safety and Performance:** Detects untrusted event data reaching sensitive sinks, synchronous SQL and other likely game-thread hotspots, source access after yields, invalid SQL placeholders/schema references, unsafe resource contracts and unused NUI handlers.

## FiveM Support

This fork is dedicated to FiveM support. Lugo activates FiveM metadata for files that belong to a detected
`fxmanifest.lua` or `__resource.lua` resource.

* **Manifest authoring:** `fxmanifest.lua` and `__resource.lua` get directive completion, hover and definition support from the embedded manifest reference. Manifest files do not expose runtime globals such as `Citizen`, `Wait`, `exports` or `source`.
* **Runtime profiles:** Files matched by the manifest are classified as `client`, `server` or `shared`. Client files see client + shared runtime metadata, server files see server + shared metadata, and shared or dual-listed files keep the shared intersection only. Plain Lua files outside a matched resource stay plain Lua.
* **Resource accounting:** Lugo warns when a Lua file sits inside a detected resource root but is not referenced by the active manifest. Unaccounted files stay isolated from the resource runtime surface until the manifest includes them.
* **Export/resource validation:** Lugo validates `exports.resourceName:methodName()` and `exports.resourceName.methodName` lookups against the addressed resource, warning for unknown resources and unknown exports.
* **Callable proxies & bridge metadata:** Imported exports and bridge callback values stay table-shaped, but Lugo still provides hover and signature help for their callable proxy surface.
* **Native helpers:** Client and server native helper docs are selected automatically from manifest metadata such as `fx_version`, `game`, `resource_manifest_version` and `use_experimental_fxv2_oal`. There is no separate FiveM setting for native bundle selection.
* **Event intelligence:** Event registrations and triggers are indexed globally, including built-in FiveM events such as `playerConnecting` and `playerDropped`. Completion, hover, definition, references, symbols and Code Lens respect client/server/shared profile visibility.
* **Resource graph:** Manifest includes, dependencies, scripts, files and unaccounted assets are tracked incrementally. Cross-resource `@resource/path.lua` references and exports are resolved through the graph.
* **Commands and convars:** Manifest `command`, `convar` and `convar_category` declarations are checked against literal uses, including scope, type and default conflicts.
* **NUI contracts:** Literal `RegisterNUICallback` and `SendNUIMessage` names are matched against local JavaScript handlers. Missing and unused handlers are reported with precise asset ranges.
* **Trust-boundary checks:** Event parameters are treated as untrusted until validated before reaching sensitive operations such as exports, SQL, HTTP, command execution or event forwarding.
* **Performance and SQL checks:** Low-confidence diagnostics flag tight `Wait(0)` loops, synchronous SQL, excessive network handlers, placeholder mismatches and optional annotated-table/column mismatches. Built-in adapter metadata covers `oxmysql` and `mysql-async`, and custom adapters can be configured.

## Telemetry and crash reporting

Lugo sends anonymous, redacted operational events to the hardcoded EU PostHog endpoint. Set `LUGO_TELEMETRY=false` (or disable telemetry in client initialization) to opt out. Opting out stops future collection, closes the local delivery queue, and removes Lugo's local trace journal when possible; it cannot retract events already accepted by the remote service.

Panic envelopes include a separately redacted and bounded stack, a bounded list of recent trace identifiers (not prior event payloads), and non-sensitive process/build metadata. Normal event metadata has a stricter bound. Lugo flushes telemetry on orderly LSP shutdown and explicitly before CI exits. No in-process handler can report crashes caused by `SIGKILL`, a forced termination, or an OOM condition that prevents the process from running its recovery/flush code.

## Repository checks

Run the same direct commands used by CI:

```bash
test -z "$(gofmt -l $(git ls-files -- '*.go'))"  # formatting
git diff --check
go test -count=1 -cover ./...                       # package coverage
go run ./scripts/benchmark-gate                      # fail unless both benchmarks report 0 allocs/op
go test -count=1 -v -race ./...                     # requires CGO and a C compiler
```

The lexer and parser benchmarks must continue to report `0 allocs/op`.

The mandatory subprocess E2E suite (`go test ./tests/e2e -v`) exercises LSP and
MCP against a static multi-resource FiveM workspace without an FXServer.
See [tests/README.md](tests/README.md) for the fixture and test layers.

## MCP server

The VS Code extension registers Lugo as an MCP server in VS Code and Cursor for each local workspace folder. Enable the Lugo tools in your editor’s MCP or agent settings; each server runs as a separate process. The extension follows `lugo.telemetry.enabled` for MCP telemetry. Cursor requires a version exposing its MCP extension API.

`lugo --mcp` also exposes the indexed workspace over MCP (stdio) independently, using one process per workspace:

```bash
lugo --mcp /path/to/project
```

The server exposes LSP/navigation and FiveM tools, plus AST inspection/edit planning, in-memory document overlays, configuration, and guarded workspace mutations. Common tools include `lugo_hover`, `lugo_completion`, `lugo_definition`, `lugo_references`, `lugo_diagnostics`, `lugo_workspace`, `lugo_workspace_status`, `lugo_fivem_contracts`, `lugo_reindex`, `lugo_ast_inspect`, `lugo_ast_edit`, `lugo_validate_workspace_edit`, `lugo_preview_workspace_edit`, `lugo_apply_workspace_edit`, and the file tools `lugo_create_file`, `lugo_rename_file`, and `lugo_delete_file`. See [MCP AST and edit tools](docs/mcp-ast-tools.md) for exact schemas and workflows.

`lugo_lsp_request_advanced` is restricted to the supported read-only methods: `textDocument/hover`, `textDocument/completion`, `textDocument/signatureHelp`, `textDocument/definition`, `textDocument/typeDefinition`, `textDocument/implementation`, `textDocument/references`, `textDocument/documentSymbol`, `workspace/symbol`, `textDocument/inlayHint`, `textDocument/semanticTokens/full`, `textDocument/foldingRange`, `textDocument/selectionRange`, `textDocument/codeLens`, `textDocument/documentLink`, and `textDocument/prepareCallHierarchy`.

Resources are available at `lugo://workspace/summary`, with templates `lugo://workspace/document/{+path}` (plain Lua source) and `lugo://workspace/resource/{name}` (FiveM metadata). Most tool paths are workspace-relative. In a declared multi-root workspace, some tools accept `@folder/path` selectors. Read and analysis tools do not mutate source; edit planning/validation tools return previews. Separate apply and file-operation tools can change saved files or open buffers, subject to their guards.

```json
{"name":"lugo_diagnostics","arguments":{"path":"client/main.lua"}}
```

A client can read `lugo://workspace/document/client/main.lua` before reviewing it. The `lugo_fivem_review` prompt takes a required workspace-relative `path` and directs clients to `lugo_diagnostics`, `lugo_hover`, `lugo_definition`, `lugo_references`, and `lugo_workspace`.

MCP paths are checked against the active or declared workspace roots; mutation paths reject traversal and symbolic-link components. Configured external library roots are available for indexing and the dedicated read tool, but do not grant write access. `lugo_read_library_document` accepts an absolute path inside a configured library. File creation, rename and deletion have separate path/hash and overlay checks. Rename may return `willRenameEdit` reference edits as a preview; the rename operation does not apply those edits. File operations have distinct validation and side-effect behavior and should not be treated as a general transaction.

Workspace edit validation and preview are separate from application. `lugo_apply_workspace_edit` revalidates paths, hashes, versions, ranges and overlaps, then applies the requested edits. Saved files are replaced one at a time: each replacement is atomic, but the whole set is not, and a later failure can leave earlier files applied. Batches may combine open buffers and saved files; failures report files already changed. For MCP-owned overlays the server updates its in-memory LSP document; for VS Code-owned buffers it uses the extension bridge. VS Code batches are routed to the appropriate declared roots and report `atomic:false`; cross-root batches are not atomic, and partial or indeterminate results must be reconciled; the extension's application result is confirmed by operation ID. If an outcome is indeterminate, use `lugo_vscode_apply_status` to reconcile before considering a retry. Unknown or expired operation IDs do not prove that an edit was not applied.

`lugo_open_document` and `lugo_close_document` manage unsaved MCP document overlays for analysis. AST inspection returns a `sourceHash` and, for an overlay, `sourceVersion`; AST node IDs belong only to that exact source snapshot. AST edit planning checks these values and returns `applied:false`, preview text, and an LSP `WorkspaceEdit`. A client can pass corresponding edits and hashes to the explicit apply tool; open buffers also require their current version. File mutation tools are not an alternative apply path for AST edits. Rename reference edits are returned separately and are not applied automatically.

Lua documents with an `untitled:` URI are also supported as in-memory documents. In VS Code, the first workspace folder owns their synchronization and edit bridge; applying an edit updates the editor buffer without creating a file. The bridge retains up to 128 operation records per workspace folder, so reconcile indeterminate results promptly: older completed records can become unknown as new operations arrive.

MCP workspace freshness hashes the contents and workspace-relative paths of every `.lua` and `.cfg` file under the declared workspace roots (extensions are case-insensitive). This lets changes to FiveM server configuration, including files loaded with `exec`, make `lugo_workspace_status` report a stale index. Other file types are outside this freshness hash. Symlink entries are skipped, and directory traversal does not follow symlinks, so linked files and directories are not read or included.

`lugo_reindex` accepts optional workspace-relative `paths` for compatibility and validation, but reindexing is currently a global workspace refresh: the supplied paths do not limit the refresh. The response may report those paths, while the underlying LSP workspace refresh and freshness revision cover the whole workspace.

## Installation

### VS Code
Simply install the extension from the [VS Code Marketplace](https://marketplace.visualstudio.com/items?itemName=FRFlo.lugo-vscode-fivem-enhanced). The extension automatically detects your OS and architecture and runs the correct bundled Go binary. No external dependencies are required.

### Other Editors (Neovim, Helix, etc.)
Lugo is entirely editor-agnostic and communicates using standard JSON-RPC over `stdio`. You can download the standalone LSP binaries for Windows, Linux and macOS from the [GitHub Releases](https://github.com/FRFlo/lugo/releases) page.

Because Lugo does not rely on a generic wrapper, you must pass your settings directly into `initializationOptions` when setting up the client.

#### Neovim (`nvim-lspconfig`)
You can easily add Lugo as a custom server in your Neovim environment. Since Lugo is standalone, you will need to pass the initialization options directly.

See [**`example.init.lua`**](example.init.lua) for a complete setup snippet.

### Building from source

Generate the FiveM Lua native stubs before building or testing the server:

```sh
go run ./cmd/rage-lua-natives -out ./lsp/stdlib
go test -race ./...
go build -o lugo .
```

The generator downloads upstream native metadata. The generated Lua stubs are
ignored by Git and embedded at build time. A plain `go build` from a clean
checkout does not download them; such a binary lacks their native definitions
and may report many additional undefined globals in FiveM projects.

## CI/CD Pipeline Integration

Lugo can be run directly in your CI/CD pipelines (like GitHub Actions) to enforce the exact same strictness and diagnostics as your local editor. By passing the `--ci` flag along with a configuration JSON file, Lugo bypasses the standard JSON-RPC loop, indexes your workspace and outputs diagnostics in standard GitHub Actions format (`::warning`, `::error`).

This means line-specific annotations will automatically appear in your Pull Request diffs!

Check out the examples:
* [**`example.ci.json`**](example.ci.json) - An example CI configuration file (maps exactly to the LSP `initializationOptions`).
* [**`example.ci.yml`**](example.ci.yml) - A sample GitHub Actions workflow demonstrating how to download and execute Lugo.

CI policy can filter diagnostic codes, set the failure severity and enforce diagnostic budgets. It can also emit a SARIF report for code-scanning integrations:

```json
{
  "workspaceFolders": ["."],
  "settings": {},
  "ciPolicy": {
    "failOnSeverity": "warning",
    "excludeCodes": ["style"],
    "maxErrors": 0,
    "maxWarnings": 25,
    "sarifPath": "lugo.sarif"
  }
}
```

## Configuration

You can configure Lugo via your VS Code `settings.json` (also available via the settings UI under **Extensions -> Lugo LSP**):

**Workspace & Environment**
* `lugo.workspace.libraryPaths`: An array of absolute paths to external Lua libraries to index.
* `lugo.workspace.ignoreGlobs`: Additional glob patterns to ignore during indexing. Inherits VS Code's `files.exclude` automatically.
* `lugo.environment.knownGlobals`: Global variables to ignore when reporting undefined globals. Supports wildcards (e.g., `N_0x*`).
* `lugo.workspace.maxFileSizeMB`: Maximum file size in megabytes to index (default: `4`). Files larger than this are ignored to prevent out-of-memory crashes.
* `lugo.telemetry.enabled`: Enable or disable anonymous crash reporting and telemetry (default: `true`).

### Telemetry and local tracing

Lugo collects only bounded, anonymous operational metadata when telemetry is
enabled. Source code, absolute paths, workspace names, symbols, MCP arguments,
and document contents are redacted before they can leave the process. The
extension and Go processes keep a bounded local trace journal so an abnormal
LSP/MCP exit can report the most recent correlated operations. Traces are not
exported through OTLP; PostHog receives analytics and redacted crash summaries
only.

The Go binaries use these environment variables:

* `LUGO_TELEMETRY=false`: global opt-out; stop collection and purge Lugo's
  local journal when possible.
* `LUGO_TELEMETRY_LOCAL_ONLY=true`: keep the bounded local trace journal but
  disable PostHog delivery. `LUGO_TELEMETRY=false` takes precedence.
The bundled project token targets the EU PostHog Cloud project and uses
`https://eu.i.posthog.com`; EU and US PostHog projects are region-isolated, so
the EU project token must be sent to the EU ingestion host.
* `LUGO_TRACE_JOURNAL`: optional path for the local NDJSON trace journal. By
  default it is stored under the platform user cache directory.
* `LUGO_TRACE_MAX_BYTES`: maximum journal size (default: 1 MiB).

The MCP executable also accepts `LUGO_MCP_TELEMETRY=0|false|off|no` for an
explicit MCP opt-out. MCP trace boundaries are recorded locally without raw
tool arguments or paths.

**Parser & Diagnostics**
* `lugo.diagnostics.bannedSymbols`: Map of banned global functions/symbols to a custom warning message (e.g., `{"print": "Use customLogger instead"}`).
* `lugo.parser.maxErrors`: Maximum number of syntax errors to report per file (default: `50`). Reduces cascade noise on heavily broken files. Set to `0` for unlimited.
* `lugo.diagnostics.undefinedGlobals`: Toggle undefined global warnings.
* `lugo.diagnostics.implicitGlobals`: Toggle warnings for forgetting the `local` keyword.
* `lugo.diagnostics.unused.local`: Toggle unused local variable detection.
* `lugo.diagnostics.unused.function`: Toggle unused local function detection.
* `lugo.diagnostics.unused.parameter`: Toggle unused parameter detection.
* `lugo.diagnostics.unused.loopVar`: Toggle unused loop variable detection.
* `lugo.diagnostics.shadowing`: Toggle warnings when a local shadows an outer scope or global.
* `lugo.diagnostics.unreachableCode`: Toggle graying out unreachable code.
* `lugo.diagnostics.ambiguousReturns`: Toggle warnings for expressions accidentally returned due to newlines.
* `lugo.diagnostics.duplicateField`: Toggle warnings for duplicate fields inside table literals.
* `lugo.diagnostics.unbalancedAssignment`: Toggle warnings when assigning fewer or more values than variables.
* `lugo.diagnostics.duplicateLocal`: Toggle warnings when a local variable is defined twice in the exact same scope.
* `lugo.diagnostics.selfAssignment`: Toggle warnings when assigning a variable to itself.
* `lugo.diagnostics.emptyBlock`: Toggle hints for empty blocks (e.g., `do end`).
* `lugo.diagnostics.formatString`: Toggle diagnostics for `string.format` argument counts.
* `lugo.diagnostics.typeCheck`: Toggle strict type checking for operations like calling numbers or indexing non-tables.
* `lugo.diagnostics.redundantParameter`: Toggle diagnostics for passing more arguments to a function than it accepts.
* `lugo.diagnostics.redundantValue`: Toggle diagnostics for assigning more values than there are variables.
* `lugo.diagnostics.redundantReturn`: Toggle diagnostics for empty return statements at the very end of a function.
* `lugo.diagnostics.loopVarMutation`: Toggle diagnostics for mutating a loop variable inside the loop body.
* `lugo.diagnostics.incorrectVararg`: Toggle diagnostics for using the vararg `...` expression outside of a vararg function.
* `lugo.diagnostics.shadowingLoopVar`: Toggle diagnostics when a loop variable shadows an outer local or global variable.
* `lugo.diagnostics.constantCondition`: Toggle diagnostics for conditions that are statically known to be always true or always false.
* `lugo.diagnostics.unreachableElse`: Toggle diagnostics for unreachable `elseif` or `else` branches.
* `lugo.diagnostics.usedIgnoredVariable`: Toggle diagnostics for variables that are used but their name starts with `_`.
* `lugo.diagnostics.deprecated`: Toggle warnings for usage of `@deprecated` symbols.

**Editor Features**
* `lugo.completion.suggestFunctionParams`: Automatically insert function parameters as snippets when autocompleting a function call.
* `lugo.inlayHints.parameterNames`: Enable inline parameter name hints for function and method calls.
* `lugo.inlayHints.suppressWhenArgumentMatchesName`: Suppress parameter name hints when the argument name exactly matches the parameter name (e.g., avoiding `pSource: pSource`).
* `lugo.inlayHints.implicitSelf`: Enable inline `self` hints for method definitions using the colon syntax.
* `lugo.features.documentHighlight`: Enable document highlights for variables and function/method calls.
* `lugo.features.hoverEvaluation`: Evaluate and display the result of constant expressions on hover (e.g., `1 + 2` -> `3`).
* `lugo.features.codeLens`: Enable CodeLens annotations (e.g., reference counts) above function definitions.
* `lugo.features.formatAlerts`: Format special comment tags (e.g., `NOTE:`, `TODO:`) with emojis and bold text in hovers.
* `lugo.features.formatting`: Enable the built-in Lua formatter for inline format fixing and document formatting.
* `lugo.features.formatOpinionated`: Apply opinionated formatting tweaks (e.g., forcing blank lines between unrelated statements).

**FiveM Support**

VS Code uses the `lugo.fivem.*` names below. Standalone clients and CI use the matching `initializationOptions` keys shown in parentheses.

* `lugo.fivem.diagnostics.eventDirection` (`diagFiveMEventDirection`): Toggle client/server event direction validation.
* `lugo.fivem.diagnostics.eventPayload` (`diagFiveMEventPayload`): Toggle FiveM event payload and inferred callback argument diagnostics.
* `lugo.fivem.serverConfig` (`fiveMServerConfig`): Optional path to the server configuration, relative to the workspace or absolute. When unset, Lugo searches workspace folders and their ancestors for `server.cfg`.
* `lugo.fivem.diagnostics.serverConfig` (`diagFiveMServerConfig`): Toggle warnings for missing or cyclic `exec` files and for a direct startup event whose known handlers all start later.
* `lugo.fivem.diagnostics.unregisteredNetEvent` (`diagFiveMUnregisteredNetEvent`): Toggle checks for registered-but-never-triggered and triggered-but-never-registered network events.
* `lugo.fivem.diagnostics.unknownEvent` (`diagFiveMUnknownEvent`): Toggle warnings for event names unknown to the workspace.
* `lugo.fivem.diagnostics.unaccountedFile` (`diagFiveMUnaccountedFile`): Toggle warnings for Lua files inside a detected resource root that are not matched by the active manifest. Unaccounted files remain plain Lua.
* `lugo.fivem.diagnostics.unknownExport` (`diagFiveMUnknownExport`): Toggle warnings for missing exports on known FiveM resources addressed through the `exports` bridge.
* `lugo.fivem.diagnostics.unknownResource` (`diagFiveMUnknownResource`): Toggle warnings for unknown resource names addressed through the `exports` bridge.
* `lugo.fivem.diagnostics.trustBoundary` (`diagFiveMTrustBoundary`): Toggle diagnostics for untrusted event data flowing to sensitive FiveM APIs.
* `lugo.fivem.diagnostics.performance` (`diagFiveMPerformance`): Toggle FiveM game-thread performance diagnostics.
* `lugo.fivem.diagnostics.sql` (`diagFiveMSQL`): Toggle SQL diagnostics for synchronous calls, placeholder counts, and annotated schemas.
* `lugo.fivem.frameworkAdapters` (`frameworkAdapters`): Optional metadata packs for `esx`, `qbcore`, and `ox`. Each item accepts `name`, optional `version`, and optional `enabled`, for example `[{"name":"qbcore","version":"1"}]`.
* `lugo.fivem.sqlAdapters` (`sqlAdapters`): Additional SQL adapter metadata. Each item requires `name` and may set `calls` and `syncCalls` arrays. Built-in `oxmysql` and `mysql-async` call shapes are always available.

Manifest/runtime/native selection remains derived from the active resource manifest. The FiveM Resources view discovers manifests asynchronously and incrementally; diagnostic changes refresh it after a short debounce.

Lugo infers literal or locally constant event names, event payloads, and values passed to local event callbacks across resources. Multiple compatible handlers contribute a union; client and server runtimes remain separate. This includes patterns such as `TriggerEvent('esx:getSharedObject', function(obj) ESX = obj end)`. When a framework's `RegisterServerCallback` / `TriggerServerCallback` dispatcher is present and its callback position can be established from source, Lugo also infers the request and response types across the network. For a complete server configuration, literal `ensure` and `start` commands, nested `exec` files, resource groups and manifest dependencies determine which resources contribute. Calls deferred through functions or threads may reach resources started later. If the configuration is absent, incomplete, or does not list the calling resource, Lugo falls back to the workspace. Runtime-created names, dynamically started resources, and `stop`/`restart` sequences involving active dependents cannot always be determined statically, so the workspace fallback avoids assuming a fixed runtime state.

## Commands

Available via the VS Code Command Palette (`Ctrl+Shift+P`):
* **Lugo: Re-index Workspace:** Manually trigger a full workspace re-index.
* **Lugo: Apply Safe Fixes (Current File):** Automatically clean up unused variables, parameters and assignments in the active file without breaking side-effects.
* **Lugo: Apply Safe Fixes (Workspace):** Apply all safe fixes across the entire workspace.
* **Lugo: Ignore Diagnostic:** Instantly adds a `---@diagnostic disable-next-line` (or `disable-file`) comment for the selected rule (Triggered via Quick Fix Code Actions).
* **Lugo: Export Debug Data...:** Export selected workspace/index/resource data for troubleshooting without exposing source files by default.
* **Lugo: Refresh FiveM Resources:** Refresh the asynchronous FiveM Resources view in the Explorer.

The Explorer also provides folder actions for adding a directory to `libraryPaths` or `ignoreGlobs`. The FiveM Resources view discovers manifests asynchronously and refreshes after relevant diagnostics or workspace changes.
