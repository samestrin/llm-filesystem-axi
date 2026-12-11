//go:build !windows

package core

import (
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"testing"
)

// deviceEntry is a directory entry described by the real lstat of /dev/null.
// Creating a device node needs root, so a test that wants one inside its own
// directory hands this to listReadDir instead.
type deviceEntry struct {
	name string
	info fs.FileInfo
}

func (e deviceEntry) Name() string               { return e.name }
func (e deviceEntry) IsDir() bool                { return false }
func (e deviceEntry) Type() fs.FileMode          { return e.info.Mode().Type() }
func (e deviceEntry) Info() (fs.FileInfo, error) { return e.info, nil }

// Epic 39 T2: list-directory named a FIFO, a socket and a device "file", the
// same word as a regular file, so a caller reading type had no reason to
// doubt that read-file or write-file would work on it -- and a write to a
// FIFO blocks. Each must report its real kind, and the regular file,
// directory and symlink beside them must keep the word they had.
func TestListDirectoryNamesEachEntryKind(t *testing.T) {
	// Short, not t.TempDir: a unix socket's bind path has a length limit
	// that a path carrying the test name can exceed.
	dir, err := os.MkdirTemp("", "k")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	if err := makeFIFO(filepath.Join(dir, "fifo")); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	l, err := net.Listen("unix", filepath.Join(dir, "sock"))
	if err != nil {
		t.Skip("unix socket unavailable:", err)
	}
	t.Cleanup(func() { l.Close() })
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("ok.txt", filepath.Join(dir, "link")); err != nil {
		t.Skip("cannot create symlinks:", err)
	}
	null, err := os.Lstat("/dev/null")
	if err != nil {
		t.Skip("no /dev/null:", err)
	}

	orig := listReadDir
	t.Cleanup(func() { listReadDir = orig })
	listReadDir = func(path string) ([]os.DirEntry, error) {
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		return append(entries, deviceEntry{name: "null", info: null}), nil
	}

	res, err := ListDirectory(ListDirectoryOptions{Path: dir})
	if err != nil {
		t.Fatalf("ListDirectory: %v", err)
	}
	want := map[string]string{
		"fifo":   "pipe",
		"sock":   "socket",
		"null":   "device",
		"ok.txt": "file",
		"sub":    "directory",
		"link":   "symlink",
	}
	if len(res.Items) != len(want) {
		t.Fatalf("listed %d entries, want %d: %+v", len(res.Items), len(want), res.Items)
	}
	for _, e := range res.Items {
		if e.Type != want[e.Name] {
			t.Errorf("%s: type = %q, want %q", e.Name, e.Type, want[e.Name])
		}
		// A non-regular entry is never opened, so it claims no access. (The
		// link points at ok.txt, so it is probed through.)
		if (e.Name == "fifo" || e.Name == "sock" || e.Name == "null") && (e.IsReadable || e.IsWritable) {
			t.Errorf("%s: is_readable=%v is_writable=%v, want both false", e.Name, e.IsReadable, e.IsWritable)
		}
	}
}
