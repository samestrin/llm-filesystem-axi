package core

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Epic 48 fix F1: every recursive delete walked the tree first, and the walk
// deduplicated each path by scanning the list built so far. A flat directory
// of 50,000 files took about 7s of comparisons before anything was deleted
// (about 28s under -race), on the path every clean delete takes.
//
// The limit is a growth rate, not a number of seconds: removing the files took
// 4s by itself on a macOS runner, so a fixed bound failed there at random.
// Fifty times the files cost about 50 times as much of our own time; with the
// list scan they cost over 2,000 times as much. The limit sits between the
// two, and since a stall on a busy machine can inflate one measurement, only a
// rate over the limit in every attempt is a failure.
func TestDeleteFileRecursiveOverLargeTreeFinishesInLinearTime(t *testing.T) {
	const (
		files    = 50000
		growth   = 50
		maxRatio = 10 * growth
		attempts = 3
	)
	for attempt := 1; ; attempt++ {
		small := timeRecursiveDelete(t, files/growth)
		large := timeRecursiveDelete(t, files)
		ratio := float64(large) / float64(small)
		t.Logf("attempt %d: %d files in %v, %d files in %v: ratio %.1f", attempt, files/growth, small, files, large, ratio)
		if ratio <= maxRatio {
			return
		}
		if attempt == attempts {
			t.Fatalf("%d times the files took %.1f times as long in %d attempts, want at most %d", growth, ratio, attempts, maxRatio)
		}
	}
}

// timeRecursiveDelete deletes a real flat directory of n files and returns the
// time DeleteFile spent outside the disk calls, which vary by machine and
// would hide the cost of its own bookkeeping. The walk is read in full first
// and then replayed, so the callback is timed and the reads are not.
func timeRecursiveDelete(t *testing.T, n int) time.Duration {
	t.Helper()
	root := filepath.Join(t.TempDir(), "big")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("f%06d", i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	type visit struct {
		path  string
		entry fs.DirEntry
		err   error
	}
	var disk time.Duration
	visited := 0
	originalWalkDir, originalRemoveAll := walkDir, removeAll
	defer func() { walkDir, removeAll = originalWalkDir, originalRemoveAll }()
	walkDir = func(root string, fn fs.WalkDirFunc) error {
		start := time.Now()
		var visits []visit
		err := originalWalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			visits = append(visits, visit{path, entry, err})
			return nil
		})
		disk += time.Since(start)
		visited += len(visits)
		for _, v := range visits {
			if err := fn(v.path, v.entry, v.err); err != nil {
				t.Errorf("walk callback returned %v, which the replay cannot honor", err)
			}
		}
		return err
	}
	removeAll = func(path string) error {
		start := time.Now()
		defer func() { disk += time.Since(start) }()
		return originalRemoveAll(path)
	}

	start := time.Now()
	result, err := DeleteFile(DeleteFileOptions{Path: root, Recursive: true})
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if !result.Success {
		t.Errorf("success = false for a clean delete")
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatalf("deleted root still exists or cannot be checked: %v", err)
	}
	// Without the walk there is nothing to time, and the ratio means nothing.
	if visited != n+1 {
		t.Fatalf("the delete walked %d paths, want the root and %d files", visited, n)
	}
	return elapsed - disk
}

// Epic 48 fix F1: a failed delete over a large tree must build its report in
// linear time too. Every removed path was checked against every uninspected
// directory, and the error text joined every path, so a failure with 50,000
// of each took seconds and printed megabytes. The structured fields keep
// every path; the message gives counts and a bounded sample.
func TestRemoveDirectoryTrackedReportsLargeFailureInLinearTime(t *testing.T) {
	const n = 50000
	root := filepath.Join(t.TempDir(), "dd")
	dirs, files := make([]string, n), make([]string, n)
	denied := make([]error, n)
	for i := range dirs {
		dirs[i] = filepath.Join(root, fmt.Sprintf("d%06d", i))
		files[i] = filepath.Join(root, fmt.Sprintf("f%06d", i))
		denied[i] = &fs.PathError{Op: "open", Path: dirs[i], Err: fs.ErrPermission}
	}
	dir := func(i int) string { return dirs[i] }
	file := func(i int) string { return files[i] }
	originalWalkDir := walkDir
	walkCalls := 0
	walkDir = func(_ string, fn fs.WalkDirFunc) error {
		walkCalls++
		fn(root, nil, nil)
		for i := 0; i < n; i++ {
			fn(dir(i), nil, nil)
			fn(dir(i), nil, denied[i])
			if walkCalls == 1 {
				fn(file(i), nil, nil)
			}
		}
		return nil
	}
	originalRemoveAll := removeAll
	removeAll = func(string) error {
		return &fs.PathError{Op: "unlinkat", Path: dir(0), Err: fs.ErrPermission}
	}
	t.Cleanup(func() {
		walkDir = originalWalkDir
		removeAll = originalRemoveAll
	})

	start := time.Now()
	err := removeDirectoryTracked(root)
	elapsed := time.Since(start)
	var partial *PartialDeleteError
	if !errors.As(err, &partial) {
		t.Fatalf("error = %v, want a PartialDeleteError", err)
	}
	t.Logf("reported a %d-path failure in %v", 2*n, elapsed)
	if bound := 5 * time.Second; elapsed > bound {
		t.Errorf("reporting a %d-path failure took %v, want under %v", 2*n, elapsed, bound)
	}
	if len(partial.Removed) != n || partial.Removed[0] != file(0) || partial.Removed[n-1] != file(n-1) {
		t.Errorf("removed has %d paths, want the %d files", len(partial.Removed), n)
	}
	if len(partial.Remaining) != n+1 || partial.Remaining[0] != root {
		t.Errorf("remaining has %d paths, want the root and %d directories", len(partial.Remaining), n)
	}
	if len(partial.Uninspected) != n || partial.Uninspected[0] != dir(0) {
		t.Errorf("uninspected has %d paths, want the %d directories", len(partial.Uninspected), n)
	}
	fields := partial.DiagnosticFields()
	for key, want := range map[string]int{"removed": n, "remaining": n + 1, "uninspected": n} {
		if got := len(fields[key].([]string)); got != want {
			t.Errorf("structured %s has %d paths, want all %d", key, got, want)
		}
	}

	msg := err.Error()
	if len(msg) > 8192 {
		t.Errorf("error message is %d bytes, want a bounded summary", len(msg))
	}
	for _, part := range []string{
		fmt.Sprintf("removed (%d)", n), fmt.Sprintf("remaining (%d)", n+1), fmt.Sprintf("uninspected (%d)", n),
		file(0), dir(0),
	} {
		if !strings.Contains(msg, part) {
			t.Errorf("error message does not contain %q", part)
		}
	}
	if strings.Contains(msg, file(n-1)) {
		t.Errorf("error message lists every removed path instead of a sample")
	}
}
