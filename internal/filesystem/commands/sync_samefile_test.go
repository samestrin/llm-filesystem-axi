package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 36 T3 review: the text summary said "N skipped (not regular files)" for
// every skip, but a destination hard-linked to its source is a regular file
// skipped for another reason. The summary contradicted the detail line under
// it. It now gives the count alone and leaves the reason to each entry.
func TestSyncDirectoriesTextNamesAHardLinkSkipTruthfully(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "f.txt"), []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(src, "f.txt"), filepath.Join(dst, "f.txt")); err != nil {
		t.Skip("hard links unavailable:", err)
	}

	stdout, _, code := runCLI(t, "--format", "text", "sync-directories", "--source", src, "--dest", dst)

	if code != -1 {
		t.Errorf("exit = %d, want 0: a skip is not a failure", code)
	}
	assertFileContent(t, filepath.Join(dst, "f.txt"), "keep me")
	if !strings.Contains(stdout, "1 skipped") || !strings.Contains(stdout, "f.txt: same file as the destination") {
		t.Errorf("text output does not name the skipped hard link:\n%s", stdout)
	}
	if strings.Contains(stdout, "not regular files") {
		t.Errorf("text output calls a hard-linked regular file not a regular file:\n%s", stdout)
	}
}
