package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Epic 31 F1: list-directory probed every entry's access by opening it, and
// os.Open on a FIFO blocks until a writer connects, so listing a directory that
// held one hung forever. A non-regular entry is still listed, because it
// exists, but it is never opened, so neither access field may claim a
// readability or writability that was never checked.
func TestListDirectoryListsAFIFOWithoutOpeningIt(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if err := makeFIFO(fifo); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	if err := os.Symlink(fifo, filepath.Join(dir, "link")); err != nil {
		t.Skip("cannot create symlinks:", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Record every path the read probe opens, so the test can tell "never
	// opened" from "opened and refused": openRegularFile refuses a FIFO
	// either way, and only the recording shows the early return held.
	var opened []string
	orig := openRegularFile
	openRegularFile = func(path string) (*os.File, error) {
		opened = append(opened, path)
		return orig(path)
	}
	t.Cleanup(func() { openRegularFile = orig })

	type outcome struct {
		res *ListDirectoryResult
		err error
	}
	ch := make(chan outcome, 1)
	go func() {
		res, err := ListDirectory(ListDirectoryOptions{Path: dir})
		ch <- outcome{res, err}
	}()
	var res *ListDirectoryResult
	select {
	case got := <-ch:
		if got.err != nil {
			t.Fatalf("ListDirectory: %v", got.err)
		}
		res = got.res
	case <-time.After(2 * time.Second):
		t.Fatal("ListDirectory did not return: opening the FIFO blocked")
	}

	byName := map[string]DirectoryEntry{}
	for _, e := range res.Items {
		byName[e.Name] = e
	}
	for _, name := range []string{"pipe", "link"} {
		e, ok := byName[name]
		if !ok {
			t.Errorf("%s is missing from the listing: it exists, so it is listed", name)
			continue
		}
		if e.IsReadable || e.IsWritable {
			t.Errorf("%s: is_readable=%v is_writable=%v, want both false: a non-regular file is never opened, so its access is unchecked",
				name, e.IsReadable, e.IsWritable)
		}
	}
	if ok := byName["ok.txt"]; !ok.IsReadable || !ok.IsWritable {
		t.Errorf("ok.txt: is_readable=%v is_writable=%v, want both true: a regular file is still probed", ok.IsReadable, ok.IsWritable)
	}
	// The directory probe opens non-blocking and re-checks the descriptor;
	// a broken re-check would report every directory unreadable.
	if sub := byName["sub"]; !sub.IsReadable || !sub.IsWritable {
		t.Errorf("sub: is_readable=%v is_writable=%v, want both true: a directory is still probed", sub.IsReadable, sub.IsWritable)
	}
	for _, p := range opened {
		if p == fifo || p == filepath.Join(dir, "link") {
			t.Errorf("the read probe opened %s: a non-regular entry must never be opened", p)
		}
	}
	if res.Skipped != nil && res.Skipped.Count != 0 {
		t.Errorf("skipped = %+v, want nothing skipped: every entry was described", res.Skipped)
	}
}
