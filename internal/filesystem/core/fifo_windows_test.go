//go:build windows

package core

import "errors"

// makeFIFO has no Windows equivalent in the syscall package. A test that needs
// a named pipe treats a non-nil result as "unavailable" and skips.
func makeFIFO(path string) error {
	return errors.New("mkfifo is unavailable on Windows")
}
