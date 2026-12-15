//go:build !windows

package core

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Epic 43 T1: epic 41 refused a pipe, socket or device as the top-level
// destination of a copy or move, but one nested inside an existing destination
// tree was still renamed over by the tree copy, and sync-directories replaced
// one the same way: the FIFO a reader was waiting on was destroyed and the
// operation reported success.

// nestedFIFOTrees builds src with a.txt, sub/pipe and z.txt, all regular, and
// an existing dst whose sub/pipe is a FIFO. It returns src, dst and the FIFO.
func nestedFIFOTrees(t *testing.T) (string, string, string) {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join(root, "src")
	dst := filepath.Join(root, "dst")
	for _, d := range []string{filepath.Join(src, "sub"), filepath.Join(dst, "sub")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"a.txt", filepath.Join("sub", "pipe"), "z.txt"} {
		if err := os.WriteFile(filepath.Join(src, f), []byte("new"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fifo := filepath.Join(dst, "sub", "pipe")
	if err := makeFIFO(fifo); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	return src, dst, fifo
}

// countTreeWrites swaps copyTreeFile for a counter of the files a tree copy
// writes. A rollback removes what a failed copy wrote, so the destination
// alone cannot show whether a refusal came before the first write.
func countTreeWrites(t *testing.T) *int {
	t.Helper()
	n := new(int)
	orig := copyTreeFile
	copyTreeFile = func(src, dst string) error {
		*n++
		return orig(src, dst)
	}
	t.Cleanup(func() { copyTreeFile = orig })
	return n
}

func assertFIFOKept(t *testing.T, fifo string) {
	t.Helper()
	if info, err := os.Lstat(fifo); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Errorf("destination FIFO %s was not left in place (lstat err = %v)", fifo, err)
	}
}

func assertRefusalNames(t *testing.T, err error, path string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "not a regular file: "+path) {
		t.Fatalf("error = %v, want not a regular file: %s", err, path)
	}
}

// A directory copy refuses before writing anything: neither the entry sorted
// before the FIFO nor the one after it reaches the destination.
func TestCopyFileDirectoryRefusesANestedDestinationFIFOBeforeWriting(t *testing.T) {
	src, dst, fifo := nestedFIFOTrees(t)
	writes := countTreeWrites(t)

	_, err := CopyFile(CopyFileOptions{Source: src, Destination: dst})
	assertRefusalNames(t, err, fifo)
	if *writes != 0 {
		t.Errorf("the copy wrote %d file(s) before refusing", *writes)
	}
	assertFIFOKept(t, fifo)
	for _, f := range []string{"a.txt", "z.txt"} {
		if _, err := os.Lstat(filepath.Join(dst, f)); !os.IsNotExist(err) {
			t.Errorf("%s was written by a refused copy (lstat err = %v)", f, err)
		}
	}
}

// move-file's cross-device fallback copies the tree with copyDirTracked. It
// refuses the same nested FIFO, writes nothing, and keeps the source.
func TestMoveFileFallbackRefusesANestedDestinationFIFO(t *testing.T) {
	src, dst, fifo := nestedFIFOTrees(t)

	orig := renamePath
	renamePath = func(string, string) error { return syscall.EXDEV }
	t.Cleanup(func() { renamePath = orig })
	writes := countTreeWrites(t)

	_, err := MoveFile(MoveFileOptions{Source: src, Destination: dst})
	assertRefusalNames(t, err, fifo)
	if *writes != 0 {
		t.Errorf("the move wrote %d file(s) before refusing", *writes)
	}
	assertFIFOKept(t, fifo)
	for _, f := range []string{"a.txt", filepath.Join("sub", "pipe"), "z.txt"} {
		if _, err := os.Stat(filepath.Join(src, f)); err != nil {
			t.Errorf("source %s gone after a refused move: %v", f, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(dst, "a.txt")); !os.IsNotExist(err) {
		t.Errorf("a.txt was written by a refused move (lstat err = %v)", err)
	}
}

// The backstop: a FIFO that appears after the preflight is still refused by
// the tree copy itself rather than renamed over.
func TestCopyDirTrackedRefusesADestinationFIFO(t *testing.T) {
	src, dst, fifo := nestedFIFOTrees(t)

	err := copyDirTracked(src, dst, &copyRecord{})
	assertRefusalNames(t, err, fifo)
	assertFIFOKept(t, fifo)
}

// sync-directories refuses only the entry over the FIFO, as a per-entry
// failure naming the path, and copies the others. --confirm is set because a
// FIFO at the destination counts as a replacement.
func TestSyncDirectoriesRefusesANestedDestinationFIFO(t *testing.T) {
	src, dst, fifo := nestedFIFOTrees(t)

	res := syncWithin(t, SyncDirectoriesOptions{Source: src, Destination: dst, Confirm: true})
	if res.Success || res.Failed != 1 {
		t.Errorf("success = %v, failed = %d; want the FIFO entry counted as failed", res.Success, res.Failed)
	}
	if len(res.Failures) != 1 || !strings.Contains(res.Failures[0], "not a regular file: "+fifo) {
		t.Errorf("failures = %q, want one naming %s", res.Failures, fifo)
	}
	assertFIFOKept(t, fifo)
	for _, f := range []string{"a.txt", "z.txt"} {
		if got, err := os.ReadFile(filepath.Join(dst, f)); err != nil || string(got) != "new" {
			t.Errorf("%s = %q (err %v), want it copied", f, got, err)
		}
	}
	if res.FilesCopied != 2 {
		t.Errorf("files_copied = %d, want 2", res.FilesCopied)
	}
}
