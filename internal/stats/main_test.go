package stats

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain keeps the tests off the network and out of the real data dir:
// HOME and ATRACK_HOME point at a temp dir and the remote price lists are off.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "atrack-stats-test-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	os.Setenv("USERPROFILE", home)
	os.Setenv("ATRACK_HOME", filepath.Join(home, ".atrack"))
	os.Setenv("ATRACK_OPENROUTER_MODELS_URL", "off")
	os.Setenv("ATRACK_LITELLM_PRICES_URL", "off")
	os.Setenv("ATRACK_MODELSDEV_URL", "off")
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
