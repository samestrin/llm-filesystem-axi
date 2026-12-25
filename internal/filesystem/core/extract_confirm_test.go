package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The replacement preflight must use the real run's entry cap and bound its
// path sample. Otherwise a caller can be asked to replace entries extraction
// will never reach, or receive an unbounded list from a hostile archive.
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
		})
	}
}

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
			if !strings.Contains(usage.Hint, "--confirm") || strings.Contains(usage.Hint, "over MCP") {
				t.Errorf("hint = %q, want the local --confirm remedy without sync's MCP clause", usage.Hint)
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
