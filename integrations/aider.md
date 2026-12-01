# Aider Integration for AgentTrack

[Aider](https://aider.chat) is an AI pair-programming tool for the terminal.

## Setup

Aider is tracked by AgentTrack's **background watcher**, which reads the `.aider.chat.history.md` file Aider keeps in each project:

```bash
atrack autostart install
```

The watcher checks the projects AgentTrack already knows about (directories that appear in your logs) every few seconds. A project you have never used with AgentTrack before is picked up after its first logged entry, for example `atrack log "start"` run inside that project.

## Do not change `.aider.conf.yml`

Older AgentTrack versions wrote a `message:` key into `~/.aider.conf.yml`. In Aider that option sends the message and **exits**, so Aider stopped working interactively. Current `atrack init` no longer touches Aider. If an older version did, run:

```bash
atrack uninstall-rules
```

and delete the AgentTrack `message:` block from `~/.aider.conf.yml` (the command tells you when it has to be done by hand).
