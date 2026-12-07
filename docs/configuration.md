# Configuration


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
* **Lugo: Open FiveM Resource Graph:** Open an interactive graph of the workspace resources.

The Explorer also provides folder actions for adding a directory to `libraryPaths` or `ignoreGlobs`. The FiveM Resources view discovers manifests asynchronously and refreshes after relevant diagnostics or workspace changes.

The resource graph can also be opened from the FiveM Resources view title. Search for or select a resource to focus on its incoming and outgoing links; drag nodes and the canvas, scroll to zoom, or use **Show all** to return to the workspace. The relation list names each link and can open a source occurrence or the manifest declaration for a compiled script. Yellow nodes represent referenced resources that were not found. Use **Refresh** to recalculate the graph, including unsaved Lua and declared JavaScript, TypeScript, C# source and NUI files.

Resources are grouped by their parent folder. Select one to arrange its neighbours by direction and show orthogonal links; dashed links are incoming and solid links are outgoing. Multiple relations between the same two resources share a line and remain individually accessible in the list. Enable **Overview links** to show connections across the whole workspace.

Use **Relation name** to search event, export or convar names and **Relation type** to limit the graph and list to one kind of link. When a resource is selected, **Direction** can isolate incoming or outgoing relations; self-relations appear in both. The count shows how many relations remain after filtering.

For exports, the graph keeps the resource-level reference and adds a separate `resource:member` relation when the called member is statically known. This makes individual export names searchable while retaining references whose member is dynamic.

The graph combines manifest dependencies and includes, export calls, events and framework callbacks, commands, State Bag writes and handlers, convars, resource API calls, resolved Lua modules and literal NUI callbacks. Command links match literal `RegisterCommand` declarations with `ExecuteCommand` invocations or `RegisterKeyMapping` bindings. State Bag links match literal writes with `AddStateBagChangeHandler` listeners. JavaScript and TypeScript runtime scripts also contribute latent network events and static ESX, QBCore and ox_lib callbacks when the callback API, name and runtime side are recognizable. Declared .NET assemblies are inspected without execution for static `CitizenFX.Core.EventHandler` attributes, recognizable calls with literal event names, convar access and literal targets of `StartResource`, `StopResource`, `GetResourceState`, `GetResourcePath`, `LoadResourceFile`, `GetNumResourceMetadata` and `GetResourceMetadata` when the necessary arguments are statically recognized. Other compiled calls, dynamically registered handlers and computed names may be missing, and some links based on matching event, convar, command or State Bag names are potential relationships. Scripts and assets subject to workspace ignore and size settings are not scanned; assemblies larger than 16 MiB are skipped.

NUI callbacks are detected in declared assets for supported static `fetch`, `$.post`, `axios.post`, `$.ajax`/`jQuery.ajax` and locally constructed `XMLHttpRequest.open` URLs. AJAX options that can replace the URL dynamically and ambiguous request bindings are excluded.
