package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const extractReplacementMessage = "extract would replace 1 existing file(s) in the destination (nested/a.txt), which requires --confirm"

// An MCP caller has no --confirm flag, so the hint must name the parameter too.
const extractReplacementHint = "Replace them: re-run the same command with --confirm (over MCP, pass confirm: true)"

// extract-archive truncated an existing destination before reporting it as
// overwritten. Refusing before any entry is written protects both that file and
// its siblings; each output format must carry the same count and relative path.
func TestExtractArchiveExistingFilesNeedConfirm(t *testing.T) {
	for _, archiveFmt := range []string{"zip", "tar.gz"} {
		for _, outputFmt := range []string{"toon", "json", "text"} {
			t.Run(archiveFmt+"/"+outputFmt, func(t *testing.T) {
				dest := t.TempDir()
				mustWrite(t, filepath.Join(dest, "nested", "a.txt"), "old")
				mustWrite(t, filepath.Join(dest, "keep.txt"), "keep")
				archive := writeArchive(t, archiveFmt, [][2]string{
					{"nested/a.txt", "new"},
					{"fresh.txt", "fresh"},
				})
				args := []string{}
				if outputFmt != "toon" {
					args = append(args, "--format", outputFmt)
				}
				args = append(args, "extract-archive", "--archive", archive, "--dest", dest)

				out, _, code := runCLI(t, args...)

				if code != 2 {
					t.Errorf("exit = %d, want 2 for an unconfirmed replacement\n%s", code, out)
				}
				switch outputFmt {
				case "json":
					var doc struct {
						Message   string   `json:"message"`
						NextSteps []string `json:"next_steps"`
					}
					if err := json.Unmarshal([]byte(out), &doc); err != nil {
						t.Fatalf("not one JSON document: %v\n%s", err, out)
					}
					if doc.Message != extractReplacementMessage {
						t.Errorf("message = %q, want %q", doc.Message, extractReplacementMessage)
					}
					if len(doc.NextSteps) != 1 || doc.NextSteps[0] != extractReplacementHint {
						t.Errorf("next_steps = %q, want only %q", doc.NextSteps, extractReplacementHint)
					}
				default:
					if !strings.Contains(out, extractReplacementMessage) {
						t.Errorf("%s output lacks the count and relative path:\n%s", outputFmt, out)
					}
					if !strings.Contains(out, extractReplacementHint) {
						t.Errorf("%s output lacks the hint %q:\n%s", outputFmt, extractReplacementHint, out)
					}
				}
				if got := readString(t, filepath.Join(dest, "nested", "a.txt")); got != "old" {
					t.Errorf("nested/a.txt = %q, want its original content", got)
				}
				if got := readString(t, filepath.Join(dest, "keep.txt")); got != "keep" {
					t.Errorf("keep.txt = %q, want its original content", got)
				}
				if _, err := os.Lstat(filepath.Join(dest, "fresh.txt")); !os.IsNotExist(err) {
					t.Errorf("a refused run wrote fresh.txt (Lstat error = %v)", err)
				}
			})
		}
	}
}

// A preflight alone misses a second archive entry with the same name: the first
// write creates the path. The write-time recheck must preserve the first entry,
// report the second as a failure, and make the partial run exit 1.
func TestExtractArchiveDuplicateEntryNeedsConfirm(t *testing.T) {
	for _, archiveFmt := range []string{"zip", "tar.gz"} {
		t.Run(archiveFmt, func(t *testing.T) {
			dest := t.TempDir()
			archive := writeArchive(t, archiveFmt, [][2]string{{"same.txt", "first"}, {"same.txt", "second"}})

			out, _, code := runCLI(t, "extract-archive", "--archive", archive, "--dest", dest)

			if code != 1 {
				t.Errorf("exit = %d, want 1 for the second entry's failure\n%s", code, out)
			}
			for _, want := range []string{"files_extracted: 1", "failed: 1", "success: false"} {
				if !hasTOONLine(out, want) {
					t.Errorf("TOON output lacks %q:\n%s", want, out)
				}
			}
			if !strings.Contains(out, "same.txt") || !strings.Contains(out, "--confirm") {
				t.Errorf("the failed duplicate does not name the entry and --confirm:\n%s", out)
			}
			if got := readString(t, filepath.Join(dest, "same.txt")); got != "first" {
				t.Errorf("same.txt = %q, want the first entry's content", got)
			}
		})
	}
}

// The gate applies only to replacements. A fresh extraction and an archive that
// does not name an existing file must keep working without another flag.
func TestExtractArchiveWithoutReplacementsNeedsNoConfirm(t *testing.T) {
	for _, archiveFmt := range []string{"zip", "tar.gz"} {
		for _, test := range []struct {
			name      string
			unrelated bool
		}{{"empty destination", false}, {"unrelated existing file", true}} {
			t.Run(archiveFmt+"/"+test.name, func(t *testing.T) {
				dest := t.TempDir()
				if test.unrelated {
					mustWrite(t, filepath.Join(dest, "keep.txt"), "keep")
				}
				archive := writeArchive(t, archiveFmt, [][2]string{{"fresh.txt", "fresh"}})

				out, _, code := runCLI(t, "extract-archive", "--archive", archive, "--dest", dest)

				if code != -1 && code != 0 {
					t.Errorf("exit = %d for an extraction that replaces nothing\n%s", code, out)
				}
				if got := readString(t, filepath.Join(dest, "fresh.txt")); got != "fresh" {
					t.Errorf("fresh.txt = %q, want the archive's content", got)
				}
				if test.unrelated {
					if got := readString(t, filepath.Join(dest, "keep.txt")); got != "keep" {
						t.Errorf("keep.txt = %q, want its original content", got)
					}
				}
			})
		}
	}
}

// A safety flag that is accepted but absent from help is hard for a caller to
// discover; the command must advertise both the flag and what it authorizes.
func TestExtractArchiveHelpOffersConfirm(t *testing.T) {
	out, _, _ := runCLI(t, "extract-archive", "--help")
	if !strings.Contains(out, "--confirm") || !strings.Contains(out, "Replacing files that already exist") {
		t.Errorf("extract-archive help does not document the replacement gate:\n%s", out)
	}
}

// The real run stops at the first entry that crosses --max-bytes and never reads
// later entries. The preflight must stop there too, rather than asking to
// replace a later path that extraction would not touch.
func TestExtractArchivePreflightStopsAtByteCap(t *testing.T) {
	for _, archiveFmt := range []string{"zip", "tar.gz"} {
		t.Run(archiveFmt, func(t *testing.T) {
			dest := t.TempDir()
			mustWrite(t, filepath.Join(dest, "a.txt"), "old")
			archive := writeArchive(t, archiveFmt, [][2]string{
				{"big.txt", strings.Repeat("x", 5000)},
				{"a.txt", "new"},
			})

			out, _, code := runCLI(t, "extract-archive", "--archive", archive, "--dest", dest, "--max-bytes", "1000")

			if code != 1 {
				t.Errorf("exit = %d, want the capped run's exit 1\n%s", code, out)
			}
			for _, want := range []string{"files_extracted: 0", "failed: 1", "truncated: true"} {
				if !hasTOONLine(out, want) {
					t.Errorf("TOON output lacks %q:\n%s", want, out)
				}
			}
			if !strings.Contains(out, "big.txt") || strings.Contains(out, "would replace") {
				t.Errorf("the cap failure names the wrong entry or became a replacement refusal:\n%s", out)
			}
			if got := readString(t, filepath.Join(dest, "a.txt")); got != "old" {
				t.Errorf("a.txt = %q, want the unread entry's original bytes", got)
			}
			if _, err := os.Lstat(filepath.Join(dest, "big.txt")); !os.IsNotExist(err) {
				t.Errorf("the capped partial file remains (Lstat error = %v)", err)
			}
		})
	}
}

// A corrupt zip must retain the extractor's archive error even when the new
// preflight opens it first. This pins behavior that already holds in the scan.
func TestExtractArchiveRejectsCorruptZipWithoutConfirm(t *testing.T) {
	root := t.TempDir()
	archive := filepath.Join(root, "broken.zip")
	if err := os.WriteFile(archive, []byte("not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "out")

	out, _, code := runCLI(t, "extract-archive", "--archive", archive, "--dest", dest)

	if code != 1 {
		t.Errorf("exit = %d, want 1 for an unreadable archive\n%s", code, out)
	}
	if !strings.Contains(out, "failed to extract archive") {
		t.Errorf("the archive open error is missing:\n%s", out)
	}
	assertDestinationEmpty(t, dest)
}
