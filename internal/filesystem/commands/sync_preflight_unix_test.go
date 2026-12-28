//go:build !windows

package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 51 T2: an unreadable source subtree must be a whole-run preflight error,
// not a partial sync that has already copied the entries before it. The dry run
// used to report a per-entry failure too, so asserting the top-level Error body
// is what makes both modes fail without checkTreeDestRegular.
func TestSyncDirectoriesRefusesAnUnreadableSourceTreeBeforeWriting(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	for _, run := range []struct {
		name string
		args []string
	}{
		{name: "dry run", args: []string{"--dry-run"}},
		{name: "real run", args: []string{"--confirm"}},
	} {
		t.Run(run.name, func(t *testing.T) {
			src, dst, locked, fifo := unreadableSourceTrees(t, 0o000)
			args := append([]string{"--format", "text", "sync-directories", "--source", src, "--dest", dst}, run.args...)

			stdout, _, code := runCLI(t, args...)
			if code != 1 {
				t.Errorf("exit = %d, want 1: %s", code, stdout)
			}
			if !strings.HasPrefix(stdout, "Error: ") {
				t.Errorf("output = %q, want a whole-run preflight error rather than a partial sync result", stdout)
			}
			if !strings.Contains(stdout, locked) {
				t.Errorf("output %q does not name the unreadable path %s", stdout, locked)
			}
			assertUnreadableTreeRefusalLeftDestination(t, src, dst, fifo)
		})
	}
}

// Epic 51 T2: a nested destination FIFO refuses the entire sync in both modes,
// before the replacement gate as well as before any write. The write-loop
// refusal remains only as a backstop for a destination that changes later.
func TestSyncDirectoriesRefusesANestedDestinationFIFOBeforeWriting(t *testing.T) {
	for _, run := range []struct {
		name string
		args []string
	}{
		{name: "dry run", args: []string{"--dry-run"}},
		{name: "real run without confirm"},
		{name: "real run with confirm", args: []string{"--confirm"}},
	} {
		t.Run(run.name, func(t *testing.T) {
			root := t.TempDir()
			src := filepath.Join(root, "src")
			dst := filepath.Join(root, "dst")
			for _, dir := range []string{filepath.Join(src, "sub"), filepath.Join(dst, "sub")} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{"a.txt", filepath.Join("sub", "pipe"), "z.txt"} {
				if err := os.WriteFile(filepath.Join(src, name), []byte("new"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			fifo := fifoIn(t, filepath.Join(dst, "sub"), "pipe")
			args := append([]string{"--format", "text", "sync-directories", "--source", src, "--dest", dst}, run.args...)

			stdout, _, code := runCLI(t, args...)
			if code != 1 {
				t.Errorf("exit = %d, want 1: %s", code, stdout)
			}
			if !strings.HasPrefix(stdout, "Error: ") || !strings.Contains(stdout, "not a regular file: "+fifo) {
				t.Errorf("output = %q, want a preflight error naming %s", stdout, fifo)
			}
			for _, name := range []string{"a.txt", "z.txt"} {
				if _, err := os.Lstat(filepath.Join(dst, name)); !os.IsNotExist(err) {
					t.Errorf("%s was written by a refused sync (lstat err = %v)", name, err)
				}
			}
			if info, err := os.Lstat(fifo); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
				t.Errorf("destination FIFO was not preserved (info = %v, err = %v)", info, err)
			}
		})
	}
}
