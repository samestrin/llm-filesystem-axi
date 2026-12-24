//go:build !windows

package core

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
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

// failMkdirAfter makes the nth directory creation in mkdirAllTracked fail, so
// a test can stop it part-way through a chain of missing parents.
func failMkdirAfter(t *testing.T, n int) {
	t.Helper()
	orig := makeDir
	calls := 0
	makeDir = func(name string, perm os.FileMode) error {
		calls++
		if calls > n {
			return syscall.EACCES
		}
		return orig(name, perm)
	}
	t.Cleanup(func() { makeDir = orig })
}

// Epic 36 T2 (review): a move whose parent creation fails part-way removes the
// parents it did make before reporting the failure.
func TestMoveFileFailedParentCreationLeavesNoNewParents(t *testing.T) {
	src := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(src, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(t.TempDir(), "one")
	dst := filepath.Join(first, "two", "a.txt")
	failMkdirAfter(t, 1)

	if _, err := MoveFile(MoveFileOptions{Source: src, Destination: dst}); err == nil {
		t.Fatal("MoveFile succeeded with its destination directory uncreatable")
	}
	if _, err := os.Lstat(first); !os.IsNotExist(err) {
		t.Errorf("%s exists after a failed move (Lstat err %v)", first, err)
	}
	if _, err := os.Lstat(src); err != nil {
		t.Errorf("source gone after a failed move: %v", err)
	}
}

// Epic 36 T2 (review): the directory branch cleans up when copyDir itself
// fails, not only when checkTreeRegular refuses. An unreadable source
// directory passes the regular-file check, then copyDir makes the destination
// directory and fails to list the source: that empty destination and the
// parents above it were all made by this call and must go.
func TestMoveFileFailedDirCopyLeavesNoNewParents(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-300 directory")
	}
	src := filepath.Join(t.TempDir(), "tree")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(src, 0o300); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(src, 0o755) })
	first := filepath.Join(t.TempDir(), "one")
	dst := filepath.Join(first, "two", "tree")
	forceCopyFallback(t)

	if _, err := MoveFile(MoveFileOptions{Source: src, Destination: dst}); err == nil {
		t.Fatal("MoveFile succeeded copying an unreadable directory")
	}
	if _, err := os.Lstat(first); !os.IsNotExist(err) {
		t.Errorf("%s exists after a failed move (Lstat err %v)", first, err)
	}
	if _, err := os.Lstat(src); err != nil {
		t.Errorf("source gone after a failed move: %v", err)
	}
}

// Epic 36 T2 (review): a directory another process makes between the check and
// the mkdir is not this call's, so it is never reported created and never
// removed, even when the creation then fails.
func TestMkdirAllTrackedNeverClaimsAForeignPath(t *testing.T) {
	root := t.TempDir()
	foreignDir := filepath.Join(root, "a")
	orig := makeDir
	makeDir = func(name string, perm os.FileMode) error {
		if name == foreignDir {
			os.Mkdir(name, perm) // another process wins the race
			return syscall.EEXIST
		}
		return orig(name, perm)
	}
	t.Cleanup(func() { makeDir = orig })

	created, err := mkdirAllTracked(filepath.Join(foreignDir, "b"))
	if err != nil {
		t.Fatal(err)
	}
	if len(created) != 1 || created[0] != filepath.Join(foreignDir, "b") {
		t.Errorf("created %v, want only %s; %s was made by someone else", created, filepath.Join(foreignDir, "b"), foreignDir)
	}

	// A regular file put where a directory was expected fails the creation;
	// it is not reported created, so cleanup cannot delete it.
	foreignFile := filepath.Join(root, "f")
	makeDir = func(name string, perm os.FileMode) error {
		if name == foreignFile {
			os.WriteFile(name, nil, 0o644)
			return syscall.EEXIST
		}
		return orig(name, perm)
	}
	created, err = mkdirAllTracked(filepath.Join(foreignFile, "x"))
	if err == nil || len(created) != 0 {
		t.Errorf("created %v, err %v; want an error and nothing claimed", created, err)
	}
	removeCreatedDirs(created)
	if _, err := os.Lstat(foreignFile); err != nil {
		t.Errorf("foreign file %s removed: %v", foreignFile, err)
	}
}

// raceAtDestination makes the mkdir of dst lose a race: foreign is called to
// put another process's entry there first, and the mkdir reports EEXIST.
func raceAtDestination(t *testing.T, dst string, foreign func()) {
	t.Helper()
	orig := makeDir
	makeDir = func(name string, perm os.FileMode) error {
		if name == dst {
			foreign()
			return syscall.EEXIST
		}
		return orig(name, perm)
	}
	t.Cleanup(func() { makeDir = orig })
}

// Epic 36 T2 (review): the directory branch claimed the destination root from
// an earlier Lstat, so an entry another process put there before copyDir ran
// was removed by the cleanup as if this call had made it. Only a mkdir this
// call made counts; a foreign empty directory or file at the destination is
// left alone when the move then fails. The source is readable and the copy
// failure is injected because epic 49 T1 refuses an unreadable source during
// preflight, before this destination race can happen.
func TestMoveFileFailedDirCopyKeepsAForeignDestination(t *testing.T) {
	for _, tc := range []struct {
		name    string
		foreign func(string)
	}{
		{"empty directory", func(p string) { os.Mkdir(p, 0o755) }},
		{"regular file", func(p string) { os.WriteFile(p, []byte("theirs"), 0o644) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "tree")
			if err := os.Mkdir(src, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("ours"), 0o644); err != nil {
				t.Fatal(err)
			}
			dst := filepath.Join(t.TempDir(), "one", "tree")
			raceAtDestination(t, dst, func() { tc.foreign(dst) })
			forceCopyFallback(t)
			failTreeCopyAfter(t, 0)

			if _, err := MoveFile(MoveFileOptions{Source: src, Destination: dst}); err == nil {
				t.Fatal("MoveFile succeeded with the copy failed")
			}
			if _, err := os.Lstat(dst); err != nil {
				t.Errorf("foreign %s at %s removed by the cleanup: %v", tc.name, dst, err)
			}
		})
	}
}
