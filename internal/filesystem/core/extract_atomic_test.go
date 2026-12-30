package core

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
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
