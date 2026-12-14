//go:build !windows

package core

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Epic 41 T2: a directory copy that failed part-way left every file it had
// already written at the destination, and the error did not say so, so the
// caller saw a failed copy and a destination it believed untouched. The files
// and directories the copy made must go; a file that was already there and
// the copy never reached survives; the source is whole.
func TestCopyFileFailedDirCopyRemovesWhatItWrote(t *testing.T) {
	src := filepath.Join(t.TempDir(), "tree")
	srcFiles := map[string]string{"a.txt": "a", "b.txt": "b", "sub/c.txt": "c"}
	writeTree(t, src, srcFiles)
	dst := filepath.Join(t.TempDir(), "tree")
	writeTree(t, dst, map[string]string{"keep.txt": "untouched"})
	failTreeCopyAfter(t, 1) // a.txt is written; b.txt fails

	result, err := CopyFile(CopyFileOptions{Source: src, Destination: dst})
	if err == nil {
		t.Fatalf("CopyFile succeeded (%q) with the copy failed part-way", result.Message)
	}

	assertTree(t, src, srcFiles)
	assertGone(t, dst, "a.txt", "b.txt", "sub")
	assertTree(t, dst, map[string]string{"keep.txt": "untouched"})
	if msg := err.Error(); !strings.Contains(msg, "input/output error") {
		t.Errorf("error %q does not name the copy failure", msg)
	}
}

// Epic 41 T2: a destination file whose Lstat failed for a reason other than
// "does not exist" (here a parent without search permission) was recorded as
// overwritten, so the error claimed a file had been replaced when nothing was
// known about it. Only a file Lstat found may be named as overwritten.
func TestCopyFileUnreadableParentIsNotClaimedOverwritten(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	src := filepath.Join(t.TempDir(), "tree")
	writeTree(t, src, map[string]string{"sub/c.txt": "c", "z.txt": "z"})
	dst := filepath.Join(t.TempDir(), "tree")
	locked := filepath.Join(dst, "sub")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	// A copy into the locked directory reports success without writing, so
	// only the bookkeeping decides what the error claims; the next file fails.
	orig := copyTreeFile
	copyTreeFile = func(s, d string) error {
		if filepath.Dir(d) == locked {
			return nil
		}
		return syscall.EIO
	}
	t.Cleanup(func() { copyTreeFile = orig })

	_, err := CopyFile(CopyFileOptions{Source: src, Destination: dst})
	if err == nil {
		t.Fatal("CopyFile succeeded with the copy failed")
	}
	if msg := err.Error(); strings.Contains(msg, "overwritten") {
		t.Errorf("error %q claims an overwrite of a file whose state was never known", msg)
	}
}

// Epic 41 T2: CopyFile made missing destination parents with a bare MkdirAll,
// so a copy that then failed left those new directories behind. They are
// this call's own and must go with the rest of the partial copy.
func TestCopyFileFailedDirCopyRemovesTheParentsItMade(t *testing.T) {
	src := filepath.Join(t.TempDir(), "tree")
	srcFiles := map[string]string{"a.txt": "a", "b.txt": "b"}
	writeTree(t, src, srcFiles)
	base := t.TempDir()
	dst := filepath.Join(base, "new1", "new2", "tree")
	failTreeCopyAfter(t, 1)

	if _, err := CopyFile(CopyFileOptions{Source: src, Destination: dst}); err == nil {
		t.Fatal("CopyFile succeeded with the copy failed part-way")
	}

	assertTree(t, src, srcFiles)
	assertGone(t, base, "new1")
}

// Epic 41 T2: the parents CopyFile makes are removed on every failure path,
// not only a failed directory copy: a parent chain that fails part-way, and a
// single-file copy that fails after its parents were made (here an unreadable
// source, which Stat passes and the open refuses).
func TestCopyFileFailureRemovesTheParentsItMade(t *testing.T) {
	newSrc := func(t *testing.T) string {
		src := filepath.Join(t.TempDir(), "a.txt")
		if err := os.WriteFile(src, []byte("a"), 0o644); err != nil {
			t.Fatal(err)
		}
		return src
	}
	t.Run("parent chain fails part-way", func(t *testing.T) {
		src := newSrc(t)
		first := filepath.Join(t.TempDir(), "one")
		failMkdirAfter(t, 1)
		if _, err := CopyFile(CopyFileOptions{Source: src, Destination: filepath.Join(first, "two", "a.txt")}); err == nil {
			t.Fatal("CopyFile succeeded with its destination directory uncreatable")
		}
		if _, err := os.Lstat(first); !os.IsNotExist(err) {
			t.Errorf("%s exists after a failed copy (Lstat err %v)", first, err)
		}
	})
	t.Run("file copy fails", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads a mode-000 file")
		}
		src := newSrc(t)
		if err := os.Chmod(src, 0o000); err != nil {
			t.Fatal(err)
		}
		first := filepath.Join(t.TempDir(), "one")
		if _, err := CopyFile(CopyFileOptions{Source: src, Destination: filepath.Join(first, "two", "a.txt")}); err == nil {
			t.Fatal("CopyFile succeeded with an unreadable source")
		}
		if _, err := os.Lstat(first); !os.IsNotExist(err) {
			t.Errorf("%s exists after a failed copy (Lstat err %v)", first, err)
		}
	})
}
