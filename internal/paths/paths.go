// Package paths locates AgentTrack's private data directory and keeps what
// is in it private to the user.
package paths

import (
	"io"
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
	PrivateDirPerm  fs.FileMode = 0700
	PrivateFilePerm fs.FileMode = 0600
)

// AppDir returns the data directory: $ATRACK_HOME, else ~/.atrack. It is
// created private if missing, and its permissions are tightened once per
// process.
func AppDir() string {
	if envDir := os.Getenv("ATRACK_HOME"); envDir != "" {
		// Create the override like ~/.atrack; otherwise every log write
		// fails until the user creates it by hand.
		_ = os.MkdirAll(envDir, PrivateDirPerm)
		tightenAppDirPerms(envDir)
		return envDir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "."
	}
	dir := filepath.Join(home, ".atrack")
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		os.MkdirAll(dir, PrivateDirPerm)
	}
	tightenAppDirPerms(dir)
	return dir
}

// WatcherStateDir returns the directory for a watcher's state (e.g.
// "claude_cli_state") under the data directory, so ATRACK_HOME moves watcher
// state together with logs and config. It is created private if missing.
//
// Older versions always kept watcher state in ~/.atrack/<name>. When the data
// directory is elsewhere and has no state yet, that legacy state is copied
// (never moved or modified) so already-logged turns are not logged again.
func WatcherStateDir(name string) string {
	dir := filepath.Join(AppDir(), name)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if home, err := os.UserHomeDir(); err == nil {
			legacy := filepath.Join(home, ".atrack", name)
			if legacy != dir {
				copyStateFiles(legacy, dir)
			}
		}
	}
	_ = os.MkdirAll(dir, PrivateDirPerm)
	return dir
}

// copyStateFiles copies the regular files of src into dst (best effort).
func copyStateFiles(src, dst string) {
	entries, err := os.ReadDir(src)
	if err != nil || len(entries) == 0 {
		return
	}
	if err := os.MkdirAll(dst, PrivateDirPerm); err != nil {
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
		out, err := os.OpenFile(filepath.Join(dst, e.Name()), os.O_WRONLY|os.O_CREATE|os.O_EXCL, PrivateFilePerm)
		if err == nil {
			_, _ = io.Copy(out, in)
			out.Close()
		}
		in.Close()
	}
}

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
			want := PrivateFilePerm
			if d.IsDir() {
				want = PrivateDirPerm
			}
			if perm := info.Mode().Perm(); perm&^want != 0 {
				_ = os.Chmod(path, perm&want)
			}
			return nil
		})
	})
}
