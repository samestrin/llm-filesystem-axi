//go:build windows

package core

func lockAppend(string) (unlock func(), resultNote string) {
	return func() {}, "; append lock not taken: advisory locks are not supported on Windows"
}
