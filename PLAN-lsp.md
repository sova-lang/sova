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
- **Two-stage parsing** (`compiler.parseSource`). SLL first with a silent error counter, full LL only when SLL reports a syntax error. `TestTwoStageParseMatchesFullLL` asserts identical trees for every `.sova` in the repo (also verified once on 118 files from other Sova projects). antlr4-go's `BailErrorStrategy` cannot be used: generated rules clear the error with `SetError(nil)`.
- **File cache** (`lsp.fileCache`). Workspace and `.sova/deps` contents reused by `(mtime, size)`.
- **Grammar**: composable bodies are an optional suffix of `FuncCallExpr` instead of a separate `ComposableCallExpr` alternative, so the parser no longer re-scans every argument list to look for a trailing `{`. HIR verified identical on 174 files.

| testsuite/lang | before | after |
| --- | --- | --- |
| compile, warm cache | 50 ms | 2.1 ms |
| compile, cold | 50 ms | 12.4 ms |
| allocations per compile | 930k | 16k |

- **SLL-predictable grammar.** Call statements are `exprStmt: expr` (last alternative of `stmt`, non-calls rejected with `ErrNotAStatement`) instead of duplicating `expr '(' args ')'`; composable bodies are disallowed by a predicate directly inside `if`/`else if`/`while`/`for` headers (parentheses lift it, like Go composite literals). Before, 90 of 174 corpus files fell back to full LL; now none do (`TestTwoStageParseMatchesFullLL` fails on any fallback). HIR verified identical on all 174 files.

| File | before | after |
| --- | --- | --- |
| howtobeahelper `character_editor.sova` (37 KB) | 365 ms | 3.8 ms |
| browserx `core.sova` (415 KB) | 667 ms | 25 ms |
| browserx `html.sova` (7 MB) | 10 s | 0.44 s |

| LSP check, whole workspace | warm | cold |
| --- | --- | --- |
| testsuite/lang | 2.5 ms | 4.8 ms |
| krasser-test | 4.2 ms | 7.9 ms |
| faithbook | 19 ms | 38 ms |
| howtobeahelper | 28 ms | 57 ms |

Fixed along the way: import resolution stopped at the first loader error, so `import "authx/client"` failed or succeeded depending on map order (`authx/client` only exists after `authx` is crawled); the LSP swallowed that error and skipped every pass. Imports now resolve to a fixed point and leftovers are reported at the import (`ErrImportNotResolved`). Empty files no longer crash the visitor.

Open:

- Warm checks on larger projects are now ~50% HIR visitor and ~40% passes, plus heavy GC from rebuilding HIR (about 12 MB per check). Reusing HIR across compiles needs passes that do not write into nodes (types, symbols, inlined mixins) or a cheap reset/clone; per-package reuse additionally needs shareable symbol/type tables (gopls `cache/check.go`).
- An on-disk cache is no longer needed for generated deps (7 MB parses in under half a second).
- `GOGC=400` only gains ~10%; not applied.

## Phase C - Correctness and indexes - DONE (branch `lsp`)

- **Cross-reference index** (`xref.go`). One reflection walk per snapshot (lazy, ~10 ms on howtobeahelper) collects every `NameRef`, resolved field/method chains (`FieldAccessExpr`, `FieldAssignmentStmt`) and named `TypeRef`s, with declaration and write flags. References, highlight, rename, code lens, type hierarchy and semantic tokens use it. It finds strictly more than the old hand-written walker (verified on three real projects) and fixed its wrong "assignment is a declaration" flags.
- **Safe rename** (`rename.go`). Refuses std/dependency symbols and invalid identifiers (lexer-checked), applies the edits to a probe snapshot, recompiles and rejects the rename if it introduces errors or changes any binding (shadowing, conflicts). `documentChanges` with versions when the client supports it.
- **Code actions by diagnostic code** (`quickfix.go`, `unused.go`). Unused locals and imports are reported as faded hints with fixes (remove when side-effect free, otherwise `let _ =`); `Undeclared symbol` on a package qualifier offers `import "std/x"`.
- **Completion** (`completion_rank.go`). Expected-type ranking (call arguments, `return`), call snippets with parameter placeholders, statement snippets, std packages with auto-import.
- **Compiler**: cascading type errors on `<unresolved>` operands are suppressed while a root error exists, identical diagnostics are deduplicated, unresolved call arguments no longer report "missing required argument".

## Phase D - Protocol and features - DONE (branch `lsp`)

- **LSP 3.17 extension layer** (`protocol_ext.go`). go.lsp.dev/protocol v0.12 lacks the 3.17 methods, so the dispatcher routes them to typed handlers and adds their capabilities to the `initialize` result: inlay hints (inferred `let` types, parameter names for literal arguments), selection range, type hierarchy.
- **Settings** (`settings.go`). `workspace/configuration` pull plus `didChangeConfiguration` push for `sova.inlayHints.*`, `sova.codeLens.*`, `sova.diagnostics.unused` and `sova.diagnostics.delay`; contributed by the VS Code extension.
- `workspace/didChangeWatchedFiles`, range formatting, minimal formatting edits (line diff instead of whole-document replace), semantic token modifiers (`declaration`, `readonly`, `defaultLibrary`, `frontend`, `backend`).

## Sova-specific - DONE (branch `lsp`)

- Hover on wired functions shows side, endpoint (`POST /api/app/load-name/:id`), transport and access rules.
- Code lens on wired functions: endpoint plus the number of callers on the other side.
- Semantic token modifiers per declaring side.

## Phase E - Remaining parity items - DONE (branch `lsp`)

- **Cross-side references require `wire`** (compiler pass `check_sides`, `ErrCrossSideReference`). Using a plain backend function or variable from a frontend file (or the other way round) is an error; shared declarations and wired ones (including `wire { ... }` groups) are fine. No false positives on seven real projects. Quick fix inserts `wire` at the declaration, adding the type annotation that wired variables need.
- **Semantic token deltas** (`semanticTokens/full/delta`, single prefix/suffix edit per result id).
- **`completionItem/resolve`**: documentation is stashed server-side and filled on resolve.
- **Pull diagnostics** (`textDocument/diagnostic`, 3.17): advertised only when the client supports it; open documents are then pulled (with `unchanged` reports) and cleared from push, other files stay pushed, `workspace/diagnostic/refresh` after every full check.
- **Progress**: `window/workDoneProgress` for the initial workspace load.
- **Refactorings**: extract to function (free locals become parameters, later-used declarations become (tuple) results; refuses selections with `return`/`break`/`continue`/`guard` or writes to outer variables) and extract to variable (refuses positions where hoisting changes evaluation order). Every offered edit is compiled on a probe snapshot first and only offered if it introduces no errors, the same check rename uses.

## Open

- Warm checks on larger projects (~28 ms) are dominated by rebuilding HIR and the passes; see Phase B.
- The VS Code extension changes are type-checked and bundled but not yet exercised in a running editor.

## Findings from the marker tests

- Cascading errors and duplicate `Undeclared symbol` reports: fixed (Phase C).
- CSS class reference columns (`cssclasses.Ref.Char`) are not UTF-16 converted.
