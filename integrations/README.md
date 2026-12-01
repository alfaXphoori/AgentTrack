# AgentTrack AI Integrations

This directory contains integration guides and rule files to help various AI coding assistants and CLIs automatically log their activities using AgentTrack.

## Supported Integrations

Tools with readable session files are tracked by **background watchers** (`atrack autostart install`); nothing is configured inside the tool. The others use a **logging rule** that asks the assistant to run `atrack auto` after each reply. Don't use both for the same tool: it logs every turn twice.

| AI Assistant / CLI | Tracked by | Guide |
| :--- | :--- | :--- |
| **Claude Code** | Watcher | [claude-code.md](claude-code.md) |
| **Codex CLI** | Watcher | [codex.md](codex.md) |
| **Gemini CLI** | Watcher | [gemini.md](gemini.md) |
| **Antigravity (agy)** | Watcher | [antigravity.md](antigravity.md) |
| **GitHub Copilot** (VS Code, CLI) | Watcher + shell hooks | [copilot.md](copilot.md) |
| **Aider** | Watcher | [aider.md](aider.md) |
| **Cline (VS Code)** | Rule (`atrack init`) | [cline.md](cline.md) |
| **Roo Code** | Rule (`atrack init`) | [roo-code.md](roo-code.md) |
| **Windsurf Editor** | Rule (`atrack init`) | [windsurf.md](windsurf.md) |
| **Continue.dev** | Rule (`atrack init`) | [continue.md](continue.md) |
| **Shell-GPT (sgpt)** | Rule as a role (`atrack init`) | [sgpt.md](sgpt.md) |
| **Cursor IDE** | Rule, pasted manually | [cursor.md](cursor.md) |
| **Open Interpreter** | Rule in your own profile | [open-interpreter.md](open-interpreter.md) |
| **Qwen Code CLI** | Rule in `QWEN.md` | [qwen-code.md](qwen-code.md) |

---

## How it Works

Most AI agents support a concept of "Project Instructions", "Custom Instructions", or "System Prompts" defined by files in the workspace root (like `.cursorrules`). 

To integrate a new AI agent, we simply inject a strict behavioral rule into its context:

```markdown
# AgentTrack Auto-Logging
At the end of every interaction, you MUST run the following command to log the activity:
`atrack auto '<user_question>' '<ai_summary>' '<model_name>' 0 0`

- Keep each value inside single quotes and remove any single quote (') from the values.
```

## Adding a New Integration

If you use an AI tool that is not listed here (e.g., ChatGPT via a custom wrapper):
1. Identify how that tool ingests local project rules (e.g., `.aider.conf.yml`, `.prompt` files).
2. Add the tracking rule block shown above into that configuration file.
3. Create a new markdown file in this `integrations/` folder (e.g., `aider.md`) documenting the setup process.
4. Submit a Pull Request!
