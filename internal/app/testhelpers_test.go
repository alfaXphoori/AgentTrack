package app

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// isolateHome points every home-relative path used by a test at a temp dir so
// nothing touches the real ~/.atrack, shell profiles or tool directories.
func isolateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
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
