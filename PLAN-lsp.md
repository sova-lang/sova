# LSP roadmap (gopls as reference)

Reference checkout: gopls (`golang.org/x/tools/gopls`). File paths below are relative to `gopls/internal/`.

## Phase A - Foundation - DONE (branch `lsp`)

- **Concurrent dispatch + cancellation** (`dispatch.go`). Notifications run in order on the read loop, requests run in their own goroutine, `$/cancelRequest` cancels the request context and the reply becomes `RequestCancelled`. Mirrors `protocol/protocol.go` (`CancelHandler(AsyncHandler(...))`), but without go.lsp.dev's `AsyncHandler`, which waits for the previous reply and stays effectively serial.
- **Cancellable snapshots** (`session.go`, `snapshot.go`). Every snapshot owns a context. A superseded snapshot is cancelled once no request holds it (`Session.Acquire`). The compiler checks `CompilerContext.SetContext` between passes and packages (`passes.PassManager.SetContext`).
- **Two-phase diagnostics** (`diagnostics.go`). Parse errors of the changed file are published immediately; the full check runs after `diagnosticsDelay` (250ms) unless a newer snapshot cancels it. Mirrors `server/diagnostics.go` (`diagnoseSnapshot`). Identical diagnostics are deduplicated.
- **UTF-16 mapping** (`mapper.go`, `mapper_cache.go`). Byte offsets and rune columns internally, UTF-16 only at the protocol edge, mappers cached per compile result. Mirrors `protocol/mapper.go`. Compiler fix: span end columns are rune-based and syntax error columns are 1-based.
- **Marker tests** (`marker_test.go`, `testdata/markers/`). txtar workspaces with `//@hover`, `def`, `refs`, `diag`, `complete`, `loc` markers; strict about unclaimed errors. Mirrors `test/marker`.

## Phase B - Speed: caching - DONE (branch `lsp`)

Profiling (`BenchmarkCompileWorkspace*` in `internal/services/lsp/compile_bench_test.go`, workspace `testsuite/lang`) showed ~95% of a compile in ANTLR parsing, ~2% in the check passes, ~1% in file reads. Per-package check reuse (gopls `cache/check.go`) is therefore not worth its cost yet; parse reuse is.

- **Parse cache** (`compiler.ParseCache`). ANTLR parse tree, token stream and syntax diagnostics keyed by `(filename, content)`; a hit re-runs only the HIR visitor, so every compile still gets fresh HIR and fresh IDs from its own allocators. Entries unused for two compiles are swept. Shared between the full check and the fast parse-diagnostics phase.
- **Two-stage parsing** (`compiler.parseSource`). SLL first with a silent error counter, full LL only when SLL reports a syntax error. `TestTwoStageParseMatchesFullLL` asserts identical trees for every `.sova` in the repo (also verified once on 118 files from other Sova projects). go.lsp.dev's ANTLR `BailErrorStrategy` cannot be used: generated rules clear the error with `SetError(nil)`.
- **File cache** (`lsp.fileCache`). Workspace and `.sova/deps` contents reused by `(mtime, size)`.
- **Grammar**: composable bodies are an optional suffix of `FuncCallExpr` instead of a separate `ComposableCallExpr` alternative, so the parser no longer re-scans every argument list to look for a trailing `{`. HIR verified identical on 174 files.

| testsuite/lang | before | after |
| --- | --- | --- |
| compile, warm cache | 50 ms | 2.1 ms |
| compile, cold | 50 ms | 12.4 ms |
| allocations per compile | 930k | 16k |

Open:

- **SLL mispredictions.** `exprStmt: expr '(' funcArgList? ')'` duplicates `FuncCallExpr`, so for `a.b()` followed by another statement SLL cannot tell whose `(` it is and falls back to LL (e.g. a 37 KB view file: 264 ms, LL alone ~250 ms). Fixing it means turning call statements into `expr` + a visitor check, which changes edge cases (`foo()` followed by a block on the next line would become a composable call). Needs a deliberate grammar decision.
- **Huge generated deps** (browserx `html.sova` 7 MB: ~10 s, `svg.sova` ~5 s) are parsed once per server start. Surviving restarts needs an on-disk cache (gopls `filecache`) of a serialisable form (HIR with relocatable IDs).
- Check passes become the next cost once parsing is cached; per-package reuse needs shareable symbol/type tables (gopls `cache/check.go`, `packageHandle`).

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
