//go:build !windows

package core

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fifoTree makes a directory holding a regular file and a FIFO: a tree the
// copy fallback refuses before it writes anything.
func fifoTree(t *testing.T) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "tree")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := makeFIFO(filepath.Join(src, "pipe")); err != nil {
		t.Skipf("cannot make a FIFO: %v", err)
	}
	return src
}

// Epic 36 T2 (debt 5c13b24a9ffcdca9): MoveFile created the destination's
// parents before it knew the move would go ahead, so a move the copy fallback
// refused (a tree holding a FIFO) reported the refusal and still left new,
// empty directories behind. A refused move must leave nothing the call made.
func TestMoveFileRefusedLeavesNoNewParents(t *testing.T) {
	src := fifoTree(t)
	root := t.TempDir()
	first := filepath.Join(root, "one")
	second := filepath.Join(first, "two")
	dst := filepath.Join(second, "tree")
	forceCopyFallback(t)

	result, err := MoveFile(MoveFileOptions{Source: src, Destination: dst})
	if err == nil {
		t.Fatalf("MoveFile succeeded (%q) moving a tree that holds a FIFO", result.Message)
	}
	if !errors.Is(err, errNotRegularFile) {
		t.Errorf("error is not the FIFO refusal: %v", err)
	}
	for _, p := range []string{second, first} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s exists after a refused move (Lstat err %v); the call created it and must remove it", p, err)
		}
	}
	if _, err := os.Stat(root); err != nil {
		t.Errorf("%s existed before the move and is gone: %v", root, err)
	}
	if _, err := os.Stat(filepath.Join(src, "a.txt")); err != nil {
		t.Errorf("source tree damaged by a refused move: %v", err)
	}
}

// Epic 36 T2: the cleanup removes only what this call created. A parent that
// existed before the move, even an empty one, is the caller's and stays.
func TestMoveFileRefusedKeepsParentsThatExisted(t *testing.T) {
	src := fifoTree(t)
	existing := filepath.Join(t.TempDir(), "existing")
	if err := os.Mkdir(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	created := filepath.Join(existing, "new")
	dst := filepath.Join(created, "tree")
	forceCopyFallback(t)

	if _, err := MoveFile(MoveFileOptions{Source: src, Destination: dst}); err == nil {
		t.Fatal("MoveFile succeeded moving a tree that holds a FIFO")
	}
	if _, err := os.Lstat(created); !os.IsNotExist(err) {
		t.Errorf("%s exists after a refused move (Lstat err %v)", created, err)
	}
	if info, err := os.Stat(existing); err != nil || !info.IsDir() {
		t.Errorf("empty parent %s existed before the move and was removed: %v", existing, err)
	}
}

// Epic 36 T2: the file branch of the fallback cleans up the same way when the
// copy itself fails (an unreadable source), not only when it is refused.
func TestMoveFileFailedFileCopyLeavesNoNewParents(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-000 file")
	}
	src := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(src, []byte("a"), 0o000); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(t.TempDir(), "one")
	dst := filepath.Join(first, "two", "a.txt")
	forceCopyFallback(t)

	if _, err := MoveFile(MoveFileOptions{Source: src, Destination: dst}); err == nil {
		t.Fatal("MoveFile succeeded copying an unreadable file")
	}
	if _, err := os.Lstat(first); !os.IsNotExist(err) {
		t.Errorf("%s exists after a failed move (Lstat err %v)", first, err)
	}
	if _, err := os.Lstat(src); err != nil {
		t.Errorf("source gone after a failed move: %v", err)
	}
}

// Epic 36 T2: mkdirAllTracked reports exactly the directories it made, deepest
// first, which is the order removeCreatedDirs needs to empty them; a directory
// that was already there is never in the list, so it is never removed.
func TestMkdirAllTrackedReportsOnlyWhatItCreated(t *testing.T) {
	root := t.TempDir()
	deep := filepath.Join(root, "a", "b", "c")
	created, err := mkdirAllTracked(deep)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{deep, filepath.Join(root, "a", "b"), filepath.Join(root, "a")}
	if len(created) != len(want) {
		t.Fatalf("created %v, want %v", created, want)
	}
	for i := range want {
		if created[i] != want[i] {
			t.Errorf("created[%d] = %s, want %s", i, created[i], want[i])
		}
	}
	again, err := mkdirAllTracked(deep)
	if err != nil || len(again) != 0 {
		t.Errorf("second call created %v (err %v); every directory already existed", again, err)
	}

	// A path under a regular file cannot be made; nothing is reported created.
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if created, err := mkdirAllTracked(filepath.Join(file, "x", "y")); err == nil || len(created) != 0 {
		t.Errorf("under a regular file: created %v, err %v; want an error and nothing created", created, err)
	}
}
