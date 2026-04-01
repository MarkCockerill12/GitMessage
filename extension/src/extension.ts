import * as vscode from 'vscode';
import { GitExtension, Repository } from './git';

const HF_API_URL = "https://api-inference.huggingface.co/models/Hypernova823/GitMessage";
const CHAR_LIMIT = 15000;
const CHUNK_SIZE = 2000;

export function activate(context: vscode.ExtensionContext) {
    let disposable = vscode.commands.registerCommand('gitmessage.generate', async (uri: any) => {
        const gitExtension = vscode.extensions.getExtension<GitExtension>('vscode.git')?.exports;
        if (!gitExtension) {
            vscode.window.showErrorMessage('❌ Git integration not found. Is it disabled?');
            return;
        }

        const api = gitExtension.getAPI(1);
        let repo: Repository | undefined;

        // 1. Smart Repository Discovery
        if (uri?.rootUri) {
            // Context menu from SCM title or resource
            repo = api.repositories.find(r => r.rootUri.toString() === uri.rootUri.toString());
        }

        if (!repo) {
            if (api.repositories.length === 0) {
                vscode.window.showErrorMessage('❌ No Git repository found in the current workspace.');
                return;
            }
            if (api.repositories.length === 1) {
                repo = api.repositories[0];
            } else {
                // Multiple repos: Let the user choose
                const items = api.repositories.map(r => ({
                    label: vscode.workspace.name || 'Repository',
                    description: vscode.workspace.asRelativePath(r.rootUri),
                    repo: r
                }));
                const selection = await vscode.window.showQuickPick(items, {
                    placeHolder: 'Select a repository to generate a commit message for'
                });
                if (!selection) {return;}
                repo = selection.repo;
            }
        }

        if (!repo) {return;}
        const currentRepo = repo; // For closure

        const hfToken = vscode.workspace.getConfiguration('gitmessage').get<string>('huggingfaceToken');
        if (!hfToken) {
            const configure = 'Configure...';
            const result = await vscode.window.showErrorMessage('Hugging Face Token not configured', configure);
            if (result === configure) {
                vscode.commands.executeCommand('workbench.action.openSettings', 'gitmessage.huggingfaceToken');
            }
            return;
        }

        await vscode.window.withProgress({
            location: vscode.ProgressLocation.SourceControl,
            title: "Analyzing changes...",
            cancellable: true
        }, async (progress, token) => {
            try {
                // 1. Read Staged Files
                const stagedChanges = currentRepo.state.indexChanges;
                if (stagedChanges.length === 0) {
                    vscode.window.showErrorMessage('⚠️ No staged changes found. Please stage your files first.');
                    return;
                }

                // 2. Circuit Breaker & Filter
                let diffText = "";
                const changedFiles: string[] = [];

                for (const change of stagedChanges) {
                    if (token.isCancellationRequested) {return;}
                    const path = change.uri.path;

                    // Filter garbage (lockfiles, binaries, minis)
                    if (/(package-lock\.json|yarn\.lock|\.svg|\.min\.js|\.bin)$/i.test(path)) {
                        continue;
                    }

                    changedFiles.push(path);
                    const diff = await currentRepo.diffIndexWithHEAD(path);
                    diffText += diff || "";
                }

                let finalInput = diffText;
                let useFilenamesOnly = false;

                if (diffText.length > CHAR_LIMIT) {
                    useFilenamesOnly = true;
                    finalInput = "Changed files:\n" + changedFiles.join("\n");
                }

                // 3. Semantic Chunking (split at diff --git)
                const chunks: string[] = [];
                if (useFilenamesOnly) {
                    chunks.push(finalInput);
                } else {
                    const diffParts = diffText.split(/^diff --git/m);
                    let currentChunk = "";

                    for (const part of diffParts) {
                        if (token.isCancellationRequested) {return;}
                        if (!part.trim()) {continue;}
                        const partWithPrefix = "diff --git" + part;
                        
                        if ((currentChunk.length + partWithPrefix.length) > CHUNK_SIZE && currentChunk.length > 0) {
                            chunks.push(currentChunk);
                            currentChunk = partWithPrefix;
                        } else {
                            currentChunk += partWithPrefix;
                        }
                    }
                    if (currentChunk) {chunks.push(currentChunk);}
                }

                // 4. API Pipeline (Map)
                progress.report({ message: "Summarizing changes..." });
                const summaries: string[] = [];

                for (const chunk of chunks) {
                    if (token.isCancellationRequested) {return;}
                    const summary = await callHF(hfToken, `Summarize the following git diff in bullet points:\n\n${chunk}`);
                    summaries.push(summary);
                }

                // 5. API Pipeline (Reduce)
                progress.report({ message: "Reducing summaries..." });
                const combinedBullets = summaries.join("\n");
                const finalMessage = await callHF(hfToken, `Based on these bullet points, write a single, imperative Git commit message (e.g., 'feat: update routing'):\n\n${combinedBullets}`);

                // 6. Output
                currentRepo.inputBox.value = finalMessage.trim();
                vscode.window.showInformationMessage('✨ Commit message generated!');
            } catch (err: any) {
                vscode.window.showErrorMessage(`❌ Error: ${err.message}`);
                console.error(err);
            }
        });
    });

    context.subscriptions.push(disposable);
}

async function callHF(token: string, prompt: string): Promise<string> {
    const response = await fetch(HF_API_URL, {
        method: "POST",
        headers: {
            // eslint-disable-next-line @typescript-eslint/naming-convention
            "Authorization": `Bearer ${token}`,
            // eslint-disable-next-line @typescript-eslint/naming-convention
            "Content-Type": "application/json"
        },

        body: JSON.stringify({
            inputs: prompt,
            parameters: {
                // eslint-disable-next-line @typescript-eslint/naming-convention
                max_new_tokens: 40,
                temperature: 0.1,
                // eslint-disable-next-line @typescript-eslint/naming-convention
                repetition_penalty: 1.15
            }
        })
    });


    if (!response.ok) {
        let errorMsg = `HF API error: ${response.status}`;
        try {
            const error = await response.json() as any;
            errorMsg += ` - ${error.error || JSON.stringify(error)}`;
        } catch {
            const text = await response.text();
            errorMsg += ` - ${text}`;
        }
        throw new Error(errorMsg);
    }

    const data: any = await response.json();
    return data[0]?.generated_text || data.generated_text || "";
}

export function deactivate() {
    // Clean up resources if needed
}


