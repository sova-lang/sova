# LSP roadmap (gopls as reference)

Reference checkout: gopls (`golang.org/x/tools/gopls`). File paths below are relative to `gopls/internal/`.

## Phase A - Foundation - DONE (branch `lsp`)

- **Concurrent dispatch + cancellation** (`dispatch.go`). Notifications run in order on the read loop, requests run in their own goroutine, `$/cancelRequest` cancels the request context and the reply becomes `RequestCancelled`. Mirrors `protocol/protocol.go` (`CancelHandler(AsyncHandler(...))`), but without go.lsp.dev's `AsyncHandler`, which waits for the previous reply and stays effectively serial.
- **Cancellable snapshots** (`session.go`, `snapshot.go`). Every snapshot owns a context. A superseded snapshot is cancelled once no request holds it (`Session.Acquire`). The compiler checks `CompilerContext.SetContext` between passes and packages (`passes.PassManager.SetContext`).
- **Two-phase diagnostics** (`diagnostics.go`). Parse errors of the changed file are published immediately; the full check runs after `diagnosticsDelay` (250ms) unless a newer snapshot cancels it. Mirrors `server/diagnostics.go` (`diagnoseSnapshot`). Identical diagnostics are deduplicated.
- **UTF-16 mapping** (`mapper.go`, `mapper_cache.go`). Byte offsets and rune columns internally, UTF-16 only at the protocol edge, mappers cached per compile result. Mirrors `protocol/mapper.go`. Compiler fix: span end columns are rune-based and syntax error columns are 1-based.
- **Marker tests** (`marker_test.go`, `testdata/markers/`). txtar workspaces with `//@hover`, `def`, `refs`, `diag`, `complete`, `loc` markers; strict about unclaimed errors. Mirrors `test/marker`.

## Phase B - Speed: caching

1. Memoized file reads + overlays keyed by content hash (`cache/fs_memoized.go`, `cache/fs_overlay.go`). Today every compile walks and re-reads the workspace and `.sova/deps`.
2. Parse cache keyed by `(path, hash)` (`cache/parse_cache.go`). Blocker: HIR node IDs come from the global `NodeAlloc`, so reusing HIR across compiles needs per-file ID ranges or an ID rebase.
3. Per-package check results reused across snapshots, stdlib and deps checked once and frozen (`cache/check.go`, `packageHandle`, `localPackageKey`). This is the main win for large projects and needs the symbol/type tables to be shareable read-only.

## Phase C - Correctness and indexes

- Reference index per package (`cache/xrefs`); references, rename, code lens counts and call hierarchy stop walking the whole IR per request. Move code lens counts to `codeLens/resolve`.
- Safe rename (`golang/rename_check.go`): conflict and shadowing checks, refuse stdlib/deps symbols, `documentChanges` with versions. `canRenameSymbol` currently always returns true.
- Code actions keyed on diagnostic codes instead of message text (`golang/codeaction.go`, `golang/fix.go`).
- Completion rewrite (`golang/completion/`): expected-type ranking, fuzzy matching, snippets, `completionItem/resolve`, auto-import.

## Phase D - Protocol and features

- Move to LSP 3.17 types (generated from the metaModel like `protocol/generate`, or vendored). Unlocks inlay hints, type hierarchy, pull diagnostics.
- Inlay hints for inferred types and parameter names (`golang/inlay_hint.go`), type hierarchy, selection range, document links, range formatting, semantic token modifiers + delta, `workspace/didChangeWatchedFiles`, `workspace/configuration` (`settings/settings.go`), progress reporting.

## Sova-specific

- Hover shows the declaring side and wire metadata (transport, path, auth).
- Go-to-definition / references across the wire boundary; call hierarchy across sides.
- Code lens on wired functions (`GET /users/:id - authz: admin`, open generated Go/JS).
- Quick fixes for side violations (`ErrImportSideMismatch`, `ErrExternTypeWrongSide`, `ErrSessionOutsideWired`).
- Semantic token modifiers per side.

## Findings from the marker tests

- Cascading errors: an undeclared callee also reports `Type mismatch: expected function, got <unresolved>`; an undeclared argument also reports `missing required argument`. gopls suppresses errors whose operands are already invalid.
- The compiler reports `Undeclared symbol` twice for the same reference (masked by the LSP dedupe, still visible in `sova build`).
- CSS class reference columns (`cssclasses.Ref.Char`) are not UTF-16 converted.
