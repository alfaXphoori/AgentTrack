package watch

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/alfaXphoori/AgentTrack/internal/paths"
)

// ReadLoggedCount reads a pre-v2 "<session>.logged" turn count.
func ReadLoggedCount(path string) (int, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	var n int
	if _, err := fmt.Sscanf(string(data), "%d", &n); err != nil {
		return 0, false
	}
	return n, true
}

// SaveLoggedCount writes a pre-v2 <session>.logged count.
func SaveLoggedCount(stateDir, sessionID string, n int) {
	_ = os.MkdirAll(stateDir, paths.PrivateDirPerm)
	_ = os.WriteFile(filepath.Join(stateDir, sessionID+".logged"), []byte(fmt.Sprintf("%d", n)), paths.PrivateFilePerm)
}
