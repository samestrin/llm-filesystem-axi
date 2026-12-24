//go:build !windows

package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 49 T1: an unreadable source subdirectory made every tree preflight skip
// the rest of that subtree. copy-file then wrote the entries before it, and
// move-file's copy fallback reported the later copy failure. Both commands must
// refuse during preflight, name the unreadable directory, and add nothing to
// the destination; the nested FIFO makes skipping the subtree observable.
func TestCopyMoveRefuseAnUnreadableSourceTreeBeforeWriting(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	for _, command := range []string{"copy-file", "move-file"} {
		t.Run(command, func(t *testing.T) {
			src, dst, locked, fifo := unreadableSourceTrees(t, 0o000)
			stdout, _, code := runCLI(t, "--format", "text", command, "--source", src, "--dest", dst, "--confirm")
			if code != 1 {
				t.Errorf("exit = %d, want 1: %s", code, stdout)
			}
			if !strings.Contains(stdout, locked) {
				t.Errorf("output %q does not name the unreadable path %s", stdout, locked)
			}
			operationFailure := "failed to copy directory"
			if command == "move-file" {
				operationFailure = "failed to move directory"
			}
			if strings.Contains(stdout, operationFailure) {
				t.Errorf("output %q reports a later operation failure, want a preflight refusal", stdout)
			}
			assertUnreadableTreeRefusalLeftDestination(t, src, dst, fifo)
		})
	}
}

// A readable tree keeps the existing nested-destination FIFO refusal: the new
// walk-error propagation must not turn an ordinary preflight into a copy.
func TestCopyMoveStillRefuseANestedFIFOInAReadableTree(t *testing.T) {
	for _, command := range []string{"copy-file", "move-file"} {
		t.Run(command, func(t *testing.T) {
			src, dst, _, fifo := unreadableSourceTrees(t, 0o755)
			stdout, _, code := runCLI(t, "--format", "text", command, "--source", src, "--dest", dst, "--confirm")
			if code != 1 {
				t.Errorf("exit = %d, want 1: %s", code, stdout)
			}
			if !strings.Contains(stdout, "not a regular file: "+fifo) {
				t.Errorf("output %q does not refuse the destination FIFO %s", stdout, fifo)
			}
			assertUnreadableTreeRefusalLeftDestination(t, src, dst, fifo)
		})
	}
}

func unreadableSourceTrees(t *testing.T, lockedMode os.FileMode) (src, dst, locked, fifo string) {
	t.Helper()
	root := t.TempDir()
	srcParent := filepath.Join(root, "source-parent")
	src = filepath.Join(srcParent, "tree")
	dst = filepath.Join(root, "destination")
	locked = filepath.Join(src, "z-locked")
	for _, dir := range []string{locked, filepath.Join(dst, "z-locked")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{filepath.Join(src, "a.txt"), filepath.Join(locked, "pipe")} {
		if err := os.WriteFile(path, []byte("source"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fifo = fifoIn(t, filepath.Join(dst, "z-locked"), "pipe")
	if err := os.Chmod(locked, lockedMode); err != nil {
		t.Fatal(err)
	}
	// A read-only source parent makes move-file's rename fail even when the
	// destination happens to be on the same filesystem, reaching copy fallback.
	if err := os.Chmod(srcParent, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		os.Chmod(srcParent, 0o755)
		os.Chmod(locked, 0o755)
	})
	return src, dst, locked, fifo
}

func assertUnreadableTreeRefusalLeftDestination(t *testing.T, src, dst, fifo string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(dst, "a.txt")); !os.IsNotExist(err) {
		t.Errorf("destination a.txt exists after the refusal (lstat err = %v)", err)
	}
	info, err := os.Lstat(fifo)
	if err != nil {
		t.Errorf("destination FIFO was not preserved: %v", err)
	} else if info.Mode()&os.ModeNamedPipe == 0 {
		t.Errorf("destination mode = %v, want the FIFO preserved", info.Mode())
	}
	if data, err := os.ReadFile(filepath.Join(src, "a.txt")); err != nil || string(data) != "source" {
		t.Errorf("source a.txt = %q, %v; want it intact", data, err)
	}
}
