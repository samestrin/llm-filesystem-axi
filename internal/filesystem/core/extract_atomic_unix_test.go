//go:build !windows

package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Extraction historically used os.Create, so a new file was 0666 before umask.
// Moving a CreateTemp file into place must not silently narrow every extracted
// file to 0600. Set a known umask and assert the resulting literal mode.
func TestExtractArchiveCreatesFileWithOsCreateMode(t *testing.T) {
	old := syscall.Umask(0o027)
	t.Cleanup(func() { syscall.Umask(old) })

	dest := t.TempDir()
	archive := buildZip(t, []archiveEntry{{name: "entry.txt", body: "new"}})
	res, err := ExtractArchive(ExtractArchiveOptions{Archive: archive, Destination: dest})
	if err != nil {
		t.Fatalf("ExtractArchive: %v", err)
	}
	if !res.Success || res.FilesExtracted != 1 {
		t.Fatalf("result = %+v, want one successful extraction", res)
	}
	info, err := os.Stat(filepath.Join(dest, "entry.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o640 {
		t.Errorf("extracted mode under umask 027 = %v, want 0640", got)
	}
	assertOnlyExtractedOriginal(t, dest, "entry.txt", "new")
}

// os.Create truncates an existing file without changing its inode or mode.
// The temp-file replacement must therefore restore the prior mode before the
// rename, rather than giving every replaced file the process umask's mode.
func TestExtractArchiveConfirmedReplacementKeepsExistingMode(t *testing.T) {
	old := syscall.Umask(0o027)
	t.Cleanup(func() { syscall.Umask(old) })

	for _, mode := range []os.FileMode{0o600, 0o755} {
		t.Run(fmt.Sprintf("mode=%04o", mode), func(t *testing.T) {
			dest := t.TempDir()
			target := filepath.Join(dest, "entry.txt")
			if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(target, mode); err != nil {
				t.Fatal(err)
			}
			archive := buildZip(t, []archiveEntry{{name: "entry.txt", body: "new"}})

			res, err := ExtractArchive(ExtractArchiveOptions{Archive: archive, Destination: dest, Confirm: true})
			if err != nil {
				t.Fatalf("ExtractArchive: %v", err)
			}
			if !res.Success || res.FilesExtracted != 1 || res.Overwritten != 1 {
				t.Fatalf("result = %+v, want one completed replacement", res)
			}
			info, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != mode {
				t.Errorf("replacement mode = %v, want original mode %v", got, mode)
			}
			assertOnlyExtractedOriginal(t, dest, "entry.txt", "new")
		})
	}
}

// Only regular files may be replaced. A FIFO proves the non-directory branch:
// opening it could block, while renaming over it would silently destroy its type.
func TestExtractArchiveRefusesNonRegularTarget(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		t.Run(fmt.Sprintf("confirm=%v", confirm), func(t *testing.T) {
			dest := t.TempDir()
			target := filepath.Join(dest, "entry.txt")
			if err := makeFIFO(target); err != nil {
				t.Skipf("cannot create FIFO: %v", err)
			}
			archive := buildZip(t, []archiveEntry{{name: "entry.txt", body: "new"}})

			res, err := ExtractArchive(ExtractArchiveOptions{Archive: archive, Destination: dest, Confirm: confirm})
			if err != nil {
				t.Fatalf("ExtractArchive: %v", err)
			}
			if res.FilesExtracted != 0 || res.Failed != 1 || res.Overwritten != 0 {
				t.Errorf("result = %+v, want one failed entry and no replacement", res)
			}
			if !strings.Contains(strings.Join(res.Failures, "\n"), "not a regular file") {
				t.Errorf("failures = %q, want the non-regular-file reason", res.Failures)
			}
			assertStillFIFO(t, target)
			entries, err := os.ReadDir(dest)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Name() != "entry.txt" {
				t.Errorf("destination entries = %v, want only the FIFO with no temp file", entries)
			}
		})
	}
}
