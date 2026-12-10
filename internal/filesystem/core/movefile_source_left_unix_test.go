//go:build !windows

package core

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// forceCopyFallback makes every rename fail as a cross-filesystem one does, so
// MoveFile takes its copy-then-remove path without a second mount.
func forceCopyFallback(t *testing.T) {
	t.Helper()
	orig := renamePath
	renamePath = func(string, string) error { return syscall.EXDEV }
	t.Cleanup(func() { renamePath = orig })
}

// readOnlyDir makes dir unwritable for the rest of the test, so nothing in it
// can be removed, and restores it so t.TempDir can clean up.
func readOnlyDir(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
}

// Epic 36 T1 (debt ca242a77e1611937, HIGH): the cross-filesystem fallback
// dropped the error from removing the source, so a source in a read-only
// directory was copied, left in place, and reported "Move completed
// successfully". The caller believed the file moved when two copies existed.
// The move must fail, say the copy is complete and the source is still there,
// and keep both: deleting the copy is not this call's decision.
func TestMoveFileFallbackThatCannotRemoveTheSourceFails(t *testing.T) {
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "a.txt")
	want := []byte("the only copy of this data")
	if err := os.WriteFile(src, want, 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "a.txt")
	readOnlyDir(t, srcDir)
	forceCopyFallback(t)

	result, err := MoveFile(MoveFileOptions{Source: src, Destination: dst})
	if err == nil {
		t.Fatalf("MoveFile succeeded (%q) with the source still in place", result.Message)
	}
	var usage *UsageError
	if errors.As(err, &usage) {
		t.Errorf("error is a usage error (exit 2); the move was attempted and must exit 1: %v", err)
	}
	msg := err.Error()
	for _, part := range []string{dst + " holds a complete copy", "source is still in place at " + src, "permission denied"} {
		if !strings.Contains(msg, part) {
			t.Errorf("error %q does not say %q", msg, part)
		}
	}
	for _, p := range []string{src, dst} {
		got, err := os.ReadFile(p)
		if err != nil {
			t.Errorf("%s: %v", p, err)
		} else if !bytes.Equal(got, want) {
			t.Errorf("%s holds %q, want %q", p, got, want)
		}
	}
}

// Epic 36 T1: the directory branch dropped the RemoveAll error the same way.
// RemoveAll empties what it can before it fails on the source itself, so the
// message cannot promise the source tree is intact; it says what remains is
// still there, and the copy at the destination is complete.
func TestMoveFileFallbackThatCannotRemoveASourceDirectoryFails(t *testing.T) {
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "tree")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	want := []byte("alpha")
	if err := os.WriteFile(filepath.Join(src, "a.txt"), want, 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "tree")
	readOnlyDir(t, srcDir)
	forceCopyFallback(t)

	result, err := MoveFile(MoveFileOptions{Source: src, Destination: dst})
	if err == nil {
		t.Fatalf("MoveFile succeeded (%q) with the source directory still in place", result.Message)
	}
	msg := err.Error()
	for _, part := range []string{dst + " holds a complete copy", "still at " + src} {
		if !strings.Contains(msg, part) {
			t.Errorf("error %q does not say %q", msg, part)
		}
	}
	if _, err := os.Stat(src); err != nil {
		t.Errorf("source directory gone: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dst, "a.txt")); err != nil || !bytes.Equal(got, want) {
		t.Errorf("destination copy = %q (err %v), want %q", got, err, want)
	}
}

// Epic 36 T1: checking the remove must not turn an ordinary fallback move into
// a failure. A source that is removed cleanly still reports today's success.
func TestMoveFileFallbackThatRemovesTheSourceStillSucceeds(t *testing.T) {
	for _, dir := range []bool{false, true} {
		srcDir := t.TempDir()
		src := filepath.Join(srcDir, "a")
		want := []byte("moved bytes")
		check := src
		if dir {
			if err := os.Mkdir(src, 0o755); err != nil {
				t.Fatal(err)
			}
			check = filepath.Join(src, "f.txt")
		}
		if err := os.WriteFile(check, want, 0o644); err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(t.TempDir(), "a")
		forceCopyFallback(t)

		result, err := MoveFile(MoveFileOptions{Source: src, Destination: dst})
		if err != nil {
			t.Fatalf("dir=%v: MoveFile: %v", dir, err)
		}
		if !result.Success || result.Message != "Move completed successfully" {
			t.Errorf("dir=%v: result = success %v message %q, want today's success", dir, result.Success, result.Message)
		}
		if _, err := os.Lstat(src); !os.IsNotExist(err) {
			t.Errorf("dir=%v: source still present (lstat err = %v)", dir, err)
		}
		got := filepath.Join(dst, strings.TrimPrefix(check, src))
		if b, err := os.ReadFile(got); err != nil || !bytes.Equal(b, want) {
			t.Errorf("dir=%v: destination = %q (err %v), want %q", dir, b, err, want)
		}
	}
}
