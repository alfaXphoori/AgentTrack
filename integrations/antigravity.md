# 🚀 Antigravity (agy) Integration

Antigravity is tracked by AgentTrack's **background watcher**, which reads its transcripts in `~/.gemini/antigravity-cli/brain/<session>/.system_generated/logs/transcript.jsonl`:

```bash
atrack autostart install
```

> The service starts the Gemini/Antigravity watcher only when `~/.gemini/tmp` exists. If you use Antigravity without Gemini CLI, create that directory once (`mkdir -p ~/.gemini/tmp`).

## Real billed tokens (optional)

Antigravity's transcript contains no token counts, so by default AgentTrack logs an estimate (marked as estimated). Antigravity reports the real per-request usage only to its `statusLine` hook. If your status line command also appends each JSON payload it receives to a file, AgentTrack picks the real numbers up from there:

- File: `$ATRACK_AGY_HOOK_LOG`, default `~/agy_statusline_capture.jsonl`
- Entries using it are tagged `billed:statusline-hook`.

The capture has no timestamps, so AgentTrack attributes the usage that appeared since the last logged turn to the newest turn. Summed over a session the numbers match Antigravity's own totals; if several turns are logged at once, the earlier ones show 0 and the tag `billed:in-later-turn`.

## Do not add a logging rule

Older versions of `atrack init` wrote a skill file to `~/.gemini/config/skills/AgentTrack.md`. With the watcher that logs every turn twice; current versions no longer write it. Remove an old one with `atrack uninstall-rules && atrack init`.
