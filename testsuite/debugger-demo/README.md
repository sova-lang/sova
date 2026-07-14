# debugger-demo

A tiny multi-side Sova project that exercises every Phase 0–7 feature
of the [Sova debugger](../../docs/debugging.md). Use it as a
sandbox when learning the debugger UX, verifying a fresh install, or
recording a screencast.

## What's inside

Three source files that together touch every debugger surface:

- [`src/backend.sova`](src/backend.sova) — a Go-side package with a
  `Character` type, an in-memory store, and two `wire` handlers
  (`listCharacters`, `saveCharacter`).
- [`src/store.sova`](src/store.sova) — a frontend `CharacterStore`
  with `@reactive loading`, `@reactive lastError`, `@reactive
  selected` fields.
- [`src/main.sova`](src/main.sova) — frontend `refresh()` and
  `saveDemo()` that call the wires and mutate the reactive fields.

## Quick tour

```bash
cd testsuite/debugger-demo
sova build --with-debug-info
sova dev                            # in terminal 1

# in terminal 2:
sova debug                          # unified debugger on stdio
```

The unified session exposes both sides at once. From VS Code with the
Sova extension installed, F5 with the ready-made launch config below
opens Chromium at http://localhost:8080/, attaches to the running Go
binary via Delve, and merges both into a single debug view.

`launch.json`:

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
                "projectRoot": "${workspaceFolder}/testsuite/debugger-demo"
            },
            "backend": {
                "mode": "exec",
                "program": "${workspaceFolder}/testsuite/debugger-demo/dist/output"
            }
        }
    ]
}
```

## What to try

Every scenario below should Just Work — if any of these misbehaves,
the debugger has regressed.

### Phase 1 — Sova breakpoint in the Go binary

1. Set a breakpoint on [`src/backend.sova:20`](src/backend.sova#L20)
   (`saveCharacter`, first line of the loop).
2. From the browser DevTools console:
   ```js
   saveCharacter(1, "Sova", 5).then(console.log)
   ```
3. `sova debug` pauses, the Variables panel shows `id`, `name`,
   `level` in Sova terms.

### Phase 2 — Frontend pause with Sova source

1. Breakpoint on [`src/main.sova:9`](src/main.sova#L9) (inside
   `saveDemo`).
2. Reload the page. Execution pauses at that Sova line.

### Phase 4 — Threads in the unified session

While paused on either side, open the Threads panel:

- `frontend: Frontend` (id 1)
- `backend: goroutine N` (id N + 10000)

### Phase 5 — Wire correlation

1. Breakpoints on both sides of the wire call:
   - [`src/main.sova:11`](src/main.sova#L11) (frontend, before
     `await saveCharacter`).
   - [`src/backend.sova:20`](src/backend.sova#L20) (backend, inside
     the handler).
2. Trigger `saveDemo()` from DevTools.
3. Both sides pause. The debug console shows exactly one line:
   ```
   [wire=<uuid>] frontend paused on thread 1 ↔ backend paused on thread 10007 — one request, two frames
   ```

### Phase 6 — Reactive-field change stream

1. Trigger `refresh()` from DevTools.
2. Watch the debug console for `sova-reactive-change` events on
   `CharacterStore.loading` (true → false) and `CharacterStore.selected`.

### Phase 6 — Reactive-field catalogue

Send a `sovaReactiveFields` DAP request via your IDE extension. The
response body carries entries for `CharacterStore.loading`,
`CharacterStore.lastError`, `CharacterStore.selected`.

### Phase 6 — Composable tree

Send a `sovaComposableTree` request. Currently returns
`installed: true` (Strix's runtime hook is wired) with a tree that
mirrors the mounted components — populates as soon as you introduce
a `Composable` root (this demo is intentionally minimal to keep the
build fast, so you'll see `roots: []` until you extend it).

### Phase 7 — REPL

```bash
sova debug repl --url http://localhost:8080/
```

At a paused frame:

```
sova> store.selected
"Alice"
sova> store.loading
false
```

### Phase 7 — `sova test --debug`

Not exercised by this project (no `.test.sova` files) — see
[`../lang/`](../lang) for tests to try `--debug` against.

## Verifying compiler artefacts

After `sova build --with-debug-info`, four artefacts should exist:

```bash
ls -la .output/output.js .output/output.js.map .output/output.js.sova-debug.json
ls -la .output/output.go .output/output.go.sova-debug.json
grep -c '//line' .output/output.go        # non-zero — Phase 1 pragmas
grep -c 'X-Sova-Wire-Trace' .output/output.js  # 1+ — Phase 5 header
grep -c '__sovaDebugReactiveChange' .output/output.js  # per @reactive setter
```
