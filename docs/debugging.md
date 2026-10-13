# Debugging Sova

Sova ships a full DAP-speaking debug adapter as part of the compiler
binary. `sova debug` is the entry point most users touch - one command
covers the whole app, both browser and Go sides in the same session.

For the full design and phase-by-phase rationale, see
[`PLAN-debugger.md`](../PLAN-debugger.md).

## Quick start

Requirements:

- The `sova` binary on `$PATH`.
- Chromium or Chrome (Sova auto-discovers, or pass `--browser <path>`).
- Delve for the Go-side. First run installs it into `$SOVA_HOME/tools`:

  ```bash
  sova debug backend --auto-install-dlv
  ```

Then, in your Sova project:

```bash
sova build --with-debug-info   # once, ahead of the debug session
sova dev                        # in terminal 1 - serves the app
```

In terminal 2 (or from VS Code - see below):

```bash
sova debug                      # one debug session, both sides
# or:
sova debug frontend             # browser side only
sova debug backend              # Go side only
sova debug repl --url http://localhost:8080/   # interactive expression REPL
```

## VS Code

The debugger ships with the regular **Sova** VS Code extension (`DasDarki.sova`, repository `vscode-sova`), version 0.2.0 or later. It launches the adapter through the `sova.serverPath` setting.

Then create `.vscode/launch.json`:

```json
{
    "version": "0.2.0",
    "configurations": [
        {
            "type": "sova",
            "request": "launch",
            "name": "Debug Sova (frontend + backend)",
            "frontend": {
                "url": "http://localhost:8080/",
                "projectRoot": "${workspaceFolder}"
            },
            "backend": {
                "mode": "exec",
                "program": "${workspaceFolder}/dist/output"
            }
        }
    ]
}
```

Press F5. Breakpoints in any `.sova` file work on both sides; the
Variables panel shows Sova names + types, not the compiler-emitted
mangled names.

## What the debugger sees

Breakpoints, stack frames, and watched expressions all speak Sova, not
JS or Go. The compiler emits three artefacts that make this possible:

- `output.js.map` (Source Map v3) - Sova ↔ JS position mapping. See
  Phase 0.1 in the plan.
- `output.js.sova-debug.json` - sidecar with symbol / scope / type /
  reactive-field / wire-call metadata for the JS side.
- `output.go.sova-debug.json` + `//line` pragmas in `output.go` - same
  for the Go side. dlv reads the pragmas via DWARF natively, so
  Sova-file breakpoints just work in the backend adapter with no
  translation.

Ordinary `sova build` (production) omits these artefacts by default;
`--with-debug-info` opts in. `sova dev` always emits them.

## Threads in a unified session

The unified `sova debug` mux presents both sides as one debug target:

- `frontend: Frontend` - the browser's synthetic thread (id 1).
- `backend: goroutine N` - one entry per Go goroutine, with the id
  bumped by 10000 to keep it disjoint from the frontend's thread 1.

Set-breakpoint requests broadcast to both sides; whichever child
claims the source places the breakpoint. Thread-scoped commands
(`continue`, `next`, `stepIn`, `stepOut`, `pause`, `stackTrace`) route
by threadId.

## Wire-boundary correlation

Every frontend wire call attaches `X-Sova-Wire-Trace: <uuid>` to its
HTTP request; every backend wire handler reads that header and stashes
the trace id on the goroutine. When both sides pause on the same wire
call, the mux logs to the debug console:

```
[wire=7f3a-abcd] frontend paused on thread 1 ↔ backend paused on thread 10007 - one request, two frames
```

You get one visible pair per request, and can jump between them via
the thread selector.

## Reactive-field observation

Every `@reactive` field's compiler-generated setter fires a
`sova-reactive-change` DAP event whenever it mutates:

```
{ "side": "frontend",
  "owner": "SessionStore",
  "field": "currentCharacter",
  "oldVal": "…",
  "newVal": "…" }
```

IDE plugins render this as a live change log; a break-on-mutation
feature is a natural next step.

The static catalogue (which fields exist, where, and their setter /
observer names) is available via the custom `sovaReactiveFields` DAP
request.

## Composable-tree inspector

The `sovaComposableTree` DAP request evaluates
`globalThis.__strixDebugTree()` in the browser and returns
`{ installed, tree }`. When Strix ships the runtime hook, IDE plugins
that consume this request get a live tree of every mounted composable
without a code change.

## REPL

`sova debug repl --url <url>` opens a Chromium window and gives you a
prompt:

```
sova debug repl - type .help for commands, .quit to exit
sova> .pause
(paused)
sova> self.currentCharacter.name
"Alice"
sova> .continue
(running)
```

Sova identifier demangling runs on every expression's leading
identifier - you write Sova, the REPL rewrites to the mangled JS name
before CDP sees it.

## Diagnostic tooling

- `sova debug verify-sourcemap <path>` - round-trips every mapping in
  a Source Map v3 file, reports coverage per source. Useful for
  diagnosing "why doesn't my breakpoint stick".

## Under the hood

The compiler ships four adapters that share one mapping layer:

- `internal/debug/mapping` - `Mapper` interface. `JSMapper` (source map
  + sidecar) and `GoMapper` (`//line` pragmas + sidecar) both satisfy
  it. Everything downstream - variable pretty-printing, expression
  rewrite, scope resolution - is target-independent.
- `internal/debug/adapter/frontend` - DAP ↔ CDP bridge (Chromium).
- `internal/debug/adapter/backend` - DAP-to-DAP proxy over `dlv dap`.
- `internal/debug/adapter/mux` - the unifier the `sova debug` command
  wraps around both.

Each adapter is exercised in unit tests via a fake target
(`internal/debug/browser.Fake`, in-memory pipe against `dlv`).
Livesmoke tests behind `//go:build livesmoke` run the same flow
against a real Chromium / real dlv when those binaries are on `PATH`.

## What isn't implemented yet

- "Step into wire call" - the semi-magic single-step that follows a
  wire call across the boundary. Requires coordinated one-shot BP
  installation; deferred (see Phase 5 in the plan).
- Composable-tree Strix hook - the debugger surface exists; Strix has
  to ship `globalThis.__strixDebugTree()` for the tree to populate.
- Break-on-reactive-mutation - the event stream is in place; the
  IDE-side UI to convert it to gutter breakpoints is future work.
- Post-mortem / reverse debugging - out of scope.

See [`PLAN-debugger.md`](../PLAN-debugger.md) for the phase status
table and open questions.
