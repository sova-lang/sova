const vscode = require('vscode');

function activate(context) {
    const frontendProvider = {
        resolveDebugConfiguration(folder, config) {
            if (!config.type && !config.request && !config.name) {
                const editor = vscode.window.activeTextEditor;
                if (editor && editor.document.languageId === 'sova') {
                    config.type = 'sova-frontend';
                    config.request = 'launch';
                    config.name = 'Debug Sova frontend';
                    config.url = 'http://localhost:8080/';
                    config.projectRoot = folder ? folder.uri.fsPath : '${workspaceFolder}';
                }
            }

            if (!config.url) {
                return vscode.window
                    .showInformationMessage('Sova frontend launch: "url" is required.')
                    .then(() => undefined);
            }

            if (folder && !config.projectRoot) {
                config.projectRoot = folder.uri.fsPath;
            }

            if (!config.cwd && folder) {
                config.cwd = folder.uri.fsPath;
            }

            return config;
        },
    };

    const unifiedProvider = {
        resolveDebugConfiguration(folder, config) {
            if (folder) {
                if (config.frontend && !config.frontend.projectRoot) {
                    config.frontend.projectRoot = folder.uri.fsPath;
                }

                if (!config.cwd) {
                    config.cwd = folder.uri.fsPath;
                }
            }

            if (!config.frontend && !config.backend) {
                return vscode.window
                    .showInformationMessage('Sova launch: at least one of "frontend" or "backend" is required.')
                    .then(() => undefined);
            }

            return config;
        },
    };

    const reactivePanel = new ReactivePanelProvider(context.extensionUri);

    context.subscriptions.push(
        vscode.debug.registerDebugConfigurationProvider('sova-frontend', frontendProvider),
        vscode.debug.registerDebugConfigurationProvider('sova', unifiedProvider),
        vscode.window.registerWebviewViewProvider('sova.reactivePanel', reactivePanel),
        vscode.debug.onDidStartDebugSession(session => reactivePanel.onSessionStart(session)),
        vscode.debug.onDidTerminateDebugSession(session => reactivePanel.onSessionEnd(session)),
        vscode.debug.onDidReceiveDebugSessionCustomEvent(evt => reactivePanel.onCustomEvent(evt)),
    );
}

function deactivate() {}

class ReactivePanelProvider {
    constructor(_extensionUri) {
        this.view = null;
        this.activeSession = null;
        this.fields = [];
        this.changes = [];
    }

    resolveWebviewView(view) {
        this.view = view;
        view.webview.options = { enableScripts: true };
        view.webview.html = this.render();
        view.onDidDispose(() => { this.view = null; });

        view.webview.onDidReceiveMessage((msg) => {
            if (msg && msg.type === 'refresh' && this.activeSession) {
                this.requestFields(this.activeSession);
            } else if (msg && msg.type === 'clear') {
                this.changes = [];
                this.push();
            }
        });

        this.push();
    }

    onSessionStart(session) {
        if (!isSovaDebugSession(session)) return;
        this.activeSession = session;
        this.fields = [];
        this.changes = [];
        this.push();
        this.requestFields(session);
    }

    onSessionEnd(session) {
        if (this.activeSession && this.activeSession.id === session.id) {
            this.activeSession = null;
            this.push();
        }
    }

    onCustomEvent(evt) {
        if (!evt || !evt.session || !isSovaDebugSession(evt.session)) return;

        if (evt.event === 'sova-reactive-change') {
            const b = evt.body || {};
            this.changes.unshift({
                time: new Date().toLocaleTimeString(),
                side: b.side || '?',
                owner: b.owner || '?',
                field: b.field || '?',
                oldVal: stringify(b.oldVal),
                newVal: stringify(b.newVal),
            });
            if (this.changes.length > 200) this.changes.length = 200;
            this.push();
        }
    }

    async requestFields(session) {
        try {
            const resp = await session.customRequest('sovaReactiveFields', {});
            if (resp && Array.isArray(resp.fields)) {
                this.fields = resp.fields;
                this.push();
            }
        } catch (_) {
            // Session dropped or adapter doesn't implement it — leave list empty.
        }
    }

    push() {
        if (!this.view) return;
        this.view.webview.postMessage({
            type: 'state',
            active: !!this.activeSession,
            fields: this.fields,
            changes: this.changes,
        });
    }

    render() {
        return `<!doctype html><html><head><meta charset="utf-8"><style>
            body { font-family: var(--vscode-font-family); font-size: 12px; padding: 6px; margin: 0; color: var(--vscode-foreground); }
            h3 { margin: 8px 0 4px; font-size: 11px; text-transform: uppercase; opacity: 0.7; }
            .status { padding: 4px 6px; margin-bottom: 6px; border-radius: 3px; }
            .status.on { background: var(--vscode-testing-iconPassed); color: var(--vscode-editor-background); }
            .status.off { background: var(--vscode-testing-iconSkipped); color: var(--vscode-editor-background); opacity: 0.6; }
            table { width: 100%; border-collapse: collapse; }
            td { padding: 2px 4px; border-bottom: 1px solid var(--vscode-panel-border); vertical-align: top; }
            .owner { color: var(--vscode-symbolIcon-classForeground); font-weight: 600; }
            .field { color: var(--vscode-symbolIcon-fieldForeground); }
            .side { font-size: 10px; opacity: 0.7; margin-right: 4px; }
            .time { font-size: 10px; opacity: 0.5; }
            .arrow { opacity: 0.5; padding: 0 4px; }
            .val { font-family: var(--vscode-editor-font-family); font-size: 11px; word-break: break-all; }
            .old { opacity: 0.6; }
            .new { color: var(--vscode-charts-blue); }
            .actions { display: flex; gap: 4px; margin: 6px 0; }
            button { background: var(--vscode-button-background); color: var(--vscode-button-foreground); border: 1px solid var(--vscode-button-border); padding: 2px 8px; cursor: pointer; font-family: inherit; font-size: 11px; border-radius: 2px; }
            button:hover { background: var(--vscode-button-hoverBackground); }
            .empty { opacity: 0.5; font-style: italic; padding: 8px 4px; }
        </style></head><body>
        <div id="status" class="status off">no active Sova debug session</div>
        <div class="actions">
            <button id="refresh">Refresh fields</button>
            <button id="clear">Clear changes</button>
        </div>
        <h3>Reactive fields</h3>
        <div id="fields"><div class="empty">(none)</div></div>
        <h3>Live changes</h3>
        <div id="changes"><div class="empty">(no changes yet)</div></div>
        <script>
        const vscode = acquireVsCodeApi();
        window.addEventListener('message', (e) => {
            const m = e.data || {};
            if (m.type !== 'state') return;
            const s = document.getElementById('status');
            s.className = 'status ' + (m.active ? 'on' : 'off');
            s.textContent = m.active ? 'attached' : 'no active Sova debug session';
            const fEl = document.getElementById('fields');
            if (!m.fields || !m.fields.length) {
                fEl.innerHTML = '<div class="empty">(none)</div>';
            } else {
                fEl.innerHTML = '<table>' + m.fields.map(f =>
                    '<tr><td><span class="owner">' + esc(f.owner || '') + '</span>.<span class="field">' + esc(f.field || '') + '</span></td></tr>'
                ).join('') + '</table>';
            }
            const cEl = document.getElementById('changes');
            if (!m.changes || !m.changes.length) {
                cEl.innerHTML = '<div class="empty">(no changes yet)</div>';
            } else {
                cEl.innerHTML = '<table>' + m.changes.map(c =>
                    '<tr><td>' +
                    '<span class="time">' + esc(c.time) + '</span> ' +
                    '<span class="side">[' + esc(c.side) + ']</span>' +
                    '<span class="owner">' + esc(c.owner) + '</span>.<span class="field">' + esc(c.field) + '</span>' +
                    '<div class="val"><span class="old">' + esc(c.oldVal) + '</span><span class="arrow">→</span><span class="new">' + esc(c.newVal) + '</span></div>' +
                    '</td></tr>'
                ).join('') + '</table>';
            }
        });
        document.getElementById('refresh').addEventListener('click', () => vscode.postMessage({ type: 'refresh' }));
        document.getElementById('clear').addEventListener('click', () => vscode.postMessage({ type: 'clear' }));
        function esc(s) { return String(s == null ? '' : s).replace(/[&<>"']/g, (c) => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c])); }
        </script>
        </body></html>`;
    }
}

function isSovaDebugSession(session) {
    if (!session || !session.type) return false;
    return session.type === 'sova' || session.type === 'sova-frontend' || session.type === 'sova-backend';
}

function stringify(v) {
    if (v == null) return String(v);
    if (typeof v === 'object') {
        try { return JSON.stringify(v); } catch (_) { return String(v); }
    }
    return String(v);
}

module.exports = { activate, deactivate };
