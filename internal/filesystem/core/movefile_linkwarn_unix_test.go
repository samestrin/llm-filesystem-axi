//go:build !windows

package core

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// linkWarnTree makes dir/real holding target.txt and a relative link
// real/link -> target.txt, plus dir/alias, a link to real. It returns dir.
func linkWarnTree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "real", "target.txt"), []byte("target bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target.txt", filepath.Join(dir, "real", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(dir, "alias")); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Epic 40 T2: the warning compared the lexical parent directories, so moving
// real/link to alias/renamed, where alias is a link to real, warned that the
// relative link might break though it stays in the same real directory and
// still resolves. The resolved directories are compared.
func TestMoveFileLinkIntoAnAliasOfItsOwnDirectoryDoesNotWarn(t *testing.T) {
	dir := linkWarnTree(t)
	dst := filepath.Join(dir, "alias", "renamed")

	result, err := MoveFile(MoveFileOptions{Source: filepath.Join(dir, "real", "link"), Destination: dst})
	if err != nil {
		t.Fatalf("MoveFile: %v", err)
	}
	if !result.Symlink || result.RelativeTargetMayBreak {
		t.Errorf("symlink %v may_break %v, want true false", result.Symlink, result.RelativeTargetMayBreak)
	}
	// The premise of no warning: the moved link still resolves.
	if got, err := os.ReadFile(filepath.Join(dir, "real", "renamed")); err != nil || string(got) != "target bytes" {
		t.Errorf("moved link reads %q (err %v), want the target's bytes", got, err)
	}
}

// Epic 40 T2: comparing resolved directories must not hide a real change. A
// relative link moved to a genuinely different directory still warns.
func TestMoveFileLinkIntoADifferentDirectoryStillWarns(t *testing.T) {
	dir := linkWarnTree(t)
	dst := filepath.Join(dir, "other", "renamed")

	result, err := MoveFile(MoveFileOptions{Source: filepath.Join(dir, "real", "link"), Destination: dst})
	if err != nil {
		t.Fatalf("MoveFile: %v", err)
	}
	if !result.Symlink || !result.RelativeTargetMayBreak {
		t.Errorf("symlink %v may_break %v, want true true", result.Symlink, result.RelativeTargetMayBreak)
	}
	// The premise of the warning: the moved link no longer resolves.
	if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stat through moved link: err = %v, want not-exist", err)
	}
}

// Epic 40 T2: an absolute link target means the same thing from any
// directory, so moving such a link anywhere never warns.
func TestMoveFileLinkWithAnAbsoluteTargetNeverWarns(t *testing.T) {
	dir := linkWarnTree(t)
	src := filepath.Join(dir, "real", "abs")
	if err := os.Symlink(filepath.Join(dir, "real", "target.txt"), src); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "other", "renamed")

	result, err := MoveFile(MoveFileOptions{Source: src, Destination: dst})
	if err != nil {
		t.Fatalf("MoveFile: %v", err)
	}
	if !result.Symlink || result.RelativeTargetMayBreak {
		t.Errorf("symlink %v may_break %v, want true false", result.Symlink, result.RelativeTargetMayBreak)
	}
}

// Epic 40 T2: when a directory cannot be resolved the comparison falls back
// to the lexical path rather than guessing, so the alias move warns again:
// a warning that may be needless beats silence that may be wrong.
func TestMoveFileLinkWarningFallsBackToTheLexicalDirectory(t *testing.T) {
	dir := linkWarnTree(t)
	orig := evalSymlinks
	evalSymlinks = func(string) (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { evalSymlinks = orig })

	result, err := MoveFile(MoveFileOptions{Source: filepath.Join(dir, "real", "link"), Destination: filepath.Join(dir, "alias", "renamed")})
	if err != nil {
		t.Fatalf("MoveFile: %v", err)
	}
	if !result.RelativeTargetMayBreak {
		t.Errorf("may_break = false, want true when neither directory resolves")
	}
}
