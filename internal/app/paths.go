package app

import (
	"io"
	"os"
	"path/filepath"
)

// watcherStateDir returns the directory for a watcher's state (e.g. "claude_cli_state")
// under the data directory, so ATRACK_HOME moves watcher state together with
// logs and config. It is created private if missing.
//
// Older versions always kept watcher state in ~/.atrack/<name>. When the data
// directory is elsewhere and has no state yet, that legacy state is copied
// (never moved or modified) so already-logged turns are not logged again.
func watcherStateDir(name string) string {
	dir := filepath.Join(getAppDir(), name)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if home, err := os.UserHomeDir(); err == nil {
			legacy := filepath.Join(home, ".atrack", name)
			if legacy != dir {
				copyStateFiles(legacy, dir)
			}
		}
	}
	_ = os.MkdirAll(dir, privateDirPerm)
	return dir
}

// copyStateFiles copies the regular files of src into dst (best effort).
func copyStateFiles(src, dst string) {
	entries, err := os.ReadDir(src)
	if err != nil || len(entries) == 0 {
		return
	}
	if err := os.MkdirAll(dst, privateDirPerm); err != nil {
		return
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		in, err := os.Open(filepath.Join(src, e.Name()))
		if err != nil {
			continue
		}
		out, err := os.OpenFile(filepath.Join(dst, e.Name()), os.O_WRONLY|os.O_CREATE|os.O_EXCL, privateFilePerm)
		if err == nil {
			_, _ = io.Copy(out, in)
			out.Close()
		}
		in.Close()
	}
}
