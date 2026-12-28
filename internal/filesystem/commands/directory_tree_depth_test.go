package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A per-node marker that the default children projection drops would still
// leave a cut directory looking empty. Both formats must also give the exact
// depth and count, while a shallow tree stays free of all three markers.
func TestGetDirectoryTreeReportsDepthLimitInDefaultViews(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "a", "b", "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	args := []string{"get-directory-tree", "--path", root, "--depth", "2"}
	wantHelp := "1 directories at --depth 2 were not expanded: raise --depth"

	toon, _, code := runCLI(t, args...)
	if code != 0 && code != -1 {
		t.Fatalf("TOON exit = %d\n%s", code, toon)
	}
	if !hasTOONLine(toon, "depth_limited: 1") {
		t.Errorf("TOON lacks depth_limited: 1:\n%s", toon)
	}
	if !strings.Contains(toon, "truncated: true") {
		t.Errorf("default TOON children projection dropped truncated:\n%s", toon)
	}
	if !strings.Contains(toon, wantHelp) {
		t.Errorf("TOON lacks depth help %q:\n%s", wantHelp, toon)
	}

	text, _, code := runCLI(t, append(args, "--format", "text")...)
	if code != 0 && code != -1 {
		t.Fatalf("text exit = %d\n%s", code, text)
	}
	if !strings.Contains(text, wantHelp) {
		t.Errorf("text lacks depth help %q:\n%s", wantHelp, text)
	}

	shallowArgs := []string{"get-directory-tree", "--path", root, "--depth", "3"}
	shallowTOON, _, _ := runCLI(t, shallowArgs...)
	if hasTOONField(shallowTOON, "depth_limited") || strings.Contains(shallowTOON, "truncated: true") || strings.Contains(shallowTOON, "were not expanded") {
		t.Errorf("uncut TOON tree carries a depth marker:\n%s", shallowTOON)
	}
	shallowText, _, _ := runCLI(t, append(shallowArgs, "--format", "text")...)
	if strings.Contains(shallowText, "were not expanded") {
		t.Errorf("uncut text tree carries depth help:\n%s", shallowText)
	}
}
