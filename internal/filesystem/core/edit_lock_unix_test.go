//go:build !windows

package core

import (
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
