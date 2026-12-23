package cli

import (
	"go/build"
	"os"
	"path/filepath"
	"testing"
)

// Homebrew links bin/atrack into a versioned directory and deletes that
// directory on upgrade, so the saved path must be the link, not its target.
func TestServicePathSurvivesUpgrade(t *testing.T) {
	requireUnix(t)
	root := t.TempDir()
	oldGOPATH := build.Default.GOPATH
	build.Default.GOPATH = filepath.Join(root, "no-go")
	t.Cleanup(func() { build.Default.GOPATH = oldGOPATH })

	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(bin, "atrack")
	install := func(version string) {
		t.Helper()
		dir := filepath.Join(root, "Caskroom", "atrack", version)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(dir, "atrack")
		if err := os.WriteFile(target, []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
		_ = os.Remove(link)
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}

	install("1.0.0")
	t.Setenv("PATH", bin)
	got, err := serviceExecutablePath()
	if err != nil {
		t.Fatal(err)
	}
	if got != link {
		t.Errorf("service path = %s, want the link %s", got, link)
	}

	install("1.0.1")
	if err := os.RemoveAll(filepath.Join(root, "Caskroom", "atrack", "1.0.0")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(got); err != nil {
		t.Errorf("service path is broken after an upgrade: %v", err)
	}
}
