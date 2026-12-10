package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 36 T3: sync-directories called copyFile directly, so a destination
// entry hard-linked to its source was not refused the way copy-file refuses
// it. copyFile's temp-file rename gave the destination name a new inode,
// silently splitting the link, and the sync counted it as copied. The pair is
// now listed under skipped with the reason and left alone, in the preview and
// the real run alike, and it does not count as a replacement that needs
// --confirm because nothing is replaced.
func TestSyncDirectoriesSkipsAHardLinkedPair(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	sf, df := filepath.Join(src, "f.txt"), filepath.Join(dst, "f.txt")
	if err := os.WriteFile(sf, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(sf, df); err != nil {
		t.Skip("hard links unavailable:", err)
	}
	if err := os.WriteFile(filepath.Join(src, "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	runs := []struct {
		name string
		opts SyncDirectoriesOptions
	}{
		{"dry run", SyncDirectoriesOptions{Source: src, Destination: dst, DryRun: true}},
		{"real run without --confirm", SyncDirectoriesOptions{Source: src, Destination: dst}},
		{"real run with --confirm", SyncDirectoriesOptions{Source: src, Destination: dst, Confirm: true}},
	}
	for _, run := range runs {
		res, err := SyncDirectories(run.opts)
		if err != nil {
			t.Fatalf("%s: %v; the only existing destination entry is the source itself, so nothing needs --confirm", run.name, err)
		}
		if !res.Success || res.Failed != 0 {
			t.Errorf("%s: success=%v failed=%d failures=%v, want success: a skip is not a failure",
				run.name, res.Success, res.Failed, res.Failures)
		}
		if res.FilesCopied != 1 {
			t.Errorf("%s: files_copied = %d, want 1 (ok.txt only)", run.name, res.FilesCopied)
		}
		if res.Skipped == nil || res.Skipped.Count != 1 || len(res.Skipped.Paths) != 1 {
			t.Fatalf("%s: skipped = %+v, want exactly the hard-linked f.txt", run.name, res.Skipped)
		}
		got := res.Skipped.Paths[0]
		if !strings.HasPrefix(got, "f.txt: ") || !strings.Contains(got, "same file") || !strings.Contains(got, "nothing was copied") {
			t.Errorf("%s: skipped entry %q, want f.txt with the same-file reason", run.name, got)
		}
		for _, p := range res.Planned {
			if p == "f.txt" {
				t.Errorf("%s: planned lists f.txt, which the sync skips", run.name)
			}
		}

		si, _ := os.Stat(sf)
		di, _ := os.Stat(df)
		if !os.SameFile(si, di) {
			t.Fatalf("%s: the hard link was split", run.name)
		}
		if b, err := os.ReadFile(df); err != nil || string(b) != "keep me" {
			t.Errorf("%s: destination holds %q, %v; want the original bytes", run.name, b, err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dst, "ok.txt")); err != nil || string(b) != "ok" {
		t.Errorf("ok.txt: %q, %v; the rest of the sync must still run", b, err)
	}
}
