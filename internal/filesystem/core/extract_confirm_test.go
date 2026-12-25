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
