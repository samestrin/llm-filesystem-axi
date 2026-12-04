package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	goaxi "github.com/samestrin/go-axi"
)

// Epic 23 T3 at the CLI. get-disk-usage and find-large-files dropped an
// unreadable directory below a readable root with no trace and exited 0, so a
// total over a tree they could not fully read answered as if it had. What was
// skipped must reach the caller as search-files reports it: the skipped field
// in TOON and JSON, a help line naming the path, and the text header. A partial
// walk still exits 0, as search-files does.
func TestSizeWalksReportWhatTheySkipped(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root; permission bits would not be enforced")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	for _, p := range []string{filepath.Join(dir, "ok.txt"), filepath.Join(locked, "inner.txt")} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("large enough\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Skip("cannot remove permissions")
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	for _, c := range []struct {
		name string
		args []string
	}{
		{"get-disk-usage", []string{"get-disk-usage", "--path", dir}},
		{"find-large-files", []string{"find-large-files", "--path", dir, "--min-size", "1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, _, code := runCLI(t, c.args...)
			if code != int(goaxi.ExitOK) && code != -1 {
				t.Fatalf("exit = %d, want 0 for a partial walk\n%s", code, out)
			}
			if !hasTOONField(out, "skipped") || !hasTOONLine(out, "  count: 1") {
				t.Errorf("TOON has no skipped field with count 1:\n%s", out)
			}
			if !helpNames(out, locked+": ") {
				t.Errorf("no help line names %s:\n%s", locked, tail(out, 3))
			}

			js, _, _ := runCLI(t, append(c.args, "--format", "json")...)
			var payload struct {
				Skipped *struct {
					Count int      `json:"count"`
					Paths []string `json:"paths"`
				} `json:"skipped"`
				NextSteps []string `json:"next_steps"`
			}
			if err := json.Unmarshal([]byte(js), &payload); err != nil {
				t.Fatalf("json: %v\n%s", err, js)
			}
			if payload.Skipped == nil || payload.Skipped.Count != 1 || len(payload.Skipped.Paths) != 1 {
				t.Fatalf("json skipped = %+v, want 1 entry", payload.Skipped)
			}
			if !strings.HasPrefix(payload.Skipped.Paths[0], locked+": ") {
				t.Errorf("json skipped entry = %q, want %s: <reason>", payload.Skipped.Paths[0], locked)
			}
			if len(payload.NextSteps) == 0 || !strings.HasPrefix(payload.NextSteps[0], "Not read (1): ") {
				t.Errorf("next_steps does not lead with the skipped hint: %q", payload.NextSteps)
			}

			text, _, _ := runCLI(t, append(c.args, "--format", "text")...)
			if !strings.Contains(firstLines(text, 1), "1 skipped") {
				t.Errorf("text header does not say 1 skipped: %q", firstLines(text, 1))
			}
			if !strings.Contains(text, locked+": ") {
				t.Errorf("text output does not name %s:\n%s", locked, text)
			}
		})
	}
}

// The other half: a walk that read everything carries no skipped field, no
// help line and no text note, in any format.
func TestSizeWalksOnAReadableTreeHaveNoSkippedMarker(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"get-disk-usage", "--path", dir},
		{"find-large-files", "--path", dir, "--min-size", "1"},
	} {
		out, _, _ := runCLI(t, args...)
		if hasTOONField(out, "skipped") {
			t.Errorf("%v: TOON has a skipped field on a readable tree:\n%s", args, out)
		}
		for _, format := range []string{"json", "text"} {
			out, _, _ := runCLI(t, append(args, "--format", format)...)
			// Lowercase "skipped" never occurs in the temp path, which carries
			// the test name with a capital S.
			if strings.Contains(out, "skipped") || strings.Contains(out, "Not read") {
				t.Errorf("%v --format %s mentions skipped with nothing skipped:\n%s", args, format, out)
			}
		}
	}
}
