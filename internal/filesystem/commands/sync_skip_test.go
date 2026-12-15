//go:build !windows

package commands

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Epic 44 T1: sync-directories caps skipped.paths at maxPlannedPaths (100), and
// its Skipped step appends "; and N more" for the rest. Nothing turned red when
// that branch was deleted, so 101 skipped FIFOs could read as 100 in the hint.
// 101 is the smallest count that crosses the cap. Both formats are checked:
// JSON carries the step in next_steps, TOON in its trailing help block.
func TestSyncDirectoriesHelpCountsSkipsBeyondTheSample(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 101; i++ {
		if err := syscall.Mkfifo(filepath.Join(src, fmt.Sprintf("pipe%03d", i)), 0o600); err != nil {
			t.Skip("mkfifo unavailable:", err)
		}
	}

	// skipStep returns the one step that reports the skips, from "Skipped (101): " on.
	skipStep := func(t *testing.T, lines []string) string {
		t.Helper()
		var step string
		for _, line := range lines {
			if i := strings.Index(line, "Skipped (101): "); i >= 0 {
				if step != "" {
					t.Fatalf("two \"Skipped (101): \" steps:\n%s\n%s", step, line[i:])
				}
				step = line[i:]
			}
		}
		if step == "" {
			t.Fatalf("no \"Skipped (101): \" step in:\n%s", strings.Join(lines, "\n"))
		}
		if n := strings.Count(step, ": not a regular file"); n != 100 {
			t.Errorf("the step names %d skipped paths, want the 100 sampled", n)
		}
		return step
	}

	t.Run("json", func(t *testing.T) {
		dst := filepath.Join(t.TempDir(), "out")
		out, _, code := runCLI(t, "--json", "sync-directories", "--source", src, "--dest", dst)

		if code != -1 {
			t.Errorf("a sync whose only omissions are skips exited %d, want no exit", code)
		}
		var doc struct {
			Success bool `json:"success"`
			Skipped *struct {
				Count int      `json:"count"`
				Paths []string `json:"paths"`
			} `json:"skipped"`
			NextSteps []string `json:"next_steps"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("not JSON: %v\n%s", err, out)
		}
		if !doc.Success || doc.Skipped == nil || doc.Skipped.Count != 101 || len(doc.Skipped.Paths) != 100 {
			t.Errorf("want success, skipped.count 101 and 100 sampled paths; got %s", out)
		}
		step := skipStep(t, doc.NextSteps)
		if !strings.HasSuffix(step, "; and 1 more") {
			t.Errorf("next_steps does not count the skip beyond the sample:\n%s", step)
		}
		if entries, err := os.ReadDir(dst); err == nil && len(entries) != 0 {
			t.Errorf("a FIFO reached the destination: %d entries", len(entries))
		}
	})

	t.Run("toon", func(t *testing.T) {
		dst := filepath.Join(t.TempDir(), "out")
		out, _, code := runCLI(t, "--format", "toon", "sync-directories", "--source", src, "--dest", dst)

		if code != -1 {
			t.Errorf("a sync whose only omissions are skips exited %d, want no exit", code)
		}
		step := skipStep(t, strings.Split(out, "\n"))
		if !strings.HasSuffix(strings.TrimRight(step, "\" "), "; and 1 more") {
			t.Errorf("the help step does not count the skip beyond the sample:\n%s", step)
		}
	})
}
