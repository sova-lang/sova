# PLAN — Sova Debugger

> Working plan for the Sova debugger. Lives here (not in `_ Sova Docs⁄Concepts/`) because it will drive concrete changes to `internal/codegen/`, `internal/passes/`, `internal/cli/`, and new packages under `internal/debug/`. Move / promote to a stable doc after the MVP ships.

## Vision

A Sova developer opens VS Code (or Neovim, JetBrains — anything speaking DAP), sets a breakpoint in `character_editor.sova:127`, presses F5. The debugger:

- Halts the browser at the emitted JS statement but shows `character_editor.sova` in the Sources panel.
- Shows `self.currentCharacter.skills` in the Watch panel with the Sova type `[]shared.Skill`, not a mangled JS struct.
- `Step Into` on `backend.saveCharacter(...)` follows the wire call onto the backend server and pauses in Sova backend code (eventually — see Phase 4).
- Renders the call stack as Sova frames, not `fn__abc.foo()` noise.

That's the bar. Anything less isn't shippable.

## Decisions (locked in)

| Question | Decision |
|---|---|
| VS Code First or DAP First? | **DAP first.** Neovim + JetBrains + everything else get it for free. VS Code extension is a thin launcher afterwards. |
| Where does the debug server live? | **Built into the main `sova` binary** as `sova debug`. One distribution, one download, one version. |
| Delve dependency | **Auto-install on first use** of `sova debug backend`. Version pinned. Cache under `$SOVA_HOME/tools/dlv`. |
| Time pressure | **None.** Work happens on a feature branch. Wire-correlation and other stretch items are in scope, not deferred. |
| Debug-info emission | **Always on in `sova dev` / watch mode.** In `sova build` (prod), off by default; opt-in via `--with-debug-info`. |

## What already exists (foundation)

**Frontend — mostly there:**
- `internal/codegen/javascript/jsgen/helpers.go` already builds a Source Map v3 via `SourceMapBuilder`.
- `output.js.map` is emitted next to `output.js` with every Sova source in the `sources` array.
- Per-statement position tracking via `withPosFromStmt` — the emitter attaches an IR `Span` to each `jen`-generated statement.
- Deterministic mangling (as of `6a5cb14`) means `NameMap`'s original ↔ mangled table is stable across builds.

**Backend — nearly empty:**
- **No** `//line src/foo.sova:N` pragmas in the emitted Go. Delve/DWARF today points at `output.go` line numbers, not Sova.
- Only `// Original name: X` comments, useful for humans reading `output.go`, useless as debug info.
- Position tracking flows through the Go emitter (`emitStmt` receives IR nodes with spans), it just doesn't get translated to Go pragmas.

**IR — enough hooks for what we need:**
- Every AST/HIR node has `Span` (file, line, col, length).
- `NameMap` is the mangled ↔ original oracle.
- `TypeUniverse` has the type structures, but they aren't serialised to any debugger-consumable format yet.

**Gap analysis:**
1. Source Map v3's `names` section is under-populated — we probably don't map Sova identifiers to mangled JS names in the map itself.
2. No sidecar with types, scopes, reactive-field metadata.
3. No `//line` in the Go emitter.
4. No DAP server.
5. No CDP/Delve bridges.

## Architecture

```
                 ┌────────────────────────────────────────┐
IDE (VS Code, ──▶│  sova debug — DAP server (stdio)       │
Neovim, IDEA)    │  translation layer (Sova ↔ target)     │
                 └──┬────────────────────────────┬────────┘
                    │                            │
         Frontend bridge                 Backend bridge
                    │                            │
      ┌─────────────▼───────────┐   ┌────────────▼──────────┐
      │ Chrome DevTools Protocol │   │ Delve (dlv)           │
      │ + Source Map v3         │   │ headless DAP mode     │
      │ + Sova sidecar          │   │ + //line pragmas      │
      │                          │   │ + Sova sidecar        │
      └─────────────┬───────────┘   └────────────┬──────────┘
                    │                            │
      ┌─────────────▼───────────┐   ┌────────────▼──────────┐
      │ Chromium / Firefox      │   │ Go process            │
      │ (sova dev host)         │   │ (dist/output)         │
      └─────────────────────────┘   └───────────────────────┘
```

**Key insight:** We do **not** write a debugger from scratch. We write the **translation layer**:

- DAP requests from the IDE (`setBreakpoints`, `stackTrace`, `variables`, `evaluate`) come in Sova terms (Sova file, Sova line, Sova identifier).
- We translate them into CDP or Delve terms and forward.
- Responses come back in target terms (JS position, mangled identifier).
- We translate them back into Sova terms before answering the DAP client.

Chrome and Delve already know how to set breakpoints, walk stacks, pause on exceptions. We're the cartographer between languages.

## Phases

### Phase 0 — Source-Map hardening + Debug-Sidecar (~1 week)

Nothing user-visible; this is the foundation. If Phase 0 is wrong everything after it is halved in value.

**0.1 — Verify Source Map v3 coverage**

- Write an offline verifier under `internal/debug/` that walks a compiled `output.js.map`, picks 50 random Sova source positions across the loaded input, resolves them forward → JS position via `source-map` semantics, back → Sova via reverse lookup, and asserts round-trip.
- Fill in the `names` section: add every Sova identifier at its emit site so DevTools shows `mySkill`, not `v__a3`, in the Locals panel.

**0.2 — Design the sidecar format**

New emit artifact `output.sova-debug.json` (same directory as `output.js` / `output.go`). Not a Source Map — a Source Map's cousin that carries what Source Maps can't:

```json
{
  "version": 1,
  "sova": { "version": "0.x.y", "commit": "…" },
  "target": "js" | "go",
  "syms": {
    "v__a3": {
      "name": "self",
      "type": "howtobeahelper/frontend/views.CharacterEditorView",
      "scope": 42,
      "kind": "local" | "field" | "param" | "func" | "type"
    }
  },
  "scopes": [
    {
      "id": 42,
      "parent": 5,
      "file": "src/frontend/views/character_editor.sova",
      "range": [ [120, 4], [340, 1] ]
    }
  ],
  "types": {
    "howtobeahelper/frontend/views.CharacterEditorView": {
      "kind": "struct",
      "fields": [ { "name": "activeTab", "type": "string", "reactive": true } ]
    }
  },
  "wireCalls": [
    { "clientFn": "howtobeahelper/backend.saveCharacter",
      "serverPath": "/api/characters/:id/save",
      "method": "POST" }
  ],
  "reactive": [
    { "owner": "howtobeahelper/frontend/store.SessionStore",
      "field": "currentCharacter",
      "setter": "setCurrentCharacter",
      "observer": "observeCurrentCharacter" }
  ]
}
```

**0.3 — Emit the sidecar from both codegen paths**

- `internal/codegen/javascript/emitter.go`: emit `output.sova-debug.json` alongside `output.js.map`.
- `internal/codegen/golang/emitter.go`: emit the same schema (`target: "go"`) alongside `output.go`. Same Sym IDs on both sides where they refer to the same Sova symbols.

**0.4 — Gate emission**

`internal/cli/build.go`: emit sidecar + source map when `--with-debug-info` OR `dev` mode. In prod `sova build`, only when `--with-debug-info`. Default off in prod to keep dist size honest.

### Phase 1 — Backend `//line` pragmas (~1 week)

Delve reads DWARF, DWARF is generated by `go build`, and `go build` respects `//line` pragmas. Any Sova statement emitted to Go can carry a `//line src/foo.sova:N:C` directive one line above, and Delve will show the Sova file in its stack trace with zero work on our side.

**1.1 — Threading**

`internal/codegen/golang/emitter.go` already has `emitStmt` receiving IR nodes. Add a per-emitted-statement wrapper:

```go
func (e *CodeEmitter) emitStmtWithPos(ctx, pkg, f, group, st, topLevel) {
    if e.emitLinePragmas && st != nil {
        span := st.Span()
        if span.File != "" && span.Line > 0 {
            group.Add(jsgen.LineComment(fmt.Sprintf("line %s:%d:%d", span.File, span.Line, span.Col)))
        }
    }
    e.emitStmt(ctx, pkg, f, group, st, topLevel)
}
```

Route all existing `emitStmt` calls through `emitStmtWithPos`.

**1.2 — Compiler-generated statements**

Reactive-field setters + observer method bodies + auto-toString etc. are compiler-generated — they have no Sova position. Emit them with `//line output.go:<own line>` so Delve knows to skip past them instead of jumping to a bogus Sova line. jen's line-comment emit needs a mode flag for this.

**1.3 — Verify**

New test under `internal/debug/tests/` — compile a small Sova program with debug info, run `go tool objdump -S ./dist/output`, assert that the object contains file references to the `.sova` sources.

Manual test: `dlv debug dist/output`, `b src/backend/auth.sova:75`, run — Delve should hit it.

Deliverable: **anyone can debug the Sova backend with Delve + VS Code Go extension today, no Sova debugger needed.** The CI reads this as "Phase 1 done ⇒ backend debugging works" independent of everything after.

### Phase 2 — DAP frontend adapter (~2 weeks) — DONE

Delivered on the `debugger` branch across six milestones (A/B/C1/C2/D/E/F) plus a closing milestone (headless wiring + VS Code extension shell + live smoke). Usage:

```bash
sova dev                                        # in one terminal
# in another (headless is default; --headed for a visible window)
sova debug frontend                             # speaks DAP on stdio
```

Or from VS Code: install `vscode-extension/` (`npx vsce package && code --install-extension …`), press F5, pick "Debug Sova frontend". `launch.json` skeleton is contributed automatically; `url` is the only required field. `headless` in launch args now overrides the CLI default (`--headed` on the CLI still wins if explicitly passed).

Wired DAP requests: `initialize`, `launch`, `configurationDone`, `setBreakpoints`, `threads`, `stackTrace`, `scopes`, `variables`, `evaluate`, `continue`, `next`, `stepIn`, `stepOut`, `pause`, `disconnect`. Package layout:

- `internal/debug/dap` — Content-Length framing + hand-authored message types.
- `internal/debug/browser` — Browser interface (`rod`-backed + `fake`).
- `internal/debug/mapping` — target-agnostic `Mapper` interface + `JSMapper` (source-map + sidecar-backed). Phase 3 wires a `GoMapper` against the same interface.
- `internal/debug/adapter/frontend` — the DAP <-> CDP bridge.
- `internal/cli/debug_frontend.go` — the `sova debug frontend` subcommand.
- `vscode-extension/` — VS Code extension shell (single JS file + language contribution + debugger contribution).



**2.1 — Skeleton**

New subcommand `sova debug frontend` under `internal/cli/debug.go`. Takes a Sova project path + optional `--browser=headless|headed` + optional `--port=<dap-port>` (default: stdio).

- Spawns `chromium --remote-debugging-port=<n> --headless` (auto-detect Chromium; fall back to `google-chrome`, `chrome`, `chromium-browser`).
- Boots the same `sova dev` HTTP server the app talks to.
- Opens two connections: CDP to the browser, DAP server to the IDE.

**2.2 — DAP surface**

Implement the minimum viable set of DAP requests. Not all of DAP, just what an interactive session needs:

| DAP request | Bridge to |
|---|---|
| `initialize` | Reply capabilities: breakpoints, conditional breakpoints, step-in/out/over, variables, evaluate, exceptionInfo |
| `launch` | Spawn browser, connect CDP, load URL |
| `setBreakpoints(source, lines)` | Source Map lookup Sova → JS position, `Debugger.setBreakpointByUrl` |
| `configurationDone` | `Runtime.runIfWaitingForDebugger` |
| `threads` | Return synthetic thread (Chrome is single-threaded from DAP perspective) |
| `stackTrace` | CDP `Debugger.paused` frames → reverse Source Map → Sova frames |
| `scopes` | Sidecar scope hierarchy at the paused Sova position |
| `variables(scopeRef)` | CDP `Runtime.getProperties` on the corresponding JS scope object, then pretty-print via sidecar type info |
| `evaluate(expr, frameId)` | Parse `expr` as Sova, translate to JS (see 2.4), `Runtime.evaluate` in the target frame |
| `continue` / `next` / `stepIn` / `stepOut` | CDP `Debugger.resume` / `Debugger.stepOver` / … |
| `pause` | `Debugger.pause` |
| `disconnect` | Close CDP, kill browser |

**2.3 — Position translation library**

Extract source-map + sidecar handling into `internal/debug/mapping/`:

```go
type Position struct { File string; Line, Col int }
type Frame struct { Function string; Position Position; ScopeID int }

type Mapper interface {
    SovaToTarget(Position) (Position, error)   // for breakpoints
    TargetToSova(Position) (Position, error)   // for stack frames
    ResolveVariable(mangled string, scope int) (name, typeName string, ok bool)
    Scopes(atFile string, atLine int) []Scope
}
```

Both frontend and backend adapters consume this same interface. Only the underlying protocol client (CDP vs Delve) differs.

**2.4 — Sova expression evaluation for watches**

The DAP client sends `evaluate` with a user-typed Sova expression like `self.currentCharacter.skills[0].points`. We need to run it in the paused frame.

- Parse the expression through the existing Sova parser (limited grammar: field access, index, function call).
- Type-check against the sidecar's captured type at the paused scope.
- Lower to JS using the same emitter rules the compiler uses (but on a tiny subtree, no full pipeline needed).
- Send the lowered JS to `Runtime.evaluate` with the correct `callFrameId`.
- Reify the result back through the sidecar's type info so watches show Sova values, not JS objects.

This is the hardest piece of Phase 2. First cut: allow only variable references (no function calls). Iterate.

**2.5 — VS Code extension shell**

Not a debugger implementation, just a launcher:

- `launch.json` `type: "sova"` config, adapter path points at `sova debug frontend`.
- Language server registration already exists via the LSP work.
- ~200 lines of `package.json` + one launch spec.

Ship as `sova.vsix`.

Deliverable: **F5 in VS Code on a Sova project opens Chrome, breakpoint-hits show Sova code, watches show typed Sova values.**

### Phase 3 — DAP backend adapter (~2 weeks) — DONE

Delivered on the `debugger` branch across five milestones (M-A GoMapper, M-B pure-proxy skeleton, M-C translations, M-D dlv auto-install, M-E live end-to-end with real dlv). Usage:

```bash
sova build --with-debug-info
sova debug backend           # spawns dlv dap, forwards DAP on stdio
# or, one-time first-run:
sova debug backend --auto-install-dlv
```

Key finding from M-E: because Phase 1's `//line` pragmas put `.sova` entries directly into DWARF, dlv sets breakpoints on Sova files natively — no source-path translation needed. The adapter therefore only translates the things dlv *can't*: mangled variable names → Sova originals (via sidecar), and Sova expressions → mangled Go names in the `evaluate` request.

Wired DAP requests: `evaluate` (expression rewrite), everything else pass-through. Wired DAP responses: `variables` (name/type demangling), everything else pass-through.

Package layout:

- `internal/debug/mapping/go.go` — `GoMapper` implementing the shared `mapping.Mapper` interface via `//line` pragma parsing + sidecar. Satisfies the same interface as `JSMapper`, so downstream translation code is target-agnostic.
- `internal/debug/delve` — spawns `dlv dap --listen=127.0.0.1:0`, watches stdout for the DAP banner, dials the announced port. `EnsureBinary` implements the four-way lookup ladder (explicit override / `$SOVA_HOME/tools/dlv-<PinnedVersion>` cache / PATH / auto-install via `go install`).
- `internal/debug/adapter/backend` — DAP-to-DAP bridge; forwards frames byte-identical except for the two translation points above. Handles orderly shutdown after `disconnect`.
- `internal/cli/debug_backend.go` — the `sova debug backend` subcommand, wires `--dlv`, `--project`, `--output-dir`, `--auto-install-dlv`.



Same shape as Phase 2 but wired against Delve.

**3.1 — Delve integration**

Delve exposes DAP directly (`dlv dap`). Two options:

- **Full pass-through**: our DAP server proxies most requests to Delve unchanged and only preprocesses `setBreakpoints` (Sova → Go line lookup) and postprocesses stack frames + variables.
- **Wrap fully**: our DAP server is the only DAP endpoint the IDE sees, Delve is an implementation detail.

Empirical choice — start with pass-through, migrate to wrap-fully if Delve's DAP surface leaks target-specific details (e.g., "goroutine" concept, which we want to hide).

**3.2 — Auto-install Delve**

`internal/cli/debug.go` on first invocation:

1. Check `$SOVA_HOME/tools/dlv` for the pinned version.
2. If missing, `go install github.com/go-delve/delve/cmd/dlv@<pinned>` into a temp GOBIN, move binary to `$SOVA_HOME/tools/dlv-<version>`.
3. Symlink `$SOVA_HOME/tools/dlv → dlv-<version>`.
4. Version is baked into the Sova binary as a const so upgrades are one line in the compiler source.

Show a friendly message on first install: "Installing Delve <version> (one-time, ~40MB)…"

**3.3 — Same mapper interface**

The `Mapper` from 2.3 is target-agnostic — the backend adapter constructs one from `output.go` + `output.sova-debug.json` (target: go) and Phase-1 pragmas. Everything downstream (variable lookup, scope resolution, expression evaluation) is shared.

**3.4 — Variable pretty-printing**

Go's reflected values through Delve carry Go struct info. We remap:

- Go struct → Sova struct (name + fields lookup in sidecar `types`)
- Go pointer to struct → Sova struct (dereferenced automatically)
- Go slice/map → same shape but with Sova element type
- Sova `option<T>` (emitted as `*T` in Go): show as `None` when nil, `Some(T)` when non-nil
- Sova enums: read the emitted tag, show `SkillBlock.Wissen` not `1`

**3.5 — Test**

Full round-trip: breakpoint in `characters.sova:70`, hit via `curl POST`, walk the stack, evaluate `c.name`, resume.

Deliverable: **symmetry with Phase 2 — same DAP UX on the backend.**

### Phase 4 — Unified `sova debug` (~1 week) — DONE

Delivered on the `debugger` branch across three milestones (M-A mux skeleton, M-B thread-scoped routing + setBreakpoints union, M-C CLI + extension). Usage:

```bash
sova dev                                     # in one terminal
# IDE launch config uses the sova debugger type:
{
  "type": "sova",
  "request": "launch",
  "frontend": { "url": "http://localhost:8080/" },
  "backend":  { "mode": "exec", "program": "./dist/output" }
}
```

One F5, both sides debuggable in the same IDE window. Threads visible as `frontend: Frontend` (id 1) and `backend: goroutine N` (id N + 10000 to avoid collisions). setBreakpoints in any `.sova` file broadcasts to both children; the child that claims the source places the BP. Thread-scoped requests (`continue`, `next`, `stepIn`, `stepOut`, `pause`, `stackTrace`) route by threadId — anything ≥ `BackendThreadOffset` (10000) goes to backend with the offset subtracted.

Package layout:

- `internal/debug/adapter/mux/mux.go` — the multiplexer. Reads DAP off IDE stdio, spawns both child adapters as goroutines with io.Pipe stdios, dispatches every frame, handles the four merge-both requests (initialize/launch/threads/disconnect) and per-threadId routing.
- `internal/cli/debug.go` — bare `sova debug` invocation now runs the unified adapter; `sova debug frontend` and `sova debug backend` still exist as single-side entry points.
- `vscode-extension/` — adds a `sova` debugger type with launch config wrapping `frontend` + `backend` sub-objects.



`sova debug` (no `frontend`/`backend` suffix) is the entry point most users touch.

- Starts backend adapter in one goroutine.
- Starts frontend adapter in another (with `--wait` — it holds until backend is ready).
- Runs a **DAP multiplexer**: presents ONE DAP server to the IDE, forwards each request to the correct child adapter based on which source file the breakpoint is in (or which thread is paused).
- Threads visible in the IDE: `main` (browser), `backend` (Go process), plus per-goroutine children on the backend side collapsed under `backend`.

Config: `sova.toml`'s existing `[debug]` section (new) chooses browser, DAP port, extra Chrome flags.

Deliverable: **one F5 → both sides debugged, in the same session, in the same IDE window.**

### Phase 5 — Wire-boundary correlation (~2 weeks) — DONE (MVP)

Delivered on the `debugger` branch across three milestones (M-A trace propagation, M-B adapter probing, M-C mux correlation). MVP scope: the marketing-screenshot correlation between a frontend and backend pause on the same request. The "step into wire call" magic (5.4) is deferred — sufficient signal for a follow-up.

Usage (no user-visible config; happens automatically):

1. Every JS wire client call now attaches `X-Sova-Wire-Trace: <uuid>` and sets `globalThis.__sovaCurrentWireTrace()` for the duration.
2. Every Go wire handler reads that header and stashes it in a goid-keyed `sync.Map` so `__sovaCurrentWireTrace()` (Go) returns it for the whole handler goroutine.
3. On any pause, each adapter evaluates its side's `__sovaCurrentWireTrace()` and emits a custom `sova-wire-trace` DAP event with `{ side, trace, threadId }`.
4. The mux consumes both children's `sova-wire-trace` events (never forwards them to the IDE). When it sees the same trace on both sides, it emits one DAP `output` event to the IDE's debug console:

```
[wire=7f3a-abcd] frontend paused on thread 1 ↔ backend paused on thread 10007 — one request, two frames
```

Package layout:

- `internal/codegen/golang/wire_trace.go` — const `wireTraceHeader` + `emitWireTraceHelpers` (goid trick + `sync.Map` + Set / Clear / Current).
- `internal/codegen/javascript/wire_client_runtime.go` — trace generation + header attach + `globalThis.__sovaCurrentWireTrace()`.
- `internal/debug/adapter/frontend/adapter.go` — `emitWireTraceIfAny` runs `Debugger.evaluateOnCallFrame` on pause.
- `internal/debug/adapter/backend/adapter.go` — `probeWireTrace` chains `stackTrace` + `evaluate` via internal probe seqs (`probeSeqBase = 900_000_000`) that route back through `consumeProbeResponse` without reaching the IDE.
- `internal/debug/adapter/mux/mux.go` — `wireTraceState` map, `ingestWireTraceEvent`, one-shot announcement per trace.



The Sova USP. Nothing else has this natively.

**5.1 — Request-ID propagation**

- Every frontend wire call generates a random `X-Sova-Wire-Trace: <uuid>` header (already emitted? — check `internal/codegen/javascript/wire_client_runtime.go`).
- Every backend wire handler pulls the header out of `req` and injects it into the goroutine context.
- The Sova runtime (`__sova`) exposes `currentWireTrace()` on both sides.

**5.2 — Debug event stream**

Both adapters emit debug events into the mux: `wireCallStart(trace, fn, args)`, `wireCallEnd(trace, result)`, `pausedInWireHandler(trace, position)`.

**5.3 — DAP feature: correlated stacks**

When the frontend is paused after a wire call and the backend is paused in that call's handler, the mux shows a synthetic stack:

```
▼ frontend
  saveCurrent()             character_editor.sova:412
  saveCharacter(1, c)        (wire call)
▼ backend  (via wire /api/characters/:id/save, trace 7f3a…)
  saveCharacter(id, c)       characters.sova:70
  appendHistorySnapshot(…)   history.sova:31
```

**5.4 — "Step into wire call"**

Semi-magic: DAP `stepIn` on a wire call. The frontend adapter runs the call, waits for the backend adapter to receive the corresponding request, sets a one-shot breakpoint at the wire's Sova entry, resumes the frontend. Backend hits the breakpoint. IDE-side, this looks like a single step.

Async-safe? Not fully — see Risks.

Deliverable: **one debug session spans the whole request lifecycle.** This is worth marketing screenshots.

### Phase 6 — Reactive-graph + composable-tree inspectors (~1 week) — DONE (MVP)

Delivered on the `debugger` branch across three milestones (M-A reactive-change instrumentation, M-B `sovaReactiveFields` request, M-C `sovaComposableTree` request). MVP scope: the debugger surface is wired end-to-end; the Strix-side composable-tree hook (`globalThis.__strixDebugTree()`) is not yet provided by Strix itself — when it lands, the adapter picks it up transparently.

Wired custom DAP requests + events:

| Kind | Name | Purpose |
|---|---|---|
| Event | `sova-reactive-change` | Every `set<Field>` on any `@reactive` field fires this with `{ side, owner, field, oldVal, newVal }`. |
| Request | `sovaReactiveFields` | Returns the sidecar's full `@reactive` catalogue as `{ fields: [{owner, field, setter, observer}, ...] }`. |
| Request | `sovaComposableTree` | Evaluates `globalThis.__strixDebugTree()` in the browser; returns `{ installed, tree }`. Backend answers with `installed:false, reason:"composable tree is a frontend concern"`. |

Runtime + adapter plumbing:

- `internal/codegen/javascript/emitter_stmts.go` — every generated reactive setter appends an optional-hook block that calls `globalThis.__sovaDebugReactiveChange(className, fieldName, __old, v, this)` when set. Zero cost when the debugger isn't attached.
- `internal/debug/browser` — new methods `EvaluateGlobal`, `AddBinding`, `OnBindingCalled`; fake grows `EvaluateGlobalOverride` and `TriggerBindingCalled`; rod side wires `Runtime.addBinding` + `Runtime.bindingCalled`.
- `internal/debug/adapter/frontend/adapter.go` — `installReactiveHook` on launch registers the `__sovaDebugReactiveBinding` and plants the JS shim that pipes every setter firing through it; `onReactiveBinding` decodes payload + emits `sova-reactive-change`.
- `internal/debug/mapping/mapping.go` — `Mapper.ReactiveFields()` lifts the sidecar's `Reactive` list into the target-agnostic shape adapters consume; both `JSMapper` and `GoMapper` implement it identically.
- `internal/debug/adapter/backend/adapter.go` — `maybeAnswerLocally` intercepts Sova-specific requests before the dlv forward so the mux's broadcast+first-success routing always sees a well-formed response from both sides.



DAP has a concept of "variable presentation hints" that IDEs use for custom views.

- Reactive fields expose an `observe*` hook; the frontend adapter installs an observer on every reactive field when the debugger connects, and emits `variableChanged(sym, old, new)` DAP events. IDE renders as breakpoints of shape "break when `session.currentCharacter` mutates".
- Composable tree: on `Debugger.paused`, ask the strix runtime (via a hidden global installed only in debug builds) for `__strixDebugTree()` — returns the mounted Composable tree. Present as a top-level `Composable Tree` scope in the DAP `scopes` response.

Deliverable: **reactivity is first-class in the debugger, not something you have to reason about from JS internals.**

### Phase 7 — REPL, testing, polish (~2 weeks) — DONE (MVP)

Delivered on the `debugger` branch across three milestones (M-A `sova debug repl`, M-B hover/conditional-BP capabilities + silent hover eval, M-C docs). The deferred items — `sova test --debug`, inline value hints, testsuite/debugger-demo — are called out below with pointers.

**M-A `sova debug repl`.** Interactive stdin loop that opens Chromium, waits for pauses, evaluates Sova expressions at the top paused frame (or globally when not paused). Same identifier demangling the DAP evaluate path uses (`mapping.JSMapper.FindMangled`). Commands: `.help`, `.pause`, `.continue`, `.frame`, `.quit`. Ships as `internal/cli/debug_repl.go`; unit tests cover the rewrite + render + state-transition primitives.

**M-B DAP capabilities polish.** `initialize` response now advertises `SupportsEvaluateForHovers`, `SupportsConditionalBreakpoints`, `SupportsClipboardContext` — the IDE features backed by the adapter's existing surface. Evaluate handler treats `context='hover'` as silent-on-failure so hover-eval doesn't spam the debug console.

**M-C Docs.** New [`docs/debugging.md`](docs/debugging.md) covers the whole surface — quick start, VS Code integration, thread namespacing, wire correlation, reactive-field observation, composable-tree, REPL, diagnostic tooling, package layout, and the still-open items (see below).

### Deferred / open

Kept out of Phase 7 to keep the milestone honest — meaningful in their own right, best done as focused follow-ups:

- **`sova test --debug`** — auto-pause the test runner at failures with the adapter attached. Wants tighter integration with `internal/passes` test discovery; not blocking any Phase 0–6 feature.
- **Composable-tree Strix hook.** The debugger surface (`sovaComposableTree` DAP request) is shipped; Strix has to expose `globalThis.__strixDebugTree()` for the tree to populate.
- **Break-on-reactive-mutation UI.** The `sova-reactive-change` event stream is live (Phase 6 M-A); wiring it into the VS Code extension as a checkbox in the reactive-field list is UI work.
- **`testsuite/debugger-demo/`** — an example project that exercises Phases 0–6 as a single-command smoke. Would double as a screencast harness.
- **Step into wire call** (Phase 5.4) — kept out of the Phase 5 MVP as fragile (async-stack semantics across the boundary). Still open.



- `sova debug repl` — attach to a running debug session, evaluate Sova expressions interactively. Uses the same expression evaluator from 2.4 but as a stdin loop, not DAP.
- `sova test --debug` — run the testsuite pausing at failures.
- Inline value hints in VS Code (DAP `inlineValueHint` request).
- Docs (`_ Sova Docs⁄Concepts/Debugging.md`).
- Example project (`testsuite/debugger-demo/`) demonstrating all Phase 0–6 features. Also serves as the smoke-test harness.

## Risks (honest)

**Serious — could kill features:**

1. **Async / await stacks across the wire boundary.** JS Promises and Go goroutines have incompatible logical-stack models. "Step Into Wire Call" (5.4) might have to become "Show Correlated Server Stack" — same info, different UX.
2. **Optimised Go emit.** Go inlines, dead-code-eliminates, reorders. DWARF loses precision. Fix: `//go:noinline` on every Sova top-level function when `--with-debug-info` is set. Costs performance in debug builds, that's fine.
3. **esbuild + source-map chaining.** esbuild rewrites source maps during bundling. If its rewrite is lossy for our positions, DevTools shows wrong lines. Verify early in Phase 0 by round-tripping through esbuild.

**Medium — annoying but solvable:**

4. **Reactive-field setter emit inserts extra statements.** Debugger must skip them, not show them as Sova source lines. Handle via the compiler-generated-statement marker from Phase 1.2.
5. **Extern bindings have no Sova source.** Mark as external in the sidecar; adapters show them as `<extern>`, not garbage.
6. **Delve version drift.** DAP surface can change between Delve versions. Pinned version + auto-install (Phase 3.2) contains the blast radius.

**Small — obvious once you write the code:**

7. **LSP integration for breakpoint markers.** The existing LSP server needs to expose debugger state to editors that render inline. Additive; not blocking.
8. **Multiple concurrent debug sessions.** Unlikely early, but two developers debugging the same running server needs thought. Punt to Phase 7+.
9. **Windows path separators everywhere.** Source Map and DWARF paths are forward-slash by convention; Sova on Windows must normalise.

## Deliverable checkpoints

Each is independently valuable — even without the ones after.

| Checkpoint | Status | What works | Value if released alone |
|---|---|---|---|
| 0.4 | ✅ done | Debug info emitted, sidecar exists, source map covers `names` | Someone else could write a debugger against this |
| 1.3 | ✅ done | Backend debuggable with Delve + Go extension | Backend debugging works today, no Sova debugger required |
| 2.5 | ✅ done | Frontend debuggable via `sova debug frontend` in VS Code | Frontend developers can breakpoint-and-step in Sova sources |
| 3.5 | ✅ done | Backend debuggable via `sova debug backend` too | Symmetry; DAP UX on both sides |
| 4 | ✅ done | `sova debug` — unified | The advertised experience |
| 5 | ✅ done | Wire correlation | Sova USP |
| 6 | ✅ done | Reactive + composable | Beyond stdlib debugger UX |
| 7 | ✅ done (MVP) | REPL, hover eval, docs; `sova test --debug` + example project deferred | Ship-ready |

## Suggested branch layout

Long-lived feature branch `debugger` off `main`. Sub-branches merged into `debugger` per phase:

- `debugger/phase-0-sidecar`
- `debugger/phase-1-line-pragmas`
- `debugger/phase-2-frontend-dap`
- …

`main` gets Phase 0 (sidecar + source map hardening) and Phase 1 (line pragmas) early — those are non-invasive and unlock third parties. Phases 2+ stay on the branch until Phase 4 lands together.

## Open questions to answer during Phase 0

- Do we ship a Sova-specific VS Code extension, or piggy-back on a generic DAP-consumer extension the user configures manually? (Answer influences distribution.)
- Should the sidecar be inline in the source map's `x_sova_debug` extension field, or a separate file? (Inline: simpler distribution. Separate: cleaner, no Source Map v3 spec violation risk.)
- Test-debugger UX: rerun a failing `sova test` in a paused state? Or attach to a live suite that pauses on next failure?

## Non-goals for this plan

- **Post-mortem debugging** of crashed processes (core dumps). Out of scope until we've written the live one.
- **Reverse debugging** (rr-style). Way beyond scope.
- **Profiling / tracing**. Different tooling category; may share the sidecar format.
- **Remote debugging** (browser on iOS device via network CDP). Interesting later; not MVP.
