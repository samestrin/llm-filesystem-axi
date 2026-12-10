package core

import (
	"bytes"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 35 T1: the reads and the searches must agree on what binary content is,
// or read-file would call a file binary that search-code searches (or the other
// way round). One table drives both paths: isBinaryContent is the read path's
// verdict, isBinaryFile the search path's. The searches keep their extension
// list and their empty-file rule on top of the content check, so a text file
// named .dat and an empty file are text to a read but still skipped by a search.
func TestBinaryContentVerdictIsSharedByReadAndSearch(t *testing.T) {
	random := make([]byte, 3000)
	rand.New(rand.NewSource(35)).Read(random)
	if bytes.IndexByte(random[:512], 0) < 0 {
		t.Fatal("fixture: the random bytes hold no NUL in the first 512 bytes")
	}

	tests := []struct {
		name    string
		file    string
		content []byte
		binary  bool // the content check: a NUL in the first 512 bytes
		search  bool // the search's final verdict: extension, empty file, then content
	}{
		{"text", "plain.txt", []byte("hello\nworld\n"), false, false},
		{"UTF-8 multibyte", "utf8.txt", []byte("héllo wörld — 日本語 🚀\n"), false, false},
		{"empty file", "empty.txt", nil, false, true},
		{"text named .dat", "notes.dat", []byte("plain text\n"), false, true},
		{"text named .db", "notes.db", []byte("plain text\n"), false, true},
		{"NUL byte", "nul.txt", []byte("abc\x00def\n"), true, true},
		{"random bytes", "random.txt", random, true, true},
		// Pinned as text: NUL-only detection is the owner's answer on epic 35;
		// the U+FFFD it still produces on read is debt row ddbc5700b8b9b72a.
		{"invalid UTF-8 with no NULs", "invalid.txt", []byte("\xff\xfe\xfdabc\n"), false, false},
		// The verdict is of the first 512 bytes only.
		{"NUL past byte 512", "late.txt", append([]byte(strings.Repeat("a", 512)), 0), false, false},
	}

	dir := t.TempDir()
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(dir, test.file)
			if err := os.WriteFile(path, test.content, 0o644); err != nil {
				t.Fatal(err)
			}

			read, err := isBinaryContent(path)
			if err != nil {
				t.Fatalf("isBinaryContent: %v", err)
			}
			if read != test.binary {
				t.Errorf("read path: isBinaryContent = %v, want %v", read, test.binary)
			}

			search, err := isBinaryFile(path)
			if err != nil {
				t.Fatalf("isBinaryFile: %v", err)
			}
			if search != test.search {
				t.Errorf("search path: isBinaryFile = %v, want %v", search, test.search)
			}

			// Same bytes under a name and size the search's own rules do not
			// touch: what is left of its verdict is the content check alone.
			if len(test.content) > 0 {
				neutral := filepath.Join(t.TempDir(), "neutral.txt")
				if err := os.WriteFile(neutral, test.content, 0o644); err != nil {
					t.Fatal(err)
				}
				got, err := isBinaryFile(neutral)
				if err != nil {
					t.Fatalf("isBinaryFile: %v", err)
				}
				if got != read {
					t.Errorf("search content check = %v, read content check = %v; they must agree", got, read)
				}
			}
		})
	}
}

// Epic 35 T1: a file the check cannot open is an error, not a verdict. Calling
// it binary would let a read report "binary" for a file it never looked at,
// the same dishonesty epic 14 T2 removed from the search.
func TestBinaryContentOpenFailureIsAnError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.txt")
	binary, err := isBinaryContent(missing)
	if err == nil {
		t.Fatalf("isBinaryContent on a missing file = %v, nil; want an error", binary)
	}
	if binary {
		t.Error("an open failure must not also report binary")
	}
}
