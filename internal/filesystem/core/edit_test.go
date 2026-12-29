package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEditBlock(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "code.go")
	if err := os.WriteFile(f, []byte("hello world\ngoodbye world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := EditBlock(EditBlockOptions{Path: f, OldString: "hello world", NewString: "hi there"})
	if err != nil {
		t.Fatalf("EditBlock: %v", err)
	}
	if !res.Success {
		t.Errorf("EditBlock not successful: %+v", res)
	}
	got, _ := os.ReadFile(f)
	if !strings.Contains(string(got), "hi there") || strings.Contains(string(got), "hello world") {
		t.Errorf("file after edit = %q", got)
	}
}

func TestEditBlockMissingTargetErrors(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "code.go")
	if err := os.WriteFile(f, []byte("content"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := EditBlock(EditBlockOptions{Path: f, OldString: "not present", NewString: "x"}); err == nil {
		t.Error("editing a non-existent block should error")
	}
}

// EditBlock, the singular form, already refuses when its target is not in the
// file — TestEditBlockMissingTargetErrors pins that. EditBlocks did not. It
// reported:
//
//	changes: 0
//	message: Applied 0 edits successfully
//	success: true
//
// at exit 0, having changed nothing. Two sibling functions disagreeing about
// whether a no-op is a success is not a design choice, it is a bug.
//
// It matters most through JSON. The --edits payload decodes into
// EditPair{old_string,new_string}, and Go ignores unknown fields, so a payload
// keyed {old,new} — which this project's own documentation shipped for months —
// decodes to entirely empty edits, skips every one, and reports success.
func TestEditBlocksFailsWhenNothingMatched(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("hello world"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := EditBlocks(EditBlocksOptions{
		Path:        path,
		Edits:       []EditPair{{OldString: "absent", NewString: "x"}},
		AllowedDirs: []string{dir},
	})

	if err == nil {
		t.Errorf("an edit that matched nothing reported success: %+v", res)
	}
	if got, _ := os.ReadFile(path); string(got) != "hello world" {
		t.Errorf("file was rewritten despite nothing matching: %q", got)
	}
}

// The wrong-JSON-key symptom, at the level where it actually bites. An edit with
// no old_string cannot match anything, and skipping it silently is what turned a
// mistyped payload into a reported success.
func TestEditBlocksFailsOnAnEmptyOldString(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := EditBlocks(EditBlocksOptions{
		Path:        path,
		Edits:       []EditPair{{OldString: "", NewString: "x"}},
		AllowedDirs: []string{dir},
	})

	if err == nil {
		t.Errorf("an empty old_string was accepted and reported as success: %+v", res)
	}
	// 1-based, matching EditMultipleBlocks' EditIndex — end users read this.
	if err != nil && !strings.Contains(err.Error(), "edit 1") {
		t.Errorf("error = %q, want it to name the 1-based edit index", err)
	}
}

// Partial application keeps the edits that matched, but the caller must be told
// what did NOT apply, or it assumes all of it did: success is false (epic 47 T1).
func TestEditBlocksReportsPartialApplication(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("keep alpha here"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := EditBlocks(EditBlocksOptions{
		Path: path,
		Edits: []EditPair{
			{OldString: "alpha", NewString: "beta"},
			{OldString: "nowhere", NewString: "x"},
		},
		AllowedDirs: []string{dir},
	})
	if err != nil {
		t.Fatalf("a partially applied edit is reported, not refused: %v", err)
	}

	if res.Success {
		t.Error("success = true for a batch that left an edit undone")
	}
	if res.Changes != 1 {
		t.Errorf("changes = %d, want 1", res.Changes)
	}
	if !strings.Contains(res.Message, "1") || !strings.Contains(res.Message, "2") {
		t.Errorf("message = %q, want it to say how many of how many applied", res.Message)
	}
	// Structured, so a caller detects the partial result without reading prose.
	if res.Unmatched != 1 {
		t.Errorf("unmatched = %d, want 1", res.Unmatched)
	}
	if got, _ := os.ReadFile(path); string(got) != "keep beta here" {
		t.Errorf("content = %q, want the matching edit applied", got)
	}
}

// The happy path must keep working, or the fix above is just breakage.
func TestEditBlocksStillAppliesEveryMatchingEdit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("one two"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := EditBlocks(EditBlocksOptions{
		Path: path,
		Edits: []EditPair{
			{OldString: "one", NewString: "1"},
			{OldString: "two", NewString: "2"},
		},
		AllowedDirs: []string{dir},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Changes != 2 {
		t.Errorf("changes = %d, want 2", res.Changes)
	}
	if got, _ := os.ReadFile(path); string(got) != "1 2" {
		t.Errorf("content = %q, want %q", got, "1 2")
	}
}

// The same silent success EditBlocks had, one door down — the tests above pin
// edit-blocks, and the original report names both commands. Before the fix this
// one returned "Safe multiple blocks edited successfully" with
// successful_edits: 0 at exit 0, rewrote the file anyway, and with backup
// enabled even wrote a backup of a file it was not about to change.
func TestEditMultipleBlocksFailsWhenNothingMatched(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("hello world"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := EditMultipleBlocks(EditMultipleBlocksOptions{
		Path:        path,
		Edits:       []MultiEditOperation{{OldText: "absent", NewText: "x", Mode: "replace"}},
		Backup:      true,
		AllowedDirs: []string{dir},
	})

	if err == nil {
		t.Errorf("an edit that matched nothing reported success: %+v", res)
	}
	if got, _ := os.ReadFile(path); string(got) != "hello world" {
		t.Errorf("file was rewritten despite nothing matching: %q", got)
	}
	// A no-op run must not leave a backup of an unchanged file behind.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("a backup was created for a run that changed nothing: %d files in dir, want 1", len(entries))
	}
}

// An edit with no old_text cannot match anything. It used to come back as
// Status "skipped" inside a run that still reported success — the wrong-JSON-key
// symptom again ({old,new} where old_text/new_text is expected decodes to an
// empty edit).
func TestEditMultipleBlocksFailsOnAnEmptyOldText(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := EditMultipleBlocks(EditMultipleBlocksOptions{
		Path:        path,
		Edits:       []MultiEditOperation{{NewText: "x", Mode: "replace"}},
		AllowedDirs: []string{dir},
	})

	if err == nil {
		t.Errorf("an empty old_text was accepted and reported as success: %+v", res)
	}
	if err != nil && !strings.Contains(err.Error(), "edit 1") {
		t.Errorf("error = %q, want it to name the 1-based edit index", err)
	}
}

// Partial application keeps the edits that matched, but the caller must be told
// what did NOT apply, as a field, or it assumes all of it did (epic 47 T1).
func TestEditMultipleBlocksReportsPartialApplication(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("keep alpha here"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := EditMultipleBlocks(EditMultipleBlocksOptions{
		Path: path,
		Edits: []MultiEditOperation{
			{OldText: "alpha", NewText: "beta", Mode: "replace"},
			{OldText: "nowhere", NewText: "x", Mode: "replace"},
		},
		AllowedDirs: []string{dir},
	})
	if err != nil {
		t.Fatalf("a partially applied edit is reported, not refused: %v", err)
	}

	if res.Success {
		t.Error("success = true for a batch that left an edit undone")
	}
	if res.SuccessfulEdits != 1 {
		t.Errorf("successful_edits = %d, want 1", res.SuccessfulEdits)
	}
	if !strings.Contains(res.Message, "1") || !strings.Contains(res.Message, "2") {
		t.Errorf("message = %q, want it to say how many of how many applied", res.Message)
	}
	// Structured, so a caller detects the partial result without reading prose.
	if res.Unmatched != 1 {
		t.Errorf("unmatched = %d, want 1", res.Unmatched)
	}
	if res.EditResults[1].Status != "not_found" {
		t.Errorf("second edit status = %q, want not_found", res.EditResults[1].Status)
	}
	if got, _ := os.ReadFile(path); string(got) != "keep beta here" {
		t.Errorf("content = %q, want the matching edit applied", got)
	}
}

// The happy path — text replace and line modes together — must keep working,
// or the fix above is just breakage.
func TestEditMultipleBlocksStillAppliesEveryMatchingEdit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("one two\nthree\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := EditMultipleBlocks(EditMultipleBlocksOptions{
		Path: path,
		Edits: []MultiEditOperation{
			{OldText: "one", NewText: "1", Mode: "replace"},
			{OldText: "two", NewText: "2", Mode: "replace"},
			{Mode: "delete_line", LineNumber: 2},
		},
		AllowedDirs: []string{dir},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.SuccessfulEdits != 3 {
		t.Errorf("successful_edits = %d, want 3", res.SuccessfulEdits)
	}
	if res.Unmatched != 0 {
		t.Errorf("unmatched = %d, want 0", res.Unmatched)
	}
	if got, _ := os.ReadFile(path); string(got) != "1 2\n" {
		t.Errorf("content = %q, want %q", got, "1 2\n")
	}
}

func TestSearchAndReplace(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(f, []byte("foo foo foo"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := SearchAndReplace(SearchReplaceOptions{Path: f, Pattern: "foo", Replacement: "bar"})
	if err != nil {
		t.Fatalf("SearchAndReplace: %v", err)
	}
	if res.TotalChanges == 0 {
		t.Errorf("expected changes, got %+v", res)
	}
	got, _ := os.ReadFile(f)
	if strings.Contains(string(got), "foo") {
		t.Errorf("replacement incomplete: %q", got)
	}
}

func TestSearchAndReplaceDryRunMessageIsPreview(t *testing.T) {
	// Debt edc8a88c29f87caa: --dry-run reported each file as `message: Modified`
	// even though nothing was written. A preview that says "Modified" tells the
	// agent a write happened — the exact failure mode this repo exists to
	// prevent. The per-file prose must say what would happen, not what did not.
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	original := "keep me foo"
	if err := os.WriteFile(f, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := SearchAndReplace(SearchReplaceOptions{Path: f, Pattern: "foo", Replacement: "bar", DryRun: true})
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if len(res.Results) != 1 {
		t.Fatalf("results = %d, want 1", len(res.Results))
	}
	if res.Results[0].Message != "Would modify" {
		t.Errorf("dry-run message = %q, want %q (a preview must not claim a write happened)",
			res.Results[0].Message, "Would modify")
	}
	got, _ := os.ReadFile(f)
	if string(got) != original {
		t.Errorf("dry run modified file: %q, want %q", got, original)
	}
}

func TestSearchAndReplaceDryRunLeavesFile(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	original := "keep me foo"
	if err := os.WriteFile(f, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := SearchAndReplace(SearchReplaceOptions{Path: f, Pattern: "foo", Replacement: "bar", DryRun: true}); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	got, _ := os.ReadFile(f)
	if string(got) != original {
		t.Errorf("dry run modified file: %q, want %q", got, original)
	}
}

// search-and-replace's reported counts and per-file messages are what a caller
// reads to learn what was written, so moving the edit lock to only the files
// it writes (epic 26 T1) must leave them as they were. reportGolden is the
// output of the code before that change (d59f971^), recorded verbatim for each
// case, real and dry run. The one stated difference is applied in code, by
// reportAfterT1, rather than baked into the golden: a dry run takes no lock,
// so its preview no longer carries a lock note (epic 26 T2).
var reportGolden = map[string]map[bool]string{
	"matched": {
		false: `files_modified=1 total_changes=2
result m.txt changes=2 in_place=false message="Modified"
file m.txt = "bar bar\n"
file n.txt = "nothing\n"`,
		true: `files_modified=1 total_changes=2
result m.txt changes=2 in_place=false message="Would modify"
file m.txt = "foo foo\n"
file n.txt = "nothing\n"`,
	},
	"unmatched": {
		false: `files_modified=0 total_changes=0
file n.txt = "nothing\n"`,
		true: `files_modified=0 total_changes=0
file n.txt = "nothing\n"`,
	},
	"hard-link-skipped": {
		false: `files_modified=1 total_changes=1
result a.txt changes=1 in_place=false message="Modified"
skipped b.txt reason="has 2 hard links, and the others may be outside the allowed directories; writing would change them too"
file a.txt = "bar\n"
file b.txt = "foo\n"`,
		true: `files_modified=1 total_changes=1
result a.txt changes=1 in_place=false message="Would modify"
skipped b.txt reason="has 2 hard links, and the others may be outside the allowed directories; writing would change them too"
file a.txt = "foo\n"
file b.txt = "foo\n"`,
	},
	"unreadable": {
		false: `files_modified=1 total_changes=1
result ok.txt changes=1 in_place=false message="Modified"
skipped gone.txt reason="open: no such file or directory"
file ok.txt = "bar\n"`,
		true: `files_modified=1 total_changes=1
result ok.txt changes=1 in_place=false message="Would modify"
skipped gone.txt reason="open: no such file or directory"
file ok.txt = "foo\n"`,
	},
	"lock-unavailable": {
		false: `files_modified=1 total_changes=1
result f.txt changes=1 in_place=false message="Modified; edit lock not taken: open <dir>: permission denied"
file f.txt = "bar\n"`,
		true: `files_modified=1 total_changes=1
result f.txt changes=1 in_place=false message="Would modify; edit lock not taken: open <dir>: permission denied"
file f.txt = "foo\n"`,
	},
}

// reportAfterT1 is today's report with the single difference epic 26 allows:
// a dry-run preview drops its lock note, since no lock is taken. A real run
// is returned unchanged.
func reportAfterT1(today string, dryRun bool) string {
	if !dryRun {
		return today
	}
	lines := strings.Split(today, "\n")
	for i, line := range lines {
		if at := strings.Index(line, "; edit lock not taken"); at >= 0 && strings.HasPrefix(line, "result ") {
			lines[i] = line[:at] + `"`
		}
	}
	return strings.Join(lines, "\n")
}

// reportFixture lays out one case and returns the options to run, the
// directory whose path the report shows as <dir>, and the regular files whose
// content the report records.
type reportFixture func(t *testing.T) (opts SearchReplaceOptions, dir string, files []string)

var reportFixtures = map[string]reportFixture{
	"matched": func(t *testing.T) (SearchReplaceOptions, string, []string) {
		dir := t.TempDir()
		writeReportFiles(t, dir, map[string]string{"m.txt": "foo foo\n", "n.txt": "nothing\n"})
		return SearchReplaceOptions{Path: dir}, dir, []string{"m.txt", "n.txt"}
	},
	"unmatched": func(t *testing.T) (SearchReplaceOptions, string, []string) {
		dir := t.TempDir()
		writeReportFiles(t, dir, map[string]string{"n.txt": "nothing\n"})
		return SearchReplaceOptions{Path: dir}, dir, []string{"n.txt"}
	},
	"hard-link-skipped": func(t *testing.T) (SearchReplaceOptions, string, []string) {
		allowed, _, _ := skipFixture(t)
		return SearchReplaceOptions{Path: allowed, AllowedDirs: []string{allowed}}, allowed, []string{"a.txt", "b.txt"}
	},
	"unreadable": func(t *testing.T) (SearchReplaceOptions, string, []string) {
		dir := t.TempDir()
		writeReportFiles(t, dir, map[string]string{"ok.txt": "foo\n"})
		if err := os.Symlink("missing-target", filepath.Join(dir, "gone.txt")); err != nil {
			t.Skipf("cannot create a symlink: %v", err)
		}
		return SearchReplaceOptions{Path: dir}, dir, []string{"ok.txt"}
	},
	// A write-only directory denies the open flock needs but still lets the
	// file be read and replaced; the walk is given the file, since it cannot
	// list the directory.
	"lock-unavailable": func(t *testing.T) (SearchReplaceOptions, string, []string) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("needs Unix permission bits that are enforced")
		}
		dir := t.TempDir()
		writeReportFiles(t, dir, map[string]string{"f.txt": "foo\n"})
		if err := os.Chmod(dir, 0o333); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		return SearchReplaceOptions{Path: filepath.Join(dir, "f.txt")}, dir, []string{"f.txt"}
	},
}

func writeReportFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// renderReport prints the counts, each result and skip, and each file's
// content after the run, with the fixture directory shown as <dir> so the
// golden does not depend on the temp path. The lock note names the resolved
// directory, so both spellings are replaced.
func renderReport(t *testing.T, res *SearchReplaceResult, dir string, files []string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		resolved = dir
	}
	rel := func(s string) string {
		s = strings.ReplaceAll(s, resolved, "<dir>")
		s = strings.ReplaceAll(s, dir, "<dir>")
		return strings.TrimPrefix(s, "<dir>"+string(filepath.Separator))
	}
	lines := []string{fmt.Sprintf("files_modified=%d total_changes=%d", res.FilesModified, res.TotalChanges)}
	for _, r := range res.Results {
		lines = append(lines, fmt.Sprintf("result %s changes=%d in_place=%t message=%q", rel(r.Path), r.Changes, r.InPlace, rel(r.Message)))
	}
	for _, s := range res.Skipped {
		lines = append(lines, fmt.Sprintf("skipped %s reason=%q", rel(s.Path), rel(s.Reason)))
	}
	for _, name := range files {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s after the run: %v", name, err)
		}
		lines = append(lines, fmt.Sprintf("file %s = %q", name, got))
	}
	return strings.Join(lines, "\n")
}

func TestSearchAndReplaceReportMatchesTodayExceptTheDryRunLockNote(t *testing.T) {
	for name, fixture := range reportFixtures {
		for _, dryRun := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/dry_run=%t", name, dryRun), func(t *testing.T) {
				opts, dir, files := fixture(t)
				opts.Pattern, opts.Replacement, opts.DryRun = "foo", "bar", dryRun

				res, err := SearchAndReplace(opts)
				if err != nil {
					t.Fatalf("SearchAndReplace: %v", err)
				}
				got := renderReport(t, res, dir, files)
				if want := reportAfterT1(reportGolden[name][dryRun], dryRun); got != want {
					t.Errorf("report differs from today's beyond the dry-run lock note\n got:\n%s\nwant:\n%s", got, want)
				}
			})
		}
	}
}

// reportAfterT1 must change only a dry run's lock note: if it touched a real
// run, or anything else, the golden test above would allow more than the one
// stated difference.
func TestReportAfterT1ChangesOnlyTheDryRunLockNote(t *testing.T) {
	for name, modes := range reportGolden {
		for dryRun, today := range modes {
			after := reportAfterT1(today, dryRun)
			hadNote := strings.Contains(today, "lock not taken")
			switch {
			case !dryRun && after != today:
				t.Errorf("%s real run: reportAfterT1 changed it:\n%s", name, after)
			case dryRun && !hadNote && after != today:
				t.Errorf("%s dry run without a lock note: reportAfterT1 changed it:\n%s", name, after)
			case dryRun && hadNote && (strings.Contains(after, "lock not taken") || len(strings.Split(after, "\n")) != len(strings.Split(today, "\n"))):
				t.Errorf("%s dry run: want only the lock note removed, got:\n%s", name, after)
			}
		}
	}
	if got := reportAfterT1(reportGolden["lock-unavailable"][true], true); !strings.Contains(got, `message="Would modify"`+"\n") {
		t.Errorf("dry-run lock-unavailable after T1 = %q, want a plain \"Would modify\"", got)
	}
}

// Epic 55 T2: a caller of EditFile that sets Content for a delete, and not
// ContentSet, is refused too: the flag only adds the empty string, which Content
// alone cannot show. The delete must not have happened.
func TestEditFileDeleteRefusesContent(t *testing.T) {
	const body = "one\ntwo\n"
	for name, opts := range map[string]EditFileOptions{
		"content":            {Content: "x"},
		"explicit but empty": {ContentSet: true},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "f.txt")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			opts.Path, opts.Operation, opts.Line = path, "delete", 2
			_, err := EditFile(opts)
			var usage *UsageError
			if !errors.As(err, &usage) {
				t.Errorf("err = %v, want a UsageError", err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != body {
				t.Errorf("file changed to %q", got)
			}
		})
	}
}
