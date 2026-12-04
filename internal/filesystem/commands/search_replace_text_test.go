package commands

import (
	"strings"
	"testing"

	"github.com/samestrin/llm-filesystem-axi/internal/filesystem/core"
)

// search-and-replace takes one lock per directory, so every file it writes
// in a directory whose lock could not be taken carries the same note. The
// text output appended it once per file: three files, three identical
// warning lines. The caller needs to read it once (epic 25 T2).
func TestSearchReplaceTextShowsLockWarningOnce(t *testing.T) {
	const note = "Modified; edit lock not taken: open /d: permission denied"
	result := &core.SearchReplaceResult{
		FilesModified: 3,
		TotalChanges:  3,
		Results: []core.EditResult{
			{Path: "/d/a", Changes: 1, Message: note},
			{Path: "/d/b", Changes: 1, Message: note},
			{Path: "/d/c", Changes: 1, Message: note},
		},
	}

	got := searchReplaceText(result)
	want := "Modified 3 files, 3 total changes\nedit lock not taken: open /d: permission denied"
	if got != want {
		t.Errorf("searchReplaceText =\n%q\nwant\n%q", got, want)
	}
	if n := strings.Count(got, "edit lock not taken"); n != 1 {
		t.Errorf("warning appears %d times, want 1", n)
	}
}

// Two directories whose locks failed for different reasons are two warnings,
// not one: the dedupe drops only a line already printed.
func TestSearchReplaceTextKeepsDistinctLockWarnings(t *testing.T) {
	result := &core.SearchReplaceResult{
		FilesModified: 3,
		TotalChanges:  3,
		Results: []core.EditResult{
			{Path: "/d/a", Changes: 1, Message: "Modified; edit lock not taken: open /d: permission denied"},
			{Path: "/e/b", Changes: 1, Message: "Modified; edit lock not taken: open /e: permission denied"},
			{Path: "/d/c", Changes: 1, Message: "Modified; edit lock not taken: open /d: permission denied"},
		},
	}

	got := searchReplaceText(result)
	want := "Modified 3 files, 3 total changes" +
		"\nedit lock not taken: open /d: permission denied" +
		"\nedit lock not taken: open /e: permission denied"
	if got != want {
		t.Errorf("searchReplaceText =\n%q\nwant\n%q", got, want)
	}
}

// With no lock note the text is what the inline closure printed before the
// function existed, byte for byte, including the dry-run prefix and the
// skipped count.
func TestSearchReplaceTextWithoutNoteUnchanged(t *testing.T) {
	cases := []struct {
		name   string
		result *core.SearchReplaceResult
		want   string
	}{
		{"modified", &core.SearchReplaceResult{
			FilesModified: 2, TotalChanges: 5,
			Results: []core.EditResult{{Path: "/d/a", Message: "Modified"}, {Path: "/d/b", Message: "Modified"}},
		}, "Modified 2 files, 5 total changes"},
		{"dry run with skipped", &core.SearchReplaceResult{
			FilesModified: 1, TotalChanges: 1, DryRun: true,
			Results: []core.EditResult{{Path: "/d/a", Message: "Would modify"}},
			Skipped: []core.SkippedFile{{Path: "/d/b", Reason: "hard link"}},
		}, "[DRY RUN] Modified 1 files, 1 total changes (1 skipped)"},
		{"nothing", &core.SearchReplaceResult{}, "Modified 0 files, 0 total changes"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := searchReplaceText(c.result); got != c.want {
				t.Errorf("searchReplaceText = %q, want %q", got, c.want)
			}
		})
	}
}
