package cli

import (
	"encoding/xml"
	"fmt"
	"go/build"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/alfaXphoori/AgentTrack/internal/paths"
	"github.com/alfaXphoori/AgentTrack/internal/rules"
	"github.com/gofrs/flock"
)

const autoStartServiceLabel = "com.agenttrack.watcher"

type managedWatcher struct {
	command string
	cmd     *exec.Cmd
	running bool
}

type autoStartManager struct {
	mu       sync.Mutex
	watchers map[string]*managedWatcher
}

func newAutoStartManager() *autoStartManager {
	return &autoStartManager{
		watchers: map[string]*managedWatcher{
			"internal-watch-gemini":      {command: "internal-watch-gemini"},
			"internal-watch-copilot":     {command: "internal-watch-copilot"},
			"internal-watch-copilot-cli": {command: "internal-watch-copilot-cli"},
			"internal-watch-aider":       {command: "internal-watch-aider"},
			"internal-watch-claude":      {command: "internal-watch-claude"},
			"internal-watch-codex":       {command: "internal-watch-codex"},
		},
	}
}

// watcherDataDirs lists, per watcher, the directories under home where its
// tool keeps sessions; the watcher is started once any of them exists.
// Watchers not listed are always started.
var watcherDataDirs = map[string][]string{
	// Gemini CLI sessions, or Antigravity alone (which has no ~/.gemini/tmp).
	"internal-watch-gemini": {".gemini/tmp", ".gemini/antigravity-cli/brain"},
	"internal-watch-claude": {".claude"},
	"internal-watch-codex":  {".codex"},
}

func shouldStartWatcher(command string) bool {
	dirs, ok := watcherDataDirs[command]
	if !ok {
		return true
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(home, filepath.FromSlash(d))); err == nil {
			return true
		}
	}
	return false
}

func (m *autoStartManager) ensureRunning(command string) {
	m.mu.Lock()
	watcher, ok := m.watchers[command]
	if !ok {
		watcher = &managedWatcher{command: command}
		m.watchers[command] = watcher
	}
	if watcher.running {
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()

	if !shouldStartWatcher(command) {
		return
	}

	executable, err := os.Executable()
	if err != nil {
		fmt.Printf("Warning: could not resolve executable for %s: %v\n", command, err)
		return
	}

	cmd := exec.Command(executable, command)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		fmt.Printf("Warning: could not start %s: %v\n", command, err)
		return
	}

	m.mu.Lock()
	watcher.cmd = cmd
	watcher.running = true
	m.mu.Unlock()

	go func(w *managedWatcher, startedCmd *exec.Cmd) {
		err := startedCmd.Wait()
		m.mu.Lock()
		if w.cmd == startedCmd {
			w.cmd = nil
			w.running = false
		}
		m.mu.Unlock()
		if err != nil {
			fmt.Printf("Watcher %s stopped: %v\n", w.command, err)
		}
	}(watcher, cmd)

	fmt.Printf("Started %s\n", command)
}

func (m *autoStartManager) stopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, watcher := range m.watchers {
		if watcher.cmd != nil && watcher.cmd.Process != nil {
			_ = watcher.cmd.Process.Kill()
		}
		watcher.cmd = nil
		watcher.running = false
	}
}

func runAutoStartService() {
	lockPath := filepath.Join(paths.AppDir(), "service.lock")
	fileLock := flock.New(lockPath)
	locked, err := fileLock.TryLock()
	if err != nil || !locked {
		fmt.Println("AgentTrack service is already running.")
		return
	}
	defer fileLock.Unlock()

	fmt.Println("🔍 AgentTrack auto-run service started")
	rules.RefreshHooks(atrackExecutable())
	manager := newAutoStartManager()

	for {
		loadConfig()
		if config.AutoRun {
			manager.ensureRunning("internal-watch-gemini")
			manager.ensureRunning("internal-watch-copilot")
			manager.ensureRunning("internal-watch-copilot-cli")
			manager.ensureRunning("internal-watch-aider")
			manager.ensureRunning("internal-watch-claude")
			manager.ensureRunning("internal-watch-codex")
		} else {
			manager.stopAll()
		}
		time.Sleep(30 * time.Second)
	}
}

func enableAutoStartFlag() error {
	loadConfig()
	config.AutoRun = true
	return saveConfig()
}

func disableAutoStartFlag() error {
	loadConfig()
	config.AutoRun = false
	return saveConfig()
}

// installAutoStartService primes history the watchers have never seen, then
// installs and starts the OS service and turns auto-run on.
func installAutoStartService() error {
	// Before the service starts, so the watchers do not race the priming.
	PrimeWatchers(false)
	return startAutoStartService()
}

// startAutoStartService (re)installs the OS service for the current binary,
// (re)starts it so a running service picks up a new binary, and turns
// auto-run on. It primes nothing: the watchers resume from their state.
func startAutoStartService() error {
	var err error
	switch runtime.GOOS {
	case "darwin":
		err = installMacAutoStartService()
	case "linux":
		err = installLinuxAutoStartService()
	case "windows":
		err = installWindowsAutoStartService()
	default:
		err = fmt.Errorf("auto-run is not supported on %s", runtime.GOOS)
	}
	if err != nil {
		return err
	}

	// Install shell hooks (Auto-Init)
	rules.InstallHooks(atrackExecutable())

	// launchd and systemd have started the service. The Windows Run key only
	// takes effect at the next sign-in, so start it now.
	if runtime.GOOS == "windows" {
		if executable, _ := serviceExecutablePath(); executable != "" {
			exec.Command("powershell", "-NoProfile", "-Command", fmt.Sprintf("Start-Process -FilePath '%s' -ArgumentList 'autostart', 'run' -WindowStyle Hidden", executable)).Run()
		}
	}

	return enableAutoStartFlag()
}

func uninstallAutoStartService() error {
	if err := disableAutoStartFlag(); err != nil {
		return err
	}

	switch runtime.GOOS {
	case "darwin":
		return uninstallMacAutoStartService()
	case "linux":
		return uninstallLinuxAutoStartService()
	case "windows":
		return uninstallWindowsAutoStartService()
	default:
		return nil
	}
}

// serviceExecutablePath is the atrack path saved in the OS service, the shell
// hooks and the rules, so it must stay valid when atrack is upgraded.
func serviceExecutablePath() (string, error) {
	// 1. Prefer GOPATH/bin — the canonical location after `go install`.
	// build.Default.GOPATH is $GOPATH or the default ~/go; it avoids running
	// `go env`, which is slow and starts Go's background telemetry process.
	if gopath := build.Default.GOPATH; gopath != "" {
		candidate := filepath.Join(strings.Split(gopath, string(os.PathListSeparator))[0], "bin", "atrack")
		if runtime.GOOS == "windows" {
			candidate += ".exe"
		}
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	// 2. Look on PATH (covers Homebrew, apt, and other system installs).
	// Symlinks are kept: Homebrew's bin/atrack points into a versioned
	// directory that the next upgrade deletes, while the link itself stays.
	if found, err := exec.LookPath("atrack"); err == nil {
		return filepath.Abs(found)
	}
	// 3. Last resort: the currently-running binary
	return os.Executable()
}

func installMacAutoStartService() error {
	executable, err := serviceExecutablePath()
	if err != nil {
		return err
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}

	launchAgentDir := filepath.Join(home, "Library", "LaunchAgents")
	launchAgentPath := filepath.Join(launchAgentDir, autoStartServiceLabel+".plist")
	if err := os.MkdirAll(launchAgentDir, 0755); err != nil {
		return err
	}

	// Service output can include prompt snippets, so it goes to the private
	// data directory rather than world-readable /tmp.
	logDir := paths.AppDir()
	stdoutPath := filepath.Join(logDir, "watcher.log")
	stderrPath := filepath.Join(logDir, "watcher.err")

	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>%s</string>
    <key>ProgramArguments</key>
    <array>
        <string>%s</string>
        <string>autostart</string>
        <string>run</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <true/>
    <key>StandardOutPath</key>
    <string>%s</string>
    <key>StandardErrorPath</key>
    <string>%s</string>
</dict>
</plist>
`, xmlEscape(autoStartServiceLabel), xmlEscape(executable), xmlEscape(stdoutPath), xmlEscape(stderrPath))

	if err := os.WriteFile(launchAgentPath, []byte(plist), 0644); err != nil {
		return err
	}

	// Remove logs that older versions left in /tmp.
	_ = os.Remove("/tmp/agenttrack-watcher.log")
	_ = os.Remove("/tmp/agenttrack-watcher.err")

	_ = exec.Command("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), autoStartServiceLabel)).Run()
	if err := exec.Command("launchctl", "bootstrap", fmt.Sprintf("gui/%d", os.Getuid()), launchAgentPath).Run(); err != nil {
		return err
	}
	_ = exec.Command("launchctl", "enable", fmt.Sprintf("gui/%d/%s", os.Getuid(), autoStartServiceLabel)).Run()
	return exec.Command("launchctl", "kickstart", "-k", fmt.Sprintf("gui/%d/%s", os.Getuid(), autoStartServiceLabel)).Run()
}

func uninstallMacAutoStartService() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	launchAgentPath := filepath.Join(home, "Library", "LaunchAgents", autoStartServiceLabel+".plist")
	_ = exec.Command("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), autoStartServiceLabel)).Run()
	if err := os.Remove(launchAgentPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func installLinuxAutoStartService() error {
	executable, err := serviceExecutablePath()
	if err != nil {
		return err
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}

	userSystemdDir := filepath.Join(home, ".config", "systemd", "user")
	servicePath := filepath.Join(userSystemdDir, autoStartServiceLabel+".service")
	if err := os.MkdirAll(userSystemdDir, 0755); err != nil {
		return err
	}

	unit := fmt.Sprintf(`[Unit]
Description=AgentTrack auto-run service
After=network.target

[Service]
ExecStart=%q autostart run
Restart=always
RestartSec=10

[Install]
WantedBy=default.target
`, executable)

	if err := os.WriteFile(servicePath, []byte(unit), 0644); err != nil {
		return err
	}

	if _, err := exec.LookPath("systemctl"); err != nil {
		return fmt.Errorf("systemctl is required to install the Linux auto-run service")
	}

	if err := exec.Command("systemctl", "--user", "daemon-reload").Run(); err != nil {
		return err
	}
	if err := exec.Command("systemctl", "--user", "enable", autoStartServiceLabel+".service").Run(); err != nil {
		return err
	}
	// restart, not `enable --now`: a running service must load the new binary.
	return exec.Command("systemctl", "--user", "restart", autoStartServiceLabel+".service").Run()
}

func uninstallLinuxAutoStartService() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	servicePath := filepath.Join(home, ".config", "systemd", "user", autoStartServiceLabel+".service")
	if _, err := exec.LookPath("systemctl"); err == nil {
		_ = exec.Command("systemctl", "--user", "disable", "--now", autoStartServiceLabel+".service").Run()
		_ = exec.Command("systemctl", "--user", "daemon-reload").Run()
	}
	if err := os.Remove(servicePath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func installWindowsAutoStartService() error {
	executable, err := serviceExecutablePath()
	if err != nil {
		return err
	}

	// Use the Registry Run key for user-level autostart (no admin required)
	taskRun := fmt.Sprintf("\"%s\" autostart run", executable)
	return exec.Command("reg", "add", "HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Run", "/v", "AgentTrack", "/t", "REG_SZ", "/d", taskRun, "/f").Run()
}

func uninstallWindowsAutoStartService() error {
	return exec.Command("reg", "delete", "HKCU\\Software\\Microsoft\\Windows\\CurrentVersion\\Run", "/v", "AgentTrack", "/f").Run()
}

func printAutoStartHelp() {
	fmt.Println("Auto-start commands:")
	fmt.Println("  atrack autostart install")
	fmt.Println("      Enable auto-run for the current OS and save auto_run=true")
	fmt.Println("  atrack autostart run")
	fmt.Println("      Run the background watcher loop used by the service")
	fmt.Println("  atrack autostart uninstall")
	fmt.Println("      Remove the OS service and disable auto-run")
}

func handleAutoStartCommand(args []string) {
	if len(args) == 0 || strings.EqualFold(args[0], "help") {
		printAutoStartHelp()
		return
	}

	switch strings.ToLower(args[0]) {
	case "install":
		if err := installAutoStartService(); err != nil {
			fmt.Printf("Error: %v\n", err)
			return
		}
		fmt.Println("Auto-run enabled and service installed.")
	case "run":
		runAutoStartService()
	case "uninstall":
		if err := uninstallAutoStartService(); err != nil {
			fmt.Printf("Error: %v\n", err)
			return
		}
		fmt.Println("Auto-run service removed.")
	default:
		fmt.Printf("Error: Unknown autostart command: %s\n", args[0])
		printAutoStartHelp()
	}
}

// xmlEscape escapes s for use as plist <string> text.
func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
