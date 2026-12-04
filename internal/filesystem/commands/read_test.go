package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	goaxi "github.com/samestrin/go-axi"
)

// bigFile writes a line-structured file comfortably over DefaultMaxSize (70000),
// so a truncating read has a line boundary to cut on.
func bigFile(t *testing.T) (path string, size int) {
	t.Helper()

	body := strings.Repeat("line of filler text\n", 6000) // 120,000 bytes
	path = filepath.Join(t.TempDir(), "big.txt")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, len(body)
}

// AC8: a file over the budget was REFUSED, and refused inconsistently. Under
// --format json the refusal exited 0 while printing an error body, so an agent
// checking the exit code was told the read had succeeded. TOON and text exited 1
// for the identical condition. One condition, two contracts, and one of them a
// lie.
//
// The refusal also bypassed the renderer: commands/read.go called fmt.Println
// against the real os.Stdout instead of the outWriter indirection, which is why
// the captured stdout below is empty today and why no test could ever see it.
//
// AXI principle 3 asks for truncation with a size hint, not a refusal. Asserting
// the exit code and the body TOGETHER is what makes this non-vacuous: today's
// JSON refusal already exits 0, so an exit-code-only test would pass against the
// bug it exists to catch.
func TestOversizedReadIsTruncatedNotRefused(t *testing.T) {
	path, total := bigFile(t)

	for _, f := range []Format{FormatTOON, FormatJSON} {
		t.Run(string(f), func(t *testing.T) {
			stdout, _, code := runCLI(t, "--format", string(f), "read-file", "--path", path)

			if stdout == "" {
				t.Fatal("nothing reached the captured sink; the renderer was bypassed")
			}
			if code != int(goaxi.ExitOK) && code != -1 {
				t.Errorf("exit = %d, want ExitOK (%d) or no explicit exit", code, goaxi.ExitOK)
			}
			if strings.Contains(stdout, "error: true") || strings.Contains(stdout, `"error":true`) {
				t.Errorf("a truncated read reported an error body: %q", truncForMsg(stdout))
			}
		})
	}

	t.Run("json carries the size hint", func(t *testing.T) {
		stdout, _, _ := runCLI(t, "--format", "json", "read-file", "--path", path)

		var got struct {
			Content    string `json:"content"`
			Size       int64  `json:"size"`
			Truncated  bool   `json:"truncated"`
			TotalSize  int64  `json:"total_size"`
			NextOffset int64  `json:"next_offset"`
		}
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("a truncated read must still be one JSON document: %v", err)
		}

		if !got.Truncated {
			t.Error("truncated flag not set on a truncated read")
		}
		if got.TotalSize != int64(total) {
			t.Errorf("total_size = %d, want the real file size %d", got.TotalSize, total)
		}
		if got.Size >= int64(total) {
			t.Errorf("size = %d, want less than the whole file (%d)", got.Size, total)
		}
		if got.NextOffset != got.Size {
			t.Errorf("next_offset = %d, want it to equal the bytes returned (%d)", got.NextOffset, got.Size)
		}
		if got.Content == "" {
			t.Error("a truncated read returned no content at all")
		}
	})

	t.Run("toon carries guidance naming the escape hatch", func(t *testing.T) {
		stdout, _, _ := runCLI(t, "read-file", "--path", path)

		if !strings.Contains(stdout, "help[") {
			t.Fatalf("a truncated read gave no next step: %q", truncForMsg(stdout))
		}
		if !strings.Contains(stdout, "--start-offset") {
			t.Errorf("guidance must name how to resume: %q", truncForMsg(stdout))
		}
		if !strings.Contains(stdout, "--full") {
			t.Errorf("guidance must name how to get the whole file: %q", truncForMsg(stdout))
		}
	})
}

// The truncation help block told the agent to run --full, and on a large file
// that loads the whole thing: 300MB in gives roughly 1.8GB resident, and with
// LLM_FILESYSTEM_FULL=1 far more. --full meaning "everything" is the caller's
// choice to make; the tool ACTIVELY SUGGESTING it is this branch's fault.
//
// Above the threshold the resume is offered instead, and --full is described
// rather than recommended.
func TestLargeTruncatedReadDoesNotAdvertiseFull(t *testing.T) {
	prev := fullSuggestionLimit
	fullSuggestionLimit = 1000 // keeps the fixture small and the test fast
	t.Cleanup(func() { fullSuggestionLimit = prev })

	path, _ := bigFile(t) // 120,000 bytes, well over the lowered threshold

	stdout, _, _ := runCLI(t, "read-file", "--path", path)

	if !strings.Contains(stdout, "help[") {
		t.Fatalf("a truncated read gave no guidance: %q", truncForMsg(stdout))
	}
	if strings.Contains(stdout, "--full") {
		t.Errorf("a large truncated read still recommends --full: %q", truncForMsg(stdout))
	}
	if !strings.Contains(stdout, "--start-offset") {
		t.Errorf("guidance must still name the resume: %q", truncForMsg(stdout))
	}
}

// Below the threshold --full is a reasonable thing to suggest, and must survive.
func TestSmallTruncatedReadStillAdvertisesFull(t *testing.T) {
	path, _ := bigFile(t)

	stdout, _, _ := runCLI(t, "read-file", "--path", path)

	if !strings.Contains(stdout, "--full") {
		t.Errorf("a modestly sized truncated read should still offer --full: %q", truncForMsg(stdout))
	}
}

// AC8: the same file and the same limit must produce the same exit code however
// the output happens to be formatted. This is the specific defect: json exited
// 0, toon and text exited 1.
func TestTruncationExitCodeIsIdenticalAcrossFormats(t *testing.T) {
	path, _ := bigFile(t)

	codes := map[Format]int{}
	for _, f := range []Format{FormatTOON, FormatJSON, FormatText} {
		_, _, code := runCLI(t, "--format", string(f), "read-file", "--path", path)
		codes[f] = code
	}

	if codes[FormatTOON] != codes[FormatJSON] || codes[FormatTOON] != codes[FormatText] {
		t.Errorf("exit codes differ by format: toon=%d json=%d text=%d",
			codes[FormatTOON], codes[FormatJSON], codes[FormatText])
	}
}

// AC8: truncation needs an escape hatch, and --full is it. Extending --full from
// "all fields" to "all fields and all bytes" keeps one flag meaning "do not
// reduce what you return" rather than adding a second one to discover.
func TestFullFlagDefeatsTruncation(t *testing.T) {
	path, total := bigFile(t)

	stdout, _, code := runCLI(t, "--format", "json", "--full", "read-file", "--path", path)

	if code != int(goaxi.ExitOK) && code != -1 {
		t.Errorf("exit = %d, want success", code)
	}

	var got struct {
		Content   string `json:"content"`
		Truncated bool   `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("--full read must be one JSON document: %v", err)
	}
	if got.Truncated {
		t.Error("--full still truncated the read")
	}
	if len(got.Content) != total {
		t.Errorf("content = %d bytes, want the whole file (%d)", len(got.Content), total)
	}
}

// An explicit --max-size is more specific than --full, so it wins. This mirrors
// the precedence --format already has over the legacy --json.
func TestExplicitMaxSizeBeatsFull(t *testing.T) {
	path, total := bigFile(t)

	stdout, _, _ := runCLI(t, "--format", "json", "--full",
		"read-file", "--path", path, "--max-size", "1000")

	var got struct {
		Size      int64 `json:"size"`
		Truncated bool  `json:"truncated"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("read must be one JSON document: %v", err)
	}
	if !got.Truncated {
		t.Error("an explicit --max-size was overridden by --full")
	}
	if got.Size >= int64(total) {
		t.Errorf("size = %d, want it bounded by --max-size", got.Size)
	}
}

// A file inside the budget must be untouched: no truncation flags, whole
// content. This is the guard that truncation did not leak into the normal path.
func TestSmallReadIsNotMarkedTruncated(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "small.txt")
	body := "small content\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, _, _ := runCLI(t, "--format", "json", "read-file", "--path", path)

	var got struct {
		Content    string `json:"content"`
		Truncated  bool   `json:"truncated"`
		TotalSize  int64  `json:"total_size"`
		NextOffset int64  `json:"next_offset"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("read must be one JSON document: %v", err)
	}
	if got.Truncated {
		t.Error("a file within the budget was marked truncated")
	}
	if got.Content != body {
		t.Errorf("content = %q, want %q", got.Content, body)
	}
	if got.TotalSize != 0 || got.NextOffset != 0 {
		t.Errorf("a complete read emitted truncation metadata: total_size=%d next_offset=%d",
			got.TotalSize, got.NextOffset)
	}
}

// truncForMsg keeps a failure message readable when the body is a large file.
func truncForMsg(s string) string {
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}

// Epic 24 T1: a read that starts past the end of the file printed `content: ""`
// and `size: 0` and nothing else, which is exactly what an empty file prints. An
// agent that resumed one offset too far, or asked for line 50 of a 3-line file,
// concluded the file was empty. The read itself succeeded — the true remainder
// IS empty — so it still exits 0, but the result must carry the file's real
// extent and say the start was past the end.
//
// Fields are matched at line start: t.TempDir() puts the test name, and so
// words like "past" and "end", into the printed path.
func TestReadFilePastTheEndSaysSo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(path, []byte("a\nb\nc\n"), 0o600); err != nil { // 6 bytes, 3 lines
		t.Fatal(err)
	}

	cases := []struct {
		name      string
		args      []string
		extent    string // the field naming the file's real extent
		wantValue string
		absent    string // the other extent field, which must not appear
	}{
		{"offset beyond size", []string{"--start-offset", "999"}, "total_size", "6", "total_lines"},
		// N == size is the same case: zero bytes remain, and it must not pass
		// for an empty file either.
		{"offset equal to size", []string{"--start-offset", "6"}, "total_size", "6", "total_lines"},
		{"line start beyond last line", []string{"--line-start", "50"}, "total_lines", "3", "total_size"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"read-file", "--path", path}, tc.args...)
			stdout, _, code := runCLI(t, args...)

			if code != int(goaxi.ExitOK) && code != -1 {
				t.Errorf("exit = %d, want ExitOK: the read succeeded and returned the true, empty remainder", code)
			}
			if !hasTOONField(stdout, tc.extent) {
				t.Errorf("no %s field; an agent cannot tell this from an empty file:\n%s", tc.extent, stdout)
			}
			if hasTOONField(stdout, tc.absent) {
				t.Errorf("%s emitted on a read that does not measure in those units:\n%s", tc.absent, stdout)
			}
			if !hasTOONField(stdout, "note") {
				t.Errorf("no note saying the start is past the end:\n%s", stdout)
			}
			if !hasTOONField(stdout, "size") {
				t.Errorf("size of what was returned (0) is missing:\n%s", stdout)
			}
			if hasTOONField(stdout, "truncated") || hasTOONField(stdout, "next_offset") {
				t.Errorf("nothing remains past the end, so there is nothing to resume:\n%s", stdout)
			}

			// The values, through JSON, so the numbers are checked exactly.
			jout, _, _ := runCLI(t, append([]string{"--format", "json"}, args...)...)
			var got map[string]any
			if err := json.Unmarshal([]byte(jout), &got); err != nil {
				t.Fatalf("not one JSON document: %v\n%s", err, jout)
			}
			if v, _ := got[tc.extent].(float64); fmtNum(v) != tc.wantValue {
				t.Errorf("%s = %v, want %s", tc.extent, got[tc.extent], tc.wantValue)
			}
			if v, ok := got["size"].(float64); !ok || v != 0 {
				t.Errorf("size = %v, want 0", got["size"])
			}
			if note, _ := got["note"].(string); !strings.Contains(note, "past the end") {
				t.Errorf("note = %q, want it to say the start is past the end", note)
			}
		})
	}
}

// The other half of T1's contract: a read that starts INSIDE the file is
// unchanged. No note and no extent field may leak onto an ordinary read, or
// every consumer of a complete read sees new fields it never asked for.
func TestReadFileInsideTheFileHasNoNote(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(path, []byte("a\nb\nc\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"--start-offset", "5"}, // the last byte: one byte remains
		{"--line-start", "3"},   // the last line
		{"--line-start", "1", "--line-count", "1"},
		{},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			stdout, _, _ := runCLI(t, append([]string{"read-file", "--path", path}, args...)...)
			for _, f := range []string{"note", "total_lines", "total_size"} {
				if hasTOONField(stdout, f) {
					t.Errorf("%s emitted on a read inside the file:\n%s", f, stdout)
				}
			}
		})
	}
}

func fmtNum(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// Epic 24 T2: extract-lines printed `lines: 0` and `content: ""` for a range
// past the end, a reversed range and --start without --end alike. An agent
// could not tell "the file has only 3 lines" from "my range was backwards" from
// "I forgot --end". The two malformed invocations are now usage errors (exit 2)
// naming what is wrong; a range past the end still succeeds — the lines really
// do not exist — but carries total_lines so the agent can re-aim.
func TestExtractLinesUsageErrors(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(path, []byte("a\nb\nc\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		args []string
		want []string // every one must appear in the error
	}{
		{"reversed range", []string{"--start", "7", "--end", "2"}, []string{"7", "2", "--start", "--end"}},
		{"start without end", []string{"--start", "2"}, []string{"--end is required with --start"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := runCLI(t, append([]string{"extract-lines", "--path", path}, tc.args...)...)
			if code != int(goaxi.ExitUsage) {
				t.Errorf("exit = %d, want ExitUsage (%d): the invocation is wrong, not the file", code, goaxi.ExitUsage)
			}
			out := stdout + stderr
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("error does not name %q:\n%s", w, out)
				}
			}
			if hasTOONField(stdout, "content") {
				t.Errorf("a usage error printed a result:\n%s", stdout)
			}
		})
	}

	// Both ends are inclusive, so --start equal to --end is one line, not an
	// empty or reversed range.
	t.Run("start equal to end is one line", func(t *testing.T) {
		jout, _, code := runCLI(t, "--format", "json", "extract-lines", "--path", path, "--start", "2", "--end", "2")
		if code != int(goaxi.ExitOK) && code != -1 {
			t.Errorf("exit = %d, want ExitOK", code)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(jout), &got); err != nil {
			t.Fatalf("not one JSON document: %v\n%s", err, jout)
		}
		if got["content"] != "2: b\n" || got["lines"] != float64(1) {
			t.Errorf("content = %q lines = %v, want line 2 alone", got["content"], got["lines"])
		}
	})
}

// The past-the-end half of T2. Each case pins exactly which of total_lines and
// note appear: a wholly-past request gets both (nothing came back, so it needs
// saying); a clipped range gets total_lines alone (it returned real lines, and
// the count says where the file stopped); anything with every requested line
// present gets neither, so an ordinary extract is byte-for-byte what it was.
func TestExtractLinesPastTheEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(path, []byte("a\nb\nc\n"), 0o600); err != nil { // 3 lines
		t.Fatal(err)
	}

	cases := []struct {
		name        string
		args        []string
		wantContent string
		wantTotal   bool
		wantNote    bool
	}{
		{"wholly past", []string{"--start", "50", "--end", "60"}, "", true, true},
		{"clipped", []string{"--start", "2", "--end", "60"}, "2: b\n3: c\n", true, false},
		{"lines all past", []string{"--lines", "7,9"}, "", true, true},
		// At least one requested line exists: no annotation at all.
		{"lines partly inside", []string{"--lines", "3,9"}, "3: c\n", false, false},
		{"lines fully inside", []string{"--lines", "1,3"}, "1: a\n3: c\n", false, false},
		{"range fully inside", []string{"--start", "1", "--end", "3"}, "1: a\n2: b\n3: c\n", false, false},
		// The last line exactly: not clipped.
		{"range ending on the last line", []string{"--start", "3", "--end", "3"}, "3: c\n", false, false},
		// A pattern that matches nothing is an empty answer, not a past-the-end one.
		{"empty pattern match", []string{"--pattern", "zzz"}, "", false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"extract-lines", "--path", path}, tc.args...)
			stdout, _, code := runCLI(t, args...)
			if code != int(goaxi.ExitOK) && code != -1 {
				t.Errorf("exit = %d, want ExitOK: the read succeeded", code)
			}
			if got := hasTOONField(stdout, "total_lines"); got != tc.wantTotal {
				t.Errorf("total_lines present = %v, want %v:\n%s", got, tc.wantTotal, stdout)
			}
			if got := hasTOONField(stdout, "note"); got != tc.wantNote {
				t.Errorf("note present = %v, want %v:\n%s", got, tc.wantNote, stdout)
			}

			jout, _, _ := runCLI(t, append([]string{"--format", "json"}, args...)...)
			var got map[string]any
			if err := json.Unmarshal([]byte(jout), &got); err != nil {
				t.Fatalf("not one JSON document: %v\n%s", err, jout)
			}
			if got["content"] != tc.wantContent {
				t.Errorf("content = %q, want %q", got["content"], tc.wantContent)
			}
			if tc.wantTotal && got["total_lines"] != float64(3) {
				t.Errorf("total_lines = %v, want 3", got["total_lines"])
			}
			if tc.wantNote {
				if note, _ := got["note"].(string); !strings.Contains(note, "the file has 3 lines") {
					t.Errorf("note = %q, want it to say the file has 3 lines", note)
				}
			}
			// Nothing else may leak onto the result.
			for k := range got {
				switch k {
				case "path", "content", "lines", "total_lines", "note":
				default:
					t.Errorf("unexpected field %q in %v", k, got)
				}
			}
		})
	}
}
