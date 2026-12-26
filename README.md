<div align="center">
<img src="assets/Atrack.png" alt="AgentTrack Logo" width="480" />

### ⚡ AI Activity Tracker for the Terminal

[![Version](https://img.shields.io/badge/version-0.18.1-blue?style=for-the-badge)](https://github.com/alfaXphoori/AgentTrack/releases)
[![Go](https://img.shields.io/badge/Go-1.26+-00ADD8?style=for-the-badge&logo=go)](https://go.dev)
[![License](https://img.shields.io/badge/license-Apache%202.0-blue?style=for-the-badge)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Linux%20%7C%20Windows-lightgrey?style=for-the-badge)](#-installation)

Track every AI interaction across **Cursor, Copilot, Gemini CLI, Claude Code, Aider** and more — *automatically*.  
Token counts, costs, summaries, and a full TUI dashboard — all directly in your terminal.

[Installation](#-installation) • [Quick Start](#-quick-start) • [Features](#-features) • [Dashboard](#-dashboard) • [Usage](#-usage) • [Integrations](#-ai-agent-integrations)

</div>

---

## ✨ What's New in v0.18.1
- **Gemini CLI and Antigravity logs now have a project:** they were all shown under "Unknown". New logs get the project folder and git branch. Logs already recorded are not changed.
- **After upgrading with Homebrew, run `atrack autostart install`** so the background watchers use the new version.

## ✨ What's New in v0.18.0
- **A new dashboard:** cost, budget, tokens, models, projects, tags, latest logs and watchers on one screen, and every other screen redrawn to match. Press `Enter` on a log to read the whole prompt and answer, `p` to show one project only, and `?` for the keys of the screen you are on.
- **Number keys have a new order:** `1` Overview and `2` Logs stay. The rest are now `3` Search, `4` Stats, `5` Trends, `6` Heatmap, `7` Cost, `8` Projects, `9` Tags and `0` Settings.
- **Settings are saved as soon as you change them:** there is no Save button any more.
- **Search replaces the filters on Logs:** it covers prompts, answers, categories, models, tags, projects and file names. The Live switch is gone because every screen updates by itself.
- **The dashboard needs a terminal of at least 80×24** and has dark colours only.
- **"Today" is right in every time zone:** Overview read log times as UTC, so in Thailand it also counted logs from 17:00 the day before.
- **Typing in a field no longer runs shortcuts:** a `q` in the search text used to close the dashboard.
- **Projects show the same prices as the other screens,** so their totals can differ from earlier versions.

## ✨ What's New in v0.17.4
- **Your shell profile lines are kept:** in earlier versions, installing or updating the Copilot shell hooks could delete your own lines after the AgentTrack block in `.zshrc`, `.bashrc`, `.bash_profile` or `.profile`. Now only the block itself changes. **Deleted lines can't be restored automatically, so if a command or setting has gone missing, check those files.**
- **Homebrew no longer stops background tracking:** installing or upgrading with Homebrew could stop the background watchers without restarting them. The formula now leaves them alone. **After installing or upgrading with Homebrew, run `atrack autostart install`** to start the watchers on the new version.

## ✨ What's New in v0.17.3
- **Background tracking survives upgrades:** `atrack autostart install` now saves the permanent `atrack` link instead of a versioned path that Homebrew deletes on upgrade. **If you installed with Homebrew and use the background service, run `atrack autostart install` once after upgrading.**
- **Security: built with Go 1.26.12,** which fixes known vulnerabilities in Go's standard library. `atrack update` and `go install` build with your own Go, so keep that up to date too.
- **`atrack run` shuts down cleanly:** it finishes resizing the terminal before closing it.
- **Stable ordering:** entries with equal counts are listed by name (case-insensitive) instead of in a random order that changed on every run. This applies to `atrack summary` and `atrack tags`, and in the dashboard to Top Models, the tag chart and the projects and files tables. In the dashboard, a tie at the top-5 models or top-21 tags cut-off no longer changes which entries are shown.

## ✨ What's New in v0.17.2
- **Security: no shell injection through prompts.** The Copilot shell hooks pass your arguments straight to `atrack run -- copilot "$@"`; prompt text such as `$(...)` or backticks is never executed. The logging rule written by `atrack init` single-quotes its arguments.
- **`atrack run` runs your command exactly once** and exits with its exit code (127 not found, 126 not executable, 128+signal). With piped input it no longer hangs.
- **Correct token totals:** Antigravity and Codex usage is now logged per turn instead of repeating the session total on every turn.
- **`edit` / `delete` act on the entry you see** in `list` / `search`, never lose entries a watcher appends meanwhile, and keep fields they don't know.
- **Private by default:** the data directory is `0700` and its files `0600`; existing installs are tightened automatically. macOS service logs moved out of `/tmp`.
- **`atrack init` stops double-logging:** Claude Code, Codex, Gemini CLI / Antigravity, Copilot and Aider are tracked by background watchers, so `init` no longer injects the rule into them, and it no longer writes Aider or Open Interpreter configs. Re-running `init` keeps `uninstall-rules` fully reversible, and `uninstall-rules` keeps files you edited.
- **`atrack report` honours its timeframe** (`today`, `week`, `month`, `all`, a date, or `--from/--to`).
- **Each turn logged exactly once:** the watchers keep a byte offset and the IDs of turns already logged per session file, so a turn is no longer logged twice or skipped between passes. A file rewritten in place is re-primed, not re-logged. Existing per-session counts are migrated, and every entry carries a `source_id` that blocks duplicates.
- **No more 1 MB line limit:** one large tool output no longer stops a Claude, Codex or Copilot CLI session from being read.
- **Entries describe the real turn:** time, workspace and git branch come from the transcript instead of the background watcher. Claude Code entries carry billed usage summed over the turn's API calls, and cache writes are kept apart from cache reads.
- **Better prices:** prices are cached on disk for 24 hours and come from the config, OpenRouter, LiteLLM, models.dev, then a built-in table. Cache reads and writes are priced at the model's cache rates. Set `ATRACK_LITELLM_PRICES_URL` / `ATRACK_MODELSDEV_URL` to `off` to skip a source.
- **Offline token counting:** the `cl100k_base` table is bundled, so estimates never download it.
- **Updates keep your turns:** `atrack update` restarts the service on the new binary only when auto-run is on, and no longer marks unseen turns as logged. The service also starts for Antigravity-only setups.
- **Watcher state follows `ATRACK_HOME`.** Go 1.26 is now required to build from source.

## ✨ What's New in v0.17.1
- **Antigravity Real Billed Tokens:** Recover Antigravity's true per-request usage (input / output / cache) from its live `statusLine` hook — its session transcript records none. Point AgentTrack at a hook capture log via `ATRACK_AGY_HOOK_LOG` (default `~/agy_statusline_capture.jsonl`); matching sessions then report real billed tokens (tagged `billed:statusline-hook`) instead of a content-only estimate. Inert when no capture is present.
- **One Rule, Cleanly Reversible:** `~/.atrack/rules.md` is the single source of truth for the logging rule. `atrack init` now records every config it injects across tools (Claude Code, Aider, Windsurf, Continue, Open Interpreter, Shell-GPT, Cline/Roo, Antigravity), so `atrack uninstall-rules` removes exactly what AgentTrack added — deleting only files it created and stripping only the keys it set, leaving your other settings untouched.

## ✨ What's New in v0.17.0
- **Git Context Logging:** Automatically capture `GitBranch` and `GitRoot` contexts for every AI interaction via native Git parsing.
- **Aider Watcher Daemon:** Natively monitor `.aider.chat.history.md` for AI interactions seamlessly in the background.
- **Real Tokenizer Engine:** Integrated `tiktoken-go` for 100% accurate token counting using the OpenAI `cl100k_base` standard.
- **Auto-update Pricing:** Added `atrack update-pricing` to instantly sync the latest LLM API costs from OpenRouter.
- **CSV Data Export:** `atrack export` now defaults to CSV format, making it effortless to analyze AI usage in Excel or BI tools.
- **TUI Dashboard Analytics:** Added a new "Tags" tab in `atrack dashboard` featuring a sleek text-based bar chart for tag usage frequency.
- **Smart Log Filtering:** Improved Antigravity & Gemini CLI watcher to automatically strip system XML tags and hide raw tool execution outputs for cleaner logs.

## ✨ What's New in v0.16.2
- **Global Auto-Config:** Completely redesigned initialization to stop placing rule files in project directories. `atrack init` now automatically injects global logging rules directly into AI tools (Claude Code, Aider, Cline, Continue, Open Interpreter, Shell-GPT, etc.).
- **Budget Alerts:** Set a monthly budget and receive terminal alerts and visual warnings in the dashboard when you approach your spending limit.
- **Project-Aware TUI & Per-File Cost:** Drill down from the `Projects` tab in `atrack dashboard` to see the exact AI token usage and cost for every individual file in your project. Features an advanced Regex Engine that extracts file names directly from AI logs without relying on Git.
- **AI Stand-up Reports (`atrack report --ai`):** Generate beautiful Markdown reports of your daily/weekly AI usage. Sneakily utilizes your existing local AI CLIs (like `gemini` or `sgpt`) to write human-readable executive summaries!
- **Token Waste Detector:** Radar alerts in the terminal to catch AI models that read excessive context files, helping you prevent massive token burns.
- **AI Activity Heatmap:** A beautiful GitHub-style contribution graph directly in your TUI dashboard! Toggle between measuring AI Invocations or total Token consumption to visualize your productivity.
---

## 📦 Installation

<details>
<summary><b>🛠️ Local Development / Testing (Use current source)</b></summary>

If you are testing the latest local changes on this machine:
```bash
# 1. Install from current folder
go install ./cmd/atrack

# 2. Start the background watchers (and, on macOS/Linux, the Copilot shell hooks)
atrack autostart install

# 3. Load the shell hooks in the current terminal (macOS/Linux, first time only)
source ~/.bashrc   # or ~/.zshrc
```

</details>

<details>
<summary><b>💻 macOS / Linux — Build from Source</b></summary>

```bash
git clone https://github.com/alfaXphoori/AgentTrack.git
cd AgentTrack
go build -o atrack ./cmd/atrack
go install ./cmd/atrack
```

</details>

<details>
<summary><b>🐹 macOS / Linux — via Go (Recommended) </b></summary>

```bash
go install github.com/alfaXphoori/AgentTrack/cmd/atrack@latest
```

</details>

<details>
<summary><b>🐧 Linux — Pre-compiled Binary</b></summary>

Download the latest release from [GitHub Releases](https://github.com/alfaXphoori/AgentTrack/releases):
```bash
tar -xzf AgentTrack_Linux_x86_64.tar.gz
sudo mv atrack /usr/local/bin/
```

</details>

<details>
<summary><b>🪟 Windows — via Go (Recommended)</b></summary>

1. **Install Go:** [Download and Install Go](https://go.dev/doc/install) (ensure `GOPATH/bin` is in your PATH).
2. **Install AgentTrack:**
   ```powershell
   go install github.com/alfaXphoori/AgentTrack/cmd/atrack@latest
   ```
3. **Enable Background Tracking (Auto-run):**
   ```powershell
   atrack autostart install
   ```
   *(This sets up a user-level startup entry in the Windows Registry—no Admin rights required!)*

</details>

<details>
<summary><b>📦 Windows — Manual Binary Install</b></summary>

1. Download `AgentTrack_Windows_x86_64.zip` from [Releases](https://github.com/alfaXphoori/AgentTrack/releases).
2. Extract `atrack.exe` to a folder (e.g., `C:\atrack`).
3. Add that folder to your System **PATH**.

</details>

<details>
<summary><b>💻 Windows — Build from Source</b></summary>

```powershell
git clone https://github.com/alfaXphoori/AgentTrack.git
cd AgentTrack
go build -o atrack.exe ./cmd/atrack
```

</details>

<br>

---

## 🚀 Quick Start

Get up and running in seconds:

```bash
# Start the background watchers: Claude Code, Codex, Gemini CLI / Antigravity,
# GitHub Copilot (VS Code and CLI) and Aider are then logged automatically
atrack autostart install

# Optional: add the logging rule for tools without a watcher
# (Windsurf, Continue.dev, Cline / Roo Code, Shell-GPT)
atrack init

# Open the TUI dashboard to view your tracking
atrack dashboard
```

---

## 🎯 Features

- 🔄 **Auto-Tracking:** Logs AI questions, answers, models, and token counts seamlessly in the background.
- 📺 **TUI Dashboard:** 10-tab interactive dashboard: *Overview · Logs · Stats · Trends · Heatmap · Cost · Projects · Tags · Search · Settings*.
- 🔴 **Live Watch:** Real-time log streaming directly inside the dashboard.
- 💰 **Cost Tracking:** Per-model cost estimation via OpenRouter pricing.
- 🔃 **OpenRouter Sync:** Pull the latest model prices with a single command.
- 🔍 **Search & Filter:** Full-text search with date range, model, category, and tag filters.
- 📤 **Export:** Easily export your logs to Markdown, CSV, or JSON formats.
- 🤖 **12+ Integrations:** Supports Cursor, Copilot, Gemini CLI, Claude Code, Aider, and many more.
- 🗓️ **Monthly Log Rotation:** Logs are automatically stored per-month in `~/.atrack/` to keep things tidy.

---

## 📺 Dashboard

Launch the dashboard with `atrack dashboard`. It needs a terminal of at least 80×24; from 110×32 the Overview shows every panel. The mouse works too.

| Key | Screen | Description |
|:---:|:---|:---|
| `1` | **Overview** | Cost, budget, tokens, models, projects, tags, latest logs and watchers at a glance. |
| `2` | **Logs** | Every log, for all models or one. `Enter` shows the whole prompt and answer. |
| `3` | **Search** | Finds text in prompts, answers, projects, models, tags and file names. |
| `4` | **Stats** | Usage by model and by hour of the day. |
| `5` | **Trends** | The last 30 days, and week against week. |
| `6` | **Heatmap** | Activity over the last 20 weeks, streaks and busiest days. |
| `7` | **Cost** | Cost by model and by day, and this month's budget. |
| `8` | **Projects** | Usage per project. `Enter` shows the cost per file. |
| `9` | **Tags** | Usage and cost per tag. |
| `0` | **Settings** | Changes are saved at once. Also exports and clears logs. |

| Key | What it does |
|:---|:---|
| `←` `→` | Move between panels on Overview; change the figure or model elsewhere |
| `↑` `↓` `PgUp` `PgDn` | Move through a list |
| `Enter` / `Esc` | Open / go back |
| `t` `w` `m` `c` | Today, 7 days, 30 days, or a number of days you type |
| `p` | Show one project only |
| `/` | Search |
| `?` | Keys of the current screen |
| `q` | Quit |

---

## 📖 Usage

### 📝 Logging

```bash
# Auto-Logging (AI Q&A)
atrack auto "user question" "AI answer summary" "model_name" tokens_in tokens_out

# Manual Logging
atrack log "Started research on project"
atrack log "Fixed auth bug" -c "Bugfix" -t "auth,security"
```

### 🔍 Viewing & Searching

```bash
# View Logs
atrack list                                       # all logs
atrack list last                                  # most recent
atrack list 2026-05-07                            # by date
atrack list --from 2026-05-01 --to 2026-05-07     # date range
atrack list model "gemini-2.5-pro"                # by model
atrack list category "Bugfix"                     # by category

# Search
atrack search "bug fix"
atrack search tag "export"
atrack search model "gemini-2.5-pro"
atrack search "auth" --from 2026-05-01 --to 2026-05-31
```

### 📊 Analytics & Cost

```bash
# Activity Summary
atrack summary             # today (default)
atrack summary week
atrack summary month

# Stats & Cost
atrack stats               # overall totals
atrack stats today         # today only
atrack stats model         # per-model breakdown
atrack stats cost          # estimated cost per model

# Pricing Sync (OpenRouter)
atrack pricing sync                    # sync models in logs/config
atrack pricing sync gemini-2.5-pro     # sync one model
atrack pricing sync all                # sync every model
```

### 🛠️ Management & Config

```bash
# Edit & Delete
atrack edit 5 "Corrected message"
atrack edit 5 tags "bug,reviewed"
atrack delete 5

# Export
atrack export md
atrack export csv
atrack export json

# Configure
atrack config show
atrack config set display.max_logs_view 25
atrack config set pricing.currency THB
atrack config reset

# Reset / Uninstall
atrack reset                 # interactive reset (delete logs + reset config)
atrack reset --yes           # non-interactive reset
atrack uninstall             # interactive uninstall (remove data/hooks/binary)
atrack uninstall --yes       # non-interactive uninstall
```

### ⚙️ Atrack Function Reference

| Command | What it does |
|:---|:---|
| `atrack init` | Write `~/.atrack/rules.md` and add the logging rule to tools without a watcher (Windsurf, Continue.dev, Cline / Roo Code, Shell-GPT role). Cursor needs a manual paste. |
| `atrack uninstall-rules` | Reverse the config changes `atrack init` recorded; files you edited since are kept. |
| `atrack prime` | Mark all existing AI history as logged (Clean Start). |
| `atrack autostart` | Install/uninstall the background watcher service (launchd / systemd user unit / Windows Registry). |
| `atrack log` | Add a manual log entry. |
| `atrack auto` | Record AI Q&A logs (used by wrappers/watchers). |
| `atrack run [--model M] -- <cmd> [args...]` | Run a command (no shell; arguments passed as-is) and log its output, duration and estimated tokens. Exits with the command's exit code. |
| `atrack run "<shell cmd>" [model]` | Same, but the string is run through the shell (`sh -c`, `cmd /c` on Windows). |
| `atrack report [today\|week\|month\|all\|YYYY-MM-DD] [--from D --to D] [--ai]` | Generate a Markdown usage report (default: today); `--ai` adds a summary written by a local AI CLI. |
| `atrack list` | Show logs (supports date/model/category filters). |
| `atrack search` | Search logs by keyword, model, or tag. |
| `atrack summary` | Show summary for today/week/month. |
| `atrack stats` | Show usage and token statistics. |
| `atrack stats model` | Show per-model usage breakdown. |
| `atrack stats cost` | Show estimated cost by model. |
| `atrack pricing sync`, `atrack update-pricing` | Sync model pricing from OpenRouter. |
| `atrack dashboard` | Open the interactive terminal dashboard. |
| `atrack watch` | Live watch logs in terminal. |
| `atrack tag list` | List all used tags. |
| `atrack edit` | Edit a log entry by index. |
| `atrack delete` | Delete a log entry by index. |
| `atrack clear` | Clear all logs. |
| `atrack export` | Export logs as `md`, `csv`, or `json`. |
| `atrack config` | Show/get/set/reset configuration values. |
| `atrack reset` | Delete logs and reset config to defaults. |
| `atrack uninstall` | Remove app data/hooks and local binary. |
| `atrack update` | Update AgentTrack (or show how to) and, if auto-run is on, restart the service on the new binary. Watchers resume where they left off. |
| `atrack info` | Show version/path/runtime info. |
| `atrack version` | Show current CLI version. |
| `atrack help`, `atrack -h`, `atrack --help` | Show command help. |

---

## 🤖 AI Agent Integrations

AgentTrack tracks tools in one of two ways:

- **Background watchers** (`atrack autostart install`) read a tool's own session files. Nothing to configure in the tool, and no tokens spent on logging.
- **Logging rule** (`atrack init`) adds an instruction asking the assistant to run `atrack auto ...` after each reply, for tools that have no readable session files. The rule lives in `~/.atrack/rules.md`; every config AgentTrack touches is recorded so `atrack uninstall-rules` can undo it.

| Agent | How it is tracked |
|:---|:---|
| **Claude Code** | Watcher (`~/.claude/projects`) — [integrations/claude-code.md](integrations/claude-code.md) |
| **Codex CLI** | Watcher (`~/.codex/sessions`) — [integrations/codex.md](integrations/codex.md) |
| **Gemini CLI / Antigravity** | Watcher (`~/.gemini/tmp`, `~/.gemini/antigravity-cli/brain`) — [integrations/gemini.md](integrations/gemini.md), [integrations/antigravity.md](integrations/antigravity.md) |
| **GitHub Copilot** | Watcher (VS Code chat sessions, `~/.copilot/session-state`) and shell hooks for `copilot` / `gh copilot` — [integrations/copilot.md](integrations/copilot.md) |
| **Aider** | Watcher (`.aider.chat.history.md`) — [integrations/aider.md](integrations/aider.md) |
| **Cline / Roo Code** | Rule, added by `atrack init` — [integrations/cline.md](integrations/cline.md), [integrations/roo-code.md](integrations/roo-code.md) |
| **Windsurf** | Rule, added by `atrack init` — [integrations/windsurf.md](integrations/windsurf.md) |
| **Continue.dev** | Rule, added by `atrack init` — [integrations/continue.md](integrations/continue.md) |
| **Shell-GPT** | Rule as an `atrack` role, added by `atrack init` — [integrations/sgpt.md](integrations/sgpt.md) |
| **Cursor IDE** | Rule, pasted manually into Cursor's "Rules for AI" — [integrations/cursor.md](integrations/cursor.md) |
| **Open Interpreter** | Rule in a profile you create — [integrations/open-interpreter.md](integrations/open-interpreter.md) |
| **Qwen Code** | Rule in `QWEN.md` — [integrations/qwen-code.md](integrations/qwen-code.md) |

---


## 📄 License

This project is licensed under the **Apache License 2.0**.  
See the [LICENSE](LICENSE) file for the full license text.

Built with ❤️ by [alfaXphoori](https://github.com/alfaXphoori) and the open-source community.

