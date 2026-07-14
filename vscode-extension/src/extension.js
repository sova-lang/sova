const vscode = require('vscode');

function activate(context) {
    const provider = {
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
                    .showInformationMessage('Sova launch: "url" is required.')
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

    context.subscriptions.push(
        vscode.debug.registerDebugConfigurationProvider('sova-frontend', provider),
    );
}

function deactivate() {}

module.exports = { activate, deactivate };
