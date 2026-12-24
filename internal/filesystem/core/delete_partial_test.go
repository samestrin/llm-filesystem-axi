package core

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Epic 48 T1 adversarial case: another process can add an entry while a
// recursive delete is underway. The after snapshot can therefore be larger
// than the before one; reporting must include the new path, not panic while
// sizing the removed list from the difference between the two tree sizes.
func TestRemoveDirectoryTrackedIncludesPathsCreatedDuringDelete(t *testing.T) {
	root := filepath.Join(t.TempDir(), "dd")
	aaa := filepath.Join(root, "aaa")
	zzz := filepath.Join(root, "zzz")
	removedFile := filepath.Join(aaa, "f1")
	remainingFile := filepath.Join(zzz, "f2")
	newFile := filepath.Join(zzz, "new")
	for _, dir := range []string{aaa, zzz} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{removedFile, remainingFile} {
		if err := os.WriteFile(path, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	originalRemoveAll := removeAll
	removeAll = func(string) error {
		if err := os.Remove(removedFile); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(aaa); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(newFile, []byte("new"), 0o644); err != nil {
			t.Fatal(err)
		}
		return &fs.PathError{Op: "unlinkat", Path: remainingFile, Err: fs.ErrPermission}
	}
	t.Cleanup(func() { removeAll = originalRemoveAll })

	err := removeDirectoryTracked(root)
	var partial *PartialDeleteError
	if !errors.As(err, &partial) {
		t.Fatalf("error = %v, want a PartialDeleteError", err)
	}
	if want := []string{aaa, removedFile}; !reflect.DeepEqual(partial.Removed, want) {
		t.Errorf("removed = %q, want %q", partial.Removed, want)
	}
	if want := []string{root, zzz, remainingFile, newFile}; !reflect.DeepEqual(partial.Remaining, want) {
		t.Errorf("remaining = %q, want %q", partial.Remaining, want)
	}
	if _, err := os.Lstat(newFile); err != nil {
		t.Errorf("the reported new path is not on disk: %v", err)
	}
}

// Epic 48 T1 coverage: a delete can fail before it removes anything. Its
// report must say "removed: none" and return an empty removed list, while
// still naming the root that remains.
func TestRemoveDirectoryTrackedReportsWhenNothingWasRemoved(t *testing.T) {
	root := filepath.Join(t.TempDir(), "dd")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	originalRemoveAll := removeAll
	removeAll = func(string) error {
		return &fs.PathError{Op: "unlinkat", Path: root, Err: fs.ErrPermission}
	}
	t.Cleanup(func() { removeAll = originalRemoveAll })

	err := removeDirectoryTracked(root)
	var partial *PartialDeleteError
	if !errors.As(err, &partial) {
		t.Fatalf("error = %v, want a PartialDeleteError", err)
	}
	if len(partial.Removed) != 0 {
		t.Errorf("removed = %q, want none", partial.Removed)
	}
	if want := []string{root}; !reflect.DeepEqual(partial.Remaining, want) {
		t.Errorf("remaining = %q, want %q", partial.Remaining, want)
	}
	if !strings.Contains(err.Error(), "removed: none") {
		t.Errorf("error %q does not say no paths were removed", err)
	}
}

// Epic 48 T1 adversarial case: a directory can be readable before the delete
// and unreadable afterward. Its children were present in the before snapshot,
// but the failed after walk cannot prove they were removed; only the siblings
// known to be gone may appear in the removed list.
func TestRemoveDirectoryTrackedDoesNotGuessBelowUninspectedDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-000 directory")
	}
	root := filepath.Join(t.TempDir(), "dd")
	aaa := filepath.Join(root, "aaa")
	zzz := filepath.Join(root, "zzz")
	removedFile := filepath.Join(aaa, "f1")
	remainingFile := filepath.Join(zzz, "f2")
	for _, dir := range []string{aaa, zzz} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{removedFile, remainingFile} {
		if err := os.WriteFile(path, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	originalRemoveAll := removeAll
	removeAll = func(string) error {
		if err := os.Remove(removedFile); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(aaa); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(zzz, 0); err != nil {
			t.Fatal(err)
		}
		return &fs.PathError{Op: "unlinkat", Path: remainingFile, Err: fs.ErrPermission}
	}
	t.Cleanup(func() {
		removeAll = originalRemoveAll
		os.Chmod(zzz, 0o755)
	})

	err := removeDirectoryTracked(root)
	var partial *PartialDeleteError
	if !errors.As(err, &partial) {
		t.Fatalf("error = %v, want a PartialDeleteError", err)
	}
	if want := []string{aaa, removedFile}; !reflect.DeepEqual(partial.Removed, want) {
		t.Errorf("removed = %q, want %q", partial.Removed, want)
	}
	if want := []string{root, zzz}; !reflect.DeepEqual(partial.Remaining, want) {
		t.Errorf("remaining = %q, want %q", partial.Remaining, want)
	}
	if want := []string{zzz}; !reflect.DeepEqual(partial.Uninspected, want) {
		t.Errorf("uninspected = %q, want %q", partial.Uninspected, want)
	}
}
