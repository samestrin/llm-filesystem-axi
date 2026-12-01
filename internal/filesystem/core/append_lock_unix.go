//go:build !windows

package core

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

func lockAppend(path string) (unlock func(), resultNote string) {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return func() {}, fmt.Sprintf("; append lock not taken: %v", err)
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		_ = dir.Close()
		return func() {}, fmt.Sprintf("; append lock not taken: %v", err)
	}
	// The parent directory has a stable inode when the target is atomically
	// replaced; locking the target would let the next writer lock the new inode.
	return func() {
		_ = syscall.Flock(int(dir.Fd()), syscall.LOCK_UN)
		_ = dir.Close()
	}, ""
}
