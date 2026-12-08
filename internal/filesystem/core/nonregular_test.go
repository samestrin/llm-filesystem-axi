package core

import (
	"archive/tar"
	"archive/zip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Epic 19 T2: before os.Open, the searches resolve symlinks and skip anything
// that is not a regular file. The FIFO is the hang that made this necessary —
// opening one for read blocks os.Open until a writer connects — and it must be
// listed under skipped, not dropped, so a search that could not read it never
// read as complete. A symlink to a directory keeps the walk's silent policy and
// adds no skipped entry.

func TestSearchCodeSkipsAFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if err := makeFIFO(fifo); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	type outcome struct {
		res *SearchCodeResult
		err error
	}
	ch := make(chan outcome, 1)
	go func() {
		res, err := SearchCode(SearchCodeOptions{Path: dir, Pattern: "needle"})
		ch <- outcome{res, err}
	}()

	var got outcome
	select {
	case got = <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("SearchCode did not return: opening the FIFO blocked")
	}
	if got.err != nil {
		t.Fatalf("SearchCode: %v", got.err)
	}
	if got.res.Skipped == nil {
		t.Fatal("the FIFO was not listed under skipped")
	}
	if got.res.Skipped.Count != 1 || len(got.res.Skipped.Paths) != 1 ||
		got.res.Skipped.Paths[0] != fifo+": not a regular file" {
		t.Errorf("skipped = %+v, want %q under \"not a regular file\"", got.res.Skipped, fifo)
	}
}

// A symlink whose target is neither a regular file nor a directory (here, a
// FIFO) hits the final branch of skipNonRegular. Without that branch the link
// falls through to isBinaryFile, whose os.Open on the FIFO blocks forever — the
// same hang the plain-FIFO tests guard against. Both searches must list the
// link itself under skipped with "not a regular file" and still search the
// regular file beside it.
func TestSearchCodeSkipsASymlinkToAFIFO(t *testing.T) {
	// The FIFO lives outside the searched tree so the link is the only thing
	// the walk sees, isolating the symlink-to-non-regular-target branch.
	fifoDir := t.TempDir()
	fifo := filepath.Join(fifoDir, "pipe")
	if err := makeFIFO(fifo); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "link-to-pipe")
	if err := os.Symlink(fifo, link); err != nil {
		t.Skip("cannot create a symlink:", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	type outcome struct {
		res *SearchCodeResult
		err error
	}
	ch := make(chan outcome, 1)
	go func() {
		res, err := SearchCode(SearchCodeOptions{Path: dir, Pattern: "needle"})
		ch <- outcome{res, err}
	}()

	var got outcome
	select {
	case got = <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("SearchCode did not return: opening the FIFO blocked")
	}
	if got.err != nil {
		t.Fatalf("SearchCode: %v", got.err)
	}
	if got.res.Skipped == nil {
		t.Fatal("the symlink to a FIFO was not listed under skipped")
	}
	skippedPath := link + ": not a regular file"
	if got.res.Skipped.Count != 1 || len(got.res.Skipped.Paths) != 1 ||
		got.res.Skipped.Paths[0] != skippedPath {
		t.Errorf("skipped = %+v, want %q under \"not a regular file\"", got.res.Skipped, skippedPath)
	}
}

func TestSearchAndReplaceSkipsASymlinkToAFIFO(t *testing.T) {
	// The FIFO lives outside the searched tree so the link is the only thing
	// the walk sees, isolating the symlink-to-non-regular-target branch.
	fifoDir := t.TempDir()
	fifo := filepath.Join(fifoDir, "pipe")
	if err := makeFIFO(fifo); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "link-to-pipe")
	if err := os.Symlink(fifo, link); err != nil {
		t.Skip("cannot create a symlink:", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("foo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	type outcome struct {
		res *SearchReplaceResult
		err error
	}
	ch := make(chan outcome, 1)
	go func() {
		res, err := SearchAndReplace(SearchReplaceOptions{Path: dir, Pattern: "foo", Replacement: "bar"})
		ch <- outcome{res, err}
	}()

	var got outcome
	select {
	case got = <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("SearchAndReplace did not return: opening the FIFO blocked")
	}
	if got.err != nil {
		t.Fatalf("SearchAndReplace: %v", got.err)
	}
	entry, found := skipEntryFor(got.res.Skipped, link)
	if !found || entry.Reason != "not a regular file" {
		t.Errorf("skipped = %+v, want the symlink under \"not a regular file\"", got.res.Skipped)
	}
	if got.res.FilesModified != 1 {
		t.Errorf("files_modified = %d, want 1 (ok.txt only)", got.res.FilesModified)
	}
}

func TestSearchAndReplaceSkipsAFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if err := makeFIFO(fifo); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("foo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	type outcome struct {
		res *SearchReplaceResult
		err error
	}
	ch := make(chan outcome, 1)
	go func() {
		res, err := SearchAndReplace(SearchReplaceOptions{Path: dir, Pattern: "foo", Replacement: "bar"})
		ch <- outcome{res, err}
	}()

	var got outcome
	select {
	case got = <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("SearchAndReplace did not return: opening the FIFO blocked")
	}
	if got.err != nil {
		t.Fatalf("SearchAndReplace: %v", got.err)
	}
	entry, found := skipEntryFor(got.res.Skipped, fifo)
	if !found || entry.Reason != "not a regular file" {
		t.Errorf("skipped = %+v, want the FIFO under \"not a regular file\"", got.res.Skipped)
	}
	if got.res.FilesModified != 1 {
		t.Errorf("files_modified = %d, want 1 (ok.txt only)", got.res.FilesModified)
	}
}

// Walk never follows a symlink to a directory, and opening one fails to read.
// That is the walk's policy, not an entry the replace could not read, so it
// must not appear under skipped (the same rule SearchCode's
// TestSearchCodeDoesNotSkipADirectorySymlink enforces).
func TestSearchAndReplaceDoesNotSkipADirectorySymlink(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "real", "a.txt"), []byte("foo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(dir, "link")); err != nil {
		t.Skip("cannot create a symlink")
	}

	res, err := SearchAndReplace(SearchReplaceOptions{Path: dir, Pattern: "foo", Replacement: "bar"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 0 {
		t.Errorf("a directory symlink was reported as skipped: %+v", res.Skipped)
	}
}

// compressWithin runs CompressFiles off the test goroutine, so a regression
// that opens a FIFO fails the test at the deadline instead of hanging the suite.
func compressWithin(t *testing.T, format, output string, paths ...string) *CompressResult {
	t.Helper()
	type outcome struct {
		res *CompressResult
		err error
	}
	ch := make(chan outcome, 1)
	go func() {
		res, err := CompressFiles(CompressFilesOptions{Paths: paths, Output: output, Format: format})
		ch <- outcome{res, err}
	}()
	select {
	case got := <-ch:
		if got.err != nil {
			t.Fatalf("CompressFiles: %v", got.err)
		}
		return got.res
	case <-time.After(5 * time.Second):
		t.Fatal("CompressFiles did not return: opening the FIFO blocked")
		return nil
	}
}

// Epic 31 T3: compress-files --paths <dir holding a FIFO> hung forever, because
// the walk handed the FIFO to os.Open. It is skipped and listed under skipped
// with "not a regular file", not counted as a failure, and the run still
// succeeds; the archive lacks it and its other entries are intact. A symlink to
// a FIFO is the same case seen through a link.
func TestCompressFilesSkipsAFIFOInADirectoryInput(t *testing.T) {
	for _, format := range compressFormats {
		t.Run(format, func(t *testing.T) {
			root := t.TempDir()
			src := filepath.Join(root, "src")
			if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			fifo := filepath.Join(src, "pipe")
			if err := makeFIFO(fifo); err != nil {
				t.Skip("mkfifo unavailable:", err)
			}
			link := filepath.Join(src, "link-to-pipe")
			if err := os.Symlink(fifo, link); err != nil {
				t.Skip("cannot create a symlink:", err)
			}
			for name, body := range map[string]string{"a.txt": "a", "sub/b.txt": "b"} {
				if err := os.WriteFile(filepath.Join(src, name), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			out := filepath.Join(t.TempDir(), "out."+format)

			res := compressWithin(t, format, out, src)

			if res.FilesAdded != 2 || res.Failed != 0 || !res.Success {
				t.Errorf("want files_added 2, failed 0, success true; got %+v", res)
			}
			if res.Skipped == nil {
				t.Fatal("the FIFO was not listed under skipped")
			}
			want := []string{link + ": not a regular file", fifo + ": not a regular file"}
			if res.Skipped.Count != 2 || strings.Join(res.Skipped.Paths, "\n") != strings.Join(want, "\n") {
				t.Errorf("skipped = %+v, want %q", res.Skipped, want)
			}

			dest := t.TempDir()
			if x := extract(t, out, dest); x.FilesExtracted != 2 || x.Failed != 0 {
				t.Fatalf("extracting the archive: %+v", x)
			}
			for name, body := range map[string]string{"src/a.txt": "a", "src/sub/b.txt": "b"} {
				if got, err := os.ReadFile(filepath.Join(dest, name)); err != nil || string(got) != body {
					t.Errorf("%s = %q (%v), want %q", name, got, err, body)
				}
			}
			for _, name := range []string{"src/pipe", "src/link-to-pipe"} {
				if _, err := os.Lstat(filepath.Join(dest, name)); !os.IsNotExist(err) {
					t.Errorf("%s is in the archive (lstat: %v)", name, err)
				}
			}
		})
	}
}

// A FIFO named directly as an input hung the same way. With every input
// skipped the run writes a valid empty archive and says so exactly: files_added
// 0, skipped.count the number of inputs skipped, success true (owner answer,
// epic 31 Q1).
func TestCompressFilesAllSkippedWritesAnEmptyArchive(t *testing.T) {
	for _, format := range compressFormats {
		t.Run(format, func(t *testing.T) {
			root := t.TempDir()
			fifo := filepath.Join(root, "pipe")
			if err := makeFIFO(fifo); err != nil {
				t.Skip("mkfifo unavailable:", err)
			}
			onlyPipe := filepath.Join(root, "d")
			if err := os.Mkdir(onlyPipe, 0o755); err != nil {
				t.Fatal(err)
			}
			inner := filepath.Join(onlyPipe, "inner")
			if err := makeFIFO(inner); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(t.TempDir(), "out."+format)

			res := compressWithin(t, format, out, fifo, onlyPipe)

			if res.FilesAdded != 0 || res.Failed != 0 || !res.Success {
				t.Errorf("want files_added 0, failed 0, success true; got %+v", res)
			}
			want := []string{fifo + ": not a regular file", inner + ": not a regular file"}
			if res.Skipped == nil || res.Skipped.Count != 2 || strings.Join(res.Skipped.Paths, "\n") != strings.Join(want, "\n") {
				t.Errorf("skipped = %+v, want %q", res.Skipped, want)
			}
			if x := extract(t, out, t.TempDir()); x.FilesExtracted != 0 || x.Failed != 0 {
				t.Errorf("the empty archive does not extract cleanly: %+v", x)
			}
		})
	}
}

// A clean run has nothing skipped, so skipped is omitted rather than printed
// as a zero count.
func TestCompressFilesOmitsSkippedWhenNothingWas(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := compress(t, "zip", filepath.Join(t.TempDir(), "out.zip"), src); res.Skipped != nil {
		t.Errorf("skipped = %+v on a clean run, want nil", res.Skipped)
	}
}

// addToZip and addToTar keep a guarded open: a path that became a FIFO after
// the walk checked it (the stat/open race) is refused with "not a regular
// file" instead of blocking the open, and nothing is written for it.
func TestCompressAddersRefuseAFIFO(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "pipe")
	if err := makeFIFO(fifo); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	adders := map[string]func() error{
		"zip": func() error { return addToZip(zip.NewWriter(io.Discard), fifo, "pipe") },
		"tar": func() error { return addToTar(tar.NewWriter(io.Discard), fifo, "pipe") },
	}
	for name, add := range adders {
		t.Run(name, func(t *testing.T) {
			ch := make(chan error, 1)
			go func() { ch <- add() }()
			select {
			case err := <-ch:
				if !errors.Is(err, errNotRegularFile) {
					t.Errorf("err = %v, want %v", err, errNotRegularFile)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the adder did not return: opening the FIFO blocked")
			}
		})
	}
}
