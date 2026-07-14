# Sova Debugger — VS Code Extension

A thin shell around the `sova debug frontend` DAP adapter that ships with
the Sova compiler. Sets up VS Code so F5 on a Sova project attaches to a
running dev server and shows Sova source at breakpoints, Sova values in
the Variables panel, and Sova identifiers in the Watch panel.

## Requirements

- The `sova` binary must be on your `$PATH`. The extension launches
  `sova debug frontend` as a child process and speaks DAP over its stdio.
- A running Sova dev server (`sova dev`) or a `sova build`ed app served
  somewhere reachable from the machine VS Code is running on.
- Chromium or Chrome. The extension launches a fresh instance per debug
  session; auto-discovered via `PATH`.

## Quickstart

1. `sova dev` in one terminal.
2. Open the project in VS Code.
3. Press F5. Pick "Sova: Debug Frontend" if prompted.
4. Set a breakpoint in any `.sova` file — it lands in Chromium at the
   compiled JS position, but the stack, variables, and watches all read
   in Sova.

## `launch.json`

The extension's `initialConfigurations` contribution pre-fills something
like:

```json
{
    "type": "sova-frontend",
    "request": "launch",
    "name": "Debug Sova frontend",
    "url": "http://localhost:8080/",
    "projectRoot": "${workspaceFolder}"
}
```

### Configuration

| Field | Purpose |
| --- | --- |
| `url` | Where the running app can be reached. Required. |
| `projectRoot` | Sova project root; used to locate `output.js.map` and `output.js.sova-debug.json` under `.output/`. Defaults to the workspace folder. |
| `sourceMap` | Explicit source-map path. Overrides `projectRoot`'s default. |
| `sidecar` | Explicit sidecar path. Overrides `projectRoot`'s default. |
| `headless` | Boolean, defaults to `true`. Set `false` to see the Chromium window. |
| `cwd` | Working directory for the `sova debug frontend` process. Defaults to workspace folder. |

## Packaging

```bash
cd vscode-extension
npx vsce package
```

produces `sova-debugger-<version>.vsix`. Install via
`code --install-extension sova-debugger-<version>.vsix`.

## What's actually wired

The adapter ships every DAP command an interactive session needs:
`initialize`, `launch`, `setBreakpoints`, `configurationDone`, `threads`,
`stackTrace`, `scopes`, `variables`, `evaluate`, `continue`, `next`,
`stepIn`, `stepOut`, `pause`, `disconnect`. See
[`PLAN-debugger.md`](../PLAN-debugger.md) for the Phase 2 details.
