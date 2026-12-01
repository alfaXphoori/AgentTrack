# Claude Code Integration for AgentTrack

[Claude Code](https://docs.anthropic.com/en/docs/claude-code) is Anthropic's CLI coding assistant.

## Setup

Claude Code is tracked by AgentTrack's **background watcher**. It reads Claude Code's own session transcripts in `~/.claude/projects/`, so nothing has to be configured inside Claude Code and no tokens are spent on logging.

```bash
atrack autostart install
```

Each completed turn is logged as an `AutoLog` entry with the prompt, a short answer summary, the model and the token counts from the transcript. Sessions that already existed when the watcher first started are skipped (run `atrack prime` to skip existing history again later).

## Do not add a logging rule

Older AgentTrack versions also put an "run `atrack auto` after every reply" instruction into Claude Code (`atrack init`, or a `CLAUDE.md` rule). With the watcher running that logs every turn twice. Current `atrack init` no longer configures Claude Code; if an older version did, remove it with:

```bash
atrack uninstall-rules && atrack init
```

If you added an AgentTrack rule to a `CLAUDE.md` yourself, delete it.
