package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 46 T2 at the CLI. The size walks leave a link out of their lists and
// totals and count it in symlinks. The count must reach every format: TOON and
// JSON carry the field, omitted when zero as skipped is, and the text header
// says how many were left out. Without the note a text reader of a tree whose
// only large file is a link saw "Found 0 files" with no trace of it.
func TestSizeWalksReportTheLinksTheyLeftOut(t *testing.T) {
	outside := t.TempDir()
	big := filepath.Join(outside, "big.bin")
	if err := os.WriteFile(big, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	linked := t.TempDir()
	if err := os.Symlink(big, filepath.Join(linked, "big-link")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	plain := t.TempDir()
	if err := os.WriteFile(filepath.Join(plain, "small.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name string
		args func(dir string) []string
	}{
		{"get-disk-usage", func(dir string) []string { return []string{"get-disk-usage", "--path", dir} }},
		{"find-large-files", func(dir string) []string { return []string{"find-large-files", "--path", dir, "--min-size", "1"} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, _, _ := runCLI(t, c.args(linked)...)
			if !hasTOONLine(out, "symlinks: 1") {
				t.Errorf("TOON has no symlinks: 1:\n%s", out)
			}
			js, _, _ := runCLI(t, append(c.args(linked), "--format", "json")...)
			var payload struct {
				Symlinks *int `json:"symlinks"`
			}
			if err := json.Unmarshal([]byte(js), &payload); err != nil {
				t.Fatalf("json: %v\n%s", err, js)
			}
			if payload.Symlinks == nil || *payload.Symlinks != 1 {
				t.Errorf("json symlinks = %v, want 1\n%s", payload.Symlinks, js)
			}
			text, _, _ := runCLI(t, append(c.args(linked), "--format", "text")...)
			// Epic 49 T2: the header says what happened — the links were left
			// out of the totals — not a general claim about following links.
			if !strings.Contains(firstLines(text, 1), "1 symlink left out of the totals") {
				t.Errorf("text header does not say 1 symlink left out of the totals: %q", firstLines(text, 1))
			}

			out, _, _ = runCLI(t, c.args(plain)...)
			if hasTOONField(out, "symlinks") {
				t.Errorf("TOON prints symlinks for a tree with no links:\n%s", out)
			}
			js, _, _ = runCLI(t, append(c.args(plain), "--format", "json")...)
			if strings.Contains(js, `"symlinks"`) {
				t.Errorf("json prints symlinks for a tree with no links:\n%s", js)
			}
			text, _, _ = runCLI(t, append(c.args(plain), "--format", "text")...)
			if strings.Contains(text, "symlink") {
				t.Errorf("text mentions symlinks for a tree with no links:\n%s", text)
			}
		})
	}
}

// The CLI test above walks a tree with one link, so it never reaches the
// plural wording a tree with several links gets. Each count is pinned here.
//
// Epic 49 T2: the wording is "left out of the totals", scoping the note to
// these walks' arithmetic. The old "not followed" read as a claim about every
// command's link handling, which search-code does not make: it resolves a
// link to a file and searches it.
func TestSymlinksNoteWording(t *testing.T) {
	for n, want := range map[int]string{
		0: "",
		1: " (1 symlink left out of the totals)",
		2: " (2 symlinks left out of the totals)",
	} {
		if got := symlinksNote(n); got != want {
			t.Errorf("symlinksNote(%d) = %q, want %q", n, got, want)
		}
	}
}
