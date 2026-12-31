package commands

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 54 T1: `read-file --line-count 2 --max-size 3` on three short lines
// printed `content: al`, exit 0, and nothing else: part of the window returned
// as the whole window. A cut line window now says truncated, the file's real
// size, how many lines came back in full, and the command that continues.
//
// The continuation is by line, never by next_offset, which is a byte offset. It
// starts at the first line not returned in full, so a line cut part way is read
// again whole. When not even one line fitted, the same --line-start would repeat
// forever, so the step raises --max-size instead.
func TestReadFileCutLineWindowSaysSo(t *testing.T) {
	const greek = "alpha\nbeta\ngamma\n" // 17 bytes

	cases := []struct {
		name    string
		body    string
		args    []string
		content string
		lines   int
		total   int
		note    string
		step    string // the command the help step ends with, after --path P
	}{
		{"first line cut part way", greek, []string{"--line-count", "2", "--max-size", "3"},
			"al", 0, 17,
			"the size budget cut the line window: 0 lines of 2 came back in full; the last line returned was cut part way",
			" --line-count 2 --max-size -1"},
		{"nothing fits", greek, []string{"--line-start", "2", "--line-count", "1", "--max-size", "1"},
			"", 0, 17,
			"the size budget cut the line window: 0 lines of 1 came back in full",
			" --line-start 2 --line-count 1 --max-size -1"},
		{"complete lines kept", "l1\nl2\nl3\nl4\nl5\nl6\n", []string{"--line-start", "2", "--line-count", "4", "--max-size", "9"},
			"l2\nl3\n", 2, 18,
			"the size budget cut the line window: 2 lines of 4 came back in full",
			" --line-start 4 --line-count 2"},
		{"complete lines kept to the end of the file", "l1\nl2\nl3\nl4\n", []string{"--line-start", "1", "--max-size", "5"},
			"l1\n", 1, 12,
			"the size budget cut the line window: 1 line of 4 came back in full",
			" --line-start 2"},
		{"complete lines kept from an unset start", "l1\nl2\nl3\nl4\n", []string{"--line-count", "3", "--max-size", "9"},
			"l1\nl2\n", 2, 12,
			"the size budget cut the line window: 2 lines of 3 came back in full",
			" --line-start 3 --line-count 1"},
		{"a line kept and the next cut part way", "a\n" + strings.Repeat("b", 40) + "\nc\n", []string{"--line-count", "3", "--max-size", "20"},
			"a\n" + strings.Repeat("b", 16), 1, 45,
			"the size budget cut the line window: 1 line of 3 came back in full; the last line returned was cut part way",
			" --line-start 2 --line-count 2"},
		// Epic 60 T1: "1 line of 3" read as a request for 3 when 9 were asked
		// for, so a window that held fewer lines than the request names both.
		{"more lines asked for than the window held", greek, []string{"--line-count", "9", "--max-size", "8"},
			"alpha\n", 1, 17,
			"the size budget cut the line window: 1 line of 3 came back in full (--line-count asked for 9, the window held 3)",
			" --line-start 2 --line-count 8"},
		// The window held 2 here, not the file's 3, so the note must not say
		// the file has that many.
		{"more lines asked for from a later start", greek, []string{"--line-start", "2", "--line-count", "9", "--max-size", "3"},
			"be", 0, 17,
			"the size budget cut the line window: 0 lines of 2 came back in full (--line-count asked for 9, the window held 2); the last line returned was cut part way",
			" --line-start 2 --line-count 9 --max-size -1"},
		{"exactly the lines the window held", greek, []string{"--line-count", "3", "--max-size", "8"},
			"alpha\n", 1, 17,
			"the size budget cut the line window: 1 line of 3 came back in full",
			" --line-start 2 --line-count 2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "m.txt")
			mustWrite(t, path, tc.body)
			args := append([]string{"read-file", "--path", path}, tc.args...)

			jout, _, code := runCLI(t, append([]string{"--format", "json"}, args...)...)
			if code != -1 && code != 0 {
				t.Errorf("json exit = %d, want 0: a cut read still succeeds", code)
			}
			var doc struct {
				Content    string   `json:"content"`
				Lines      int      `json:"lines"`
				Truncated  bool     `json:"truncated"`
				TotalSize  int      `json:"total_size"`
				NextOffset *int64   `json:"next_offset"`
				Note       string   `json:"note"`
				NextSteps  []string `json:"next_steps"`
			}
			if err := json.Unmarshal([]byte(jout), &doc); err != nil {
				t.Fatalf("not one JSON document: %v\n%s", err, jout)
			}
			if doc.Content != tc.content || doc.Lines != tc.lines {
				t.Errorf("content=%q lines=%d, want %q and %d", doc.Content, doc.Lines, tc.content, tc.lines)
			}
			if !doc.Truncated || doc.TotalSize != tc.total {
				t.Errorf("truncated=%v total_size=%d, want true and the file's %d bytes", doc.Truncated, doc.TotalSize, tc.total)
			}
			if doc.NextOffset != nil {
				t.Errorf("next_offset = %d on a line read; it is a byte offset", *doc.NextOffset)
			}
			if doc.Note != tc.note {
				t.Errorf("note = %q, want %q", doc.Note, tc.note)
			}
			command := "llm-filesystem read-file --path " + path + tc.step
			if len(doc.NextSteps) != 1 || !strings.HasSuffix(doc.NextSteps[0], ": "+command) {
				t.Errorf("next_steps = %q, want one step ending %q", doc.NextSteps, command)
			}
			if raise := strings.Contains(strings.Join(doc.NextSteps, ""), "raise --max-size"); raise != (tc.lines == 0) {
				t.Errorf("next_steps = %q: says to raise --max-size = %v, want %v", doc.NextSteps, raise, tc.lines == 0)
			}

			tout, _, code := runCLI(t, append([]string{"--format", "toon"}, args...)...)
			if code != -1 && code != 0 {
				t.Errorf("toon exit = %d, want 0", code)
			}
			for _, line := range []string{"truncated: true", "total_size: " + fmtNum(float64(tc.total))} {
				if !strings.Contains("\n"+tout, "\n"+line+"\n") {
					t.Errorf("toon output lacks the line %q:\n%s", line, tout)
				}
			}
			if !hasTOONField(tout, "note") || !strings.Contains(tout, tc.note) {
				t.Errorf("toon output lacks the note %q:\n%s", tc.note, tout)
			}
			if hasTOONField(tout, "next_offset") {
				t.Errorf("next_offset on a line read:\n%s", tout)
			}
			if !strings.Contains(tout, command) || strings.Contains(tout, "--start-offset") || strings.Contains(tout, "--full") {
				t.Errorf("toon help is not the one line step %q:\n%s", command, tout)
			}
		})
	}
}

// Epic 54 T1: following the help step returns every line of the window once,
// none lost and none repeated. The step is a claim about where the read stopped,
// and an off-by-one in it would still look like a sensible command.
func TestReadFileCutLineWindowContinues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.txt")
	mustWrite(t, path, "l1\nl2\nl3\nl4\nl5\nl6\n")

	args := []string{"--line-start", "2", "--line-count", "4"}
	var got string
	for i := 0; ; i++ {
		if i == 5 {
			t.Fatal("the continuation does not end")
		}
		jout, _, _ := runCLI(t, append([]string{"--format", "json", "read-file", "--path", path, "--max-size", "9"}, args...)...)
		var doc struct {
			Content   string   `json:"content"`
			NextSteps []string `json:"next_steps"`
		}
		if err := json.Unmarshal([]byte(jout), &doc); err != nil {
			t.Fatalf("not one JSON document: %v\n%s", err, jout)
		}
		got += doc.Content
		if len(doc.NextSteps) == 0 {
			break
		}
		_, flags, ok := strings.Cut(doc.NextSteps[0], path+" ")
		if !ok {
			t.Fatalf("step %q does not name %s", doc.NextSteps[0], path)
		}
		args = strings.Fields(flags)
	}
	if want := "l2\nl3\nl4\nl5\n"; got != want {
		t.Errorf("the reads together = %q, want %q", got, want)
	}
}

// Epic 54 T1: a cut window that also holds invalid UTF-8 has two things to say.
// The lossy note used to be assigned over whatever note was there, which would
// have dropped the cut.
func TestReadFileCutLineWindowKeepsTheLossyNote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.txt")
	mustWrite(t, path, "\xffa\nbeta\ngamma\n")
	args := []string{"read-file", "--path", path, "--line-count", "3", "--max-size", "12"}

	const cut = "the size budget cut the line window: 2 lines of 3 came back in full"
	const lossy = "invalid UTF-8: 1 byte replaced with U+FFFD, the first on line 1"

	jout, _, _ := runCLI(t, append([]string{"--format", "json"}, args...)...)
	var doc map[string]any
	if err := json.Unmarshal([]byte(jout), &doc); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, jout)
	}
	note, _ := doc["note"].(string)
	if doc["truncated"] != true || doc["lossy"] != true || !strings.Contains(note, cut) || !strings.Contains(note, lossy) {
		t.Errorf("truncated=%v lossy=%v note=%q, want both true and both notes", doc["truncated"], doc["lossy"], note)
	}

	tout, _, _ := runCLI(t, append([]string{"--format", "toon"}, args...)...)
	if !hasTOONField(tout, "truncated") || !hasTOONField(tout, "lossy") || !strings.Contains(tout, cut) || !strings.Contains(tout, lossy) {
		t.Errorf("toon output lacks one of the two notes:\n%s", tout)
	}
}

// Epic 54 T1: a line window that ends on its own is the caller's own window, not
// a cut one, even with lines left in the file. Its output is byte-identical to
// what it was before.
func TestReadFileLineWindowThatFitsIsUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.txt")
	mustWrite(t, path, "alpha\nbeta\ngamma\n")
	// 13 is the window's exact encoded size, so the budget is met and not passed.
	args := []string{"read-file", "--path", path, "--line-count", "2", "--max-size", "13"}

	jout, _, _ := runCLI(t, append([]string{"--format", "json"}, args...)...)
	if want := "{\n  \"content\": \"alpha\\nbeta\\n\",\n  \"lines\": 2,\n  \"path\": \"" + path + "\",\n  \"size\": 11\n}\n"; jout != want {
		t.Errorf("json = %q, want %q", jout, want)
	}
	tout, _, _ := runCLI(t, append([]string{"--format", "toon"}, args...)...)
	if want := "content: \"alpha\\nbeta\\n\"\nlines: 2\npath: " + path + "\nsize: 11\n"; tout != want {
		t.Errorf("toon = %q, want %q", tout, want)
	}
}
