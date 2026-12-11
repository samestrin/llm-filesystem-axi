package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Epic 36 T3 (debt row f3419f8ba8df6b11): two CopyFile failure branches had
// no test. A source link that stats but then fails to resolve must be
// refused, not copied with an empty "followed" field; only a seam can force
// that, because EvalSymlinks runs after a successful Stat.
func TestCopyFileRefusesASourceLinkThatFailsToResolve(t *testing.T) {
	d := t.TempDir()
	f, l, dst := filepath.Join(d, "f.txt"), filepath.Join(d, "l.txt"), filepath.Join(d, "out.txt")
	if err := os.WriteFile(f, []byte("bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f, l); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	resolveErr := errors.New("resolve failed")
	evalSymlinks = func(string) (string, error) { return "", resolveErr }
	t.Cleanup(func() { evalSymlinks = filepath.EvalSymlinks })

	res, err := CopyFile(CopyFileOptions{Source: l, Destination: dst})
	if res != nil || !errors.Is(err, resolveErr) || !strings.Contains(err.Error(), "failed to resolve source link") {
		t.Fatalf("got %+v, %v; want the resolve failure", res, err)
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Errorf("destination exists after a refused copy: %v", err)
	}
}

// A source path under a regular file fails Stat with ENOTDIR, not ENOENT.
// Every Stat failure is "source does not exist", and the cause is kept.
func TestCopyFileReportsANonENOENTStatFailure(t *testing.T) {
	d := t.TempDir()
	f := filepath.Join(d, "f.txt")
	if err := os.WriteFile(f, []byte("bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(d, "out.txt")

	res, err := CopyFile(CopyFileOptions{Source: filepath.Join(f, "under"), Destination: dst})
	if res != nil || err == nil || !strings.HasPrefix(err.Error(), "source does not exist: ") {
		t.Fatalf("got %+v, %v; want a source-does-not-exist error", res, err)
	}
	if !errors.Is(err, syscall.ENOTDIR) {
		t.Errorf("error %v does not carry ENOTDIR", err)
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Errorf("destination exists after a refused copy: %v", err)
	}
}
