package commands

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// randomBinaryFile writes the epic's repro: 3,000 random bytes, which read-file
// returned as 5,534 bytes of content holding 1,267 U+FFFD characters with no
// word that the bytes had been rewritten.
func randomBinaryFile(t *testing.T) string {
	t.Helper()
	data := make([]byte, 3000)
	rand.New(rand.NewSource(4)).Read(data)
	if strings.IndexByte(string(data[:512]), 0) < 0 {
		t.Fatal("fixture: the random bytes hold no NUL in the first 512 bytes")
	}
	path := filepath.Join(t.TempDir(), "bin.dat")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// Epic 35 T2: read-file and extract-lines handed back a binary file's bytes
// rewritten as U+FFFD and called it the content. They now return no content,
// binary: true, the file's size and a note naming how to inspect it, in every
// format, and exit 0: the command did what could be done and said so.
//
// The verdict is of the file's first 512 bytes whatever the window, so every
// windowed read is here too: a window into a binary file is still binary. The
// NUL sits in the first 512 bytes only, so a window past it proves the verdict
// is not taken from the window's own bytes.
func TestBinaryFileReadSaysBinary(t *testing.T) {
	bin := randomBinaryFile(t)

	// A file whose only NUL is in its first 512 bytes; everything after is
	// text, so a window there holds no NUL of its own.
	late := filepath.Join(t.TempDir(), "head-nul.bin")
	mustWrite(t, late, "\x00"+strings.Repeat("x", 600)+"\ntext line\n")

	cases := []struct {
		name string
		path string
		args []string
	}{
		{"read-file whole", bin, []string{"read-file"}},
		{"read-file start-offset", bin, []string{"read-file", "--start-offset", "100"}},
		{"read-file line-start", bin, []string{"read-file", "--line-start", "2", "--line-count", "1"}},
		{"read-file full", bin, []string{"read-file", "--full"}},
		{"read-file window past the NUL", late, []string{"read-file", "--start-offset", "600"}},
		{"read-file lines past the NUL", late, []string{"read-file", "--line-start", "2"}},
		{"extract-lines range", bin, []string{"extract-lines", "--start", "1", "--end", "3"}},
		{"extract-lines lines", bin, []string{"extract-lines", "--lines", "1,2"}},
		{"extract-lines pattern", bin, []string{"extract-lines", "--pattern", "a", "--context", "1"}},
		{"extract-lines range past the NUL", late, []string{"extract-lines", "--start", "2", "--end", "2"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info, err := os.Stat(tc.path)
			if err != nil {
				t.Fatal(err)
			}
			args := append(append([]string{}, tc.args...), "--path", tc.path)

			// JSON: the values, exactly.
			jout, _, code := runCLI(t, append([]string{"--format", "json"}, args...)...)
			if code != -1 && code != 0 {
				t.Errorf("json exit = %d, want 0", code)
			}
			var doc map[string]any
			if err := json.Unmarshal([]byte(jout), &doc); err != nil {
				t.Fatalf("not one JSON document: %v\n%s", err, jout)
			}
			if doc["binary"] != true {
				t.Errorf("binary = %v, want true\n%.300s", doc["binary"], jout)
			}
			if c, _ := doc["content"].(string); c != "" {
				t.Errorf("content = %d bytes, want none\n%.200s", len(c), c)
			}
			if v, _ := doc["size"].(float64); int64(v) != info.Size() {
				t.Errorf("size = %v, want the file's %d bytes", doc["size"], info.Size())
			}
			note, _ := doc["note"].(string)
			if !strings.Contains(note, "binary") || !strings.Contains(note, "xxd") {
				t.Errorf("note = %q, want it to say the file is binary and how to inspect it", note)
			}
			if strings.ContainsRune(jout, '\uFFFD') {
				t.Error("output holds U+FFFD: the bytes were rewritten and returned")
			}

			// TOON: the same fields, matched at line start.
			tout, _, code := runCLI(t, append([]string{"--format", "toon"}, args...)...)
			if code != -1 && code != 0 {
				t.Errorf("toon exit = %d, want 0", code)
			}
			for _, field := range []string{"binary: true", "note", "size"} {
				if !hasTOONField(tout, strings.SplitN(field, ":", 2)[0]) || !strings.Contains(tout, field) {
					t.Errorf("toon output lacks %q:\n%.300s", field, tout)
				}
			}
			if !strings.Contains(tout, `content: ""`) {
				t.Errorf("toon content is not empty:\n%.300s", tout)
			}

			// Text: the note, not the bytes.
			xout, _, code := runCLI(t, append([]string{"--format", "text"}, args...)...)
			if code != -1 && code != 0 {
				t.Errorf("text exit = %d, want 0", code)
			}
			if !strings.Contains(xout, note) || strings.ContainsRune(xout, '\uFFFD') {
				t.Errorf("text output = %.300q, want the note %q and none of the bytes", xout, note)
			}
		})
	}
}

// Epic 35 T2 / AC2: a text file's output must be byte-identical to what it was
// before binary detection existed, in every format and window, for UTF-8, an
// empty file, and text files named .dat and .db (extensions the searches treat
// as binary, which the reads must not). The goldens were captured from the
// built binary at 5827b92, before this change. Epic 53 T1 rewrote six of them on
// purpose, all extract-lines on the empty file: the pattern that matches nothing
// (four formats) now says so, and text prints the note of the two past-the-end
// requests. Every extract that returns a line is still its original capture.
func TestTextFileReadOutputIsUnchanged(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "text_read_golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var goldens []struct {
		Args   []string `json:"args"`
		Stdout string   `json:"stdout"`
		Exit   int      `json:"exit"`
	}
	if err := json.Unmarshal(raw, &goldens); err != nil {
		t.Fatal(err)
	}
	if len(goldens) != 96 {
		t.Fatalf("goldens = %d, want 96", len(goldens))
	}

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(dir, "utf8.txt"), "héllo wörld — 日本語 🚀\nsecond line\n")
	mustWrite(t, filepath.Join(dir, "empty.txt"), "")
	mustWrite(t, filepath.Join(dir, "notes.dat"), "plain text\n")
	mustWrite(t, filepath.Join(dir, "notes.db"), "plain text\n")

	for _, g := range goldens {
		args := make([]string, len(g.Args))
		for i, a := range g.Args {
			args[i] = strings.ReplaceAll(a, "{DIR}", dir)
		}
		want := strings.ReplaceAll(g.Stdout, "{DIR}", dir)
		stdout, _, code := runCLI(t, args...)
		if code == -1 {
			code = 0
		}
		if stdout != want || code != g.Exit {
			t.Errorf("%s\nexit %d, want %d\ngot:\n%s\nwant:\n%s", strings.Join(g.Args, " "), code, g.Exit, stdout, g.Stdout)
		}
	}
}

// Epic 35 T3: read-multiple-files returned a binary entry's bytes rewritten as
// U+FFFD, charged its size to the budget, and past the budget skipped it as
// truncated. A binary entry now carries read-file's fields in every format,
// counts as read, and is never in the re-request hint: re-reading it returns
// nothing more. The missing path keeps the exit at 1; the binary one adds no
// failure of its own.
func TestReadMultipleFilesBinaryEntrySaysBinary(t *testing.T) {
	bin := randomBinaryFile(t)
	text := filepath.Join(t.TempDir(), "text.txt")
	mustWrite(t, text, strings.Repeat("x", 100))
	missing := filepath.Join(t.TempDir(), "missing.txt")
	// Budget 50: the text file is cut and the binary entry comes after it.
	args := []string{"read-multiple-files", "--paths", text + "," + bin + "," + missing, "--max-total-size", "50"}

	jout, _, code := runCLI(t, append([]string{"--format", "json"}, args...)...)
	if code != 1 {
		t.Errorf("json exit = %d, want 1 for the missing path", code)
	}
	var doc struct {
		Files     []map[string]any `json:"files"`
		Success   int              `json:"success"`
		Failed    int              `json:"failed"`
		Skipped   int              `json:"skipped"`
		NextSteps []string         `json:"next_steps"`
	}
	if err := json.Unmarshal([]byte(jout), &doc); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, jout)
	}
	if doc.Success != 2 || doc.Failed != 1 || doc.Skipped != 0 {
		t.Errorf("success=%d failed=%d skipped=%d, want 2, 1, 0", doc.Success, doc.Failed, doc.Skipped)
	}
	entry := doc.Files[1]
	note, _ := entry["note"].(string)
	if entry["binary"] != true || entry["content"] != "" || entry["size"] != 3000.0 ||
		entry["truncated"] != nil || !strings.Contains(note, "xxd") {
		t.Errorf("binary entry = %v, want binary true, no content, size 3000, the note, not truncated", entry)
	}
	for _, step := range doc.NextSteps {
		if strings.HasPrefix(step, "Re-request") && strings.Contains(step, bin) {
			t.Errorf("binary entry is in the re-request hint: %q", step)
		}
	}
	if strings.ContainsRune(jout, '\uFFFD') {
		t.Error("output holds U+FFFD: the bytes were rewritten and returned")
	}

	tout, _, _ := runCLI(t, append([]string{"--format", "toon"}, args...)...)
	for _, field := range []string{"binary: true", "success: 2", "failed: 1"} {
		if !strings.Contains(tout, field) {
			t.Errorf("toon output lacks %q:\n%s", field, tout)
		}
	}
	if !strings.Contains(tout, note) {
		t.Errorf("toon output lacks the note %q:\n%s", note, tout)
	}

	xout, _, _ := runCLI(t, append([]string{"--format", "text"}, args...)...)
	if !strings.Contains(xout, "(2 success, 1 failed)") || !strings.Contains(xout, note) ||
		strings.ContainsRune(xout, '\uFFFD') {
		t.Errorf("text output = %q, want 2 success, 1 failed, the note and none of the bytes", xout)
	}
}

// Epic 35 T3 / AC2: read-multiple-files on text files prints exactly what it
// did before binary detection, in every format, whole, truncated and --full.
// The goldens were captured from the built binary at 3ad49c0, before this
// change.
func TestTextFileReadMultipleOutputIsUnchanged(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "text_read_multiple_golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var goldens []struct {
		Args   []string `json:"args"`
		Stdout string   `json:"stdout"`
		Exit   int      `json:"exit"`
	}
	if err := json.Unmarshal(raw, &goldens); err != nil {
		t.Fatal(err)
	}
	if len(goldens) != 9 {
		t.Fatalf("goldens = %d, want 9", len(goldens))
	}

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(dir, "utf8.txt"), "héllo wörld — 日本語 🚀\nsecond line\n")
	mustWrite(t, filepath.Join(dir, "empty.txt"), "")
	mustWrite(t, filepath.Join(dir, "notes.dat"), "plain text\n")
	mustWrite(t, filepath.Join(dir, "notes.db"), "plain text\n")

	for _, g := range goldens {
		args := make([]string, len(g.Args))
		for i, a := range g.Args {
			args[i] = strings.ReplaceAll(a, "{DIR}", dir)
		}
		want := strings.ReplaceAll(g.Stdout, "{DIR}", dir)
		stdout, _, code := runCLI(t, args...)
		if code == -1 {
			code = 0
		}
		if stdout != want || code != g.Exit {
			t.Errorf("%s\nexit %d, want %d\ngot:\n%s\nwant:\n%s", strings.Join(g.Args, " "), code, g.Exit, stdout, g.Stdout)
		}
	}
}
