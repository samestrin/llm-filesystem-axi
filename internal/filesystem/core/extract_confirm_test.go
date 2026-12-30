package core

import (
	"archive/tar"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The preflight cannot see a path that appears afterward. An unconfirmed writer
// must recheck the destination and treat either an existing path or an Lstat
// failure as that entry's failure, leaving its original bytes untouched.
func TestWriteEntryRechecksDestinationWithoutConfirm(t *testing.T) {
	for _, test := range []struct {
		name     string
		lstatErr error
		want     string
	}{
		{name: "existing destination", want: "--confirm"},
		{name: "Lstat error", lstatErr: errors.New("injected Lstat failure"), want: "injected Lstat failure"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dest := t.TempDir()
			path := filepath.Join(dest, "a.txt")
			if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
				t.Fatal(err)
			}
			origLstat := extractDestinationLstat
			extractDestinationLstat = func(candidate string) (os.FileInfo, error) {
				if candidate == path && test.lstatErr != nil {
					return nil, test.lstatErr
				}
				return origLstat(candidate)
			}
			t.Cleanup(func() { extractDestinationLstat = origLstat })
			tally := extractTally{maxBytes: -1, maxEntries: -1}
			// macOS /tmp is a symlink; ExtractArchive supplies writeEntry the
			// resolved destination, so this direct call must do the same.
			realDest, err := filepath.EvalSymlinks(dest)
			if err != nil {
				t.Fatal(err)
			}

			writeEntry(path, "a.txt", realDest, strings.NewReader("new"), &tally)

			if tally.failed != 1 || tally.extracted != 0 || tally.overwritten != 0 {
				t.Errorf("tally = %+v, want one failed entry and no write", tally)
			}
			if len(tally.failures) != 1 || !strings.HasPrefix(tally.failures[0], "a.txt: ") || !strings.Contains(tally.failures[0], test.want) {
				t.Errorf("failures = %q, want one naming a.txt and %q", tally.failures, test.want)
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != "old" {
				t.Errorf("a.txt = %q, %v; want its original content", got, err)
			}
			entries, err := os.ReadDir(dest)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Name() != "a.txt" {
				t.Errorf("destination entries = %v, want only a.txt with no temp file", entries)
			}
		})
	}
}

// The replacement preflight must use the real run's entry cap and bound its
// path sample. Otherwise a caller can be asked to replace entries extraction
// will never reach, or receive an unbounded list from a hostile archive.
func TestExtractArchiveReplacementPreflightMessage(t *testing.T) {
	for _, f := range archiveFormats {
		t.Run(f.name, func(t *testing.T) {
			dest := t.TempDir()
			var entries []archiveEntry
			for i := 0; i < 7; i++ {
				name := fmt.Sprintf("f%d.txt", i)
				entries = append(entries, archiveEntry{name: name, body: "new"})
				if err := os.WriteFile(filepath.Join(dest, name), []byte("old"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			archive := f.build(t, entries)

			res, err := ExtractArchive(ExtractArchiveOptions{
				Archive: archive, Destination: dest, MaxEntries: 6,
			})

			if res != nil {
				t.Errorf("result = %+v, want a refusal before extraction", res)
			}
			var usage *UsageError
			if !errors.As(err, &usage) {
				t.Fatalf("error = %T %v, want *UsageError", err, err)
			}
			want := "extract would replace 6 existing file(s) in the destination (f0.txt, f1.txt, f2.txt, f3.txt, f4.txt), which requires --confirm"
			if err.Error() != want {
				t.Errorf("error = %q, want %q", err, want)
			}
			// An MCP caller has no --confirm flag, so the hint names the
			// parameter as the other confirm gates do (epic 57 T1).
			wantHint := "Replace them: re-run the same command with --confirm (over MCP, pass confirm: true)"
			if usage.Hint != wantHint {
				t.Errorf("hint = %q, want %q", usage.Hint, wantHint)
			}
			for i := 0; i < 7; i++ {
				name := fmt.Sprintf("f%d.txt", i)
				got, readErr := os.ReadFile(filepath.Join(dest, name))
				if readErr != nil || string(got) != "old" {
					t.Errorf("%s = %q, %v; want its original content", name, got, readErr)
				}
			}
		})
	}
}

// Directories and unsupported archive entries never reach createExtractedFile,
// so an existing regular file at their target is not a replacement. Counting
// one would turn today's per-entry failure (CLI exit 1) into a usage refusal.
func TestExtractArchivePreflightSkipsEntriesThatCannotReplaceFiles(t *testing.T) {
	tests := []struct {
		name    string
		build   func(*testing.T, []archiveEntry) string
		entries []archiveEntry
		targets []string
	}{
		{
			name:  "zip directory and symlink",
			build: buildZip,
			entries: []archiveEntry{
				{name: "dir.txt/", dir: true},
				{name: "link.txt", symlink: "/etc/passwd"},
			},
			targets: []string{"dir.txt", "link.txt"},
		},
		{
			name:  "tar.gz symlink and fifo",
			build: func(t *testing.T, entries []archiveEntry) string { return buildTarGz(t, entries, 0) },
			entries: []archiveEntry{
				{name: "link.txt", tarTyp: tar.TypeSymlink},
				{name: "fifo", tarTyp: tar.TypeFifo},
			},
			targets: []string{"link.txt", "fifo"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dest := t.TempDir()
			for _, name := range test.targets {
				if err := os.WriteFile(filepath.Join(dest, name), []byte("old"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			res, err := ExtractArchive(ExtractArchiveOptions{
				Archive: test.build(t, test.entries), Destination: dest,
			})

			if err != nil {
				t.Fatalf("an entry that cannot replace a file triggered the replacement gate: %v", err)
			}
			if res.Success || res.Failed != len(test.entries) || res.FilesExtracted != 0 {
				t.Errorf("result = %+v, want each entry failed and none extracted", res)
			}
			for _, entry := range test.entries {
				assertFailureNamed(t, res, entry.name)
			}
			for _, name := range test.targets {
				got, readErr := os.ReadFile(filepath.Join(dest, name))
				if readErr != nil || string(got) != "old" {
					t.Errorf("%s = %q, %v; want its original content", name, got, readErr)
				}
			}
		})
	}
}
