package commands

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 38 T1: `printf '\xff\xfe\xfdabc' > f; read-file --path f --format json`
// returned three U+FFFD, exit 0, and nothing saying the bytes had been
// rewritten. JSON and TOON now carry lossy: true, replaced: 3 and a note with
// the first bad byte's offset. replaced must equal the U+FFFD the encoder
// actually wrote, or the count is a second claim that can be wrong. Text prints
// the raw bytes and stays byte-identical, with no note (owner, Q1, EST-11811).
func TestReadInvalidUTF8SaysLossy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	mustWrite(t, path, "\xff\xfe\xfdabc\nline2\n")

	cases := []struct {
		name  string
		args  []string
		text  string // --format text stdout, unchanged from before
		where string
	}{
		{"read-file", []string{"read-file", "--path", path}, "\xff\xfe\xfdabc\nline2\n\n", "byte offset 0"},
		{"read-file line window", []string{"read-file", "--path", path, "--line-start", "1", "--line-count", "1"}, "\xff\xfe\xfdabc\n\n", "line 1"},
		{"extract-lines", []string{"extract-lines", "--path", path, "--start", "1", "--end", "2"}, "1: \xff\xfe\xfdabc\n2: line2\n\n", "line 1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			jout, _, code := runCLI(t, append([]string{"--format", "json"}, tc.args...)...)
			if code != -1 && code != 0 {
				t.Errorf("json exit = %d, want 0", code)
			}
			var doc map[string]any
			if err := json.Unmarshal([]byte(jout), &doc); err != nil {
				t.Fatalf("not one JSON document: %v\n%s", err, jout)
			}
			note, _ := doc["note"].(string)
			if doc["lossy"] != true || doc["replaced"] != 3.0 || !strings.Contains(note, tc.where) {
				t.Errorf("lossy=%v replaced=%v note=%q, want true, 3 and %q", doc["lossy"], doc["replaced"], note, tc.where)
			}
			content, _ := doc["content"].(string)
			if n := strings.Count(content, "\uFFFD"); n != 3 {
				t.Errorf("content holds %d U+FFFD, want the 3 that replaced says", n)
			}

			tout, _, code := runCLI(t, append([]string{"--format", "toon"}, tc.args...)...)
			if code != -1 && code != 0 {
				t.Errorf("toon exit = %d, want 0", code)
			}
			for _, field := range []string{"lossy: true", "replaced: 3"} {
				name := strings.SplitN(field, ":", 2)[0]
				if !hasTOONField(tout, name) || !strings.Contains(tout, "\n"+field+"\n") {
					t.Errorf("toon output lacks %q:\n%s", field, tout)
				}
			}
			if !hasTOONField(tout, "note") || !strings.Contains(tout, tc.where) {
				t.Errorf("toon note lacks %q:\n%s", tc.where, tout)
			}
			if n := strings.Count(tout, "\uFFFD"); n != 3 {
				t.Errorf("toon output holds %d U+FFFD, want the 3 that replaced says", n)
			}

			xout, _, code := runCLI(t, append([]string{"--format", "text"}, tc.args...)...)
			if code != -1 && code != 0 {
				t.Errorf("text exit = %d, want 0", code)
			}
			if xout != tc.text {
				t.Errorf("text stdout = %q, want the raw bytes unchanged %q", xout, tc.text)
			}
		})
	}
}

// Epic 38 T1: a window that leaves the bad bytes out returned nothing rewritten,
// so it is not lossy, and its output is what it was before.
func TestReadWindowWithoutInvalidUTF8IsNotLossy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	mustWrite(t, path, "\xff\xfe\xfdabc\nline2\n")

	for _, args := range [][]string{
		{"read-file", "--path", path, "--start-offset", "3"},
		{"read-file", "--path", path, "--line-start", "2"},
		{"extract-lines", "--path", path, "--lines", "2"},
	} {
		jout, _, _ := runCLI(t, append([]string{"--format", "json"}, args...)...)
		if strings.Contains(jout, `"lossy"`) || strings.Contains(jout, `"replaced"`) || strings.Contains(jout, `"note"`) {
			t.Errorf("%v: a window without the bad bytes is marked:\n%s", args, jout)
		}
		tout, _, _ := runCLI(t, append([]string{"--format", "toon"}, args...)...)
		if hasTOONField(tout, "lossy") || hasTOONField(tout, "replaced") || hasTOONField(tout, "note") {
			t.Errorf("%v: a window without the bad bytes is marked:\n%s", args, tout)
		}
	}
}

// Epic 38 T2: read-multiple-files names its lossy entries in a lossy total
// beside success and failed, which stays a count of entries read. Without it a
// caller checking failed == 0 had no sign that some content was rewritten.
func TestReadMultipleFilesSaysHowManyAreLossy(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.txt")
	good := filepath.Join(dir, "good.txt")
	mustWrite(t, bad, "\xff\xfeabc\n")
	mustWrite(t, good, "abc\n")
	paths := bad + "," + good + "," + filepath.Join(dir, "missing.txt")

	jout, _, _ := runCLI(t, "--format", "json", "read-multiple-files", "--paths", paths)
	var doc struct {
		Success, Failed, Lossy int
		Files                  []map[string]any
	}
	if err := json.Unmarshal([]byte(jout), &doc); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, jout)
	}
	if doc.Success != 2 || doc.Failed != 1 || doc.Lossy != 1 {
		t.Errorf("success=%d failed=%d lossy=%d, want 2 1 1\n%s", doc.Success, doc.Failed, doc.Lossy, jout)
	}
	if len(doc.Files) != 3 || doc.Files[0]["lossy"] != true || doc.Files[0]["replaced"] != 2.0 || doc.Files[1]["lossy"] != nil {
		t.Errorf("entries = %v, want the first lossy with 2 replaced and the second not lossy", doc.Files)
	}

	tout, _, _ := runCLI(t, "--format", "toon", "read-multiple-files", "--paths", paths)
	if !strings.Contains(tout, "\nlossy: 1\n") {
		t.Errorf("toon output lacks the total lossy: 1:\n%s", tout)
	}
}
