//go:build !windows

package commands

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type cliOutcome struct {
	stdout string
	code   int
}

// runCLIWithDeadline bounds a command whose old implementation blocks in open
// on a FIFO forever, so a regression fails the test instead of hanging the
// package run. The buffered channel lets a fixed command return without leaking
// a sender.
func runCLIWithDeadline(t *testing.T, args ...string) cliOutcome {
	t.Helper()
	ch := make(chan cliOutcome, 1)
	go func() {
		stdout, _, code := runCLI(t, args...)
		ch <- cliOutcome{stdout, code}
	}()
	select {
	case got := <-ch:
		return got
	case <-time.After(2 * time.Second):
		t.Fatal("command did not return: the FIFO blocked the open")
		return cliOutcome{}
	}
}

// fifoIn makes a named pipe called name in dir, skipping where mkfifo is not
// available.
func fifoIn(t *testing.T, dir, name string) string {
	t.Helper()
	fifo := filepath.Join(dir, name)
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	return fifo
}

// assertNotRegularRefusal checks a refusal is exit 1 with a message naming the
// path as not a regular file, and that the body carries no field beyond the
// error document's own.
func assertNotRegularRefusal(t *testing.T, got cliOutcome, path string) {
	t.Helper()
	if got.code != 1 {
		t.Errorf("exit = %d, want 1", got.code)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatalf("not one JSON document: %v: %q", err, got.stdout)
	}
	msg, _ := doc["message"].(string)
	if !strings.Contains(msg, "not a regular file") || !strings.Contains(msg, path) {
		t.Errorf("message = %q, want not a regular file naming %s", msg, path)
	}
	for key := range doc {
		if key != "error" && key != "message" && key != "help" && key != "next_steps" {
			t.Errorf("unexpected output field %q in %s", key, got.stdout)
		}
	}
}

// Epic 31 T1: read-file opened a FIFO with a blocking open and waited for a
// writer forever. Every read path (whole file, line range, byte window) must
// refuse it instead.
func TestReadFileRefusesAFIFO(t *testing.T) {
	fifo := fifoIn(t, t.TempDir(), "pipe")
	for name, extra := range map[string][]string{
		"whole":  nil,
		"lines":  {"--line-start", "1", "--line-count", "2"},
		"window": {"--start-offset", "1", "--max-size", "10"},
	} {
		t.Run(name, func(t *testing.T) {
			args := append([]string{"--format", "json", "read-file", "--path", fifo}, extra...)
			assertNotRegularRefusal(t, runCLIWithDeadline(t, args...), fifo)
		})
	}
}

// Epic 31 T1: one FIFO in a read-multiple-files list must not hang the batch or
// sink the regular files beside it. The pipe gets its own failed entry, the
// regular file still comes back whole, and the exit is 1 because one read
// failed.
func TestReadMultipleFilesReadsTheRestAndFailsTheFIFO(t *testing.T) {
	dir := t.TempDir()
	regular := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(regular, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fifo := fifoIn(t, dir, "pipe")

	got := runCLIWithDeadline(t, "--format", "json", "read-multiple-files", "--paths", regular+","+fifo)

	if got.code != 1 {
		t.Errorf("exit = %d, want 1", got.code)
	}
	var doc struct {
		Files []struct {
			Path    string `json:"path"`
			Content string `json:"content"`
			Error   string `json:"error"`
		} `json:"files"`
		Success int `json:"success"`
		Failed  int `json:"failed"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatalf("not one JSON document: %v: %q", err, got.stdout)
	}
	if doc.Success != 1 || doc.Failed != 1 || len(doc.Files) != 2 {
		t.Fatalf("success=%d failed=%d files=%d, want 1, 1, 2: %s", doc.Success, doc.Failed, len(doc.Files), got.stdout)
	}
	if doc.Files[0].Content != "hello\n" || doc.Files[0].Error != "" {
		t.Errorf("regular entry = %+v, want its content and no error", doc.Files[0])
	}
	if doc.Files[1].Path != fifo || !strings.Contains(doc.Files[1].Error, "not a regular file") {
		t.Errorf("FIFO entry = %+v, want an error containing not a regular file", doc.Files[1])
	}
}

// Epic 31 T1 review: once an earlier file used up the total-size budget, a
// later entry was marked skipped without being opened, so a FIFO past the
// budget came back as skipped with exit 0 instead of failed. A non-regular
// entry is refused whatever the budget.
func TestReadMultipleFilesFailsAFIFOPastTheBudget(t *testing.T) {
	dir := t.TempDir()
	regular := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(regular, []byte("0123456789abcdef\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fifo := fifoIn(t, dir, "pipe")

	got := runCLIWithDeadline(t, "--format", "json", "read-multiple-files", "--paths", regular+","+fifo, "--max-total-size", "10")

	if got.code != 1 {
		t.Errorf("exit = %d, want 1: %s", got.code, got.stdout)
	}
	var doc struct {
		Files []struct {
			Path  string `json:"path"`
			Error string `json:"error"`
		} `json:"files"`
		Failed int `json:"failed"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatalf("not one JSON document: %v: %q", err, got.stdout)
	}
	if doc.Failed != 1 || len(doc.Files) != 2 {
		t.Fatalf("failed=%d files=%d, want 1, 2: %s", doc.Failed, len(doc.Files), got.stdout)
	}
	if doc.Files[1].Path != fifo || !strings.Contains(doc.Files[1].Error, "not a regular file") {
		t.Errorf("FIFO entry = %+v, want an error containing not a regular file", doc.Files[1])
	}
}

// Epic 31 T1: extract-lines opened its file with a blocking open. Each of its
// three modes must refuse a FIFO rather than wait on it.
func TestExtractLinesRefusesAFIFO(t *testing.T) {
	fifo := fifoIn(t, t.TempDir(), "pipe")
	for name, extra := range map[string][]string{
		"range":   {"--start", "1", "--end", "2"},
		"lines":   {"--lines", "1"},
		"pattern": {"--pattern", "x"},
	} {
		t.Run(name, func(t *testing.T) {
			args := append([]string{"--format", "json", "extract-lines", "--path", fifo}, extra...)
			assertNotRegularRefusal(t, runCLIWithDeadline(t, args...), fifo)
		})
	}
}

// Epic 31 T1: the guarded open refuses a directory too, which would have
// changed extract-lines' diagnostic for one. The directory keeps the message it
// had before the guard.
func TestExtractLinesKeepsItsDirectoryDiagnostic(t *testing.T) {
	dir := t.TempDir()
	got := runCLIWithDeadline(t, "--format", "json", "extract-lines", "--path", dir, "--start", "1", "--end", "2")
	if got.code != 1 {
		t.Errorf("exit = %d, want 1", got.code)
	}
	want := "error reading file: read " + dir + ": is a directory"
	if !strings.Contains(got.stdout, want) {
		t.Errorf("body = %s, want %q", got.stdout, want)
	}
}

// Epic 31 T1: copy-file of a FIFO blocked in open. It must refuse, and nothing
// may appear at the destination.
func TestCopyFileRefusesAFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo := fifoIn(t, dir, "pipe")
	dst := filepath.Join(dir, "copy")

	assertNotRegularRefusal(t, runCLIWithDeadline(t, "--format", "json", "copy-file", "--source", fifo, "--dest", dst), fifo)
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Errorf("destination exists after a refused copy (lstat err = %v)", err)
	}
}

// Epic 31 T1: a tree copy met the FIFO part-way, after it had already written
// the entries before it. The preflight refuses the whole copy before any write
// and names the entry that is not a regular file.
func TestCopyFileRefusesATreeHoldingAFIFOBeforeWriting(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	fifo := fifoIn(t, filepath.Join(src, "sub"), "pipe")
	dst := filepath.Join(root, "dst")

	assertNotRegularRefusal(t, runCLIWithDeadline(t, "--format", "json", "copy-file", "--source", src, "--dest", dst), fifo)
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Errorf("destination exists after a refused copy (lstat err = %v)", err)
	}
}

// socketIn binds a Unix-domain socket called name in a short temporary
// directory. The bind path has a length limit (104 bytes on macOS), which a
// t.TempDir path carrying the test name can exceed.
func socketIn(t *testing.T, name string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, name)
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Skip("unix socket unavailable:", err)
	}
	t.Cleanup(func() { l.Close() })
	return path
}

// Epic 31 T1 review: a socket fails inside the nonblocking open itself (ENXIO
// on Linux), before the descriptor can be stat'd, so every command reported
// "no such device or address" instead of not a regular file. Each must name
// it the same way as a FIFO.
func TestCommandsRefuseASocketAsNotARegularFile(t *testing.T) {
	sock := socketIn(t, "sock")
	dst := filepath.Join(t.TempDir(), "copy")
	for name, args := range map[string][]string{
		"read-file":     {"read-file", "--path", sock},
		"extract-lines": {"extract-lines", "--path", sock, "--start", "1", "--end", "2"},
		"copy-file":     {"copy-file", "--source", sock, "--dest", dst},
	} {
		t.Run(name, func(t *testing.T) {
			assertNotRegularRefusal(t, runCLIWithDeadline(t, append([]string{"--format", "json"}, args...)...), sock)
		})
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Errorf("destination exists after a refused copy (lstat err = %v)", err)
	}

	t.Run("read-multiple-files", func(t *testing.T) {
		got := runCLIWithDeadline(t, "--format", "json", "read-multiple-files", "--paths", sock)
		if got.code != 1 {
			t.Errorf("exit = %d, want 1", got.code)
		}
		if !strings.Contains(got.stdout, "not a regular file: "+sock) {
			t.Errorf("body = %s, want not a regular file naming %s", got.stdout, sock)
		}
	})
}

// Epic 31 T1 review: the tree preflight follows a symlink to judge it, because
// copyDir copies a link's target. A link to a regular file is a legitimate
// entry and must still copy, with the target's content.
func TestCopyFileCopiesATreeHoldingASymlinkToARegularFile(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("target"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("a.txt", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "dst")

	got := runCLIWithDeadline(t, "--format", "json", "copy-file", "--source", src, "--dest", dst)

	if got.code != -1 {
		t.Errorf("exit = %d, want 0: %s", got.code, got.stdout)
	}
	assertFileContent(t, filepath.Join(dst, "link"), "target")
}

// Epic 31 T1 review: a link to a directory reached copyFile, which refused it
// only after the entries before it had been written. The preflight refuses
// the whole copy first and names the link.
func TestCopyFileRefusesATreeHoldingASymlinkToADirectoryBeforeWriting(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(src, "z-link")
	if err := os.Symlink("sub", link); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "dst")

	assertNotRegularRefusal(t, runCLIWithDeadline(t, "--format", "json", "copy-file", "--source", src, "--dest", dst), link)
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Errorf("destination exists after a refused copy (lstat err = %v)", err)
	}
}

// Epic 31 T1 review: the preflight let a link it could not stat through, so
// copyDir wrote the entries before it and then failed on the dangling link,
// leaving a partial destination. The preflight refuses it before any write and
// names the link.
func TestCopyFileRefusesATreeHoldingADanglingSymlinkBeforeWriting(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(src, "z-link")
	if err := os.Symlink("missing", link); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "dst")

	got := runCLIWithDeadline(t, "--format", "json", "copy-file", "--source", src, "--dest", dst)

	if got.code != 1 {
		t.Errorf("exit = %d, want 1: %s", got.code, got.stdout)
	}
	if !strings.Contains(got.stdout, link) {
		t.Errorf("body = %s, want the link %s named", got.stdout, link)
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Errorf("destination exists after a refused copy (lstat err = %v)", err)
	}
}
