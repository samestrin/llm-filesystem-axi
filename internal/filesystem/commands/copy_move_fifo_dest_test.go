//go:build !windows

package commands

import (
	"os"
	"path/filepath"
	"testing"
)

// Epic 41 T1: copy-file and move-file with --confirm renamed a regular file
// over a FIFO at the destination and reported success, destroying the pipe a
// reader may have been waiting on; write-file already refuses that (epic 39).
// The destination entry itself is checked, so the FIFO is left a FIFO, the
// source is left where it was, and the exit is non-zero.
func TestCopyMoveRefuseAFIFODestination(t *testing.T) {
	for _, command := range []string{"copy-file", "move-file"} {
		t.Run(command, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "src.txt")
			if err := os.WriteFile(src, []byte("payload"), 0o644); err != nil {
				t.Fatal(err)
			}
			fifo := fifoIn(t, dir, "pipe")

			got := runCLIWithDeadline(t, command, "--source", src, "--dest", fifo, "--confirm", "--format", "json")
			assertNotRegularRefusal(t, got, fifo)

			info, err := os.Lstat(fifo)
			if err != nil {
				t.Fatalf("the FIFO is gone: %v", err)
			}
			if info.Mode()&os.ModeNamedPipe == 0 {
				t.Errorf("destination mode = %v, want it still a FIFO", info.Mode())
			}
			if data, err := os.ReadFile(src); err != nil || string(data) != "payload" {
				t.Errorf("source = %q, %v; want it intact", data, err)
			}
		})
	}
}

// Epic 41 T1: the refusal looks at the destination entry with Lstat, so a
// symlink that points at a FIFO is still replaced as a link would be: the
// link becomes a regular file holding the source, and the FIFO it pointed at
// is untouched. A Stat-based check would follow the link and refuse.
func TestCopyMoveReplaceASymlinkToAFIFO(t *testing.T) {
	for _, command := range []string{"copy-file", "move-file"} {
		t.Run(command, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "src.txt")
			if err := os.WriteFile(src, []byte("payload"), 0o644); err != nil {
				t.Fatal(err)
			}
			fifo := fifoIn(t, dir, "pipe")
			link := filepath.Join(dir, "link")
			if err := os.Symlink(fifo, link); err != nil {
				t.Skip("symlink unavailable:", err)
			}

			got := runCLIWithDeadline(t, command, "--source", src, "--dest", link, "--confirm", "--format", "json")
			// runCLI reports -1 when nothing called exit, which is success.
			if got.code > 0 {
				t.Fatalf("exit = %d, want success: %s", got.code, got.stdout)
			}

			info, err := os.Lstat(link)
			if err != nil {
				t.Fatalf("destination missing: %v", err)
			}
			if !info.Mode().IsRegular() {
				t.Errorf("destination mode = %v, want a regular file in place of the link", info.Mode())
			}
			if data, err := os.ReadFile(link); err != nil || string(data) != "payload" {
				t.Errorf("destination = %q, %v; want the source's content", data, err)
			}
			if info, err := os.Lstat(fifo); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
				t.Errorf("the FIFO the link pointed at changed: %v, %v", info, err)
			}
		})
	}
}
