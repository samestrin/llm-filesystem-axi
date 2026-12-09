//go:build !windows

package core

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Epic 32 T3: when rename fails across filesystems, the fallback copied what a
// link source pointed to and removed the link, so a move that reports
// symlink: true and the link text would have left a regular file (or a whole
// directory copy) at the destination. The fallback moves the link itself, as
// a rename does, and the target is left alone.
func TestMoveFileCrossFilesystemFallbackMovesTheLinkItself(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(t *testing.T, dir string) string
	}{
		{"file link", func(t *testing.T, dir string) string {
			if err := os.WriteFile(filepath.Join(dir, "real"), []byte("target bytes"), 0o644); err != nil {
				t.Fatal(err)
			}
			return "real"
		}},
		{"directory link", func(t *testing.T, dir string) string {
			if err := os.Mkdir(filepath.Join(dir, "real"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "real", "a.txt"), []byte("alpha"), 0o644); err != nil {
				t.Fatal(err)
			}
			return "real"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			text := tc.make(t, dir)
			link := filepath.Join(dir, "link")
			if err := os.Symlink(text, link); err != nil {
				t.Fatal(err)
			}
			dst := filepath.Join(dir, "sub", "link")

			orig := renamePath
			renamePath = func(string, string) error { return syscall.EXDEV }
			t.Cleanup(func() { renamePath = orig })

			result, err := MoveFile(MoveFileOptions{Source: link, Destination: dst})
			if err != nil {
				t.Fatalf("MoveFile: %v", err)
			}
			if !result.Symlink || result.Target != text || !result.RelativeTargetMayBreak {
				t.Errorf("result = symlink %v target %q may_break %v, want true %q true", result.Symlink, result.Target, result.RelativeTargetMayBreak, text)
			}
			if _, err := os.Lstat(link); !os.IsNotExist(err) {
				t.Errorf("source link still present (lstat err = %v)", err)
			}
			info, err := os.Lstat(dst)
			if err != nil {
				t.Fatalf("destination missing: %v", err)
			}
			if info.Mode()&os.ModeSymlink == 0 {
				t.Errorf("destination mode = %v, want a symlink", info.Mode())
			}
			if got, err := os.Readlink(dst); err != nil || got != text {
				t.Errorf("destination link text = %q (err %v), want %q", got, err, text)
			}
			if _, err := os.Stat(filepath.Join(dir, "real")); err != nil {
				t.Errorf("link target gone after the move: %v", err)
			}
		})
	}
}

// Epic 32 T3: a confirmed move replaces an existing destination. The copy
// fallback did that by renaming a temp file over it; recreating the link with
// a bare symlink call would fail on the existing name instead.
func TestMoveFileCrossFilesystemFallbackReplacesAnExistingDestination(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "real"), []byte("target bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink("real", link); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "existing")
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	orig := renamePath
	renamePath = func(string, string) error { return syscall.EXDEV }
	t.Cleanup(func() { renamePath = orig })

	if _, err := MoveFile(MoveFileOptions{Source: link, Destination: dst}); err != nil {
		t.Fatalf("MoveFile: %v", err)
	}
	if got, err := os.Readlink(dst); err != nil || got != "real" {
		t.Errorf("destination link text = %q (err %v), want %q", got, err, "real")
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Errorf("source link still present (lstat err = %v)", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("directory holds %d entries, want real and existing only (a temp name left behind?)", len(entries))
	}
}

// Epic 32 T3: when the fallback cannot put the link in place (here the
// destination is a non-empty directory, which a rename cannot replace), the
// move fails, the source link stays, and no temp name is left behind.
func TestMoveFileCrossFilesystemFallbackFailureKeepsTheSourceLink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Symlink("real", link); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "full")
	if err := os.Mkdir(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "real"), []byte("target bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	orig := renamePath
	renamePath = func(string, string) error { return syscall.EXDEV }
	t.Cleanup(func() { renamePath = orig })

	if result, err := MoveFile(MoveFileOptions{Source: link, Destination: dst}); err == nil {
		t.Fatalf("MoveFile succeeded (%+v), want an error", result)
	}
	if got, err := os.Readlink(link); err != nil || got != "real" {
		t.Errorf("source link = %q (err %v), want it left in place", got, err)
	}
	if b, err := os.ReadFile(filepath.Join(dst, "keep.txt")); err != nil || string(b) != "keep" {
		t.Errorf("destination contents disturbed: %q (err %v)", b, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Errorf("directory holds %d entries, want link, full and real only (a temp name left behind?)", len(entries))
	}
}
