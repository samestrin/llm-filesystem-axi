package core

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// f048dffc: search-and-replace dropped what it could not read with no trace.
// The walk error, an isBinaryFile open/read failure and an os.ReadFile failure
// all returned nil, so a replace over a tree it could not fully read reported
// its changes as if it had covered everything — the same silent drop epic 14
// fixed for the two searches. Each failure is now listed under skipped with
// the reason; a binary file stays a silent policy skip.

// skipEntryFor finds the skipped entry for path, so a test can assert both
// its presence and its reason.
func skipEntryFor(skipped []SkippedFile, path string) (SkippedFile, bool) {
	for _, s := range skipped {
		if s.Path == path {
			return s, true
		}
	}
	return SkippedFile{}, false
}

// The f048dffc reproduction: a tree with an unreadable directory, an
// unreadable file and a binary file. The directory is a walk error, the file
// fails isBinaryFile's open; both must be listed under skipped with the
// reason, and the binary file must not be. Skips as root, where permission
// bits are not enforced (the root-safe fixtures below cover the same drops).
func TestSearchAndReplaceListsWhatItCouldNotRead(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root; permission bits would not be enforced")
	}
	dir := t.TempDir()
	ok := filepath.Join(dir, "ok.txt")
	lockedFile := filepath.Join(dir, "locked.txt")
	lockedDir := filepath.Join(dir, "lockeddir")
	binary := filepath.Join(dir, "blob.png")
	for path, body := range map[string]string{
		ok:                                    "foo\n",
		lockedFile:                            "foo\n",
		filepath.Join(lockedDir, "inner.txt"): "foo\n",
		binary:                                "foo\x00binary",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{lockedFile, lockedDir} {
		if err := os.Chmod(p, 0o000); err != nil {
			t.Skip("cannot remove permissions")
		}
		t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
	}

	res, err := SearchAndReplace(SearchReplaceOptions{Path: dir, Pattern: "foo", Replacement: "bar"})
	if err != nil {
		t.Fatalf("SearchAndReplace: %v", err)
	}
	if got, _ := os.ReadFile(ok); string(got) != "bar\n" {
		t.Errorf("ok.txt = %q, want the replacement", got)
	}
	if res.FilesModified != 1 || res.TotalChanges != 1 {
		t.Errorf("files_modified=%d total_changes=%d, want 1 and 1 (ok.txt only)", res.FilesModified, res.TotalChanges)
	}
	if len(res.Skipped) != 2 {
		t.Fatalf("skipped = %+v, want the unreadable file and directory (not the binary)", res.Skipped)
	}
	for _, p := range []string{lockedFile, lockedDir} {
		entry, found := skipEntryFor(res.Skipped, p)
		if !found || !strings.Contains(entry.Reason, "permission denied") {
			t.Errorf("skipped does not list %s with permission denied: %+v", p, res.Skipped)
		}
	}
	if _, found := skipEntryFor(res.Skipped, binary); found {
		t.Errorf("the binary file was listed under skipped; it is a silent policy skip: %+v", res.Skipped)
	}
}

// A dangling symlink fails isBinaryFile's open with ENOENT without chmod, so
// this fixture works as root too. The unopenable file must be listed under
// skipped with the reason; the binary file beside it must not be, and the
// readable match must still be replaced.
func TestSearchAndReplaceListsAnUnopenableFileUnderSkipped(t *testing.T) {
	dir := t.TempDir()
	ok := filepath.Join(dir, "ok.txt")
	gone := filepath.Join(dir, "gone.txt")
	binary := filepath.Join(dir, "blob.png")
	for path, body := range map[string]string{ok: "foo\n", binary: "foo\x00binary"} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("missing-target", gone); err != nil {
		t.Skip("cannot create a symlink")
	}

	res, err := SearchAndReplace(SearchReplaceOptions{Path: dir, Pattern: "foo", Replacement: "bar"})
	if err != nil {
		t.Fatalf("SearchAndReplace: %v", err)
	}
	if got, _ := os.ReadFile(ok); string(got) != "bar\n" {
		t.Errorf("ok.txt = %q, want the replacement", got)
	}
	if res.FilesModified != 1 || res.TotalChanges != 1 {
		t.Errorf("files_modified=%d total_changes=%d, want 1 and 1", res.FilesModified, res.TotalChanges)
	}
	if len(res.Skipped) != 1 {
		t.Fatalf("skipped = %+v, want only the dangling symlink (binary stays silent)", res.Skipped)
	}
	entry, found := skipEntryFor(res.Skipped, gone)
	if !found || !strings.Contains(entry.Reason, "no such file or directory") {
		t.Errorf("skipped does not list the dangling symlink with its open error: %+v", res.Skipped)
	}
}

// The os.ReadFile branch is the third silent drop in f048dffc. It is defense
// in depth: isBinaryFile has already opened the file and read its first 512
// bytes, so no real filesystem fails the whole-file read but not that one.
// The readReplaceFile seam (like writeTempFile's) fails exactly that read,
// deterministically and as root too. The failed file must be listed under
// skipped with the reason, and its matches must not be counted.
func TestSearchAndReplaceListsAReadFailureUnderSkipped(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.txt")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, []byte("foo foo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	orig := readReplaceFile
	readReplaceFile = func(path string) ([]byte, error) {
		if path == b {
			return nil, &fs.PathError{Op: "read", Path: path, Err: errors.New("input/output error")}
		}
		return orig(path)
	}
	t.Cleanup(func() { readReplaceFile = orig })

	res, err := SearchAndReplace(SearchReplaceOptions{Path: dir, Pattern: "foo", Replacement: "bar"})
	if err != nil {
		t.Fatalf("SearchAndReplace: %v", err)
	}
	if got, _ := os.ReadFile(a); string(got) != "bar bar\n" {
		t.Errorf("a.txt = %q, want the replacement", got)
	}
	if got, _ := os.ReadFile(b); string(got) != "foo foo\n" {
		t.Errorf("b.txt = %q, want it unchanged", got)
	}
	if res.FilesModified != 1 || res.TotalChanges != 2 {
		t.Errorf("files_modified=%d total_changes=%d, want 1 and 2 (a.txt only)", res.FilesModified, res.TotalChanges)
	}
	entry, found := skipEntryFor(res.Skipped, b)
	if len(res.Skipped) != 1 || !found || entry.Reason != "read: input/output error" {
		t.Errorf("skipped = %+v, want b.txt with the read error", res.Skipped)
	}
}

// A root the walk cannot lstat was a walk error the visitor swallowed: the
// result said 0 files modified with no trace of why. Walk passes the error
// to walkFn, which must list it under skipped as SearchCode does. ENOENT
// needs no chmod, so this runs as root too.
func TestSearchAndReplaceListsAWalkErrorUnderSkipped(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")

	res, err := SearchAndReplace(SearchReplaceOptions{Path: missing, Pattern: "foo", Replacement: "bar"})
	if err != nil {
		t.Fatalf("SearchAndReplace: %v", err)
	}
	if res.FilesModified != 0 || res.TotalChanges != 0 {
		t.Errorf("files_modified=%d total_changes=%d, want 0 and 0", res.FilesModified, res.TotalChanges)
	}
	entry, found := skipEntryFor(res.Skipped, missing)
	if len(res.Skipped) != 1 || !found || !strings.Contains(entry.Reason, "no such file or directory") {
		t.Errorf("skipped = %+v, want the walk error on the root with its reason", res.Skipped)
	}
}
