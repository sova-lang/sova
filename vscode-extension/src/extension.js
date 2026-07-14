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

    context.subscriptions.push(
        vscode.debug.registerDebugConfigurationProvider('sova-frontend', frontendProvider),
        vscode.debug.registerDebugConfigurationProvider('sova', unifiedProvider),
    );
}

function deactivate() {}

module.exports = { activate, deactivate };
