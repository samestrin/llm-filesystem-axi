package core

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// A failed entry must not destroy the file it was going to replace. The
// unconfirmed cases create that file from the create seam, after the replacement
// scan, so they exercise writeEntry rather than stopping at the preflight gate.
func TestExtractArchiveFailedEntryPreservesOriginalAndCleansTemp(t *testing.T) {
	const original = "ORIGINAL"
	for _, test := range []struct {
		name        string
		body        string
		badCRC      bool
		maxBytes    int64
		wantFailure string
	}{
		{name: "byte cap", body: "0123456789", maxBytes: 5, wantFailure: "more than 5 bytes"},
		{name: "copy error", body: "corrupt", badCRC: true, maxBytes: -1, wantFailure: "copy:"},
	} {
		for _, confirm := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/confirm=%v", test.name, confirm), func(t *testing.T) {
				dest := t.TempDir()
				target := filepath.Join(dest, "entry.txt")
				if confirm {
					if err := os.WriteFile(target, []byte(original), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				archive := buildZip(t, []archiveEntry{{name: "entry.txt", body: test.body, badCRC: test.badCRC}})

				prev := createExtractedFile
				createExtractedFile = func(tempPath string) (io.WriteCloser, error) {
					if !confirm {
						if err := os.WriteFile(target, []byte(original), 0o644); err != nil {
							return nil, err
						}
					}
					return prev(tempPath)
				}
				t.Cleanup(func() { createExtractedFile = prev })

				res, err := ExtractArchive(ExtractArchiveOptions{
					Archive: archive, Destination: dest, MaxBytes: test.maxBytes, Confirm: confirm,
				})
				if err != nil {
					t.Fatalf("ExtractArchive: %v", err)
				}
				if res.FilesExtracted != 0 || res.Failed != 1 || res.Overwritten != 0 {
					t.Errorf("result = %+v, want no extraction, one failure and no completed replacement", res)
				}
				assertFailureNamed(t, res, "entry.txt")
				if !strings.Contains(strings.Join(res.Failures, "\n"), test.wantFailure) {
					t.Errorf("failures = %q, want %q", res.Failures, test.wantFailure)
				}
				assertOnlyExtractedOriginal(t, dest, "entry.txt", original)
			})
		}
	}
}

// The unconfirmed install must be exclusive, not another Lstat-then-replace
// window. A file created after the scan stays intact and the entry gets the
// same per-entry --confirm failure as any other late replacement.
func TestExtractArchiveUnconfirmedInstallDoesNotReplaceLateFile(t *testing.T) {
	dest := t.TempDir()
	target := filepath.Join(dest, "entry.txt")
	archive := buildZip(t, []archiveEntry{{name: "entry.txt", body: "new"}})

	prev := createExtractedFile
	createExtractedFile = func(tempPath string) (io.WriteCloser, error) {
		if err := os.WriteFile(target, []byte("late"), 0o644); err != nil {
			return nil, err
		}
		return prev(tempPath)
	}
	t.Cleanup(func() { createExtractedFile = prev })

	res, err := ExtractArchive(ExtractArchiveOptions{Archive: archive, Destination: dest})
	if err != nil {
		t.Fatalf("ExtractArchive: %v", err)
	}
	if res.FilesExtracted != 0 || res.Failed != 1 || res.Overwritten != 0 {
		t.Errorf("result = %+v, want the late file left alone and the entry failed", res)
	}
	assertFailureNamed(t, res, "entry.txt")
	if !strings.Contains(strings.Join(res.Failures, "\n"), "--confirm") {
		t.Errorf("failures = %q, want the per-entry --confirm reason", res.Failures)
	}
	assertOnlyExtractedOriginal(t, dest, "entry.txt", "late")
}

// Only a regular file is replaceable. In particular, the unconfirmed directory
// case must not claim --confirm would help: it keeps the os.Create failure text
// that extraction had before the replacement gate, and leaves the directory.
func TestExtractArchiveDirectoryTargetKeepsCreateFailureText(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		t.Run(fmt.Sprintf("confirm=%v", confirm), func(t *testing.T) {
			dest := t.TempDir()
			target := filepath.Join(dest, "entry.txt")
			if err := os.Mkdir(target, 0o755); err != nil {
				t.Fatal(err)
			}
			_, oldErr := os.Create(target)
			if oldErr == nil {
				t.Fatal("os.Create unexpectedly opened a directory")
			}
			archive := buildZip(t, []archiveEntry{{name: "entry.txt", body: "new"}})

			res, err := ExtractArchive(ExtractArchiveOptions{
				Archive: archive, Destination: dest, Confirm: confirm,
			})
			if err != nil {
				t.Fatalf("ExtractArchive: %v", err)
			}
			want := "entry.txt: " + oldErr.Error()
			if len(res.Failures) != 1 || res.Failures[0] != want {
				t.Errorf("failures = %q, want exactly %q", res.Failures, want)
			}
			if res.FilesExtracted != 0 || res.Failed != 1 || res.Overwritten != 0 {
				t.Errorf("result = %+v, want one failed entry and no replacement", res)
			}
			info, statErr := os.Stat(target)
			if statErr != nil || !info.IsDir() {
				t.Errorf("directory target was changed: info = %v, err = %v", info, statErr)
			}
			entries, readErr := os.ReadDir(dest)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(entries) != 1 || entries[0].Name() != "entry.txt" {
				t.Errorf("destination entries = %v, want only the original directory", entries)
			}
		})
	}
}

// An ordinary link error is an entry failure, not a successful install or an
// unsupported-hard-link fallback. The late file and the temp cleanup both need
// checking, since either one can regress independently.
func TestExtractArchiveLinkFailurePreservesLateFile(t *testing.T) {
	dest := t.TempDir()
	target := filepath.Join(dest, "entry.txt")
	archive := buildZip(t, []archiveEntry{{name: "entry.txt", body: "new"}})

	prevCreate := createExtractedFile
	createExtractedFile = func(tempPath string) (io.WriteCloser, error) {
		if err := os.WriteFile(target, []byte("late"), 0o644); err != nil {
			return nil, err
		}
		return prevCreate(tempPath)
	}
	t.Cleanup(func() { createExtractedFile = prevCreate })
	prevLink := linkExtractedTempFile
	linkExtractedTempFile = func(oldPath, newPath string) error {
		return errors.New("injected link failure")
	}
	t.Cleanup(func() { linkExtractedTempFile = prevLink })

	res, err := ExtractArchive(ExtractArchiveOptions{Archive: archive, Destination: dest})
	if err != nil {
		t.Fatalf("ExtractArchive: %v", err)
	}
	if res.FilesExtracted != 0 || res.Failed != 1 || res.Overwritten != 0 {
		t.Errorf("result = %+v, want one failed entry and no completed replacement", res)
	}
	if !strings.Contains(strings.Join(res.Failures, "\n"), "injected link failure") {
		t.Errorf("failures = %q, want the injected link error", res.Failures)
	}
	assertOnlyExtractedOriginal(t, dest, "entry.txt", "late")
}

// A confirmed rename is the commit point. If it fails, the old bytes and mode
// survive, no replacement is counted, and only the temp file is removed.
func TestExtractArchiveRenameFailurePreservesOriginal(t *testing.T) {
	dest := t.TempDir()
	target := filepath.Join(dest, "entry.txt")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := buildZip(t, []archiveEntry{{name: "entry.txt", body: "new"}})
	prevRename := renameExtractedTempFile
	renameExtractedTempFile = func(oldPath, newPath string) error {
		return errors.New("injected rename failure")
	}
	t.Cleanup(func() { renameExtractedTempFile = prevRename })

	res, err := ExtractArchive(ExtractArchiveOptions{Archive: archive, Destination: dest, Confirm: true})
	if err != nil {
		t.Fatalf("ExtractArchive: %v", err)
	}
	if res.FilesExtracted != 0 || res.Failed != 1 || res.Overwritten != 0 {
		t.Errorf("result = %+v, want one failed entry and no completed replacement", res)
	}
	if !strings.Contains(strings.Join(res.Failures, "\n"), "injected rename failure") {
		t.Errorf("failures = %q, want the injected rename error", res.Failures)
	}
	assertOnlyExtractedOriginal(t, dest, "entry.txt", "old")
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("mode after failed rename = %v, want 0600", got)
	}
}

// Preserving the prior mode is part of a completed confirmed replacement. A
// chmod failure therefore prevents the install and leaves the original intact.
func TestExtractArchiveChmodFailurePreservesOriginal(t *testing.T) {
	dest := t.TempDir()
	target := filepath.Join(dest, "entry.txt")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive := buildZip(t, []archiveEntry{{name: "entry.txt", body: "new"}})
	prevChmod := chmodExtractedTempFile
	chmodExtractedTempFile = func(path string, mode os.FileMode) error {
		return errors.New("injected chmod failure")
	}
	t.Cleanup(func() { chmodExtractedTempFile = prevChmod })

	res, err := ExtractArchive(ExtractArchiveOptions{Archive: archive, Destination: dest, Confirm: true})
	if err != nil {
		t.Fatalf("ExtractArchive: %v", err)
	}
	if res.FilesExtracted != 0 || res.Failed != 1 || res.Overwritten != 0 {
		t.Errorf("result = %+v, want one failed entry and no completed replacement", res)
	}
	if !strings.Contains(strings.Join(res.Failures, "\n"), "injected chmod failure") {
		t.Errorf("failures = %q, want the injected chmod error", res.Failures)
	}
	assertOnlyExtractedOriginal(t, dest, "entry.txt", "old")
}

// Hard links are not available on every extraction filesystem. Those errors
// fall back to the sanctioned immediate Lstat plus rename, while all the
// fallback's own failures stay visible and remove the temp file.
func TestExtractArchiveUnconfirmedHardLinkFallback(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
	}{
		{name: "ENOTSUP", err: syscall.ENOTSUP},
		{name: "EOPNOTSUPP", err: syscall.EOPNOTSUPP},
		{name: "EPERM", err: syscall.EPERM},
	} {
		t.Run(test.name, func(t *testing.T) {
			dest := t.TempDir()
			archive := buildZip(t, []archiveEntry{{name: "entry.txt", body: "new"}})
			linkCalled, renameCalled := false, false
			prevLink := linkExtractedTempFile
			linkExtractedTempFile = func(oldPath, newPath string) error {
				linkCalled = true
				return &os.LinkError{Op: "link", Old: oldPath, New: newPath, Err: test.err}
			}
			t.Cleanup(func() { linkExtractedTempFile = prevLink })
			prevRename := renameExtractedTempFile
			renameExtractedTempFile = func(oldPath, newPath string) error {
				renameCalled = true
				return prevRename(oldPath, newPath)
			}
			t.Cleanup(func() { renameExtractedTempFile = prevRename })

			res, err := ExtractArchive(ExtractArchiveOptions{Archive: archive, Destination: dest})
			if err != nil {
				t.Fatalf("ExtractArchive: %v", err)
			}
			if !res.Success || res.FilesExtracted != 1 || res.Overwritten != 0 {
				t.Errorf("result = %+v, want one successful new extraction", res)
			}
			if !linkCalled || !renameCalled {
				t.Errorf("link called = %v, rename called = %v; want the fallback to use both", linkCalled, renameCalled)
			}
			assertOnlyExtractedOriginal(t, dest, "entry.txt", "new")
		})
	}

	t.Run("late file", func(t *testing.T) {
		dest := t.TempDir()
		target := filepath.Join(dest, "entry.txt")
		archive := buildZip(t, []archiveEntry{{name: "entry.txt", body: "new"}})
		prevLink := linkExtractedTempFile
		linkExtractedTempFile = func(oldPath, newPath string) error {
			if err := os.WriteFile(target, []byte("late"), 0o644); err != nil {
				return err
			}
			return &os.LinkError{Op: "link", Old: oldPath, New: newPath, Err: syscall.ENOTSUP}
		}
		t.Cleanup(func() { linkExtractedTempFile = prevLink })

		res, err := ExtractArchive(ExtractArchiveOptions{Archive: archive, Destination: dest})
		if err != nil {
			t.Fatalf("ExtractArchive: %v", err)
		}
		if res.FilesExtracted != 0 || res.Failed != 1 || res.Overwritten != 0 {
			t.Errorf("result = %+v, want the late file preserved and the entry failed", res)
		}
		if !strings.Contains(strings.Join(res.Failures, "\n"), "--confirm") {
			t.Errorf("failures = %q, want the per-entry --confirm reason", res.Failures)
		}
		assertOnlyExtractedOriginal(t, dest, "entry.txt", "late")
	})

	t.Run("recheck error", func(t *testing.T) {
		dest := t.TempDir()
		target := filepath.Join(dest, "entry.txt")
		archive := buildZip(t, []archiveEntry{{name: "entry.txt", body: "new"}})
		prevLink := linkExtractedTempFile
		linkExtractedTempFile = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "link", Old: oldPath, New: newPath, Err: syscall.ENOTSUP}
		}
		t.Cleanup(func() { linkExtractedTempFile = prevLink })
		prevLstat := extractDestinationLstat
		calls := 0
		extractDestinationLstat = func(path string) (os.FileInfo, error) {
			if path == target {
				calls++
				if calls == 2 {
					return nil, errors.New("injected fallback Lstat failure")
				}
			}
			return prevLstat(path)
		}
		t.Cleanup(func() { extractDestinationLstat = prevLstat })

		res, err := ExtractArchive(ExtractArchiveOptions{Archive: archive, Destination: dest})
		if err != nil {
			t.Fatalf("ExtractArchive: %v", err)
		}
		if res.FilesExtracted != 0 || res.Failed != 1 || !strings.Contains(strings.Join(res.Failures, "\n"), "injected fallback Lstat failure") {
			t.Errorf("result = %+v, want the fallback recheck failure", res)
		}
		assertExtractDestinationEmpty(t, dest)
	})

	t.Run("rename error", func(t *testing.T) {
		dest := t.TempDir()
		archive := buildZip(t, []archiveEntry{{name: "entry.txt", body: "new"}})
		prevLink := linkExtractedTempFile
		linkExtractedTempFile = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "link", Old: oldPath, New: newPath, Err: syscall.ENOTSUP}
		}
		t.Cleanup(func() { linkExtractedTempFile = prevLink })
		prevRename := renameExtractedTempFile
		renameExtractedTempFile = func(oldPath, newPath string) error {
			return errors.New("injected fallback rename failure")
		}
		t.Cleanup(func() { renameExtractedTempFile = prevRename })

		res, err := ExtractArchive(ExtractArchiveOptions{Archive: archive, Destination: dest})
		if err != nil {
			t.Fatalf("ExtractArchive: %v", err)
		}
		if res.FilesExtracted != 0 || res.Failed != 1 || !strings.Contains(strings.Join(res.Failures, "\n"), "injected fallback rename failure") {
			t.Errorf("result = %+v, want the fallback rename failure", res)
		}
		assertExtractDestinationEmpty(t, dest)
	})
}

func assertExtractDestinationEmpty(t *testing.T, dest string) {
	t.Helper()
	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("destination entries = %v, want neither an entry nor a temp file", entries)
	}
}

func assertOnlyExtractedOriginal(t *testing.T, dest, name, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dest, name))
	if err != nil || string(got) != want {
		t.Errorf("%s = %q, %v; want original bytes %q", name, got, err, want)
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != name {
		t.Errorf("destination entries = %v, want only %s with no temp file", entries, name)
	}
}
