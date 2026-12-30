//go:build !windows

package core

import (
	"os"
	"path/filepath"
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
