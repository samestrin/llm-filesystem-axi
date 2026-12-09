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

// The case-only exception must cover only a rename of the source's own name.
// With f and a hard link h, macOS resolves 'H' to h: SameFile is true and no
// entry is spelled 'H', so the first exception let f -> H through, and
// rename(2) between two names of one inode did nothing yet reported success.
// The predicate is pure path logic, so this table runs on any OS.
func TestIsCaseOnlyRename(t *testing.T) {
	cases := []struct {
		src, dst string
		want     bool
	}{
		{"/d/f.txt", "/d/F.txt", true},
		{"/d/f.txt", "/d/H.txt", false},  // another name for the file, not its own
		{"/d/f.txt", "/e/F.txt", false},  // a different directory is a move
		{"/d/f.txt", "/D/F.txt", false},  // so is a case-folded directory
		{"/d/f.txt", "/d/f.txt", false},  // identical: no rename at all
		{"/d/f.txt", "/d/fx.txt", false}, // not the same letters
	}
	for _, tc := range cases {
		if got := isCaseOnlyRename(tc.src, tc.dst); got != tc.want {
			t.Errorf("isCaseOnlyRename(%q, %q) = %v, want %v", tc.src, tc.dst, got, tc.want)
		}
	}
}

// A hard link whose name differs from the source only by case is a second
// name, not a case rename, where the filesystem tells them apart: both entries
// exist, rename(2) between them does nothing, so it is refused. Skipped on a
// case-insensitive filesystem, which cannot hold both names.
func TestMoveFileRefusesACaseVariantHardLink(t *testing.T) {
	d := t.TempDir()
	f, F := filepath.Join(d, "f.txt"), filepath.Join(d, "F.txt")
	if err := os.WriteFile(f, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(f, F); err != nil {
		t.Skip("case-insensitive filesystem or no hard links:", err)
	}
	_, err := MoveFile(MoveFileOptions{Source: f, Destination: F})
	var ue *UsageError
	if !errors.As(err, &ue) {
		t.Fatalf("got %v, want a same-file usage error", err)
	}
	for _, p := range []string{f, F} {
		if b, err := os.ReadFile(p); err != nil || string(b) != "keep me" {
			t.Errorf("%s: %q, %v; want the original bytes", p, b, err)
		}
	}
}
