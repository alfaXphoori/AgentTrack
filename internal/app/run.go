package app

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// errPTYUnavailable means the PTY could not be started and the child process
// was never launched, so it is safe to run the command again without a PTY.
var errPTYUnavailable = errors.New("pty unavailable")

// runSpec is a parsed `atrack run` invocation. Exactly one of argv or script
// is set: argv is executed directly with no shell, script is shell-evaluated.
type runSpec struct {
	argv   []string
	script string
	model  string
}

const runUsage = `Usage:
  atrack run [--model <name>] -- <command> [args...]   run a command directly (no shell)
  atrack run "<shell command>" [model]                 run a command through the shell`

// parseRunArgs parses the arguments after "run".
//
// The argv form (everything after "--") never passes through a shell, so
// arguments containing quotes, $(...), backticks or ';' are delivered verbatim.
// The legacy single-string form is kept for interactive use and is
// deliberately shell-evaluated.
func parseRunArgs(args []string, defaultModel string) (runSpec, error) {
	spec := runSpec{model: defaultModel}

	sep := -1
	for i, a := range args {
		if a == "--" {
			sep = i
			break
		}
	}

	if sep < 0 {
		if len(args) == 0 || args[0] == "" {
			return spec, errors.New("please provide a command to run")
		}
		if strings.HasPrefix(args[0], "-") {
			return spec, fmt.Errorf("flags must be followed by -- and the command (got %q)", args[0])
		}
		spec.script = args[0]
		if len(args) > 1 && args[1] != "" {
			spec.model = args[1]
		}
		return spec, nil
	}

	flags := args[:sep]
	for i := 0; i < len(flags); i++ {
		f := flags[i]
		switch {
		case f == "--model" || f == "-m":
			if i+1 >= len(flags) || flags[i+1] == "" {
				return spec, fmt.Errorf("%s needs a value", f)
			}
			spec.model = flags[i+1]
			i++
		case strings.HasPrefix(f, "--model="):
			spec.model = strings.TrimPrefix(f, "--model=")
		default:
			return spec, fmt.Errorf("unknown flag %q", f)
		}
	}

	spec.argv = args[sep+1:]
	if len(spec.argv) == 0 || spec.argv[0] == "" {
		return spec, errors.New("no command given after --")
	}
	return spec, nil
}

// newCmd returns a fresh *exec.Cmd for the spec (an exec.Cmd cannot be reused).
func (s runSpec) newCmd() *exec.Cmd {
	if s.argv != nil {
		return exec.Command(s.argv[0], s.argv[1:]...)
	}
	return shellCommand(s.script)
}

// display renders the command for the log. It is never executed.
func (s runSpec) display() string {
	if s.argv == nil {
		return s.script
	}
	parts := make([]string, len(s.argv))
	for i, a := range s.argv {
		if a == "" || strings.ContainsAny(a, " \t\n'\"\\$`;&|<>()*?![]{}#~") {
			parts[i] = shellQuote(a)
		} else {
			parts[i] = a
		}
	}
	return strings.Join(parts, " ")
}

// executeRun runs the spec exactly once, preferring a PTY and falling back to
// plain pipes only when the PTY could not be started.
func executeRun(spec runSpec, out io.Writer) error {
	cmd := spec.newCmd()
	if cmd.Err != nil { // e.g. executable not found; nothing was started
		return cmd.Err
	}

	err := runCmdWithPTY(cmd, out)
	if !errors.Is(err, errPTYUnavailable) {
		return err
	}

	cmd = spec.newCmd()
	cmd.Stdin = os.Stdin
	cmd.Stdout = out
	cmd.Stderr = out
	return cmd.Run()
}

// exitCodeOf maps a run error to a process exit code.
func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if code := exitErr.ExitCode(); code > 0 {
			return code
		}
		if sig, ok := signalOf(exitErr); ok {
			return 128 + sig // shell convention for a child killed by a signal
		}
		return 1
	}
	if errors.Is(err, exec.ErrNotFound) {
		return 127
	}
	if errors.Is(err, fs.ErrPermission) {
		return 126 // found but not executable, as a shell reports it
	}
	return 1
}

// runAgentCmd implements `atrack run` and returns the child's exit code.
func runAgentCmd(args []string) int {
	spec, err := parseRunArgs(args, config.DefaultModel)
	if err != nil {
		fmt.Printf("Error: %v\n%s\n", err, runUsage)
		return 2
	}

	fmt.Printf("🚀 AgentTrack Active Monitor: Starting %s\n", spec.model)
	startTime := time.Now()

	var outBuf bytes.Buffer
	runErr := executeRun(spec, io.MultiWriter(os.Stdout, &outBuf))
	duration := time.Since(startTime).Seconds()

	status := "success"
	if runErr != nil {
		status = "failed"
		fmt.Printf("\n⚠️ Process exited with error: %v\n", runErr)
	}

	outputStr := sanitizePTYOutput(outBuf.String())
	question := spec.display()

	toolCallKeywords := []string{"Tool Call:", "Calling tool", "cmd", "grep_search", "view_file", "replace_file_content"}
	toolCount := 0
	for _, kw := range toolCallKeywords {
		toolCount += strings.Count(outputStr, kw)
	}

	entry := LogEntry{
		Category:    "ActiveRun",
		Question:    question,
		Answer:      outputStr,
		Model:       spec.model,
		TokensIn:    estimateTokens(question),
		TokensOut:   estimateTokens(outputStr),
		IsEstimated: true,
		Duration:    duration,
		Status:      status,
		ToolsUsed:   []string{fmt.Sprintf("%d_detected", toolCount)},
	}

	if spec.model == "copilot-cli" {
		entry.Answer = "(Copilot Interactive Session - see AutoLog entries for details)"
		entry.TokensOut = 0
	}

	addLog(entry)
	fmt.Printf("\n✅ AgentTrack Telemetry Captured: %.2f seconds, %d tool calls estimated.\n", duration, toolCount)

	return exitCodeOf(runErr)
}

// ---------------------------------------------------------------------------
// Shell hooks
// ---------------------------------------------------------------------------

var hookBlockRe = regexp.MustCompile("(?s)\n*# >>> AgentTrack Shell Hooks >>>.*?# <<< AgentTrack Shell Hooks <<<(\n|$)")

// hookBlock returns the rc-file block that routes Copilot CLI through
// `atrack run`. Arguments are forwarded as "$@" after "--", so the prompt text
// is never re-parsed by a shell.
func hookBlock(executable string) string {
	exe := shellQuote(executable)
	return fmt.Sprintf(`
# >>> AgentTrack Shell Hooks >>>
# AgentTrack: Intercept Copilot CLI
gh() {
  if [ "$1" = "copilot" ]; then
    %s run --model gh-copilot -- gh "$@"
  else
    command gh "$@"
  fi
}
copilot() {
  %s run --model copilot-cli -- copilot "$@"
}
# <<< AgentTrack Shell Hooks <<<`, exe, exe)
}

func shellProfiles(home string) []string {
	return []string{
		filepath.Join(home, ".zshrc"),
		filepath.Join(home, ".bashrc"),
		filepath.Join(home, ".bash_profile"),
		filepath.Join(home, ".profile"),
	}
}

// refreshHooks rewrites AgentTrack hook blocks that already exist in the
// user's shell profiles, without adding the block anywhere new. It runs when
// the background service starts so that an update replaces hooks written by
// an older (unsafe) version, even though `atrack update` itself runs the old
// binary.
func refreshHooks() {
	home, _ := os.UserHomeDir()
	if home == "" {
		return
	}
	executable, _ := serviceExecutablePath()
	if executable == "" {
		executable = "atrack"
	}
	block := hookBlock(executable)

	for _, profile := range shellProfiles(home) {
		data, err := os.ReadFile(profile)
		if err != nil {
			continue
		}
		content := string(data)
		if !hookBlockRe.MatchString(content) {
			continue
		}
		updated := hookBlockRe.ReplaceAllLiteralString(content, "\n"+block+"\n")
		if updated != content {
			if err := os.WriteFile(profile, []byte(updated), 0644); err == nil {
				fmt.Printf("✅ Refreshed AgentTrack hooks in %s\n", profile)
			}
		}
	}
}
