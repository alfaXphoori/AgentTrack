package rules

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain keeps the tests out of the real home: HOME and ATRACK_HOME point
// at a temp dir unless a test isolates itself further.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "atrack-rules-test-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	os.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming")) // VS Code data on Windows
	os.Setenv("ATRACK_HOME", filepath.Join(home, ".atrack"))
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
