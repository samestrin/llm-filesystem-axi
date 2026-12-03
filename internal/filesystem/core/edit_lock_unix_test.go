//go:build !windows

package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Concurrent edits used to read the same original and rename over each other,
// so every call reported success while only the last writer's line survived.
// The write barrier makes that overlap deterministic; its timeout lets a
// correctly locked edit, whose peers cannot reach the write yet, finish alone.
// A write-only directory denies the directory open used for flock but permits
// the edit. The result must disclose the missing edit lock without reusing the
// append warning, or callers cannot tell which operation was unserialised.
func TestEditBlockResultReportsEditLockFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can open a write-only directory")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o333); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	result, err := EditBlock(EditBlockOptions{Path: path, OldString: "old", NewString: "new"})
	if err != nil {
		t.Fatalf("EditBlock: %v", err)
	}
	if !strings.Contains(result.Message, "edit lock not taken") {
		t.Errorf("result message = %q, want the missing edit lock disclosed", result.Message)
	}
	if strings.Contains(result.Message, "append lock not taken") {
		t.Errorf("result message = %q, want edit-specific wording", result.Message)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "new\n" {
		t.Errorf("file content = %q, want the edit", content)
	}
}

func TestConcurrentEditBlockEditsAllLand(t *testing.T) {
	const edits = 8

	path := filepath.Join(t.TempDir(), "f.txt")
	var original strings.Builder
	for i := 0; i < edits; i++ {
		fmt.Fprintf(&original, "line-%d\n", i)
	}
	if err := os.WriteFile(path, []byte(original.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	var arrivals atomic.Int32
	allWritersReady := make(chan struct{})
	previousWriteTempFile := writeTempFile
	writeTempFile = func(f *os.File, data []byte) (int, error) {
		if arrivals.Add(1) == edits {
			close(allWritersReady)
		}
		select {
		case <-allWritersReady:
		case <-time.After(100 * time.Millisecond):
		}
		return previousWriteTempFile(f, data)
	}
	t.Cleanup(func() { writeTempFile = previousWriteTempFile })

	start := make(chan struct{})
	errs := make(chan error, edits)
	var wg sync.WaitGroup
	for i := 0; i < edits; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := EditBlock(EditBlockOptions{
				Path:      path,
				OldString: fmt.Sprintf("line-%d", i),
				NewString: fmt.Sprintf("edited-%d", i),
			})
			errs <- err
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("EditBlock: %v", err)
		}
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < edits; i++ {
		edited := fmt.Sprintf("edited-%d\n", i)
		if !strings.Contains(string(content), edited) {
			t.Errorf("edited file is missing %q; content:\n%s", edited, content)
		}
	}
}

// Moving line operations into the locked transform must not change their
// sequential semantics: later operations see the lines earlier ones produced.
func TestLockedLineOperationsPreserveBehavior(t *testing.T) {
	tests := []struct {
		name     string
		initial  string
		expected string
		run      func(string) error
	}{
		{
			name:     "edit file insert",
			initial:  "one\nthree\n",
			expected: "one\ntwo\nthree\n",
			run: func(path string) error {
				_, err := EditFile(EditFileOptions{Path: path, Operation: "insert", Line: 2, Content: "two"})
				return err
			},
		},
		{
			name:     "edit file delete",
			initial:  "one\ntwo\nthree\n",
			expected: "one\nthree\n",
			run: func(path string) error {
				_, err := EditFile(EditFileOptions{Path: path, Operation: "delete", Line: 2})
				return err
			},
		},
		{
			name:     "multiple block line modes",
			initial:  "one\nthree\n",
			expected: "zero\none\ntwo\n",
			run: func(path string) error {
				result, err := EditMultipleBlocks(EditMultipleBlocksOptions{Path: path, Edits: []MultiEditOperation{
					{Mode: "insert_before", LineNumber: 1, NewText: "zero"},
					{Mode: "insert_after", LineNumber: 2, NewText: "two"},
					{Mode: "delete_line", LineNumber: 4},
				}})
				if err == nil && result.SuccessfulEdits != 3 {
					return fmt.Errorf("successful edits = %d, want 3", result.SuccessfulEdits)
				}
				return err
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "f.txt")
			if err := os.WriteFile(path, []byte(test.initial), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := test.run(path); err != nil {
				t.Fatal(err)
			}
			content, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(content) != test.expected {
				t.Errorf("file content = %q, want %q", content, test.expected)
			}
		})
	}
}

// An append that takes the lock is still lost if an edit does not: the edit
// read the file before the append landed, so its rename put the old content
// back while both calls reported success. The append is started while the
// edit is between its read and its write; with the lock it waits and lands
// on the edited file, without it it lands first and the edit's rename drops it.
func TestConcurrentAppendAndEditBlockBothLand(t *testing.T) {
	appenders := []struct {
		name   string
		append func(path string) error
	}{
		{
			name: "write file",
			append: func(path string) error {
				_, err := WriteFile(WriteFileOptions{Path: path, Content: "appended\n", Append: true})
				return err
			},
		},
		{
			name: "large write file",
			append: func(path string) error {
				_, err := LargeWriteFile(LargeWriteFileOptions{Path: path, Content: "appended\n", Append: true})
				return err
			},
		},
	}
	for _, appender := range appenders {
		t.Run(appender.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "f.txt")
			if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			// Only the edit's write is held; the append's own temp-file write
			// (LargeWriteFile) must pass straight through.
			appendDone := make(chan error, 1)
			var held atomic.Bool
			previousWriteTempFile := writeTempFile
			writeTempFile = func(f *os.File, data []byte) (int, error) {
				if held.CompareAndSwap(false, true) {
					go func() { appendDone <- appender.append(path) }()
					select {
					case err := <-appendDone:
						appendDone <- err
					case <-time.After(200 * time.Millisecond):
					}
				}
				return previousWriteTempFile(f, data)
			}
			t.Cleanup(func() { writeTempFile = previousWriteTempFile })

			if _, err := EditBlock(EditBlockOptions{Path: path, OldString: "old", NewString: "new"}); err != nil {
				t.Fatalf("EditBlock: %v", err)
			}
			if !held.Load() {
				t.Fatal("the edit never reached its write, so the append was never started")
			}
			if err := <-appendDone; err != nil {
				t.Fatalf("append: %v", err)
			}

			content, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(content) != "new\nappended\n" {
				t.Errorf("file content = %q, want both the edit and the append", content)
			}
		})
	}
}

// An edit that matches nothing must say so and write nothing, and it must
// decide that under the lock, against the content no writer is midway through
// changing. The test holds the lock; an edit that does not wait for it has
// read a file another writer owns. When the lock is released the edit must
// report the miss and leave the bytes and the modification time as they were.
func TestEditBlockNoMatchUnderLockLeavesFileUntouched(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	original := []byte("keep\n")
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	// An old mtime, so any rewrite shows even on a coarse-grained clock.
	oldTime := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	unlock, note := lockAppend(path)
	if note != "" {
		t.Fatalf("test could not take the lock%s", note)
	}
	done := make(chan error, 1)
	go func() {
		_, err := EditBlock(EditBlockOptions{Path: path, OldString: "absent", NewString: "new"})
		done <- err
	}()
	select {
	case err := <-done:
		unlock()
		t.Fatalf("EditBlock returned %v while another holder had the lock; it must wait", err)
	case <-time.After(200 * time.Millisecond):
	}
	unlock()

	var err error
	select {
	case err = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("EditBlock did not return after the lock was released")
	}
	if !errors.Is(err, ErrNoMatch) {
		t.Errorf("EditBlock error = %v, want ErrNoMatch", err)
	}
	content, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(content) != string(original) {
		t.Errorf("file content = %q, want %q unchanged", content, original)
	}
	info, statErr := os.Stat(path)
	if statErr != nil {
		t.Fatal(statErr)
	}
	if !info.ModTime().Equal(oldTime) {
		t.Errorf("mtime = %v, want %v unchanged", info.ModTime(), oldTime)
	}
}
