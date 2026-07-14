# Sova Debugger — VS Code Extension

A thin shell around the Sova debug adapters shipped with the compiler.
Sets up VS Code so F5 on a Sova project either attaches to one side
(browser or Go) or spans both sides in a single debug session.

## Requirements

- The `sova` binary on `$PATH`. The extension launches `sova debug*` as
  a child process and speaks DAP over its stdio.
- Chromium/Chrome (for the frontend side; auto-discovered via `PATH`).
- Delve (for the backend side; auto-installed on first use via
  `--auto-install-dlv`, or run `go install github.com/go-delve/delve/cmd/dlv@latest`).

## Quickstart

Three configurations ship out of the box. Pick the one that matches
your workflow:

### Unified (recommended)

```json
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
```

One F5 opens a single debug session that sees Sova breakpoints on both
sides. Backend goroutines appear as threads prefixed `backend:`; the
browser side appears as `frontend: Frontend`.

### Frontend only

```json
{
    "type": "sova-frontend",
    "request": "launch",
    "name": "Debug Sova frontend",
    "url": "http://localhost:8080/",
    "projectRoot": "${workspaceFolder}"
}
```

Only the browser side. Nothing spawns for the Go binary.

### Backend only

Point your IDE at `sova debug backend` manually — the extension doesn't
contribute a launch config for the backend-only path since the Go
extension already covers that case if the user prefers it.

## Configuration reference

Fields accepted by the `sova` (unified) launch config:

| Field | Purpose |
| --- | --- |
| `frontend.url` | Where the running app can be reached. Required if `frontend` present. |
| `frontend.projectRoot` | Sova project root. Defaults to the workspace folder. |
| `frontend.sourceMap` | Explicit `output.js.map` path. Overrides the projectRoot default. |
| `frontend.sidecar` | Explicit `output.js.sova-debug.json` path. |
| `frontend.headless` | Chromium headless (default true) or headed. |
| `backend.mode` | `"exec"` (default, pre-built binary) or `"debug"` (dlv builds from source). |
| `backend.program` | Path to binary (mode=exec) or source dir (mode=debug). |
| `backend.stopOnEntry` | Break immediately after launch. |

The individual `sova-frontend` config accepts the same `frontend.*`
fields directly at the top level (no `frontend:` wrapper).

## Reactive Fields view

An activity-bar container `Sova` (debugger icon) opens a webview
that surfaces the debugger's reactive-field surface for the
active session:

- **Reactive fields** — full catalogue pulled via the
  `sovaReactiveFields` custom DAP request when the session
  starts. Refresh button re-queries on demand.
- **Live changes** — every `sova-reactive-change` DAP event
  fired by the frontend adapter appends here, newest first
  (capped at 200). Each entry shows `[side] Owner.field`,
  the old-to-new value transition, and the timestamp.

The view auto-clears between sessions so you never see stale
state from a previous debug run.

## Threads in the IDE

- `frontend: Frontend` — the browser's synthetic single thread.
- `backend: goroutine N` — one entry per Go goroutine, with the id
  bumped by 10000 to keep it disjoint from the frontend's id 1.

Set breakpoints in any `.sova` file; the unified adapter broadcasts
`setBreakpoints` to both sides so whichever child claims the source
puts the breakpoint down.

## Packaging

```bash
cd vscode-extension
npx vsce package
```

produces `sova-debugger-<version>.vsix`. Install via
`code --install-extension sova-debugger-<version>.vsix`.
