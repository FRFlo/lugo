# MCP AST and workspace edit tools

The MCP server exposes read and analysis tools alongside tools that can change
saved files or editor buffers. Validation and preview calls do not apply edits;
application is a separate, explicit tool call.

## Inspect and plan AST edits

`lugo_ast_inspect` takes a workspace-relative Lua `path` and a zero-based UTF-16
`line` and `character`. It returns `sourceHash`, `sourceVersion` (null/omitted
for a saved document), and a `node` containing `id`, `kind`, `parent`,
`children`, `range`, byte offsets, and source `text`. IDs are valid only for
that exact source snapshot.

```json
{"path":"client/main.lua","line":3,"character":5}
```

`lugo_ast_edit` accepts either a single-file request (`path`, `sourceHash`,
`operations`, optional `sourceVersion`) or a `files` array of those records.
Each operation has a positive `nodeId`, an `operation` of `replace`, `delete`,
`insertBefore`, or `insertAfter`, and optional replacement `text`. For an open
buffer, pass the exact `sourceVersion` returned by inspection. The source hash
and version are freshness checks, not authorization to apply later without
revalidation.

```json
{"path":"client/main.lua","sourceHash":"<sha256 from lugo_ast_inspect>","sourceVersion":7,"operations":[{"nodeId":12,"operation":"replace","text":"ready = true"}]}
```

The result contains an LSP `edit`, `sourceHashes`, per-file preview and text
edits, and `applied:false`. Lugo rejects stale snapshots, invalid node IDs,
overlapping operations, and results that fail parsing. With multiple files it
checks each file and returns no plan if any file fails validation. This
produces a plan only; it does not write files or guarantee later application
will succeed.

## Validate, preview, apply

`lugo_validate_workspace_edit` checks paths, source hashes, UTF-16 edit ranges,
and overlaps. `lugo_preview_workspace_edit` performs the same validation and
returns resulting source text on success. Both accept an `edits` array; each
file record has `path`, `edits`, and for application the required `sourceHash`
(open buffers also need `version`). Every edit has `range.start`, `range.end`
(each with non-negative `line` and `character`) and `newText`.

```json
{"edits":[{"path":"client/main.lua","sourceHash":"<sha256 of current source>","edits":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":5}},"newText":"local"}]}]}
```

Pass the reviewed changes explicitly to `lugo_apply_workspace_edit`:

```json
{"edits":[{"path":"client/main.lua","sourceHash":"<sha256 of current source>","edits":[{"range":{"start":{"line":0,"character":0},"end":{"line":0,"character":5}},"newText":"local"}]}]}
```

For open documents include `version` with the exact current buffer version.
Application validates first, then revalidates while holding the workspace
lock. Saved-file replacements happen one file at a time: each individual
replacement is atomic, but a multi-file set is not. A later error can be
reported after earlier files have already changed. Batches may combine open buffers with saved files; failures report files already changed. MCP-owned overlays update the in-memory LSP document;
VS Code-owned buffers use the extension bridge. VS Code bridge batches can span declared workspace roots and report `atomic:false`; cross-root partial or indeterminate results require reconciliation.

The VS Code bridge assigns an `operationId` and confirms the applied state,
versions, and resulting SHA-256 hashes. If the MCP call has an indeterminate
outcome, call `lugo_vscode_apply_status` with that 32-character lowercase
hexadecimal ID before considering a retry. Status can be `pending`, `rejected`,
`unknown`, `expired`, or `applied`. An applied result may be reconciled into the
server's imported VS Code snapshot; older bridge responses can confirm
application without enough text to reconcile. Unknown or expired status does
not establish that the edit was not applied.

## File operations and document overlays

`lugo_create_file` takes `{ "path", "text" }` and creates a new file without
overwriting an existing target. `lugo_rename_file` takes `{ "path", "newPath",
"sourceHash" }`; `lugo_delete_file` takes `{ "path", "sourceHash" }`. Rename
and delete require the current source hash. Paths are workspace-relative; a
declared multi-root folder can be selected as `@folder/path`. Mutation paths
reject traversal and symbolic-link components, and mutations reject an
unsaved MCP document overlay. Rename returns `referenceEditsApplied:false` and
may include `willRenameEdit`; those reference edits are only a preview and
must be applied separately. These file operations do not form a transaction
with text edits.

`lugo_open_document` takes `{ "path", "text", "version" }` and opens/updates an
in-memory source overlay for analysis. Its version must increase for updates.
`lugo_close_document` takes `{ "path" }` and discards the overlay, restoring
disk contents for analysis. Neither tool writes the overlay to disk.

Mixed saved-file/open-buffer batches are rejected. Bundling secondary file
operations such as rename reference edits with text edits is still in progress;
use the distinct current tools and inspect each result. External configured
libraries can be indexed and read with `lugo_read_library_document` (absolute
path inside a configured library); library roots do not expand mutation
permissions.

## Scope and safety limits

AST and workspace tool paths resolve inside the active or declared workspace
roots. Multi-root selectors are available only to tools that support them.
Configured library paths are a separate read/indexing grant. File creation,
rename, and deletion apply their own path checks; the MCP server does not
promise a general-purpose filesystem transaction or rollback for a sequence
of operations. Workspace freshness hashes `.lua` and `.cfg` contents and
workspace-relative paths, with case-insensitive extensions; other file types
are not covered. Symlink entries and traversal through symlink directories are
skipped.
