---
name: lugo-gta-data
description: >
  Extend or debug Lugo's GTA V data integration for FiveM natives. Use when
  adding or updating GTA data dumps, native argument completions, animation or
  sound pairs, or diagnostics derived from game data.
---

# Lugo GTA data integration

**Failure pattern:** treating a user-defined global with a native's name as the native produces false completions and diagnostics; replacing only the editor's current word corrupts values containing punctuation.

**Verified by:** `go test ./lsp -run 'TestFiveMGTA' -count=1` passed with checks for global shadowing, contextual animation completion, escaped prefixes, and the applied string edit. Independent overlay tests also covered homonymous globals in the same and another file.

## Procedure

1. Read `docs/gta-data-inventory.md` and the relevant source data. Check the actual schema, version and semantics; consult the upstream README and the native's documentation in `citizenfx/natives` for parameter order, type and execution context. A filename or native name alone does not establish a mapping.
2. Before editing existing functions, run the GitNexus impact analysis required by the project `AGENTS.md`; inspect its risk and callers. The completion and diagnostics paths have wide LSP, MCP and CI impact.
3. Reuse the relevant implementation in `lsp/fivem_gta_data.go`, `lsp/fivem_gta_animation.go`, `lsp/fivem_gta_audio.go` or `lsp/fivem_gta_particles.go`. Ensure the call resolves unambiguously to an embedded native with `gtaResolvedNative`; a local or project global may shadow it. Match the precise argument index. Keep unknown/custom values valid, and report a diagnostic only when the native contract proves the literal is invalid.
4. For snapshots, follow the README in the relevant `lsp/gta_data/`, `lsp/gta_animations/`, `lsp/gta_audio/` or `lsp/gta_particles/` directory. The supplied update scripts pin the upstream revision and validate or extract the documented format. Review the diff, preserve provenance, and test reproducibility. The upstream repository had no stated license when investigated; confirm redistribution permission before shipping snapshots. Avoid loading large catalogues eagerly; filter by prefix and bound LSP results with `IsIncomplete` when truncated.
5. For string completions, use the shared prefix decoding and `gtaCompletionEdits` behavior. Supply a `TextEdit` covering the string content, escape according to its Lua delimiter, and test the resulting edited source with the cursor in the middle, punctuation, and an escaped quote. Do not rely solely on labels in completion tests.
6. Run `go test ./lsp -run 'TestFiveMGTA' -count=1` and targeted tests with `-race`; run the project-wide checks appropriate to the final change. Cover valid and invalid literals, dynamic arguments, custom values, client/server visibility, local and same-file/cross-file global shadows, and bounded results.

## What didn't work

- Accepting any native among resolved global definitions incorrectly treated user globals with the same name as natives; require all applicable definitions to resolve to native metadata.
- Returning only `InsertText` lets the client replace a word rather than the Lua string content, duplicating prefixes such as those containing `@`; use an explicit edit and verify the applied result.
- Comparing the raw typed prefix misses valid names when Lua escaping is present. Decode the prefix before matching and encode the selected value for insertion.
- Treating a dump as a closed enum raises false alarms for custom resources. Some lists, including explosion names and driving-style names, also lack numeric values; do not infer IDs or bits from array order.
- Decompressing and decoding the full animation JSON on the first request caused a large heap spike and blocking delay. The animation snapshot uses a compact text index loaded on demand instead.
- Advertising quote characters without checking the LSP completion context caused ordinary strings to receive thousands of generic suggestions. Preserve event, manifest, and export completions, but return an empty list for an unmatched automatic quote trigger; leave manual requests unchanged.
