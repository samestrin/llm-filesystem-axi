package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeLossy writes content to a fresh file and returns its path.
func writeLossy(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// Epic 38 T1: read-file handed back invalid UTF-8 that the JSON and TOON
// encoders rewrite as U+FFFD, one per invalid byte, with nothing saying so. The
// caller then edits or reasons from bytes the file never held. The result now
// carries lossy, the number of bytes the encoders will replace, and a note
// naming where the first one is: a byte offset in the file for whole-file and
// byte-window reads, a line number for line-selected reads. Content itself is
// still the raw bytes, so --format text is unchanged.
func TestReadFileReportsInvalidUTF8(t *testing.T) {
	cases := []struct {
		name     string
		content  string
		opts     ReadFileOptions
		replaced int
		where    string // in the note; "" when not lossy
		cut      bool   // the note says the window cut inside a character
	}{
		// The epic's repro.
		{"whole file", "\xff\xfe\xfdabc\n", ReadFileOptions{}, 3, "the first at byte offset 0", false},
		// The offset is the file's, not the window's: index 4 in this window.
		{"byte window counts in file offsets", "abc\nxy\xffz\xfe\n", ReadFileOptions{StartOffset: 2}, 2, "the first at byte offset 6", false},
		{"window that excludes the bad bytes", "\xff\xfeabc\ndef\n", ReadFileOptions{StartOffset: 2}, 0, "", false},
		{"window that stops before the bad bytes", "abc\n\xff\xfe\n", ReadFileOptions{MaxSize: 4}, 0, "", false},
		{"valid multibyte file", "héllo wörld — 日本語 🚀\n", ReadFileOptions{}, 0, "", false},
		// A literal U+FFFD in the file is valid UTF-8 and is returned as is.
		{"literal U+FFFD is not lossy", "a�b\n", ReadFileOptions{}, 0, "", false},
		// "é" is c3 a9 at bytes 1-2: starting at 2 returns its lone a9.
		{"window starts inside a character", "aéb\n", ReadFileOptions{StartOffset: 2}, 1, "the first at byte offset 2", true},
		// Stopping at 2 returns the lone c3.
		{"window ends inside a character", "aéb\n", ReadFileOptions{MaxSize: 2}, 1, "the first at byte offset 1", true},
		// The budget cut of a whole-file read is a window too.
		{"budget cut ends inside a character", "aéb\n", ReadFileOptions{SizeCheckMaxSize: 2}, 1, "the first at byte offset 1", true},
		// A continuation byte that belongs to no character is invalid, not a cut.
		{"stray continuation byte is not a cut", "a\xa9b\n", ReadFileOptions{StartOffset: 1}, 1, "the first at byte offset 1", false},
		// A truncated sequence with nothing after it in the file is invalid too.
		{"truncated sequence at end of file is not a cut", "ab\xc3", ReadFileOptions{StartOffset: 1}, 1, "the first at byte offset 2", false},
		{"line read names the line", "ok\nbad\xff\nmore\xfe\n", ReadFileOptions{LineStart: 2}, 2, "the first on line 2", false},
		{"line window names the file's line", "ok\nfine\nmore\xfe\n", ReadFileOptions{LineStart: 2, LineCount: 2}, 1, "the first on line 3", false},
		{"line window that excludes the bad bytes", "ok\nbad\xff\n", ReadFileOptions{LineStart: 1, LineCount: 1}, 0, "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts
			opts.Path = writeLossy(t, tc.content)
			res, err := ReadFile(opts)
			if err != nil {
				t.Fatal(err)
			}

			if res.Lossy != (tc.replaced > 0) || res.Replaced != tc.replaced {
				t.Fatalf("lossy=%v replaced=%d, want %v %d (content %q)", res.Lossy, res.Replaced, tc.replaced > 0, tc.replaced, res.Content)
			}
			if tc.replaced == 0 {
				if res.Note != "" {
					t.Errorf("note = %q on a read with nothing replaced", res.Note)
				}
				return
			}
			if !strings.Contains(res.Note, tc.where) {
				t.Errorf("note = %q, want it to say %q", res.Note, tc.where)
			}
			if got := strings.Contains(res.Note, "cut inside a character"); got != tc.cut {
				t.Errorf("note = %q, says the window cut inside a character: %v, want %v", res.Note, got, tc.cut)
			}
		})
	}
}

// Epic 38 T1, review of #181: the note names each edge of the window that cut
// inside a character. A window lying wholly inside one character has no rune
// start in it at all, and was reported as invalid UTF-8 with no cut, which
// presents a valid file as a broken one. A window ending two bytes into a
// three-byte character ends on a continuation byte, so finding its lead byte
// means looking past the last byte.
func TestReadFileNamesEachCutEdge(t *testing.T) {
	cases := []struct {
		name    string
		content string
		opts    ReadFileOptions
		want    []string
		notWant []string
	}{
		{"inside a 4-byte character", "\xf0\x9f\x9a\x80\n", ReadFileOptions{StartOffset: 1, MaxSize: 2},
			[]string{"its start, byte offset 1", "its end, byte offset 3"}, nil},
		{"inside a 3-byte character", "\xe2\x82\xac\n", ReadFileOptions{StartOffset: 1, MaxSize: 1},
			[]string{"its start, byte offset 1", "its end, byte offset 2"}, nil},
		{"ends two bytes into a 3-byte character", "a\xe2\x82\xac\n", ReadFileOptions{MaxSize: 3},
			[]string{"its end, byte offset 3"}, []string{"its start"}},
		{"starts inside one character, ends inside another", "\xc3\xa9x\xc3\xa9\n", ReadFileOptions{StartOffset: 1, MaxSize: 3},
			[]string{"its start, byte offset 1", "its end, byte offset 4"}, nil},
		{"starts inside a character, ends cleanly", "\xe2\x82\xacab\n", ReadFileOptions{StartOffset: 2, MaxSize: 2},
			[]string{"its start, byte offset 2"}, []string{"its end"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts
			opts.Path = writeLossy(t, tc.content)
			res, err := ReadFile(opts)
			if err != nil {
				t.Fatal(err)
			}
			if !res.Lossy {
				t.Fatalf("not lossy: content %q", res.Content)
			}
			for _, w := range tc.want {
				if !strings.Contains(res.Note, w) {
					t.Errorf("note = %q, want it to name %q", res.Note, w)
				}
			}
			for _, w := range tc.notWant {
				if strings.Contains(res.Note, w) {
					t.Errorf("note = %q, names %q, which is not a cut", res.Note, w)
				}
			}
		})
	}
}

// Epic 38 T1: a window cut inside a character is reported, not moved. Its
// boundaries and next_offset are those of a read without the report, so a
// caller resuming from next_offset reads every byte exactly once.
func TestReadFileCutWindowKeepsItsBoundaries(t *testing.T) {
	path := writeLossy(t, "aéb\n")
	res, err := ReadFile(ReadFileOptions{Path: path, MaxSize: 2})
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != "a\xc3" || res.Size != 2 || !res.Truncated || res.NextOffset != 2 || res.TotalSize != 5 {
		t.Errorf("content=%q size=%d truncated=%v next_offset=%d total_size=%d, want \"a\\xc3\" 2 true 2 5",
			res.Content, res.Size, res.Truncated, res.NextOffset, res.TotalSize)
	}
}

// Epic 38 T1: extract-lines reports replaced bytes the same way, with the
// file's line number of the first bad line. Its scanner tracks lines, not
// bytes, so the line is the locator.
func TestExtractLinesReportsInvalidUTF8(t *testing.T) {
	path := writeLossy(t, "ok\nbad\xff\nmore\xfe\xfd\nend\n")
	cases := []struct {
		name     string
		opts     ExtractLinesOptions
		replaced int
		where    string
	}{
		{"range", ExtractLinesOptions{StartLine: 2, EndLine: 4}, 3, "the first on line 2"},
		{"lines", ExtractLinesOptions{LineNumbers: []int{3}}, 2, "the first on line 3"},
		// --lines with --context reads every line first and emits in map order;
		// the first line is the lowest, whatever order the lines came out in.
		{"lines with context", ExtractLinesOptions{LineNumbers: []int{4, 3, 2}, ContextLines: 1}, 3, "the first on line 2"},
		{"pattern", ExtractLinesOptions{Pattern: "more"}, 2, "the first on line 3"},
		{"pattern with context", ExtractLinesOptions{Pattern: "end", ContextLines: 1}, 2, "the first on line 3"},
		{"lines that exclude the bad bytes", ExtractLinesOptions{LineNumbers: []int{1, 4}}, 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts
			opts.Path = path
			res, err := ExtractLines(opts)
			if err != nil {
				t.Fatal(err)
			}
			if res.Lossy != (tc.replaced > 0) || res.Replaced != tc.replaced {
				t.Fatalf("lossy=%v replaced=%d, want %v %d (content %q)", res.Lossy, res.Replaced, tc.replaced > 0, tc.replaced, res.Content)
			}
			if tc.replaced == 0 {
				if res.Note != "" {
					t.Errorf("note = %q on a read with nothing replaced", res.Note)
				}
				return
			}
			if !strings.Contains(res.Note, tc.where) {
				t.Errorf("note = %q, want it to say %q", res.Note, tc.where)
			}
		})
	}
}
