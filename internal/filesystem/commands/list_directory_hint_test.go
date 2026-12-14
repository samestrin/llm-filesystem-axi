//go:build !windows

package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const readListedFileHint = "Read a listed file: llm-filesystem read-file --path <path>"

// listingSteps is list-directory's next_steps in JSON for dir.
func listingSteps(t *testing.T, dir string) []string {
	t.Helper()
	out, stderr, code := runCLI(t, "--format", "json", "list-directory", "--path", dir)
	if code > 0 {
		t.Fatalf("list-directory exited %d: %s%s", code, stderr, out)
	}
	var doc struct {
		Total     int      `json:"total"`
		NextSteps []string `json:"next_steps"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	if doc.Total == 0 {
		t.Fatalf("listing of %s is empty, want the entries the test made:\n%s", dir, out)
	}
	return doc.NextSteps
}

// Epic 42 T2 (debt row f9606cc584951023): list-directory offered "Read a
// listed file" for a listing of only pipes, which read-file refuses, and only
// directories, which read-file refuses too. The hint must follow a listed
// entry of type file, and stay when one is there -- otherwise dropping it
// everywhere would pass.
func TestListDirectoryReadHintFollowsAListedFile(t *testing.T) {
	fifos := t.TempDir()
	for _, name := range []string{"a", "b"} {
		if err := syscall.Mkfifo(filepath.Join(fifos, name), 0o600); err != nil {
			t.Skip("mkfifo unavailable:", err)
		}
	}
	dirs := t.TempDir()
	if err := os.Mkdir(filepath.Join(dirs, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	mixed := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(mixed, "fifo"), 0o600); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	if err := os.WriteFile(filepath.Join(mixed, "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		dir      string
		wantHint bool
	}{
		{"only fifos", fifos, false},
		{"only directories", dirs, false},
		{"fifo and file", mixed, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			steps := listingSteps(t, c.dir)
			got := false
			for _, s := range steps {
				if s == readListedFileHint {
					got = true
				}
			}
			if got != c.wantHint {
				t.Errorf("read-file hint present = %v, want %v: %q", got, c.wantHint, steps)
			}
			// The --full line is not about reading, so it stays either way.
			if !strings.HasPrefix(steps[len(steps)-1], "Add --full") {
				t.Errorf("last step = %q, want the --full line kept: %q", steps[len(steps)-1], steps)
			}
		})
	}
}
