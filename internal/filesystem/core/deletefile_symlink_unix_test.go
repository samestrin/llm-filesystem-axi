//go:build !windows

package core

import (
	"os"
	"path/filepath"
	"testing"
)

// Epic 32 T4: only a missing target makes a deleted link dangling, as in
// GetFileInfo. A loop's target cannot be found either, but not because it is
// absent, so the delete claims neither that the target survived nor that there
// was none; it still names the link and its text.
func TestDeleteFileOfALoopingLinkIsNeitherDanglingNorUntouched(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a")
	if err := os.Symlink("b", a); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a", filepath.Join(dir, "b")); err != nil {
		t.Fatal(err)
	}

	result, err := DeleteFile(DeleteFileOptions{Path: a})
	if err != nil {
		t.Fatalf("DeleteFile: %v", err)
	}
	if !result.Symlink || result.Target != "b" {
		t.Errorf("symlink = %v, target = %q; want true, %q", result.Symlink, result.Target, "b")
	}
	if result.Dangling || result.TargetUntouched {
		t.Errorf("dangling = %v, target_untouched = %v; want both false for a loop", result.Dangling, result.TargetUntouched)
	}
	if _, err := os.Lstat(a); !os.IsNotExist(err) {
		t.Errorf("the link is still there (lstat err = %v)", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "b")); err != nil {
		t.Errorf("the other link of the loop was removed: %v", err)
	}
}
