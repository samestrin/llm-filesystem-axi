package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 33 T2: CopyFile onto the same file — the same name, a hard link to it,
// or the target of a symlink source — wrote the bytes back over themselves
// and reported "Copy completed successfully". Onto a hard link it was worse
// than nothing: the temp-file rename gave that name a new inode, silently
// splitting the link. The check lives in CopyFile, not only in the CLI, so
// batch-file-operations' copy is refused too. A usage error, so exit 2.
func TestCopyFileRefusesTheSameFile(t *testing.T) {
	d := t.TempDir()
	f, h, l := filepath.Join(d, "f.txt"), filepath.Join(d, "h.txt"), filepath.Join(d, "l.txt")
	if err := os.WriteFile(f, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(f, h); err != nil {
		t.Skip("hard links unavailable:", err)
	}
	if err := os.Symlink(f, l); err != nil {
		t.Skip("symlinks unavailable:", err)
	}

	for _, tc := range []struct{ src, dst string }{{f, f}, {f, h}, {h, f}, {l, f}} {
		_, err := CopyFile(CopyFileOptions{Source: tc.src, Destination: tc.dst})
		var ue *UsageError
		if !errors.As(err, &ue) {
			t.Fatalf("copy %s to %s: got %v, want a usage error", tc.src, tc.dst, err)
		}
		if !strings.Contains(err.Error(), "are the same file") || !strings.Contains(err.Error(), "nothing was copied") {
			t.Errorf("message %q does not say they are the same file and nothing was copied", err)
		}
		if ue.Hint != "" {
			t.Errorf("hint %q offered for a request no flag can fix", ue.Hint)
		}
	}
	fi, _ := os.Stat(f)
	hi, _ := os.Stat(h)
	if !os.SameFile(fi, hi) {
		t.Error("f.txt and h.txt are no longer one file: the hard link was split")
	}
	for _, p := range []string{f, h} {
		if b, err := os.ReadFile(p); err != nil || string(b) != "keep me" {
			t.Errorf("%s: %q, %v; want the original bytes", p, b, err)
		}
	}
	entries, _ := os.ReadDir(d)
	if len(entries) != 3 {
		t.Errorf("%d entries in the directory, want 3: a temp file was left behind", len(entries))
	}
}

// A copy reads through a symlink source, but the destination is not followed:
// a symlink at the destination is its own entry and is replaced by a regular
// file holding the source's bytes, as it always was.
func TestCopyFileOntoASymlinkToTheSourceReplacesTheLink(t *testing.T) {
	d := t.TempDir()
	f, l := filepath.Join(d, "f.txt"), filepath.Join(d, "l.txt")
	if err := os.WriteFile(f, []byte("bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f, l); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	if _, err := CopyFile(CopyFileOptions{Source: f, Destination: l}); err != nil {
		t.Fatalf("copy onto a symlink refused: %v", err)
	}
	info, err := os.Lstat(l)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("destination is %v, %v; want a regular file", info, err)
	}
	if b, _ := os.ReadFile(l); string(b) != "bytes" {
		t.Errorf("destination holds %q, want the source's bytes", b)
	}
}

// A directory source onto itself is CheckNotIntoItself's case, and keeps its
// message: the same-file check leaves directories alone.
func TestCopyFileDirectoryOntoItselfKeepsItsMessage(t *testing.T) {
	d := t.TempDir()
	_, err := CopyFile(CopyFileOptions{Source: d, Destination: d})
	if err == nil || !strings.Contains(err.Error(), "a directory cannot be copied into itself") {
		t.Errorf("got %v, want the into-itself refusal", err)
	}
}

// A missing source named as its own destination is still a missing source.
func TestCopyFileMissingSourceOntoItselfSaysMissing(t *testing.T) {
	p := filepath.Join(t.TempDir(), "gone.txt")
	_, err := CopyFile(CopyFileOptions{Source: p, Destination: p})
	if err == nil || !strings.Contains(err.Error(), "source does not exist") {
		t.Errorf("got %v, want source does not exist", err)
	}
}
