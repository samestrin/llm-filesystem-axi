//go:build !windows

package core

import "syscall"

// makeFIFO creates a named pipe. It is the fixture behind the non-regular-file
// tests: opening a FIFO for read blocks os.Open until a writer connects, so
// without the guard in the two searches the test hangs instead of failing.
// syscall.Mkfifo exists only on non-Windows platforms; the Windows stub returns
// an error so the test skips.
func makeFIFO(path string) error {
	return syscall.Mkfifo(path, 0o600)
}
