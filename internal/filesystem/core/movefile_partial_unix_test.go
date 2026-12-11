//go:build !windows

package core

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// failTreeCopyAfter makes the tree copy's (n+1)th file copy fail with EIO, so
// a move's copy fallback stops part-way with n files already written.
func failTreeCopyAfter(t *testing.T, n int) {
	t.Helper()
	orig := copyTreeFile
	calls := 0
	copyTreeFile = func(src, dst string) error {
		calls++
		if calls > n {
			return syscall.EIO
		}
		return orig(src, dst)
	}
	t.Cleanup(func() { copyTreeFile = orig })
}

// writeTree writes files (relative path -> content) under root.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// assertTree fails for each file under root whose content is not as given.
func assertTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, want := range files {
		got, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Errorf("%s: %v", rel, err)
		} else if !bytes.Equal(got, []byte(want)) {
			t.Errorf("%s holds %q, want %q", rel, got, want)
		}
	}
}

// assertGone fails for each path under root that still exists.
func assertGone(t *testing.T, root string, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		if _, err := os.Lstat(filepath.Join(root, rel)); !os.IsNotExist(err) {
			t.Errorf("%s still exists after the failed move (lstat err %v)", rel, err)
		}
	}
}

// Epic 40 T1 (debt 8447978cf8ed67a8): a move whose copy fallback failed
// part-way removed only the empty directories it had made, so the files
// already copied stayed at the destination and the error did not say so. The
// caller saw a failed move and a destination it believed untouched. The files
// and directories the copy made must go; an existing destination's untouched
// files survive; a file the copy overwrote cannot be restored, so it is kept
// and the error names it; the source tree is still whole.
func TestMoveFileFailedCopyRemovesWhatItWrote(t *testing.T) {
	src := filepath.Join(t.TempDir(), "tree")
	srcFiles := map[string]string{
		"a.txt":     "new a",
		"b.txt":     "new b",
		"sub/c.txt": "new c",
		"z.txt":     "never copied",
	}
	writeTree(t, src, srcFiles)
	dst := filepath.Join(t.TempDir(), "tree")
	writeTree(t, dst, map[string]string{"a.txt": "old a", "keep.txt": "untouched"})
	forceCopyFallback(t)
	failTreeCopyAfter(t, 3) // a.txt, b.txt, sub/c.txt are written; z.txt fails

	result, err := MoveFile(MoveFileOptions{Source: src, Destination: dst})
	if err == nil {
		t.Fatalf("MoveFile succeeded (%q) with the copy failed part-way", result.Message)
	}

	assertTree(t, src, srcFiles)
	assertGone(t, dst, "b.txt", "sub", "z.txt")
	// a.txt was overwritten: the old bytes are gone, and the new ones are kept
	// rather than deleted, which would lose both versions.
	assertTree(t, dst, map[string]string{"a.txt": "new a", "keep.txt": "untouched"})
	msg := err.Error()
	for _, part := range []string{"input/output error", "overwritten", filepath.Join(dst, "a.txt"), "cannot be restored"} {
		if !strings.Contains(msg, part) {
			t.Errorf("error %q does not say %q", msg, part)
		}
	}
	if strings.Contains(msg, "keep.txt") {
		t.Errorf("error %q names keep.txt, which the copy never touched", msg)
	}
}

// Epic 40 T1: the same failure into a destination this call created removes
// the whole partial copy and the destination itself, leaving no trace.
func TestMoveFileFailedCopyIntoNewDestinationLeavesNothing(t *testing.T) {
	src := filepath.Join(t.TempDir(), "tree")
	srcFiles := map[string]string{"a.txt": "a", "b.txt": "b"}
	writeTree(t, src, srcFiles)
	dst := filepath.Join(t.TempDir(), "tree")
	forceCopyFallback(t)
	failTreeCopyAfter(t, 1)

	if _, err := MoveFile(MoveFileOptions{Source: src, Destination: dst}); err == nil {
		t.Fatal("MoveFile succeeded with the copy failed part-way")
	} else if strings.Contains(err.Error(), "overwritten") {
		t.Errorf("error %q reports an overwrite into a new destination", err)
	}
	assertTree(t, src, srcFiles)
	assertGone(t, dst, "")
}

// Epic 40 T1: when the cleanup itself cannot remove a file the copy wrote,
// the error must say a partial copy is left, where, and how much; a bare
// "failed to move directory" would let the caller think the destination
// was clean.
func TestMoveFileFailedCopyNamesWhatCleanupLeft(t *testing.T) {
	src := filepath.Join(t.TempDir(), "tree")
	srcFiles := map[string]string{"a.txt": "a", "b.txt": "b", "c.txt": "c"}
	writeTree(t, src, srcFiles)
	dst := filepath.Join(t.TempDir(), "tree")
	forceCopyFallback(t)
	failTreeCopyAfter(t, 2)
	stuck := filepath.Join(dst, "b.txt")
	orig := removePath
	removePath = func(name string) error {
		if name == stuck {
			return &os.PathError{Op: "remove", Path: name, Err: syscall.EACCES}
		}
		return orig(name)
	}
	t.Cleanup(func() { removePath = orig })

	_, err := MoveFile(MoveFileOptions{Source: src, Destination: dst})
	if err == nil {
		t.Fatal("MoveFile succeeded with the copy failed part-way")
	}
	assertTree(t, src, srcFiles)
	assertGone(t, dst, "a.txt", "c.txt")
	// b.txt and the destination directory holding it are what is left.
	assertTree(t, dst, map[string]string{"b.txt": "b"})
	msg := err.Error()
	for _, part := range []string{"partial copy at " + dst, "2 paths left behind", stuck, "permission denied"} {
		if !strings.Contains(msg, part) {
			t.Errorf("error %q does not say %q", msg, part)
		}
	}
}

// Epic 40 T1: a subdirectory another process makes at the destination while
// the copy runs is not this call's, so the cleanup leaves it and what is in it.
func TestMoveFileFailedCopyKeepsAForeignSubdirectory(t *testing.T) {
	src := filepath.Join(t.TempDir(), "tree")
	srcFiles := map[string]string{"sub/a.txt": "a", "z.txt": "z"}
	writeTree(t, src, srcFiles)
	dst := filepath.Join(t.TempDir(), "tree")
	sub := filepath.Join(dst, "sub")
	raceAtDestination(t, sub, func() { writeTree(t, sub, map[string]string{"theirs.txt": "theirs"}) })
	forceCopyFallback(t)
	failTreeCopyAfter(t, 1)

	_, err := MoveFile(MoveFileOptions{Source: src, Destination: dst})
	if err == nil {
		t.Fatal("MoveFile succeeded with the copy failed part-way")
	}
	assertTree(t, src, srcFiles)
	assertTree(t, sub, map[string]string{"theirs.txt": "theirs"})
	assertGone(t, sub, "a.txt")
	if !strings.Contains(err.Error(), "input/output error") {
		t.Errorf("error %q does not carry the copy failure; the race should have been tolerated", err)
	}
}
