# Codex CLI Integration for AgentTrack

[Codex CLI](https://github.com/openai/codex) is OpenAI's terminal coding agent.

## Setup

Codex CLI is tracked by AgentTrack's **background watcher**, which reads Codex's session rollouts in `~/.codex/sessions/`:

```bash
atrack autostart install
```

Each turn is logged with the prompt, a short answer summary, the model and **that turn's** billed usage: Codex records a running session total (`total_token_usage`), and AgentTrack logs the difference for each turn. Cached input is logged separately as cache tokens. Turns without usage data are logged with an estimate and marked as estimated.

## Do not add a logging rule

With the watcher running, an `AGENTS.md` instruction to run `atrack auto` would log every turn twice. If you added one, remove it.
