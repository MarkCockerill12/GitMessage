# GitMessage Monorepo

AI-powered Git commit messages and Pull Request descriptions using Hugging Face's Qwen 2.5 Coder 3B (LoRA).

## Repository Structure

- `extension/`: VS Code extension (TypeScript).
- `webhook/`: GitHub App Webhook server (Golang).

---

## 🚀 VS Code Extension (`/extension`)

Adds a ✨ button and keyboard shortcuts to generate commit messages instantly.

### Features
- **Smart Discovery**: Automatically detects the active repository or lets you pick.
- **Keyboard Shortcut**: `Alt+Shift+G` (Windows) / `Cmd+Shift+G` (Mac).
- **Context Menu**: Right-click staged files to generate a message specifically for them.
- **Circuit Breaker**: Skips lockfiles and large diffs using semantic filtering.
- **Forks Support**: Compatible with VS Code, VSCodium, Cursor, etc.

### Setup
1. `cd extension`
2. `npm install`
3. Press `F5` in VS Code to debug/sideload.
4. Configure `GitMessage: Huggingface Token` in VS Code settings.

---

## 🌐 GitHub Webhook Server (`/webhook`)

High-performance Go server to update PR titles and descriptions, hosted on Render.

### Features
- **Render Ready**: Includes `render.yaml` for one-click deployment.
- **Graceful Shutdown**: Handles SIGTERM for zero-downtime updates.
- **Concurrent Processing**: Parallel summarization using Goroutines.
- **Health Checks**: `/health` endpoint for monitoring.

### Deployment (Render)
1. Fork this repository.
2. Connect your GitHub account to [Render](https://render.com).
3. Create a **New > Blueprint** and select this repo.
4. Set the following environment variables:
   - `GITHUB_TOKEN`: Classic token or Github App PAT with PR write access.
   - `GITHUB_WEBHOOK_SECRET`: Secure secret shared with GitHub Webhook settings.
   - `HUGGINGFACE_TOKEN`: Your Hugging Face API Inference token.

---

## 🛡️ The Circuit Breaker & Logic

Both components use a 15,000-character circuit breaker. If the diff is too large, the AI receives a list of changed filenames instead of the raw diff, ensuring the model's context window isn't overwhelmed.

Powered by [Hypernova823/GitMessage](https://api-inference.huggingface.co/models/Hypernova823/GitMessage).

