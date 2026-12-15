package core

import (
	"os"
	"path/filepath"
	"testing"
)

// checkTreeRegular and checkTreeLinks are pre-checks: a root they cannot
// resolve is left for the operation itself to report, with its own error
// naming the path. If checkTreeRegular returned the EvalSymlinks error
// instead, a copy of a missing or dangling source would surface that raw
// error in place of the operation's, and the two pre-checks would disagree
// on the same root. No other test reached this branch, so returning err
// there stayed green.
func TestTreeChecksLeaveAnUnresolvableRootToTheOperation(t *testing.T) {
	dir := t.TempDir()
	dangling := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "no-such-target"), dangling); err != nil {
		t.Skipf("cannot create a symlink here: %v", err)
	}
	roots := map[string]string{
		"dangling symlink": dangling,
		"missing path":     filepath.Join(dir, "no-such-dir"),
	}
	for name, root := range roots {
		t.Run(name, func(t *testing.T) {
			if _, err := filepath.EvalSymlinks(root); err == nil {
				t.Fatalf("setup: %s resolves; the test needs a root that does not", root)
			}
			if err := checkTreeRegular(root); err != nil {
				t.Errorf("checkTreeRegular(%s) = %v, want nil", root, err)
			}
			if err := checkTreeLinks(root, []string{dir}); err != nil {
				t.Errorf("checkTreeLinks(%s) = %v, want nil", root, err)
			}
		})
	}
}
