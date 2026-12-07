package commands

import (
	"strings"
	"testing"

	"github.com/samestrin/llm-filesystem-axi/internal/filesystem/core"
)

// Epic 28 T1 at the CLI. list-directory reports an entry it could not stat
// under skipped, but text output printed "(N entries)" and nothing else, so a
// partial listing read as whole. An Info failure cannot be staged on a real
// filesystem, so the renderers are handed a result with Skipped set.
func TestListDirectoryTextSaysWhatItSkipped(t *testing.T) {
	gone := "/d/gone: lstat: no such file or directory"
	res := &core.ListDirectoryResult{
		Path:    "/d",
		Items:   []core.DirectoryEntry{{Name: "kept.txt", Type: "file"}},
		Total:   1,
		Skipped: &core.SkipReport{Count: 1, Paths: []string{gone}},
	}
	if h := firstLines(listDirectoryText(res), 1); !strings.Contains(h, "1 skipped") {
		t.Errorf("text header does not say 1 skipped: %q", h)
	}
	if help := listDirectoryHelp(res, ""); len(help) == 0 || !strings.Contains(help[0], gone) {
		t.Errorf("help does not name the skipped path first: %q", help)
	}

	// Nothing listed, but something skipped: the skip comes before the
	// --show-hidden suggestion, which alone would explain the wrong thing.
	empty := &core.ListDirectoryResult{Path: "/d", Items: []core.DirectoryEntry{}, Skipped: res.Skipped}
	if help := listDirectoryHelp(empty, ""); len(help) == 0 || !strings.Contains(help[0], gone) {
		t.Errorf("empty listing's help does not name the skipped path first: %q", help)
	}

	// A clean result says neither.
	res.Skipped = nil
	if h := firstLines(listDirectoryText(res), 1); strings.Contains(h, "skipped") {
		t.Errorf("clean header mentions skipped: %q", h)
	}
	for _, step := range listDirectoryHelp(res, "") {
		if strings.Contains(step, "Not read") {
			t.Errorf("clean help mentions a skip: %q", step)
		}
	}
}
