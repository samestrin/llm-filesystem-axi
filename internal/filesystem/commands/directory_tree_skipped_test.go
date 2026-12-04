package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	goaxi "github.com/samestrin/go-axi"
)

// Epic 23 T4 at the CLI. get-directory-tree showed an unreadable subdirectory
// as an empty one and exited 0, so a partial tree read as the whole answer.
// What was skipped must reach the caller in every format: the skipped field in
// TOON and JSON, a help line naming the path, and the text header. Exit stays 0.
func TestGetDirectoryTreeReportsWhatItSkipped(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root; permission bits would not be enforced")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Skip("cannot remove permissions")
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	args := []string{"get-directory-tree", "--path", dir}

	out, _, code := runCLI(t, args...)
	if code != int(goaxi.ExitOK) && code != -1 {
		t.Fatalf("exit = %d, want 0\n%s", code, out)
	}
	if !hasTOONField(out, "skipped") || !hasTOONLine(out, "  count: 1") {
		t.Errorf("TOON has no skipped field with count 1:\n%s", out)
	}
	if !helpNames(out, locked+": ") {
		t.Errorf("no help line names %s:\n%s", locked, tail(out, 3))
	}

	js, _, _ := runCLI(t, append(args, "--format", "json")...)
	var payload struct {
		Skipped *struct {
			Count int      `json:"count"`
			Paths []string `json:"paths"`
		} `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(js), &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, js)
	}
	if payload.Skipped == nil || payload.Skipped.Count != 1 || len(payload.Skipped.Paths) != 1 ||
		!strings.HasPrefix(payload.Skipped.Paths[0], locked+": ") {
		t.Fatalf("json skipped = %+v, want the locked directory", payload.Skipped)
	}

	text, _, _ := runCLI(t, append(args, "--format", "text")...)
	if !strings.Contains(firstLines(text, 1), "1 skipped") {
		t.Errorf("text header does not say 1 skipped: %q", firstLines(text, 1))
	}
	if !strings.Contains(text, locked+": ") {
		t.Errorf("text output does not name %s:\n%s", locked, text)
	}
}

// A readable tree must carry no skipped field and no "Not read" help line.
func TestGetDirectoryTreeCleanHasNoSkippedMarker(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	out, _, code := runCLI(t, "get-directory-tree", "--path", dir)
	if code != int(goaxi.ExitOK) && code != -1 {
		t.Fatalf("exit = %d\n%s", code, out)
	}
	if hasTOONField(out, "skipped") || strings.Contains(out, "Not read") {
		t.Errorf("clean tree carries a skip marker:\n%s", out)
	}
}
