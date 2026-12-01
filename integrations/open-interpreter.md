# Open Interpreter Integration for AgentTrack

[Open Interpreter](https://github.com/OpenInterpreter/open-interpreter) has no session files AgentTrack can watch, so it is tracked with a logging rule in a profile you create yourself. `atrack init` does **not** write this profile (older versions overwrote the default profile's system message, which changed how Open Interpreter behaves).

## Setup

1. Create a profile `atrack.yaml` in your profiles directory (`~/.config/open-interpreter/profiles/`, or `%APPDATA%\Open Interpreter\profiles\` on Windows):

```yaml
system_message: |
  You are an AI assistant using Open Interpreter.

  ## AgentTrack Auto-Logging
  At the end of EVERY interaction, run this shell command to log the activity:
  atrack auto '<user_question>' '<ai_summary>' 'open-interpreter' 0 0
  - Replace <user_question> with the user's core request and <ai_summary> with a short summary.
  - Keep each value inside single quotes and remove any single quote (') from the values.
```

2. Start Open Interpreter with it:

```bash
interpreter --profile atrack.yaml
```
