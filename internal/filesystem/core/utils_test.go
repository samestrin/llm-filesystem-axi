package core

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A missing or dangling root is left for the operation itself to report, with
// its own diagnostic. Returning EvalSymlinks' not-exist error here would replace
// copy-file's and sync-directories' "source is not readable" and compress-files'
// "N of M inputs cannot be read" errors.
func TestTreeChecksLeaveMissingRootsToTheOperation(t *testing.T) {
	dir := t.TempDir()
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "no-such-target"), dangling); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
	roots := map[string]string{
		"dangling symlink": dangling,
		"missing path":     filepath.Join(dir, "no-such-dir"),
	}
	for name, root := range roots {
		t.Run(name, func(t *testing.T) {
			if _, err := filepath.EvalSymlinks(root); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("setup: EvalSymlinks(%s) = %v, want a not-exist error", root, err)
			}
			if err := checkTreeRegular(root); err != nil {
				t.Errorf("checkTreeRegular(%s) = %v, want nil", root, err)
			}
			if err := checkTreeLinks(root, []string{dir}); err != nil {
				t.Errorf("checkTreeLinks(%s) = %v, want nil", root, err)
			}
			if err := checkTreeDest(root, filepath.Join(dir, "dst"), []string{dir}); err != nil {
				t.Errorf("checkTreeDest(%s) = %v, want nil", root, err)
			}
		})
	}
}

// EvalSymlinks errors other than not-exist belong to the preflight, including
// when there are no allowed dirs and only the readability walk is needed. A
// self-loop
// is invisible to filepath.Walk, which only lstats the link, so returning nil
// would let every caller proceed without inspecting the tree it will follow.
func TestTreeChecksReturnSymlinkLoopErrors(t *testing.T) {
	dir := t.TempDir()
	loop := filepath.Join(dir, "loop")
	if err := os.Symlink("loop", loop); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
	_, want := filepath.EvalSymlinks(loop)
	if want == nil || errors.Is(want, fs.ErrNotExist) {
		t.Fatalf("setup: EvalSymlinks(%s) = %v, want a non-not-exist error", loop, want)
	}
	if err := filepath.Walk(loop, func(_ string, _ os.FileInfo, err error) error {
		return err
	}); err != nil {
		t.Fatalf("setup: filepath.Walk(%s) = %v, want nil", loop, err)
	}

	if err := checkTreeLinks(loop, nil); err == nil || err.Error() != want.Error() {
		t.Errorf("checkTreeLinks with no allowed dirs = %v, want the resolution error", err)
	}
	checks := map[string]func() error{
		"checkTreeRegular": func() error { return checkTreeRegular(loop) },
		"checkTreeLinks":   func() error { return checkTreeLinks(loop, []string{dir}) },
		"checkTreeDest": func() error {
			return checkTreeDest(loop, filepath.Join(dir, "dst"), []string{dir})
		},
	}
	for name, check := range checks {
		t.Run(name, func(t *testing.T) {
			if err := check(); err == nil || err.Error() != want.Error() {
				t.Errorf("%s(%s) = %v, want %v", name, loop, err, want)
			}
		})
	}
}

// Each preflight discarded a walk error, so an unreadable subdirectory looked
// like a fully checked tree and its caller could write earlier entries before
// failing. The destination assertion makes that partial-write regression visible
// if a preflight is ever moved after a write.
func TestCheckTreeLinksReturnsWalkErrors(t *testing.T) {
	exerciseTreePreflight(t, func(src, _ string, allowedDirs []string) error {
		return checkTreeLinks(src, allowedDirs)
	})
}

// checkTreeRegular must refuse the same unreadable tree itself rather than
// relying on checkTreeDestRegular, which happened to run after it in copy-file.
func TestCheckTreeRegularReturnsWalkErrors(t *testing.T) {
	exerciseTreePreflight(t, func(src, _ string, _ []string) error {
		return checkTreeRegular(src)
	})
}

// checkTreeDest must not skip an unreadable source subtree: every source path
// needs its destination checked before sync or copy writes anything.
func TestCheckTreeDestReturnsWalkErrors(t *testing.T) {
	exerciseTreePreflight(t, checkTreeDest)
}

func exerciseTreePreflight(t *testing.T, check func(src, dst string, allowedDirs []string) error) {
	t.Helper()
	t.Run("unreadable subtree", func(t *testing.T) {
		if os.Getuid() == 0 {
			t.Skip("running as root; permission bits would not be enforced")
		}
		dir := t.TempDir()
		src := filepath.Join(dir, "src")
		locked := filepath.Join(src, "locked")
		if err := os.MkdirAll(locked, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "readable.txt"), []byte("readable"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(locked, "hidden.txt"), []byte("hidden"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(locked, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
		dst := filepath.Join(dir, "dst")

		err := check(src, dst, []string{dir})
		if err == nil {
			t.Fatal("an unreadable subtree passed the preflight")
		}
		if !strings.Contains(err.Error(), locked) {
			t.Errorf("error = %q, want it to name %s", err, locked)
		}
		if _, statErr := os.Lstat(dst); !errors.Is(statErr, fs.ErrNotExist) {
			t.Errorf("destination was written or its stat failed unexpectedly: %v", statErr)
		}
	})

	t.Run("readable tree", func(t *testing.T) {
		dir := t.TempDir()
		src := filepath.Join(dir, "src")
		if err := os.MkdirAll(filepath.Join(src, "nested"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "nested", "file.txt"), []byte("content"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := check(src, filepath.Join(dir, "dst"), []string{dir}); err != nil {
			t.Errorf("a readable tree failed its preflight: %v", err)
		}
	})

	t.Run("root symlink", func(t *testing.T) {
		dir := t.TempDir()
		real := filepath.Join(dir, "real")
		if err := os.MkdirAll(filepath.Join(real, "nested"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(real, "nested", "file.txt"), []byte("content"), 0o644); err != nil {
			t.Fatal(err)
		}
		src := filepath.Join(dir, "src-link")
		if err := os.Symlink(real, src); err != nil {
			t.Skipf("cannot create a symlink here: %v", err)
		}
		if err := check(src, filepath.Join(dir, "dst"), []string{dir}); err != nil {
			t.Errorf("a symlink to a readable tree failed its preflight: %v", err)
		}
	})
}

// Epic 49 T1: checkTreeDestRegular must not hide a source root it cannot
// resolve. Returning nil let the destination preflight claim success without
// inspecting any source paths; its caller needs the EvalSymlinks failure.
func TestCheckTreeDestRegularReportsAnUnresolvableSource(t *testing.T) {
	dir := t.TempDir()
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "no-such-target"), dangling); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
	for name, root := range map[string]string{
		"dangling symlink": dangling,
		"missing path":     filepath.Join(dir, "no-such-dir"),
	} {
		t.Run(name, func(t *testing.T) {
			_, want := filepath.EvalSymlinks(root)
			if want == nil {
				t.Fatalf("setup: %s resolves; the test needs a root that does not", root)
			}
			if err := checkTreeDestRegular(root, filepath.Join(dir, "dst")); err == nil || err.Error() != want.Error() {
				t.Errorf("checkTreeDestRegular(%s) = %v, want %v", root, err, want)
			}
		})
	}
}
