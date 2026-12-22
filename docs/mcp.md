# MCP server


The VS Code extension registers Lugo as an MCP server in VS Code and Cursor for each local workspace folder. Enable the Lugo tools in your editor’s MCP or agent settings; each server runs as a separate process. The extension follows `lugo.telemetry.enabled` for MCP telemetry. Cursor requires a version exposing its MCP extension API.

`lugo --mcp` also exposes the indexed workspace over MCP (stdio) independently, using one process per workspace:

```bash
lugo --mcp
```

With no workspace argument, Lugo indexes the MCP server process's current working directory. This is set by the client and may differ from the open project. Configure the client's server working directory when supported, or pass `lugo --mcp /path/to/project` explicitly. Check the `root` returned by `lugo_workspace` after connecting. The explicit path takes precedence over the process working directory.

The server exposes LSP/navigation and FiveM tools, plus AST inspection/edit planning, in-memory document overlays, configuration, and guarded workspace mutations. Common tools include `lugo_hover`, `lugo_completion`, `lugo_definition`, `lugo_references`, `lugo_diagnostics`, `lugo_workspace`, `lugo_workspace_status`, `lugo_fivem_contracts`, `lugo_reindex`, `lugo_ast_inspect`, `lugo_ast_edit`, `lugo_validate_workspace_edit`, `lugo_preview_workspace_edit`, `lugo_apply_workspace_edit`, and the file tools `lugo_create_file`, `lugo_rename_file`, and `lugo_delete_file`. See [MCP AST and edit tools](mcp-ast-tools.md) for exact schemas and workflows.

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

## Live control

An agent can install live control for you: ask it to "install Lugo live control", or use the `lugo_fivem_setup` prompt. It detects what exists, asks the missing questions, tells you what it will change and applies it once you agree. Once installed, live control adds tools that operate a development FiveM server and game client, and the `lugo_fivem_autopilot` prompt. Before that only the two `lugo_setup_*` tools exist. `LUGO_LIVE_CONFIG` (or the VS Code user setting `lugo.live.config`) selects another configuration file, and `off` removes all of it. See the [live control guide](live/guide.md) and its [configuration reference](live/configuration.md). This part has not been validated against a real game.
