//go:build !windows

package commands

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Epic 31 T2: a FIFO in a sync source is skipped by design, so a sync whose only
// omission is a FIFO exits 0, names the FIFO, and does not tell the caller it
// "could not be read" — nothing tried to read it. The destination is checked
// too: exit 0 must not hide the FIFO being copied.
func TestSyncDirectoriesWithOnlyAFIFOSkippedExitsZero(t *testing.T) {
	src := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(src, "pipe"), 0o600); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	if err := os.WriteFile(filepath.Join(src, "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "out")

	stdout, _, code := runCLI(t, "--format", "text", "sync-directories", "--source", src, "--dest", dst)

	if code != -1 {
		t.Errorf("exit = %d, want 0: the only omission is a non-regular file", code)
	}
	if _, err := os.Lstat(filepath.Join(dst, "pipe")); !os.IsNotExist(err) {
		t.Errorf("the FIFO reached the destination (lstat err = %v)", err)
	}
	assertFileContent(t, filepath.Join(dst, "ok.txt"), "ok")
	if strings.Contains(stdout, "could not be read") {
		t.Errorf("text output says a skipped FIFO could not be read:\n%s", stdout)
	}
	if !strings.Contains(stdout, "1 skipped") || !strings.Contains(stdout, "pipe: not a regular file") {
		t.Errorf("text output does not name the skipped FIFO:\n%s", stdout)
	}
}
