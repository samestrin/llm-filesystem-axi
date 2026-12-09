package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// negativeFlagDir is a directory with one file in a subdirectory, so a
// listing, a tree and a size search each have an entry to show. The file's
// name is what the refusal tests look for to prove nothing was listed.
func negativeFlagDir(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if err := os.Mkdir(filepath.Join(d, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(d, "sub", "listedentry.txt"), "twelve bytes")
	return d
}

// Epic 34 T2: a negative --min-size, --limit, --page, --page-size or --depth
// documents no meaning, yet each was read as if unset and reported as honoured:
// find-large-files --min-size -5 echoed min_size: -5 while filtering on
// nothing, --limit -1 was silently unlimited, list-directory --page -2 listed
// everything and echoed page: -2, and get-directory-tree --depth -1 returned
// the root alone, as if the tree were empty. Each is now exit 2 naming the
// flag and the value, with nothing listed.
//
// list-directory paginates only when both --page and --page-size are above 0,
// so one without the other was the same silent no-op: --page 2 alone listed
// every entry and echoed page: 2. Exactly one positive of the pair is refused,
// naming both flags.
func TestNegativeOrHalfPairNumericFlagIsRefused(t *testing.T) {
	cases := []struct {
		name string
		args []string
		// want are the substrings the refusal must carry: the flag(s) and
		// the value given.
		want []string
	}{
		{"find-large-files min-size", []string{"find-large-files", "--min-size", "-5"}, []string{"--min-size", "-5"}},
		{"find-large-files limit", []string{"find-large-files", "--limit", "-1"}, []string{"--limit", "-1"}},
		{"list-directory page", []string{"list-directory", "--page", "-2", "--page-size", "1"}, []string{"--page", "-2"}},
		{"list-directory page-size", []string{"list-directory", "--page", "1", "--page-size", "-3"}, []string{"--page-size", "-3"}},
		{"list-directory page alone negative", []string{"list-directory", "--page", "-2"}, []string{"--page", "-2"}},
		{"list-directory page without size", []string{"list-directory", "--page", "2"}, []string{"--page 2", "--page-size"}},
		{"list-directory size without page", []string{"list-directory", "--page-size", "1"}, []string{"--page-size 1", "--page"}},
		{"list-directory page with zero size", []string{"list-directory", "--page", "2", "--page-size", "0"}, []string{"--page 2", "--page-size"}},
		{"get-directory-tree depth", []string{"get-directory-tree", "--depth", "-1", "--include-files"}, []string{"--depth", "-1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := negativeFlagDir(t)
			args := append(append([]string{}, tc.args...), "--path", d)

			stdout, stderr, code := runCLI(t, args...)
			out := stdout + stderr
			if code != 2 {
				t.Errorf("exit %d, want 2\n%s", code, out)
			}
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Errorf("refusal does not name %q:\n%s", w, out)
				}
			}
			if strings.Contains(out, "listedentry") || strings.Contains(out, "sub") {
				t.Errorf("listed entries despite refusing:\n%s", out)
			}
		})
	}
}

// Epic 34 T2, AC2: zero keeps its present meaning. --limit 0 is the default
// 100, --page 0 --page-size 0 is an unpaginated listing and --depth 0 is the
// default 5, so each must produce the same bytes as the call that spells the
// meaning out. A refusal that caught zero along with the negatives would break
// every caller passing 0 to mean "the default".
func TestZeroNumericFlagKeepsItsMeaning(t *testing.T) {
	cases := []struct {
		name       string
		zero, same []string
	}{
		{"find-large-files limit 0 is 100",
			[]string{"find-large-files", "--limit", "0"}, []string{"find-large-files", "--limit", "100"}},
		{"find-large-files min-size 0 is unset",
			[]string{"find-large-files", "--min-size", "0"}, []string{"find-large-files"}},
		{"list-directory page 0 page-size 0 is unpaginated",
			[]string{"list-directory", "--page", "0", "--page-size", "0"}, []string{"list-directory"}},
		{"get-directory-tree depth 0 is 5",
			[]string{"get-directory-tree", "--depth", "0", "--include-files"}, []string{"get-directory-tree", "--depth", "5", "--include-files"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := negativeFlagDir(t)
			zOut, zErr, zCode := runCLI(t, append(append([]string{}, tc.zero...), "--path", d)...)
			sOut, sErr, sCode := runCLI(t, append(append([]string{}, tc.same...), "--path", d)...)
			if zCode != -1 || sCode != -1 {
				t.Fatalf("exit %d and %d, want success (-1: exitFunc not called)\n%s%s\n---\n%s%s", zCode, sCode, zOut, zErr, sOut, sErr)
			}
			if !strings.Contains(zOut, "listedentry") && !strings.Contains(zOut, "sub") {
				t.Errorf("zero listed nothing:\n%s", zOut)
			}
			if zOut != sOut || zErr != sErr {
				t.Errorf("zero output differs from %v\nzero:\n%s%s\n---\nwant:\n%s%s", tc.same, zOut, zErr, sOut, sErr)
			}
		})
	}
}

// Epic 34 T2: a valid positive pair still paginates, so the half-pair refusal
// did not swallow the case it sits beside.
func TestListDirectoryFullPageStillPaginates(t *testing.T) {
	d := negativeFlagDir(t)
	mustWrite(t, filepath.Join(d, "a.txt"), "a")
	stdout, stderr, code := runCLI(t, "list-directory", "--path", d, "--page", "2", "--page-size", "1")
	if code != -1 {
		t.Fatalf("exit %d, want success\n%s%s", code, stdout, stderr)
	}
	if !hasTOONField(stdout, "page") || !hasTOONField(stdout, "total_pages") {
		t.Errorf("no page or total_pages in a paginated listing:\n%s", stdout)
	}
}

// Epic 34 T2: the help example for list-directory passed --page-size 20
// alone, which listed every entry while echoing page_size: 20 and is now
// refused. Every shipped list-directory example gives the pair whole or not
// at all, so the help never shows a call that exits 2.
func TestListDirectoryExamplesGiveTheWholePagePair(t *testing.T) {
	examples := commandExamples["list-directory"]
	if len(examples) == 0 {
		t.Fatal("no list-directory examples; this test would pass vacuously")
	}
	for _, ex := range examples {
		fields := strings.Fields(ex)
		var page, size bool
		for _, f := range fields {
			page = page || f == "--page"
			size = size || f == "--page-size"
		}
		if page != size {
			t.Errorf("example gives half the page pair: %s", ex)
		}
	}
}
