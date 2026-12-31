package commands

import (
	"path/filepath"
	"strings"
	"testing"
)

// readFlagMarker is in every line of the file the refusal tests point at, so
// its absence from the output proves no line of the file was returned.
const readFlagMarker = "readmarker"

// readFlagFile writes a three-line file whose every line carries the marker,
// and returns it with its directory (search-code takes a directory).
func readFlagFile(t *testing.T) (dir, file string) {
	t.Helper()
	dir = t.TempDir()
	file = filepath.Join(dir, "lines.txt")
	mustWrite(t, file, "one "+readFlagMarker+"\ntwo "+readFlagMarker+"\nthree "+readFlagMarker+"\n")
	return dir, file
}

// Epic 34 T1: a negative --line-start, --line-count, --start-offset, --start,
// --end, --context or --lines element documents no meaning, yet each was read
// as if unset and the result reported as honoured: read-file --line-start -1
// returned line 1, --line-count -1 the whole file, --start-offset -1 the whole
// file marked truncated; extract-lines --lines -1,2 dropped the -1 and
// returned line 2, --context -1 returned a bare match marker, and --start -1
// --end 2 exited 0 with empty content; search-code --context -2 returned
// matches with no context and no note. Each is now exit 2 naming the flag and
// the value, as extract-lines --start 3 --end 1 already was.
//
// "No read happened" is shown twice: against the real file the output carries
// none of its lines, and against a path that does not exist the refusal is
// still the flag's, not a not-found error, so the check runs before the path
// is touched at all.
func TestNegativeReadFlagIsRefusedBeforeReading(t *testing.T) {
	cases := []struct {
		name string
		// args are the command and flags; the path flag is appended.
		args []string
		// dir is true when the command takes a directory (search-code).
		dir  bool
		want []string
	}{
		{"read-file line-start", []string{"read-file", "--line-start", "-1", "--line-count", "1"}, false, []string{"--line-start", "-1"}},
		{"read-file line-count", []string{"read-file", "--line-count", "-1"}, false, []string{"--line-count", "-1"}},
		{"read-file start-offset", []string{"read-file", "--start-offset", "-1"}, false, []string{"--start-offset", "-1"}},
		{"extract-lines start", []string{"extract-lines", "--start", "-1", "--end", "2"}, false, []string{"--start", "-1"}},
		{"extract-lines end", []string{"extract-lines", "--start", "1", "--end", "-2"}, false, []string{"--end", "-2"}},
		{"extract-lines end alone", []string{"extract-lines", "--end", "-2"}, false, []string{"--end", "-2"}},
		{"extract-lines context", []string{"extract-lines", "--pattern", "two", "--context", "-1"}, false, []string{"--context", "-1"}},
		{"extract-lines lines first element", []string{"extract-lines", "--lines", "-1,2"}, false, []string{"--lines", "-1"}},
		{"extract-lines lines later element", []string{"extract-lines", "--lines", "1,-3"}, false, []string{"--lines", "-3"}},
		{"search-code context", []string{"search-code", "--pattern", "two", "--context", "-2"}, true, []string{"--context", "-2"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, file := readFlagFile(t)
			target := file
			if tc.dir {
				target = dir
			}

			stdout, stderr, code := runCLI(t, append(append([]string{}, tc.args...), "--path", target)...)
			out := stdout + stderr
			if code != 2 {
				t.Errorf("exit %d, want 2\n%s", code, out)
			}
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("refusal does not name %q:\n%s", w, out)
				}
			}
			if strings.Contains(out, readFlagMarker) {
				t.Errorf("returned file content despite refusing:\n%s", out)
			}

			missing := filepath.Join(dir, "absent")
			stdout, stderr, code = runCLI(t, append(append([]string{}, tc.args...), "--path", missing)...)
			out = stdout + stderr
			if code != 2 || !strings.Contains(out, tc.want[0]+" "+tc.want[1]) {
				t.Errorf("on a missing path: exit %d, want 2 naming %s %s before the path is opened:\n%s",
					code, tc.want[0], tc.want[1], out)
			}
		})
	}
}

// Epic 34 T1: zero and unset keep their meaning. Each zero spells out the
// default, so it must produce the same bytes as the call that leaves the flag
// off; a refusal that caught zero along with the negatives would break every
// caller passing 0 for "the default".
//
// extract-lines --start and --end are the exception: epic 60 T2 counts an
// explicit 0 as given, and TestExtractLinesRefusesSelectorsThatCannotCombine
// has their cases.
func TestZeroReadFlagMatchesUnset(t *testing.T) {
	cases := []struct {
		name       string
		zero, same []string
	}{
		{"read-file line flags 0",
			[]string{"read-file", "--line-start", "0", "--line-count", "0", "--start-offset", "0"}, []string{"read-file"}},
		{"extract-lines context 0",
			[]string{"extract-lines", "--pattern", "two", "--context", "0"}, []string{"extract-lines", "--pattern", "two"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, file := readFlagFile(t)
			zOut, zErr, zCode := runCLI(t, append(append([]string{}, tc.zero...), "--path", file)...)
			sOut, sErr, sCode := runCLI(t, append(append([]string{}, tc.same...), "--path", file)...)
			if zCode != -1 || sCode != -1 {
				t.Fatalf("exit %d and %d, want success (-1: exitFunc not called)\n%s%s\n---\n%s%s", zCode, sCode, zOut, zErr, sOut, sErr)
			}
			if !strings.Contains(zOut, readFlagMarker) {
				t.Errorf("zero returned no line of the file:\n%s", zOut)
			}
			if zOut != sOut || zErr != sErr {
				t.Errorf("zero output differs from %v\nzero:\n%s%s\n---\nwant:\n%s%s", tc.same, zOut, zErr, sOut, sErr)
			}
		})
	}

	t.Run("search-code context 0", func(t *testing.T) {
		dir, _ := readFlagFile(t)
		zOut, zErr, zCode := runCLI(t, "search-code", "--pattern", "two", "--context", "0", "--path", dir)
		sOut, sErr, sCode := runCLI(t, "search-code", "--pattern", "two", "--path", dir)
		if zCode != -1 || sCode != -1 {
			t.Fatalf("exit %d and %d, want success\n%s%s\n---\n%s%s", zCode, sCode, zOut, zErr, sOut, sErr)
		}
		if !strings.Contains(zOut, "lines.txt") {
			t.Errorf("zero found no match:\n%s", zOut)
		}
		if zOut != sOut || zErr != sErr {
			t.Errorf("--context 0 differs from no --context\nzero:\n%s%s\n---\nunset:\n%s%s", zOut, zErr, sOut, sErr)
		}
	})
}

// Epic 34 T1: a valid positive value is still honoured, so the refusal did
// not swallow the case it sits beside. Each call asks for line 2 alone (or
// line 2 with one line of context) and must return it and not line 1 or 3
// where the window excludes them.
func TestPositiveReadFlagIsStillHonoured(t *testing.T) {
	cases := []struct {
		name          string
		args          []string
		dir           bool
		want, notWant []string
	}{
		{"read-file line window", []string{"read-file", "--line-start", "2", "--line-count", "1"}, false,
			[]string{"two " + readFlagMarker}, []string{"one ", "three "}},
		{"read-file start-offset", []string{"read-file", "--start-offset", "4"}, false,
			[]string{"two " + readFlagMarker}, []string{"one "}},
		{"extract-lines range", []string{"extract-lines", "--start", "2", "--end", "2"}, false,
			[]string{"two " + readFlagMarker}, []string{"one ", "three "}},
		{"extract-lines lines", []string{"extract-lines", "--lines", "2"}, false,
			[]string{"two " + readFlagMarker}, []string{"one ", "three "}},
		{"extract-lines context", []string{"extract-lines", "--pattern", "two", "--context", "1"}, false,
			[]string{"one " + readFlagMarker, "two " + readFlagMarker, "three " + readFlagMarker}, nil},
		{"search-code context", []string{"search-code", "--pattern", "two", "--context", "1"}, true,
			[]string{"one " + readFlagMarker, "three " + readFlagMarker}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, file := readFlagFile(t)
			target := file
			if tc.dir {
				target = dir
			}
			stdout, stderr, code := runCLI(t, append(append([]string{}, tc.args...), "--path", target)...)
			if code != -1 {
				t.Fatalf("exit %d, want success\n%s%s", code, stdout, stderr)
			}
			for _, w := range tc.want {
				if !strings.Contains(stdout, w) {
					t.Errorf("output lacks %q:\n%s", w, stdout)
				}
			}
			for _, nw := range tc.notWant {
				if strings.Contains(stdout, nw) {
					t.Errorf("output has %q outside the requested window:\n%s", nw, stdout)
				}
			}
		})
	}
}
