package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// f048dffc end to end: a file search-and-replace could not open was dropped
// with no trace in every format, so "Modified 1 files" read as full coverage
// of a tree it could not fully read. A dangling symlink fails the open with
// ENOENT without chmod, so these fixtures work as root too.

// unreadableReplaceTree lays out ok.txt holding "foo\n", a dangling symlink
// gone.txt and a binary blob.png. It returns the tree, ok and gone.
func unreadableReplaceTree(t *testing.T) (dir, ok, gone string) {
	t.Helper()
	dir = t.TempDir()
	ok = filepath.Join(dir, "ok.txt")
	gone = filepath.Join(dir, "gone.txt")
	for path, body := range map[string]string{ok: "foo\n", filepath.Join(dir, "blob.png"): "foo\x00binary"} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("missing-target", gone); err != nil {
		t.Skip("cannot create a symlink")
	}
	return dir, ok, gone
}

func TestSearchAndReplaceReportsUnreadableFilesInEveryFormat(t *testing.T) {
	t.Run("json", func(t *testing.T) {
		dir, ok, gone := unreadableReplaceTree(t)
		stdout, _, code := runCLI(t, "--format", "json",
			"search-and-replace", "--path", dir, "--pattern", "foo", "--replacement", "bar")

		if code != -1 {
			t.Errorf("exit = %d, want 0: ok.txt was written", code)
		}
		assertFileContent(t, ok, "bar\n")
		var got struct {
			FilesModified int `json:"files_modified"`
			Skipped       []struct {
				Path   string `json:"path"`
				Reason string `json:"reason"`
			} `json:"skipped"`
			NextSteps []string `json:"next_steps"`
		}
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("not one JSON document: %v: %q", err, stdout)
		}
		if len(got.Skipped) != 1 || got.Skipped[0].Path != gone || !strings.Contains(got.Skipped[0].Reason, "no such file or directory") {
			t.Errorf("skipped = %+v, want the dangling symlink with its open error (binary stays silent)", got.Skipped)
		}
		if len(got.NextSteps) == 0 || !strings.HasPrefix(got.NextSteps[0], "Not written (1)") {
			t.Errorf("next_steps does not name the skipped count: %q", got.NextSteps)
		}
	})

	t.Run("toon", func(t *testing.T) {
		dir, _, gone := unreadableReplaceTree(t)
		stdout, _, _ := runCLI(t, "--format", "toon",
			"search-and-replace", "--path", dir, "--pattern", "foo", "--replacement", "bar")

		if !hasTOONField(stdout, "skipped") || !strings.Contains(stdout, gone) {
			t.Errorf("TOON does not list the unreadable file under skipped: %q", stdout)
		}
		if !strings.Contains(stdout, "Not written (1)") {
			t.Errorf("help[] does not name the skipped count: %q", stdout)
		}
	})

	t.Run("text", func(t *testing.T) {
		dir, _, gone := unreadableReplaceTree(t)
		stdout, _, _ := runCLI(t, "--format", "text",
			"search-and-replace", "--path", dir, "--pattern", "foo", "--replacement", "bar")

		if !strings.Contains(stdout, "1 skipped") || !strings.Contains(stdout, gone+": ") {
			t.Errorf("text does not report the unreadable file: %q", stdout)
		}
	})
}

// Nothing written and something the replace could not even read: it cannot
// claim success over a tree it could not fully read. The existing no-write
// gate (epic 16 T1) must fire on a read skip too, and name the file.
func TestSearchAndReplaceWithNothingWrittenAndAnUnreadableFileExitsNonZero(t *testing.T) {
	dir := t.TempDir()
	gone := filepath.Join(dir, "gone.txt")
	if err := os.WriteFile(filepath.Join(dir, "blob.png"), []byte("foo\x00binary"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing-target", gone); err != nil {
		t.Skip("cannot create a symlink")
	}

	stdout, _, code := runCLI(t, "--format", "json",
		"search-and-replace", "--path", dir, "--pattern", "foo", "--replacement", "bar")

	if code != 1 {
		t.Errorf("exit = %d, want 1: nothing was written and a file could not be read", code)
	}
	if !strings.Contains(stdout, gone) {
		t.Errorf("the result does not name the unreadable file: %q", stdout)
	}
}
