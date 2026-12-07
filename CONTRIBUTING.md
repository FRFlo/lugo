# Contributing

## Building from source


With Go 1.26.1 or newer, generate the FiveM Lua native stubs before building or testing the server:

```sh
go run ./cmd/rage-lua-natives -out ./lsp/stdlib
go test -race ./...
go build -o lugo .
```

The generator downloads upstream native metadata. The generated Lua stubs are
ignored by Git and embedded at build time. A plain `go build` from a clean
checkout does not download them; such a binary lacks their native definitions
and may report many additional undefined globals in FiveM projects.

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

## Translations

Keep user-facing messages in `localization/en.json` and translate the same
keys in `localization/fr.json`. Preserve format arguments and identifiers such
as diagnostic codes. After editing either catalog, run
`node vscode/sync-locales.js` to update the copies required by VS Code and
regenerate both FiveM snippet files. Their titles and descriptions come from
the catalogs; their prefixes and Lua bodies come from
`vscode/snippets/fivem.template.json`. The extension build runs this
synchronization automatically, and its tests check the generated files.

Do not translate FiveM native documentation or generated `natives_*.lua` stubs.
They come from upstream metadata and must remain unchanged when regenerated.
