//go:build !windows

package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 43 T2: syncReplacements ignores a FIFO source, so replacing that FIFO
// with a regular file after the gate let an unconfirmed sync rename over an
// existing destination. The destination must be rechecked after the source is
// opened; an existing destination or an Lstat error fails only that entry.
func TestSyncDirectoriesRechecksDestinationAfterSourceTypeChange(t *testing.T) {
	tests := []struct {
		name       string
		lstatErr   error
		wantReason string
	}{
		{name: "existing destination", wantReason: "--confirm"},
		{name: "Lstat error", lstatErr: errors.New("injected Lstat failure"), wantReason: "injected Lstat failure"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			src := filepath.Join(root, "src")
			dst := filepath.Join(root, "dst")
			if err := os.MkdirAll(src, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(dst, 0o755); err != nil {
				t.Fatal(err)
			}
			source := filepath.Join(src, "pipe")
			destination := filepath.Join(dst, "pipe")
			if err := makeFIFO(source); err != nil {
				t.Skip("mkfifo unavailable:", err)
			}
			if err := os.WriteFile(destination, []byte("keep"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(src, "z.txt"), []byte("z"), 0o644); err != nil {
				t.Fatal(err)
			}

			origGate := syncReplacementGate
			origLstat := syncDestinationLstat
			origOpen := openRegularFile
			var swapErr error
			gateCalls := 0
			sourceOpened := false
			recheckBeforeOpen := false
			syncReplacementGate = func(src, dst string) (int, []string) {
				gateCalls++
				n, sample := origGate(src, dst)
				if err := os.Remove(source); err != nil {
					swapErr = err
				} else if err := os.WriteFile(source, []byte("replacement"), 0o644); err != nil {
					swapErr = err
				}
				return n, sample
			}
			openRegularFile = func(path string) (*os.File, error) {
				if path == source {
					sourceOpened = true
				}
				return origOpen(path)
			}
			syncDestinationLstat = func(path string) (os.FileInfo, error) {
				if path == destination {
					if !sourceOpened {
						recheckBeforeOpen = true
					}
					if test.lstatErr != nil {
						return nil, test.lstatErr
					}
				}
				return origLstat(path)
			}
			t.Cleanup(func() {
				syncReplacementGate = origGate
				syncDestinationLstat = origLstat
				openRegularFile = origOpen
			})

			res := syncWithin(t, SyncDirectoriesOptions{Source: src, Destination: dst})

			if swapErr != nil {
				t.Fatalf("swapping the source after the replacement gate: %v", swapErr)
			}
			if gateCalls != 1 {
				t.Errorf("replacement gate calls = %d, want 1", gateCalls)
			}
			if recheckBeforeOpen {
				t.Error("the destination was rechecked before the source was opened")
			}
			if got, err := os.ReadFile(destination); err != nil || string(got) != "keep" {
				t.Errorf("destination = %q (err %v), want its original bytes", got, err)
			}
			if res.Success || res.Failed != 1 || res.FilesCopied != 1 {
				t.Errorf("success = %v, failed = %d, files_copied = %d; want a one-entry failure with z.txt copied",
					res.Success, res.Failed, res.FilesCopied)
			}
			if len(res.Failures) != 1 || !strings.Contains(res.Failures[0], destination) ||
				!strings.Contains(res.Failures[0], test.wantReason) {
				t.Errorf("failures = %q, want one naming %s and %q", res.Failures, destination, test.wantReason)
			}
			if got, err := os.ReadFile(filepath.Join(dst, "z.txt")); err != nil || string(got) != "z" {
				t.Errorf("z.txt = %q (err %v), want the other entry copied", got, err)
			}
		})
	}
}
