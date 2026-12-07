package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	goaxi "github.com/samestrin/go-axi"
)

// Epic 27 T2. A walk whose root could not be opened for lack of permission
// failed with "Check the flags and what they mean: ... --help" — pointing the
// caller at flags that were fine, while the real cause, the root's permissions,
// went unnamed. The help line must name permissions and the root's path.
func TestWalkOnUnreadableRootHintsAtPermissions(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root; permission bits would not be enforced")
	}
	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Skip("cannot remove permissions")
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	for _, args := range walkRootArgs(locked) {
		t.Run(args[0], func(t *testing.T) {
			out, _, code := runCLI(t, args...)
			if code != int(goaxi.ExitError) {
				t.Fatalf("exit = %d, want ExitError (%d)\n%s", code, goaxi.ExitError, out)
			}
			if !helpNames(out, "permission") || !helpNames(out, locked) {
				t.Errorf("help line does not name permissions and %s:\n%s", locked, tail(out, 2))
			}
			if helpNames(out, "--help") {
				t.Errorf("help line still points at the flags:\n%s", tail(out, 2))
			}
		})
	}
}

// The other branches are unchanged: a root that does not exist still gets the
// list-directory step for its parent, not the permission hint.
func TestWalkOnMissingRootKeepsListParentHint(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "nope")

	for _, args := range walkRootArgs(missing) {
		t.Run(args[0], func(t *testing.T) {
			out, _, code := runCLI(t, args...)
			if code != int(goaxi.ExitError) {
				t.Fatalf("exit = %d, want ExitError (%d)\n%s", code, goaxi.ExitError, out)
			}
			if !helpNames(out, "llm-filesystem list-directory --path "+dir) {
				t.Errorf("help line is not the list-directory step for %s:\n%s", dir, tail(out, 2))
			}
			if strings.Contains(strings.ToLower(tail(out, 2)), "permission") {
				t.Errorf("missing root got a permission hint:\n%s", tail(out, 2))
			}
		})
	}
}

func walkRootArgs(root string) [][]string {
	return [][]string{
		{"get-disk-usage", "--path", root},
		{"find-large-files", "--path", root, "--min-size", "1"},
		{"get-directory-tree", "--path", root},
	}
}
