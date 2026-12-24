package core

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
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
