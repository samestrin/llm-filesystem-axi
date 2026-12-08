package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Epic 31 T2: sync-directories copied every walked entry that was not a
// directory, so a FIFO in the source reached copyFile, whose os.Open blocks
// until a writer connects: the sync hung. A non-regular entry is now skipped
// before the copy and listed under skipped, not failed, so a sync whose only
// omission is a FIFO completes and still says what it left out.

// syncWithin runs SyncDirectories and fails the test if it does not return,
// which is how the FIFO hang showed itself.
func syncWithin(t *testing.T, opts SyncDirectoriesOptions) *SyncResult {
	t.Helper()
	type outcome struct {
		res *SyncResult
		err error
	}
	ch := make(chan outcome, 1)
	go func() {
		res, err := SyncDirectories(opts)
		ch <- outcome{res, err}
	}()
	select {
	case got := <-ch:
		if got.err != nil {
			t.Fatalf("SyncDirectories: %v", got.err)
		}
		return got.res
	case <-time.After(5 * time.Second):
		t.Fatal("SyncDirectories did not return: opening the FIFO blocked")
	}
	return nil
}

func TestSyncDirectoriesSkipsAFIFOInDryRunAndRealRun(t *testing.T) {
	src := t.TempDir()
	if err := makeFIFO(filepath.Join(src, "pipe")); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	if err := os.WriteFile(filepath.Join(src, "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "out")

	preview := syncWithin(t, SyncDirectoriesOptions{Source: src, Destination: dst, DryRun: true})
	applied := syncWithin(t, SyncDirectoriesOptions{Source: src, Destination: dst})

	for name, res := range map[string]*SyncResult{"dry run": preview, "real run": applied} {
		if !res.Success || res.Failed != 0 {
			t.Errorf("%s: success=%v failed=%d failures=%v, want success with no failures: the only omission is a FIFO",
				name, res.Success, res.Failed, res.Failures)
		}
		if res.FilesCopied != 1 {
			t.Errorf("%s: files_copied = %d, want 1 (ok.txt only)", name, res.FilesCopied)
		}
		if res.Skipped == nil || res.Skipped.Count != 1 || len(res.Skipped.Paths) != 1 ||
			res.Skipped.Paths[0] != "pipe: not a regular file" {
			t.Errorf("%s: skipped = %+v, want the FIFO as \"pipe: not a regular file\"", name, res.Skipped)
		}
	}
	for _, p := range preview.Planned {
		if p == "pipe" {
			t.Error("the dry run planned to copy the FIFO")
		}
	}

	if _, err := os.Lstat(filepath.Join(dst, "pipe")); !os.IsNotExist(err) {
		t.Errorf("the FIFO reached the destination (lstat err = %v)", err)
	}
	if got, err := os.ReadFile(filepath.Join(dst, "ok.txt")); err != nil || string(got) != "ok" {
		t.Errorf("ok.txt = %q, %v; want the regular file copied", got, err)
	}
}

// A symlink to a FIFO is non-regular once resolved; copyFile follows the link,
// so it would open the FIFO and hang the same way.
func TestSyncDirectoriesSkipsASymlinkToAFIFO(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "pipe")
	if err := makeFIFO(fifo); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	src := t.TempDir()
	if err := os.Symlink(fifo, filepath.Join(src, "link")); err != nil {
		t.Skip("cannot create a symlink:", err)
	}
	dst := t.TempDir()

	res := syncWithin(t, SyncDirectoriesOptions{Source: src, Destination: dst})

	if !res.Success || res.Failed != 0 || res.Skipped == nil || res.Skipped.Count != 1 ||
		res.Skipped.Paths[0] != "link: not a regular file" {
		t.Errorf("result = %+v (skipped %+v), want success with the link skipped", res, res.Skipped)
	}
	if _, err := os.Lstat(filepath.Join(dst, "link")); !os.IsNotExist(err) {
		t.Errorf("the link reached the destination (lstat err = %v)", err)
	}
}

// syncReplacements walks the source on its own to gate replacements behind
// --confirm. A FIFO is never copied, so a destination file at its name is never
// replaced, and counting it refused a sync that would not touch that file.
func TestSyncDirectoriesReplacementGateIgnoresAFIFO(t *testing.T) {
	src := t.TempDir()
	if err := makeFIFO(filepath.Join(src, "pipe")); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	dst := t.TempDir()
	kept := filepath.Join(dst, "pipe")
	if err := os.WriteFile(kept, []byte("destination data"), 0o644); err != nil {
		t.Fatal(err)
	}

	res := syncWithin(t, SyncDirectoriesOptions{Source: src, Destination: dst})

	if !res.Success || res.Skipped == nil || res.Skipped.Count != 1 {
		t.Errorf("result = %+v (skipped %+v), want success with the FIFO skipped", res, res.Skipped)
	}
	if got, err := os.ReadFile(kept); err != nil || string(got) != "destination data" {
		t.Errorf("destination pipe = %q, %v; want it untouched", got, err)
	}
}

// A clean sync carries no skipped marker, as a clean search carries none.
func TestSyncDirectoriesWithNothingSkippedHasNoSkipReport(t *testing.T) {
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := syncWithin(t, SyncDirectoriesOptions{Source: src, Destination: t.TempDir()})
	if res.Skipped != nil {
		t.Errorf("skipped = %+v, want nil when nothing was skipped", res.Skipped)
	}
}
