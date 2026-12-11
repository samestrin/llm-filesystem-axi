package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 38 T2: read-multiple-files gives each entry read-file's lossy, replaced
// and note, and a lossy total says how many entries the encoders rewrote. A
// lossy entry is still a success: it was read, and only its encoding changed.
// Without the total, a caller checking failed == 0 had no way to learn that
// some of what it read is not what the files hold.
func TestReadMultipleFilesReportsLossyEntries(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	valid := write("valid.txt", "héllo\n")
	lossy := write("lossy.txt", "ok\n\xff\xfe\n")
	missing := filepath.Join(dir, "missing.txt")
	lossy2 := write("lossy2.txt", "\xc3\n")

	res, err := ReadMultipleFiles(ReadMultipleFilesOptions{Paths: []string{valid, lossy, missing, lossy2}})
	if err != nil {
		t.Fatal(err)
	}

	if res.Success != 3 || res.Failed != 1 || res.Lossy != 2 {
		t.Errorf("success=%d failed=%d lossy=%d, want 3 1 2", res.Success, res.Failed, res.Lossy)
	}
	if f := res.Files[0]; f.Lossy || f.Replaced != 0 || f.Note != "" {
		t.Errorf("valid entry lossy=%v replaced=%d note=%q, want none", f.Lossy, f.Replaced, f.Note)
	}
	if f := res.Files[1]; !f.Lossy || f.Replaced != 2 || !strings.Contains(f.Note, "the first at byte offset 3") {
		t.Errorf("lossy entry lossy=%v replaced=%d note=%q, want 2 replaced, the first at byte offset 3", f.Lossy, f.Replaced, f.Note)
	}
	if f := res.Files[2]; f.Error == "" || f.Lossy {
		t.Errorf("missing entry error=%q lossy=%v, want an error and not lossy", f.Error, f.Lossy)
	}
	if f := res.Files[3]; !f.Lossy || f.Replaced != 1 {
		t.Errorf("second lossy entry lossy=%v replaced=%d, want 1 replaced", f.Lossy, f.Replaced)
	}
}

// Epic 38 T2: the encoded-size budget pass cuts an entry after read-file has
// already marked it, so the marking described bytes no longer returned. An
// entry whose bad bytes the cut removed said lossy, and the total counted it,
// for output that was valid UTF-8; one that kept some said it replaced more
// than it did. The fields are recounted on what the cut kept.
func TestReadMultipleFilesBudgetCutRecountsLossy(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// Ten control bytes: 10 raw bytes, 60 encoded characters. The raw
	// allocation lets the next file through whole; the encoded pass then has
	// only 40 of the 100 left for it.
	escapes := write("escapes.txt", strings.Repeat("\x01", 10))
	line := strings.Repeat("a", 10) + "\n" // 12 encoded characters

	cases := []struct {
		name     string
		content  string
		replaced int
	}{
		// Three whole lines fit in 40; the bad line after them is cut.
		{"bad bytes cut away", strings.Repeat(line, 3) + line + "\xff\n", 0},
		// The first bad byte is kept, the second is cut.
		{"some bad bytes kept", "\xff" + line[1:] + strings.Repeat(line, 3) + "\xfe\n", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := write("cut.txt", tc.content)
			res, err := ReadMultipleFiles(ReadMultipleFilesOptions{Paths: []string{escapes, path}, SizeCheckMaxTotalSize: 100})
			if err != nil {
				t.Fatal(err)
			}
			f := res.Files[1]
			if !f.Truncated || len(f.Content) >= len(tc.content) {
				t.Fatalf("entry truncated=%v content %q: the setup did not make the budget pass cut it", f.Truncated, f.Content)
			}
			if f.Lossy != (tc.replaced > 0) || f.Replaced != tc.replaced {
				t.Errorf("lossy=%v replaced=%d, want %v %d (content %q)", f.Lossy, f.Replaced, tc.replaced > 0, tc.replaced, f.Content)
			}
			if tc.replaced == 0 && f.Note != "" {
				t.Errorf("note = %q on an entry with nothing replaced", f.Note)
			}
			if tc.replaced > 0 && !strings.Contains(f.Note, "the first at byte offset 0") {
				t.Errorf("note = %q, want the first at byte offset 0", f.Note)
			}
			if want := min(tc.replaced, 1); res.Lossy != want {
				t.Errorf("total lossy = %d, want %d", res.Lossy, want)
			}
			if res.Success != 2 {
				t.Errorf("success = %d, want 2: a lossy or cut entry was still read", res.Success)
			}
		})
	}
}
