//go:build !windows

package core

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// Concurrent --append calls each read the old file and rename their combined
// bytes over it. Without one lock held from before the stat through the rename,
// later writers discard earlier appends; a new target makes the same race
// visible because every writer can take the not-yet-existing branch (EST-9870).
func TestLargeWriteFileConcurrentAppendsKeepEveryLine(t *testing.T) {
	for _, existing := range []bool{true, false} {
		name := "new file"
		if existing {
			name = "existing file"
		}
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "log")
			if existing {
				if err := os.WriteFile(p, []byte("existing\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			const writers = 32
			lines := make([]string, writers)
			errs := make([]error, writers)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := 0; i < writers; i++ {
				lines[i] = fmt.Sprintf("append-%02d:%s\n", i, strings.Repeat("x", 256*1024))
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					<-start
					_, errs[i] = LargeWriteFile(LargeWriteFileOptions{Path: p, Content: lines[i], Append: true})
				}(i)
			}
			close(start)
			wg.Wait()

			for i, err := range errs {
				if err != nil {
					t.Fatalf("writer %d failed: %v", i, err)
				}
			}
			content, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range lines {
				if !strings.Contains(string(content), line) {
					t.Errorf("writer %d's line is missing from the %d-byte result", i, len(content))
				}
			}
		})
	}
}

// A final-component symlink gives the same file two apparent parents. Locking those
// names instead of their resolved target lets writers through both aliases
// discard each other's appends even though each call holds a lock.
func TestLargeWriteFileConcurrentAppendsThroughSymlinkKeepEveryLine(t *testing.T) {
	realDir := t.TempDir()
	p := filepath.Join(realDir, "log")
	if err := os.WriteFile(p, []byte("existing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	aliasDir := t.TempDir()
	aliasPath := filepath.Join(aliasDir, "log")
	if err := os.Symlink(p, aliasPath); err != nil {
		t.Skipf("file symlinks unavailable: %v", err)
	}

	const writers = 32
	lines := make([]string, writers)
	errs := make([]error, writers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		lines[i] = fmt.Sprintf("alias-%02d:%s\n", i, strings.Repeat("x", 256*1024))
		path := p
		if i%2 == 1 {
			path = aliasPath
		}
		wg.Add(1)
		go func(i int, path string) {
			defer wg.Done()
			<-start
			_, errs[i] = LargeWriteFile(LargeWriteFileOptions{Path: path, Content: lines[i], Append: true})
		}(i, path)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d failed: %v", i, err)
		}
	}
	content, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range lines {
		if !strings.Contains(string(content), line) {
			t.Errorf("writer %d's line is missing from the %d-byte result", i, len(content))
		}
	}
}

// A new file is created as the shell would create it, 0666 &^ umask, not with
// os.CreateTemp's 0600 that a rename would otherwise carry into place. The
// umask is set here and the mode asserted as a literal: comparing against
// processUmask() passed even when processUmask returned 0 and new files came
// out 0666, world-writable (review of PR #92).
func TestLargeWriteFileCreatesANewFileUnderTheUmask(t *testing.T) {
	old := syscall.Umask(0o027)
	t.Cleanup(func() { syscall.Umask(old) })

	p := filepath.Join(t.TempDir(), "new")
	if _, err := LargeWriteFile(LargeWriteFileOptions{Path: p, Content: "x"}); err != nil {
		t.Fatalf("LargeWriteFile() error = %v", err)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o640 {
		t.Errorf("new file mode under umask 027 = %v, want 0640", got)
	}
}

// An append whose parent directory cannot be opened must disclose that no
// advisory lock was taken; continuing with an empty note would silently race.
func TestLockAppendFailureIsReported(t *testing.T) {
	p := filepath.Join(t.TempDir(), "missing", "child")
	unlock, note := lockAppend(p)
	defer unlock()
	if !strings.Contains(note, "append lock not taken") {
		t.Errorf("lock failure note = %q, want the missing lock disclosed", note)
	}
}

// A write-only parent denies the directory open used for flock but permits the
// append. The successful result must carry the warning all the way to callers;
// testing lockAppend alone would not catch the result assignment being dropped.
func TestLargeWriteFileResultReportsAppendLockFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can open a write-only directory")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "log")
	if err := os.WriteFile(p, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o333); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	result, err := LargeWriteFile(LargeWriteFileOptions{Path: p, Content: "new\n", Append: true})
	if err != nil {
		t.Fatalf("LargeWriteFile() error = %v", err)
	}
	if !strings.Contains(result.Message, "append lock not taken") {
		t.Errorf("result message = %q, want the missing lock disclosed", result.Message)
	}
	assertContent(t, p, "old\nnew\n")
}

// Linux answers from /proc/self/status, so the set-and-restore fallback that
// macOS uses would otherwise run in no Linux test. Both must report the umask
// in force and leave it in force.
func TestProcessUmaskReadsTheUmaskInForce(t *testing.T) {
	old := syscall.Umask(0o027)
	t.Cleanup(func() { syscall.Umask(old) })

	for name, read := range map[string]func() fs.FileMode{"processUmask": processUmask, "umaskBySetting": umaskBySetting} {
		if got := read(); got != 0o027 {
			t.Errorf("%s() = %o, want 027", name, got)
		}
	}
	if now := syscall.Umask(0o027); now != 0o027 {
		t.Errorf("reading the umask changed it to %o", now)
	}
}
