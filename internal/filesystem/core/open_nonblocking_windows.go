//go:build windows

package core

import "os"

func openNonBlocking(path string) (*os.File, error) {
	return os.Open(path)
}

func openWriteNonBlocking(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY, 0)
}
