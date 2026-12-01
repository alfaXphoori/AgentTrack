package app

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

// AgentTrack's data directory holds full prompts and answers, so it is kept
// private to the user: the directory is 0700 and the files AgentTrack writes
// are 0600. A 0700 directory alone already stops other users reaching
// anything inside it; the file modes are a second layer.
const (
	privateDirPerm  fs.FileMode = 0700
	privateFilePerm fs.FileMode = 0600
)

var tightenOnce sync.Once

// tightenAppDirPerms makes an existing data directory private once per
// process. Directories and files created by older versions with 0755/0644
// are narrowed; nothing is ever widened, and symlinks are not followed.
// Permission bits are not meaningful on Windows, so it does nothing there.
func tightenAppDirPerms(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	tightenOnce.Do(func() {
		// The data directory itself may be a symlink (e.g. to a synced
		// folder); tighten the directory it points to. Symlinks inside it
		// are still not followed.
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			dir = resolved
		}
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // best effort: skip what cannot be read
			}
			info, err := d.Info()
			if err != nil || info.Mode()&fs.ModeSymlink != 0 {
				return nil
			}
			want := privateFilePerm
			if d.IsDir() {
				want = privateDirPerm
			}
			if perm := info.Mode().Perm(); perm&^want != 0 {
				_ = os.Chmod(path, perm&want)
			}
			return nil
		})
	})
}
