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

// Epic 31 T3: compress-files over a directory holding a FIFO used to hang.
// The FIFO is skipped, so the run exits 0 with skipped in the payload, and the
// text renderer, the only view a human reads, names it rather than printing
// counts that add up to fewer files than the directory holds.
func TestCompressFilesReportsASkippedFIFO(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(src, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}

	t.Run("json", func(t *testing.T) {
		out, _, code := runCLI(t, "--json", "compress-files", "--paths", src, "--output", filepath.Join(t.TempDir(), "o.zip"))

		if code != -1 {
			t.Errorf("a run whose only omission is a skip exited %d, want no exit", code)
		}
		var doc struct {
			FilesAdded int  `json:"files_added"`
			Failed     int  `json:"failed"`
			Success    bool `json:"success"`
			Skipped    *struct {
				Count int      `json:"count"`
				Paths []string `json:"paths"`
			} `json:"skipped"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("not JSON: %v\n%s", err, out)
		}
		if doc.FilesAdded != 1 || doc.Failed != 0 || !doc.Success {
			t.Errorf("want files_added 1, failed 0, success true; got %s", out)
		}
		if doc.Skipped == nil || doc.Skipped.Count != 1 || len(doc.Skipped.Paths) != 1 ||
			doc.Skipped.Paths[0] != fifo+": not a regular file" {
			t.Errorf("skipped does not name the FIFO: %s", out)
		}
	})

	t.Run("text", func(t *testing.T) {
		out, _, code := runCLI(t, "--min", "compress-files", "--paths", src, "--output", filepath.Join(t.TempDir(), "o.zip"))

		if code != -1 {
			t.Errorf("a run whose only omission is a skip exited %d, want no exit", code)
		}
		if !strings.Contains(out, "1 files added, 0 failed, 1 skipped") {
			t.Errorf("text output hides the skipped count:\n%s", out)
		}
		if !strings.Contains(out, "Skipped (1): "+fifo+": not a regular file") {
			t.Errorf("text output does not name the skipped FIFO:\n%s", out)
		}
	})
}

// skipped.paths is capped at maxPlannedPaths (100) like failures, so the text
// step must say how many more were left out, or 105 skipped FIFOs read as 100.
// The JSON keeps the true count beside the capped sample.
func TestCompressFilesHelpCountsSkipsBeyondTheSample(t *testing.T) {
	tree := filepath.Join(t.TempDir(), "tree")
	if err := os.Mkdir(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 105; i++ {
		if err := syscall.Mkfifo(filepath.Join(tree, fmt.Sprintf("pipe%03d", i)), 0o600); err != nil {
			t.Skip("mkfifo unavailable:", err)
		}
	}

	t.Run("json", func(t *testing.T) {
		out, _, code := runCLI(t, "--json", "compress-files", "--paths", tree, "--output", filepath.Join(t.TempDir(), "o.zip"))

		if code != -1 {
			t.Errorf("a run whose only omissions are skips exited %d, want no exit", code)
		}
		var doc struct {
			Success bool `json:"success"`
			Skipped *struct {
				Count int      `json:"count"`
				Paths []string `json:"paths"`
			} `json:"skipped"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("not JSON: %v\n%s", err, out)
		}
		if !doc.Success || doc.Skipped == nil || doc.Skipped.Count != 105 || len(doc.Skipped.Paths) != 100 {
			t.Errorf("want success, skipped.count 105 and 100 sampled paths; got %s", out)
		}
	})

	t.Run("text", func(t *testing.T) {
		out, _, _ := runCLI(t, "--min", "compress-files", "--paths", tree, "--output", filepath.Join(t.TempDir(), "o.zip"))

		var step string
		for _, line := range strings.Split(out, "\n") {
			if i := strings.Index(line, "Skipped (105): "); i >= 0 {
				step = line[i:]
			}
		}
		if step == "" {
			t.Fatalf("no \"Skipped (105): \" step:\n%s", out)
		}
		if n := strings.Count(step, ": not a regular file"); n != 100 {
			t.Errorf("the step names %d skipped paths, want the 100 sampled", n)
		}
		if !strings.HasSuffix(strings.TrimRight(step, "\" "), "; and 5 more") {
			t.Errorf("the step does not count the skips beyond the sample:\n%s", step)
		}
	})
}
