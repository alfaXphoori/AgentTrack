# GitHub Copilot Integration for AgentTrack

## Copilot Chat in VS Code

Tracked by AgentTrack's **background watcher**, which reads VS Code's chat session files (`workspaceStorage`):

```bash
atrack autostart install
```

## Copilot CLI (`copilot`) and `gh copilot`

- The **watcher** reads Copilot CLI sessions in `~/.copilot/session-state/`.
- On macOS and Linux, `atrack autostart install` also adds **shell hooks** to your shell profile (`.bashrc`, `.zshrc`, …) between `# >>> AgentTrack Shell Hooks >>>` markers. They route `copilot …` and `gh copilot …` through `atrack run`, which records the duration and output of the run:

```bash
copilot() {
  'atrack' run --model copilot-cli -- copilot "$@"
}
```

Your arguments are passed to Copilot unchanged and are never evaluated by a shell, so a prompt containing `$(...)` or backticks is safe. The exit code of `copilot` is preserved.

Load the hooks in an open terminal with `source ~/.bashrc` (or `~/.zshrc`). Hooks written by older versions are replaced automatically the next time the AgentTrack service starts.

## Manual logging

```bash
atrack auto 'How to list files?' 'Use ls -la' 'gh-copilot' 0 0
```
