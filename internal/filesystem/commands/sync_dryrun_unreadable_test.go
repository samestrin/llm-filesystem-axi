//go:build !windows

package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

// syncOutcome is the part of a sync result a dry run must predict.
type syncOutcome struct {
	Success     bool     `json:"success"`
	Failed      int      `json:"failed"`
	FilesCopied int      `json:"files_copied"`
	Planned     []string `json:"planned"`
	code        int
}

func runSyncJSON(t *testing.T, args ...string) syncOutcome {
	t.Helper()
	stdout, stderr, code := runCLI(t, append([]string{"--format", "json", "sync-directories"}, args...)...)
	var got syncOutcome
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("sync output is not one JSON document: %v\nstdout = %q\nstderr = %q", err, stdout, stderr)
	}
	got.code = code
	return got
}

// Epic 48 T2: with one source file mode 000, the dry run reported success: true,
// files_copied 3 and exit 0, while the real run exits 1 having copied 2. The
// preview never opened a source, so it promised a copy the real run could not
// make. A dry run must agree with the real run on success, failed and exit
// code, and must not list the unreadable file under planned or files_copied.
func TestSyncDryRunAgreesWithRealRunOnUnreadableSource(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-000 file, so nothing is unreadable")
	}
	src := filepath.Join(t.TempDir(), "s")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "b", "c"} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(src, "b"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Join(src, "b"), 0o644) })
	dst := filepath.Join(t.TempDir(), "d")

	dry := runSyncJSON(t, "--source", src, "--dest", dst, "--dry-run")
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Fatalf("the dry run wrote the destination (lstat err = %v)", err)
	}
	applied := runSyncJSON(t, "--source", src, "--dest", dst)

	if dry.Success != applied.Success || dry.Failed != applied.Failed || dry.code != applied.code {
		t.Errorf("dry run (success=%v failed=%d exit=%d) disagrees with the real run (success=%v failed=%d exit=%d)",
			dry.Success, dry.Failed, dry.code, applied.Success, applied.Failed, applied.code)
	}
	// Pin the real run too, so the agreement above cannot be two wrong answers.
	if applied.Success || applied.Failed != 1 || applied.code != 1 {
		t.Errorf("real run: success=%v failed=%d exit=%d, want false, 1, 1", applied.Success, applied.Failed, applied.code)
	}
	if dry.FilesCopied != applied.FilesCopied || dry.FilesCopied != 2 {
		t.Errorf("files_copied: dry run %d, real run %d, want 2 for both", dry.FilesCopied, applied.FilesCopied)
	}
	sort.Strings(dry.Planned)
	if want := []string{"a", "c"}; !reflect.DeepEqual(dry.Planned, want) {
		t.Errorf("planned = %q, want %q: the unreadable source would not be copied", dry.Planned, want)
	}
	if _, err := os.Lstat(filepath.Join(dst, "b")); !os.IsNotExist(err) {
		t.Errorf("the real run copied the unreadable file (lstat err = %v)", err)
	}
}

// Epic 48 T2: opening each source must not change a dry run over a tree it can
// read: success, no failures, exit 0, every file planned, and still nothing
// written. Opening a file must not become reading or copying it.
func TestSyncDryRunOfReadableTreeIsUnchanged(t *testing.T) {
	src, dst := syncPair(t)

	dry := runSyncJSON(t, "--source", src, "--dest", dst, "--dry-run")

	if !dry.Success || dry.Failed != 0 || dry.code != -1 {
		t.Errorf("dry run: success=%v failed=%d exit=%d, want true, 0, 0", dry.Success, dry.Failed, dry.code)
	}
	if dry.FilesCopied != 2 {
		t.Errorf("files_copied = %d, want 2", dry.FilesCopied)
	}
	sort.Strings(dry.Planned)
	if want := []string{"a.txt", filepath.Join("sub", "b.txt")}; !reflect.DeepEqual(dry.Planned, want) {
		t.Errorf("planned = %q, want %q", dry.Planned, want)
	}
	assertDestinationEmpty(t, dst)
}
