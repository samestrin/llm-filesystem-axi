//go:build !windows

package core

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// awaitOpenResult bounds a regression test whose old implementation blocks in
// open forever. The buffered channel lets a fixed implementation return without
// leaking a sender; on the old implementation the test fails instead of hanging
// the package run.
func awaitOpenResult[T any](t *testing.T, fn func() T) T {
	t.Helper()
	ch := make(chan T, 1)
	go func() { ch <- fn() }()
	select {
	case result := <-ch:
		return result
	case <-time.After(2 * time.Second):
		t.Fatal("open did not return: the FIFO blocked the read")
		var zero T
		return zero
	}
}

// Epic 21 T2: skipNonRegular's path check and the open are separate steps. This
// direct FIFO call defends the open helper itself: it must open without waiting
// for a writer and reject the descriptor as non-regular before anyone reads it.
func TestOpenRegularFileRejectsAFIFOWithoutBlocking(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "pipe")
	if err := makeFIFO(fifo); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}

	type outcome struct {
		file *os.File
		err  error
	}
	got := awaitOpenResult(t, func() outcome {
		file, err := openRegularFile(fifo)
		return outcome{file, err}
	})
	if got.file != nil {
		got.file.Close()
		t.Fatal("open returned a descriptor for a FIFO")
	}
	if got.err == nil || got.err.Error() != "not a regular file" {
		t.Fatalf("error = %v, want not a regular file", got.err)
	}
}

// Epic 21 T2: a swap can happen after isBinaryFile too, so both later read
// paths must use the same guarded open. Call each directly on a FIFO to prevent
// a regression to a blocking os.Open or os.ReadFile in any of the three paths.
func TestReadPathsRejectAFIFOWithoutBlocking(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "pipe")
	if err := makeFIFO(fifo); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}

	tests := []struct {
		name string
		read func() error
	}{
		{"search", func() error {
			_, _, err := searchInFile(fifo, func(string) bool { return true }, 0, 1, &matchMemory{})
			return err
		}},
		{"binary check", func() error {
			_, err := isBinaryFile(fifo)
			return err
		}},
		{"binary content check", func() error {
			_, err := isBinaryContent(fifo)
			return err
		}},
		{"replace read", func() error {
			_, err := readReplaceFile(fifo)
			return err
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := awaitOpenResult(t, test.read)
			if err == nil || err.Error() != "not a regular file" {
				t.Fatalf("error = %v, want not a regular file", err)
			}
		})
	}
}

// Epic 21 T2: the walk checks a regular file, then this hook substitutes a FIFO
// only at open time, reproducing the race without depending on scheduler timing.
// SearchCode must report that candidate as an ordinary non-regular skip rather
// than hanging or turning it into a search failure.
func TestSearchCodeSkipsAFIFOSubstitutedAtOpen(t *testing.T) {
	dir := t.TempDir()
	candidate := filepath.Join(dir, "candidate.txt")
	if err := os.WriteFile(candidate, []byte("needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(t.TempDir(), "pipe")
	if err := makeFIFO(fifo); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	orig := openRegularFile
	openRegularFile = func(path string) (*os.File, error) {
		if path == candidate {
			return orig(fifo)
		}
		return orig(path)
	}
	t.Cleanup(func() { openRegularFile = orig })

	type outcome struct {
		res *SearchCodeResult
		err error
	}
	got := awaitOpenResult(t, func() outcome {
		res, err := SearchCode(SearchCodeOptions{Path: dir, Pattern: "needle"})
		return outcome{res, err}
	})
	if got.err != nil {
		t.Fatalf("SearchCode: %v", got.err)
	}
	if got.res.Skipped == nil || got.res.Skipped.Count != 1 ||
		len(got.res.Skipped.Paths) != 1 ||
		got.res.Skipped.Paths[0] != candidate+": not a regular file" {
		t.Errorf("skipped = %+v, want only the open-time non-regular skip", got.res.Skipped)
	}
	if len(got.res.Matches) != 0 || got.res.TotalMatches != 0 {
		t.Errorf("matches = %+v, total = %d; the FIFO must not be searched", got.res.Matches, got.res.TotalMatches)
	}
}

// Epic 21 T2: the replace walk has the same stat/open race. Its open-time error
// must keep T1's exact by-design classification, so a no-match replace over only
// this candidate remains a successful skip instead of an error exit.
func TestSearchAndReplaceSkipsAFIFOSubstitutedAtOpen(t *testing.T) {
	dir := t.TempDir()
	candidate := filepath.Join(dir, "candidate.txt")
	if err := os.WriteFile(candidate, []byte("foo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(t.TempDir(), "pipe")
	if err := makeFIFO(fifo); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	orig := openRegularFile
	openRegularFile = func(path string) (*os.File, error) {
		if path == candidate {
			return orig(fifo)
		}
		return orig(path)
	}
	t.Cleanup(func() { openRegularFile = orig })

	type outcome struct {
		res *SearchReplaceResult
		err error
	}
	got := awaitOpenResult(t, func() outcome {
		res, err := SearchAndReplace(SearchReplaceOptions{Path: dir, Pattern: "foo", Replacement: "bar"})
		return outcome{res, err}
	})
	if got.err != nil {
		t.Fatalf("SearchAndReplace: %v", got.err)
	}
	entry, found := skipEntryFor(got.res.Skipped, candidate)
	if len(got.res.Skipped) != 1 || !found || entry.Reason != "not a regular file" {
		t.Errorf("skipped = %+v, want only the open-time non-regular skip", got.res.Skipped)
	}
	if got.res.FilesModified != 0 || got.res.TotalChanges != 0 {
		t.Errorf("modified = %d, changes = %d; the FIFO must not be read", got.res.FilesModified, got.res.TotalChanges)
	}
	content, err := os.ReadFile(candidate)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "foo\n" {
		t.Errorf("candidate = %q, want its original bytes", content)
	}
}

// Epic 31 T1: when the rename fails (another filesystem), MoveFile falls back
// to copyDir, which met a FIFO part-way after writing the entries before it.
// The preflight must refuse the whole move before any destination write, and
// the source must be left whole, since the copy never happened.
func TestMoveFileFallbackRefusesATreeHoldingAFIFOBeforeWriting(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	regular := filepath.Join(src, "a.txt")
	if err := os.WriteFile(regular, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(src, "sub", "pipe")
	if err := makeFIFO(fifo); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	dst := filepath.Join(root, "dst")

	orig := renamePath
	renamePath = func(string, string) error { return syscall.EXDEV }
	t.Cleanup(func() { renamePath = orig })

	err := awaitOpenResult(t, func() error {
		_, err := MoveFile(MoveFileOptions{Source: src, Destination: dst})
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "not a regular file") || !strings.Contains(err.Error(), fifo) {
		t.Fatalf("error = %v, want not a regular file naming %s", err, fifo)
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Errorf("destination exists after a refused move (lstat err = %v)", err)
	}
	if _, err := os.Stat(regular); err != nil {
		t.Errorf("source file gone after a refused move: %v", err)
	}
	if info, err := os.Lstat(fifo); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Errorf("source FIFO not left in place: %v", err)
	}
}
