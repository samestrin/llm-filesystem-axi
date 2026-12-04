package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// search-and-replace took the edit lock for every file it read, matched or
// not, and for a dry run that writes nothing: a replace across a large tree
// serialised against every append and edit in each directory it passed
// through (epic 26 T1). It now reads and matches unlocked and locks only a
// file it is about to write.

// countEditLocks swaps the lock hook for a counter, restored at cleanup.
func countEditLocks(t *testing.T) *int {
	t.Helper()
	n := 0
	previous := editLockTaken
	editLockTaken = func() { n++ }
	t.Cleanup(func() { editLockTaken = previous })
	return &n
}

// lockCountFixture lays out three files that do not hold "foo" and one that
// does, and returns the directory and the matching file.
func lockCountFixture(t *testing.T) (dir, match string) {
	t.Helper()
	dir = t.TempDir()
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("nothing here\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	match = filepath.Join(dir, "m.txt")
	if err := os.WriteFile(match, []byte("foo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, match
}

func TestSearchAndReplaceLocksOnlyTheFilesItWrites(t *testing.T) {
	dir, match := lockCountFixture(t)
	locks := countEditLocks(t)

	res, err := SearchAndReplace(SearchReplaceOptions{Path: dir, Pattern: "foo", Replacement: "bar"})
	if err != nil {
		t.Fatalf("SearchAndReplace: %v", err)
	}
	if *locks != 1 {
		t.Errorf("lock acquisitions = %d, want 1: only the matching file is written", *locks)
	}
	if res.FilesModified != 1 || res.TotalChanges != 1 {
		t.Errorf("files_modified=%d total_changes=%d, want 1 and 1", res.FilesModified, res.TotalChanges)
	}
	if got, _ := os.ReadFile(match); string(got) != "bar\n" {
		t.Errorf("matching file = %q, want the replacement written", got)
	}
}

func TestSearchAndReplaceNoMatchTakesNoLock(t *testing.T) {
	dir, match := lockCountFixture(t)
	if err := os.Remove(match); err != nil {
		t.Fatal(err)
	}
	locks := countEditLocks(t)

	res, err := SearchAndReplace(SearchReplaceOptions{Path: dir, Pattern: "foo", Replacement: "bar"})
	if err != nil {
		t.Fatalf("SearchAndReplace: %v", err)
	}
	if *locks != 0 {
		t.Errorf("lock acquisitions = %d, want 0 for files that do not match", *locks)
	}
	if res.FilesModified != 0 || len(res.Results) != 0 {
		t.Errorf("files_modified=%d results=%d, want none", res.FilesModified, len(res.Results))
	}
}

// A dry run writes nothing, so it takes no lock, and its preview carries no
// lock note: there was no lock to fail.
func TestSearchAndReplaceDryRunTakesNoLock(t *testing.T) {
	dir, match := lockCountFixture(t)
	locks := countEditLocks(t)

	res, err := SearchAndReplace(SearchReplaceOptions{Path: dir, Pattern: "foo", Replacement: "bar", DryRun: true})
	if err != nil {
		t.Fatalf("SearchAndReplace: %v", err)
	}
	if *locks != 0 {
		t.Errorf("lock acquisitions = %d, want 0 for a dry run", *locks)
	}
	if len(res.Results) != 1 || res.Results[0].Message != "Would modify" {
		t.Errorf("results = %+v, want one plain \"Would modify\" preview", res.Results)
	}
	if got, _ := os.ReadFile(match); string(got) != "foo\n" {
		t.Errorf("dry run changed the file to %q", got)
	}
}

// Matching unlocked leaves a window: another writer can change the file
// between that read and the locked write. Writing the first read's result
// would drop that writer's update, and counting from it would report matches
// the file no longer holds. The hook runs with the lock held, so a write in it
// is a writer that finished just before this one got the lock.
func TestSearchAndReplaceRereadsAFileChangedBeforeTheLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("foo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	previous := editLockTaken
	editLockTaken = func() {
		if err := os.WriteFile(path, []byte("foo foo kept\n"), 0o644); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { editLockTaken = previous })

	res, err := SearchAndReplace(SearchReplaceOptions{Path: dir, Pattern: "foo", Replacement: "bar"})
	if err != nil {
		t.Fatalf("SearchAndReplace: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "bar bar kept\n" {
		t.Errorf("file = %q, want the other writer's update kept and both matches replaced", got)
	}
	if res.TotalChanges != 2 || len(res.Results) != 1 || res.Results[0].Changes != 2 {
		t.Errorf("total_changes=%d results=%+v, want 2 changes counted from the fresh content", res.TotalChanges, res.Results)
	}
}

// If the other writer removed every match, there is nothing left to replace:
// the file is left as that writer made it and no result claims a change.
func TestSearchAndReplaceWritesNothingWhenTheFreshContentNoLongerMatches(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("foo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	previous := editLockTaken
	editLockTaken = func() {
		if err := os.WriteFile(path, []byte("gone\n"), 0o644); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { editLockTaken = previous })

	res, err := SearchAndReplace(SearchReplaceOptions{Path: dir, Pattern: "foo", Replacement: "bar"})
	if err != nil {
		t.Fatalf("SearchAndReplace: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "gone\n" {
		t.Errorf("file = %q, want the other writer's content untouched", got)
	}
	if res.FilesModified != 0 || res.TotalChanges != 0 || len(res.Results) != 0 || len(res.Skipped) != 0 {
		t.Errorf("result = %+v, want no modification, change, result or skip reported", res)
	}
}

// A file that cannot be read again under the lock must not be written from
// the unlocked read, which may be stale: it is listed under skipped with the
// read error, and no result claims a change.
func TestSearchAndReplaceSkipsAFileItCannotRereadUnderTheLock(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("foo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	previous := editLockTaken
	editLockTaken = func() {
		if err := os.Remove(path); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(func() { editLockTaken = previous })

	res, err := SearchAndReplace(SearchReplaceOptions{Path: dir, Pattern: "foo", Replacement: "bar"})
	if err != nil {
		t.Fatalf("SearchAndReplace: %v", err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Errorf("stat after replace = %v, want the file still absent: nothing may be written from the stale read", statErr)
	}
	if res.FilesModified != 0 || res.TotalChanges != 0 || len(res.Results) != 0 {
		t.Errorf("result = %+v, want no modification or change reported", res)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].Path != path || !strings.Contains(res.Skipped[0].Reason, "no such file") {
		t.Errorf("skipped = %+v, want %s listed with the re-read error", res.Skipped, path)
	}
}
