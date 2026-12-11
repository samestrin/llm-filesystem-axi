package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Epic 39 T1: a write to a FIFO opened it for writing, which blocks until a
// reader connects, so write-file hung forever; large-write-file renamed a
// regular file over it and reported success. A destination that exists and is
// not a regular file is now refused before anything opens it, and left as it
// was. Each case runs once on the FIFO and once on a symlink to it, since the
// check must follow the link.

// fifoDests makes a FIFO and a symlink to it, returning both paths keyed by
// how the test names the case.
func fifoDests(t *testing.T) (fifo string, cases map[string]string) {
	t.Helper()
	dir := t.TempDir()
	fifo = filepath.Join(dir, "pipe")
	if err := makeFIFO(fifo); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(fifo, link); err != nil {
		t.Skip("symlink unavailable:", err)
	}
	return fifo, map[string]string{"fifo": fifo, "link": link}
}

// withinTimeout runs fn and fails the test if it has not returned in five
// seconds: an open of the FIFO would block forever.
func withinTimeout(t *testing.T, name string, fn func() error) error {
	t.Helper()
	ch := make(chan error, 1)
	go func() { ch <- fn() }()
	select {
	case err := <-ch:
		return err
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not return: it opened the FIFO and blocked", name)
		return nil
	}
}

// assertFIFORefused checks the error is the refusal naming the caller's path,
// and that the FIFO is still a FIFO.
func assertFIFORefused(t *testing.T, err error, shown, fifo string) {
	t.Helper()
	if err == nil {
		t.Fatal("the write succeeded; want a refusal")
	}
	if !errors.Is(err, errNotRegularFile) {
		t.Errorf("err = %v, want %v", err, errNotRegularFile)
	}
	if want := "not a regular file: " + shown; err.Error() != want {
		t.Errorf("err = %q, want %q", err.Error(), want)
	}
	assertStillFIFO(t, fifo)
}

func assertStillFIFO(t *testing.T, fifo string) {
	t.Helper()
	info, err := os.Lstat(fifo)
	if err != nil {
		t.Fatalf("the FIFO is gone: %v", err)
	}
	if info.Mode()&os.ModeNamedPipe == 0 {
		t.Errorf("%s is now %v, not a FIFO: the write replaced it", fifo, info.Mode())
	}
}

func TestWriteFileRefusesAFIFO(t *testing.T) {
	for _, appendMode := range []bool{false, true} {
		fifo, cases := fifoDests(t)
		for name, path := range cases {
			t.Run(name, func(t *testing.T) {
				err := withinTimeout(t, "WriteFile", func() error {
					_, err := WriteFile(WriteFileOptions{Path: path, Content: "data", Append: appendMode})
					return err
				})
				assertFIFORefused(t, err, path, fifo)
			})
		}
	}
}

func TestLargeWriteFileRefusesAFIFO(t *testing.T) {
	opts := map[string]LargeWriteFileOptions{
		"plain":  {},
		"append": {Append: true},
		"backup": {Backup: true},
	}
	for mode, base := range opts {
		fifo, cases := fifoDests(t)
		for name, path := range cases {
			t.Run(mode+"/"+name, func(t *testing.T) {
				o := base
				o.Path, o.Content = path, "data"
				err := withinTimeout(t, "LargeWriteFile", func() error {
					_, err := LargeWriteFile(o)
					return err
				})
				assertFIFORefused(t, err, path, fifo)
				// No backup or temp file is left beside it either.
				entries, _ := os.ReadDir(filepath.Dir(fifo))
				for _, e := range entries {
					if e.Name() != "pipe" && e.Name() != "link" {
						t.Errorf("refused write left %s behind", e.Name())
					}
				}
			})
		}
	}
}

// In a batch the FIFO entry fails on its own and the entries around it are
// still written.
func TestWriteMultipleFilesRefusesAFIFOEntry(t *testing.T) {
	fifo, cases := fifoDests(t)
	dir := filepath.Dir(fifo)
	before := filepath.Join(dir, "before.txt")
	after := filepath.Join(dir, "after.txt")

	var res *WriteMultipleFilesResult
	err := withinTimeout(t, "WriteMultipleFiles", func() error {
		var err error
		res, err = WriteMultipleFiles(WriteMultipleFilesOptions{Files: []WriteFileEntry{
			{Path: before, Content: "one"},
			{Path: cases["fifo"], Content: "x"},
			{Path: cases["link"], Content: "y"},
			{Path: after, Content: "two"},
		}})
		return err
	})
	if err != nil {
		t.Fatalf("WriteMultipleFiles: %v", err)
	}
	if res.Success != 2 || res.Failed != 2 {
		t.Errorf("success=%d failed=%d, want 2 and 2", res.Success, res.Failed)
	}
	if got := res.FailedEntries; len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Errorf("failed entries = %v, want [2 3]", got)
	}
	for i, shown := range []string{cases["fifo"], cases["link"]} {
		if msg := res.Files[i+1].Message; !strings.HasPrefix(msg, "not a regular file: "+shown) {
			t.Errorf("entry %d message = %q, want the refusal naming %s", i+2, msg, shown)
		}
	}
	for path, want := range map[string]string{before: "one", after: "two"} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Errorf("%s = %q (%v), want %q", path, got, err, want)
		}
	}
	assertStillFIFO(t, fifo)
}

// A regular file and a missing destination are written as before; the check
// is only for what exists and is not regular.
func TestWriteFileStillWritesRegularAndNewFiles(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing.txt")
	if err := os.WriteFile(existing, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(existing, link); err != nil {
		t.Skip("symlink unavailable:", err)
	}
	for _, path := range []string{existing, link, filepath.Join(dir, "new.txt")} {
		if _, err := WriteFile(WriteFileOptions{Path: path, Content: "w"}); err != nil {
			t.Errorf("WriteFile(%s): %v", path, err)
		}
		if _, err := LargeWriteFile(LargeWriteFileOptions{Path: path, Content: "w"}); err != nil {
			t.Errorf("LargeWriteFile(%s): %v", path, err)
		}
	}
}
