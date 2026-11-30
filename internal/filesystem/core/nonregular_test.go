package core

import (
	"os"
	"path/filepath"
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
