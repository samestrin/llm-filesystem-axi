package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 35 T3: a binary entry in read-multiple-files carries read-file's binary
// fields and counts as read. The budget pass charged it its on-disk size, so a
// binary file named first starved the text files after it of a budget its
// empty content never used, and one named after the budget was spent was
// skipped unopened and marked truncated, as though re-requesting it would
// return more.
func TestReadMultipleFilesBinaryEntry(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin.dat")
	if err := os.WriteFile(bin, []byte("\x00"+strings.Repeat("\xff", 2999)), 0o600); err != nil {
		t.Fatal(err)
	}
	text := filepath.Join(dir, "text.txt")
	if err := os.WriteFile(text, []byte(strings.Repeat("x", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing.txt")

	// assertBinary checks the entry is read-file's binary answer, whole.
	assertBinary := func(t *testing.T, f ReadFileResult) {
		t.Helper()
		if !f.Binary || f.Content != "" || f.Size != 3000 || f.Error != "" {
			t.Errorf("binary entry = %+v, want binary true, no content, size 3000, no error", f)
		}
		if !strings.Contains(f.Note, "binary") {
			t.Errorf("note = %q, want it to say the file is binary", f.Note)
		}
		if f.Truncated || f.TotalSize != 0 || f.NextOffset != 0 {
			t.Errorf("binary entry truncated=%v total_size=%d next_offset=%d, want none: nothing more can be read",
				f.Truncated, f.TotalSize, f.NextOffset)
		}
	}

	cases := []struct {
		name   string
		paths  []string
		budget int64
		check  func(t *testing.T, res *ReadMultipleFilesResult)
	}{
		{
			// The binary file is charged nothing, so the text file after it
			// gets the whole budget and comes back whole.
			name: "binary first spends none of the budget", paths: []string{bin, text, missing}, budget: 100,
			check: func(t *testing.T, res *ReadMultipleFilesResult) {
				assertBinary(t, res.Files[0])
				if f := res.Files[1]; f.Content != strings.Repeat("x", 100) || f.Truncated {
					t.Errorf("text entry = %d bytes truncated=%v, want all 100 bytes", len(f.Content), f.Truncated)
				}
				if res.Truncated {
					t.Error("result truncated, but every file came back whole")
				}
			},
		},
		{
			// The budget is spent by the text file; the binary entry still
			// costs nothing, so it is read and reported rather than skipped.
			name: "binary after the budget is spent", paths: []string{text, bin, missing}, budget: 50,
			check: func(t *testing.T, res *ReadMultipleFilesResult) {
				assertBinary(t, res.Files[1])
				if !res.Files[0].Truncated {
					t.Error("text entry not truncated, but the budget was half its size")
				}
			},
		},
		{
			name: "no limit", paths: []string{missing, bin, text}, budget: -1,
			check: func(t *testing.T, res *ReadMultipleFilesResult) {
				assertBinary(t, res.Files[1])
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := ReadMultipleFiles(ReadMultipleFilesOptions{
				Paths:                 tc.paths,
				AllowedDirs:           []string{dir},
				SizeCheckMaxTotalSize: tc.budget,
			})
			if err != nil {
				t.Fatal(err)
			}
			if res.Success != 2 || res.Failed != 1 || res.Skipped != 0 {
				t.Errorf("success=%d failed=%d skipped=%d, want 2, 1, 0: the binary file was read",
					res.Success, res.Failed, res.Skipped)
			}
			for _, f := range res.Files {
				if f.Path == missing && f.Error == "" {
					t.Errorf("missing entry has no error: %+v", f)
				}
				if f.Path != bin && f.Binary {
					t.Errorf("%s marked binary", f.Path)
				}
			}
			tc.check(t, res)
		})
	}
}
