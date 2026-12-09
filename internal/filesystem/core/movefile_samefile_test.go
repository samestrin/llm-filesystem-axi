package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 33 T1: MoveFile onto the same file — the same name, or a hard link to
// it — renamed nothing and reported "Move completed successfully". The check
// lives in MoveFile, not only in the CLI, so batch-file-operations' move is
// refused too. A usage error, so the CLI exits 2.
func TestMoveFileRefusesTheSameFile(t *testing.T) {
	d := t.TempDir()
	f, h := filepath.Join(d, "f.txt"), filepath.Join(d, "h.txt")
	if err := os.WriteFile(f, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(f, h); err != nil {
		t.Skip("hard links unavailable:", err)
	}

	for _, dst := range []string{f, h} {
		_, err := MoveFile(MoveFileOptions{Source: f, Destination: dst})
		var ue *UsageError
		if !errors.As(err, &ue) {
			t.Fatalf("move to %s: got %v, want a usage error", dst, err)
		}
		if !strings.Contains(err.Error(), "are the same file") || !strings.Contains(err.Error(), "nothing was moved") {
			t.Errorf("message %q does not say they are the same file and nothing was moved", err)
		}
		if ue.Hint != "" {
			t.Errorf("hint %q offered for a request no flag can fix", ue.Hint)
		}
	}
	for _, p := range []string{f, h} {
		if b, err := os.ReadFile(p); err != nil || string(b) != "keep me" {
			t.Errorf("%s: %q, %v; want the original bytes", p, b, err)
		}
	}
}

// A missing source named as its own destination is still a missing source:
// nothing exists to be "the same file", and saying so would hide the typo.
func TestMoveFileMissingSourceOntoItselfSaysMissing(t *testing.T) {
	p := filepath.Join(t.TempDir(), "gone.txt")
	_, err := MoveFile(MoveFileOptions{Source: p, Destination: p})
	if err == nil || !strings.Contains(err.Error(), "source does not exist") {
		t.Errorf("got %v, want source does not exist", err)
	}
}

// Renaming a.txt to A.txt changes only its case. On a case-insensitive
// filesystem (macOS by default) the two names stat as the same file, yet it is
// one entry being renamed, not a second name for it, so it must still move.
// On a case-sensitive filesystem this is an ordinary rename.
func TestMoveFileCaseOnlyRenameStillMoves(t *testing.T) {
	d := t.TempDir()
	src, dst := filepath.Join(d, "f.txt"), filepath.Join(d, "F.txt")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := MoveFile(MoveFileOptions{Source: src, Destination: dst}); err != nil {
		t.Fatalf("case-only rename refused: %v", err)
	}
	entries, err := os.ReadDir(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "F.txt" {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("directory holds %v, want only F.txt", names)
	}
}
