//go:build !windows

package commands

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 36 T1 (debt ca242a77e1611937, HIGH): move-file out of a read-only
// directory. The rename fails (EACCES), MoveFile falls back to copy-then-
// remove, and the remove fails too. It used to drop that error and print
// "Moved", exit 0, with the file in both places. It must exit 1, say the copy
// is complete and the source is still in place, and leave both on disk.
func TestMoveFileOutOfAReadOnlyDirectoryExitsOneAndKeepsBoth(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "a.txt")
	want := []byte("the only copy of this data")
	if err := os.WriteFile(src, want, 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "a.txt")
	if err := os.Chmod(srcDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(srcDir, 0o755) })

	stdout, _, code := runCLI(t, "--format", "text", "move-file", "--source", src, "--dest", dst)
	if code != 1 {
		t.Errorf("exit = %d, want 1: %q", code, stdout)
	}
	for _, part := range []string{dst + " holds a complete copy", "source is still in place at " + src} {
		if !strings.Contains(stdout, part) {
			t.Errorf("output %q does not say %q", stdout, part)
		}
	}
	for _, p := range []string{src, dst} {
		got, err := os.ReadFile(p)
		if err != nil {
			t.Errorf("%s: %v", p, err)
		} else if !bytes.Equal(got, want) {
			t.Errorf("%s holds %q, want %q", p, got, want)
		}
	}
}
