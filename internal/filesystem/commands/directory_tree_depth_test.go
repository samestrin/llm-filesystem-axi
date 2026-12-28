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
	// Nested children use TOON's compact table form, so the marker is a column
	// and its value is the last field in b's row rather than "truncated: true".
	truncatedRow := false
	for _, line := range strings.Split(toon, "\n") {
		if strings.Contains(line, ",b,") && strings.HasSuffix(strings.TrimSpace(line), ",true") {
			truncatedRow = true
		}
	}
	if !strings.Contains(toon, "children[1]{is_dir,name,size,truncated}:") || !truncatedRow {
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
	if hasTOONField(shallowTOON, "depth_limited") || strings.Contains(shallowTOON, "{is_dir,name,size,truncated}") || strings.Contains(shallowTOON, "were not expanded") {
		t.Errorf("uncut TOON tree carries a depth marker:\n%s", shallowTOON)
	}
	shallowText, _, _ := runCLI(t, append(shallowArgs, "--format", "text")...)
	if strings.Contains(shallowText, "were not expanded") {
		t.Errorf("uncut text tree carries depth help:\n%s", shallowText)
	}

	// Explicit zero selects the core's default depth. Naming zero in the help
	// would send the caller to raise a limit that was never applied.
	defaultRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(defaultRoot, "a", "b", "c", "d", "e", "f"), 0o755); err != nil {
		t.Fatal(err)
	}
	defaultDepth, _, _ := runCLI(t, "get-directory-tree", "--path", defaultRoot, "--depth", "0")
	if !strings.Contains(defaultDepth, "1 directories at --depth 5 were not expanded: raise --depth") {
		t.Errorf("explicit zero depth does not name the effective default depth 5:\n%s", defaultDepth)
	}
}
