package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestMain makes the whole package hermetic by default, so a test that forgets
// isolateHome still cannot touch the real home or the network:
//   - HOME / USERPROFILE / APPDATA / ATRACK_HOME point at a fresh temp dir
//   - remote price lists are off (tests that need one serve a local URL)
//   - the Antigravity hook capture points into the temp dir
//
// Go's own cache locations are pinned first so `go build` inside tests still
// uses the warm cache instead of one under the temp HOME.
func TestMain(m *testing.M) {
	os.Exit(runHermetic(m))
}

func runHermetic(m *testing.M) int {
	for _, k := range []string{"GOPATH", "GOMODCACHE", "GOCACHE"} {
		if os.Getenv(k) != "" {
			continue
		}
		if out, err := exec.Command("go", "env", k).Output(); err == nil {
			os.Setenv(k, strings.TrimSpace(string(out)))
		}
	}

	home, err := os.MkdirTemp("", "atrack-test-home-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot create test home:", err)
		return 1
	}
	defer os.RemoveAll(home)

	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	os.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming")) // VS Code data on Windows
	os.Setenv("ATRACK_HOME", filepath.Join(home, ".atrack"))
	os.Setenv("ATRACK_OPENROUTER_MODELS_URL", "off")
	os.Setenv("ATRACK_LITELLM_PRICES_URL", "off")
	os.Setenv("ATRACK_MODELSDEV_URL", "off")
	os.Setenv("ATRACK_AGY_HOOK_LOG", filepath.Join(home, "agy_statusline_capture.jsonl"))
	return m.Run()
}

// isolateHome points every home-relative path used by a test at a temp dir so
// nothing touches the real ~/.atrack, shell profiles or tool directories.
func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming")) // VS Code data on Windows
	appHome := filepath.Join(home, ".atrack")
	// getAppDir does not create an ATRACK_HOME override, only ~/.atrack.
	if err := os.MkdirAll(appHome, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ATRACK_HOME", appHome)
	return home
}

func requireUnix(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell test")
	}
}

func captureOutput(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string)
	go func() {
		var b strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := r.Read(buf)
			b.Write(buf[:n])
			if err != nil {
				break
			}
		}
		done <- b.String()
	}()
	fn()
	w.Close()
	os.Stdout = old
	return <-done
}
