package core

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

type editSymlinkSwapRun struct {
	name string
	run  func(path string, allowedDirs []string) (target string, symlink bool, err error)
}

func editSymlinkSwapRuns() []editSymlinkSwapRun {
	return []editSymlinkSwapRun{
		{"edit-block", func(p string, allowed []string) (string, bool, error) {
			res, err := EditBlock(EditBlockOptions{Path: p, OldString: "alpha", NewString: "ALPHA", AllowedDirs: allowed})
			if err != nil {
				return "", false, err
			}
			return res.TargetWritten, res.Symlink, nil
		}},
		{"edit-blocks", func(p string, allowed []string) (string, bool, error) {
			res, err := EditBlocks(EditBlocksOptions{Path: p, Edits: []EditPair{{OldString: "alpha", NewString: "ALPHA"}}, AllowedDirs: allowed})
			if err != nil {
				return "", false, err
			}
			return res.TargetWritten, res.Symlink, nil
		}},
		{"safe-edit", func(p string, allowed []string) (string, bool, error) {
			res, err := SafeEdit(SafeEditOptions{Path: p, OldString: "alpha", NewString: "ALPHA", AllowedDirs: allowed})
			if err != nil {
				return "", false, err
			}
			return res.TargetWritten, res.Symlink, nil
		}},
		{"edit-file", func(p string, allowed []string) (string, bool, error) {
			res, err := EditFile(EditFileOptions{Path: p, Operation: "replace", Line: 1, Content: "ALPHA", AllowedDirs: allowed})
			if err != nil {
				return "", false, err
			}
			return res.TargetWritten, res.Symlink, nil
		}},
		{"edit-multiple-blocks", func(p string, allowed []string) (string, bool, error) {
			res, err := EditMultipleBlocks(EditMultipleBlocksOptions{Path: p, Edits: []MultiEditOperation{{OldText: "alpha", NewText: "ALPHA"}}, AllowedDirs: allowed})
			if err != nil {
				return "", false, err
			}
			return res.TargetWritten, res.Symlink, nil
		}},
		{"search-and-replace", func(p string, allowed []string) (string, bool, error) {
			res, err := SearchAndReplace(SearchReplaceOptions{Path: p, Pattern: "alpha", Replacement: "ALPHA", AllowedDirs: allowed})
			if err != nil {
				return "", false, err
			}
			if len(res.Results) == 1 {
				return res.Results[0].TargetWritten, res.Results[0].Symlink, nil
			}
			if len(res.Skipped) == 1 {
				return "", false, fmt.Errorf("edit skipped: %s", res.Skipped[0].Reason)
			}
			return "", false, fmt.Errorf("got %d results and %d skipped files, want one outcome", len(res.Results), len(res.Skipped))
		}},
	}
}

func swapLinkAtEditLock(t *testing.T, link, newTarget string) *error {
	t.Helper()
	previous := editLockTaken
	var swapErr error
	editLockTaken = func() {
		if err := os.Remove(link); err != nil {
			swapErr = err
			return
		}
		swapErr = os.Symlink(newTarget, link)
	}
	t.Cleanup(func() { editLockTaken = previous })
	return &swapErr
}

func assertEditSwapOutcome(t *testing.T, first, second, reported string, symlink, secondAllowed bool, err error) {
	t.Helper()
	resolvedFirst, firstResolveErr := filepath.EvalSymlinks(first)
	resolvedSecond, secondResolveErr := filepath.EvalSymlinks(second)
	if firstResolveErr != nil || secondResolveErr != nil {
		t.Fatalf("resolve targets: first: %v; second: %v", firstResolveErr, secondResolveErr)
	}
	first, second = resolvedFirst, resolvedSecond
	const original = "alpha\nbeta\n"
	const changed = "ALPHA\nbeta\n"
	firstContent, firstErr := os.ReadFile(first)
	secondContent, secondErr := os.ReadFile(second)
	if firstErr != nil || secondErr != nil {
		t.Fatalf("read targets after edit: first: %v; second: %v", firstErr, secondErr)
	}
	if err != nil {
		if string(firstContent) != original || string(secondContent) != original {
			t.Errorf("a refused edit changed a target: first=%q second=%q", firstContent, secondContent)
		}
		return
	}
	if !symlink {
		t.Error("a successful edit through a link did not report symlink=true")
	}
	if reported != first && reported != second {
		t.Fatalf("target_written=%q, want either resolved target %q or %q", reported, first, second)
	}
	if reported == second && !secondAllowed {
		t.Errorf("the edit wrote outside the allowed directories and reported %q", second)
	}
	wantFirst, wantSecond := original, original
	if reported == first {
		wantFirst = changed
	} else {
		wantSecond = changed
	}
	if string(firstContent) != wantFirst || string(secondContent) != wantSecond {
		t.Errorf("target_written=%q does not identify the changed file: first=%q second=%q", reported, firstContent, secondContent)
	}
}

// Epic 45 T1: the target was resolved for target_written, then resolved again
// for the write. Retargeting the link between those operations changed the new
// target while naming the old one. A successful result must name the file whose
// bytes changed; refusing the swapped edit is also valid, but then neither file
// may change.
func TestEditLinkSwapKeepsTargetWrittenAndFileChangedInAgreement(t *testing.T) {
	for _, e := range editSymlinkSwapRuns() {
		t.Run(e.name, func(t *testing.T) {
			dir := t.TempDir()
			first := filepath.Join(dir, "first.txt")
			second := filepath.Join(dir, "second.txt")
			link := filepath.Join(dir, "link.txt")
			for _, path := range []string{first, second} {
				if err := os.WriteFile(path, []byte("alpha\nbeta\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(first, link); err != nil {
				t.Skip("symlinks unavailable:", err)
			}
			swapErr := swapLinkAtEditLock(t, link, second)

			reported, symlink, err := e.run(link, nil)
			if *swapErr != nil {
				t.Fatalf("swap link: %v", *swapErr)
			}
			assertEditSwapOutcome(t, first, second, reported, symlink, true, err)
		})
	}
}

// The allowed-directories check used the first resolution too, so a link first
// aimed inside and then outside could write outside. The check and the write
// must use one resolved target; a refusal is valid only while both targets stay
// byte-identical.
func TestEditLinkSwapCannotEscapeAllowedDirectories(t *testing.T) {
	for _, e := range editSymlinkSwapRuns() {
		t.Run(e.name, func(t *testing.T) {
			allowed := t.TempDir()
			first := filepath.Join(allowed, "first.txt")
			second := filepath.Join(t.TempDir(), "outside.txt")
			link := filepath.Join(allowed, "link.txt")
			for _, path := range []string{first, second} {
				if err := os.WriteFile(path, []byte("alpha\nbeta\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(first, link); err != nil {
				t.Skip("symlinks unavailable:", err)
			}
			swapErr := swapLinkAtEditLock(t, link, second)

			reported, symlink, err := e.run(link, []string{allowed})
			if *swapErr != nil {
				t.Fatalf("swap link: %v", *swapErr)
			}
			assertEditSwapOutcome(t, first, second, reported, symlink, false, err)
		})
	}
}
