//go:build !windows

package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Epic 21 T1: a non-regular file is skipped by design, so its presence must not
// turn a replace with no matches into a failure. The regular file and FIFO on
// disk are checked too: exit 0 must not hide a write or a changed file type.
func TestSearchAndReplaceNoMatchWithOnlyNonRegularSkipsExitsZero(t *testing.T) {
	dir := t.TempDir()
	regular := filepath.Join(dir, "ordinary.txt")
	fifo := filepath.Join(dir, "pipe")
	if err := os.WriteFile(regular, []byte("nothing to replace\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}

	stdout, _, code := runCLI(t, "--format", "json",
		"search-and-replace", "--path", dir, "--pattern", "absent", "--replacement", "replacement")

	if code != -1 {
		t.Errorf("exit = %d, want 0: the only skip is a non-regular file", code)
	}
	assertFileContent(t, regular, "nothing to replace\n")
	info, err := os.Lstat(fifo)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeNamedPipe == 0 {
		t.Errorf("FIFO mode = %v, want a named pipe still on disk", info.Mode())
	}
	var got struct {
		Skipped []struct {
			Path   string `json:"path"`
			Reason string `json:"reason"`
		} `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("not one JSON document: %v: %q", err, stdout)
	}
	if len(got.Skipped) != 1 || got.Skipped[0].Path != fifo || got.Skipped[0].Reason != "not a regular file" {
		t.Errorf("skipped = %+v, want only the FIFO as not a regular file", got.Skipped)
	}
}

// Epic 16's guarantee remains: a matching regular file that cannot be written
// is a real failure, not a by-design non-regular skip. Check the original bytes
// rather than trusting the non-zero exit to mean the file was left alone.
func TestSearchAndReplaceUnwritableMatchExitsNonZeroAndLeavesFileUnchanged(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes despite file and directory permissions")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "read-only")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "match.txt")
	if err := os.WriteFile(file, []byte("foo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	_, _, code := runCLI(t, "--format", "json",
		"search-and-replace", "--path", root, "--pattern", "foo", "--replacement", "bar")

	if code != 1 {
		t.Errorf("exit = %d, want 1: the matching file could not be written", code)
	}
	assertFileContent(t, file, "foo\n")
}
