package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A depth-limited tree used to make a non-empty boundary indistinguishable from
// an empty directory. Only a boundary with something visible below it is cut;
// a full walk and an empty boundary must carry no truncation markers.
func TestGetDirectoryTreeDepthLimitMarksOnlyCutDirectories(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "a", "b", "c", "d", "e"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a", "b", "c", "d", "e", "leaf.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	limited, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: root, MaxDepth: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(limited.Tree.Children) != 1 || len(limited.Tree.Children[0].Children) != 1 {
		t.Fatalf("depth-2 tree has unexpected shape: %+v", limited.Tree)
	}
	cut := limited.Tree.Children[0].Children[0]
	if cut.Name != "b" || !cut.Truncated {
		t.Errorf("boundary b = %+v, want truncated: true", cut)
	}
	if limited.DepthLimited != 1 {
		t.Errorf("depth_limited = %d, want 1", limited.DepthLimited)
	}
	if limited.TotalDirs != 3 {
		t.Errorf("total_dirs = %d, want 3 visited directories (root, a, b)", limited.TotalDirs)
	}
	if len(cut.Children) != 0 {
		t.Errorf("boundary b has children below the limit: %+v", cut.Children)
	}

	full, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: root, MaxDepth: 6, IncludeFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	if full.DepthLimited != 0 {
		t.Errorf("full walk depth_limited = %d, want 0", full.DepthLimited)
	}
	nodes := map[string][]*TreeNode{}
	collectNodes(full.Tree, nodes)
	for path, matches := range nodes {
		for _, node := range matches {
			if node.Truncated {
				t.Errorf("fully read node %s is marked truncated", path)
			}
		}
	}
	encoded, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), `"truncated"`) || strings.Contains(string(encoded), `"depth_limited"`) {
		t.Errorf("uncut tree JSON gained a truncation marker: %s", encoded)
	}

	emptyRoot := t.TempDir()
	if err := os.Mkdir(filepath.Join(emptyRoot, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	empty, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: emptyRoot, MaxDepth: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Tree.Children) != 1 || empty.Tree.Children[0].Truncated || empty.DepthLimited != 0 {
		t.Errorf("empty boundary must not be marked or counted: tree=%+v depth_limited=%d", empty.Tree.Children, empty.DepthLimited)
	}
}

// The depth probe must make exactly the same visibility decisions as the walk.
// Otherwise it can call a directory empty when the next level has a visible
// child, or report a cut when every child would be filtered out.
func TestGetDirectoryTreeDepthProbeUsesWalkVisibility(t *testing.T) {
	tests := []struct {
		name          string
		setup         func(*testing.T, string, string)
		showHidden    bool
		includeFiles  bool
		pattern       string
		wantTruncated bool
	}{
		{
			name: "visible subdirectory",
			setup: func(t *testing.T, root, cut string) {
				if err := os.Mkdir(filepath.Join(cut, "child"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			wantTruncated: true,
		},
		{
			name: "hidden subdirectory excluded",
			setup: func(t *testing.T, root, cut string) {
				if err := os.Mkdir(filepath.Join(cut, ".child"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "hidden subdirectory included",
			setup: func(t *testing.T, root, cut string) {
				if err := os.Mkdir(filepath.Join(cut, ".child"), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			showHidden:    true,
			wantTruncated: true,
		},
		{
			name: "file excluded",
			setup: func(t *testing.T, root, cut string) {
				if err := os.WriteFile(filepath.Join(cut, "notes.txt"), []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "file included",
			setup: func(t *testing.T, root, cut string) {
				if err := os.WriteFile(filepath.Join(cut, "notes.txt"), []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			includeFiles:  true,
			wantTruncated: true,
		},
		{
			name: "file pattern mismatch",
			setup: func(t *testing.T, root, cut string) {
				if err := os.WriteFile(filepath.Join(cut, "notes.txt"), []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			includeFiles: true,
			pattern:      "*.go",
		},
		{
			name: "file pattern match",
			setup: func(t *testing.T, root, cut string) {
				if err := os.WriteFile(filepath.Join(cut, "notes.txt"), []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			includeFiles:  true,
			pattern:       "*.txt",
			wantTruncated: true,
		},
		{
			name: "directory symlink ignores file filters",
			setup: func(t *testing.T, root, cut string) {
				target := filepath.Join(root, "target")
				if err := os.Mkdir(target, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, filepath.Join(cut, "link.txt")); err != nil {
					t.Skip("cannot create symlinks")
				}
			},
			pattern:       "*.go",
			wantTruncated: true,
		},
		{
			name: "dangling symlink ignores file filters",
			setup: func(t *testing.T, root, cut string) {
				if err := os.Symlink(filepath.Join(root, "missing"), filepath.Join(cut, "link.txt")); err != nil {
					t.Skip("cannot create symlinks")
				}
			},
			pattern:       "*.go",
			wantTruncated: true,
		},
		{
			name: "file symlink excluded",
			setup: func(t *testing.T, root, cut string) {
				target := filepath.Join(root, "target.txt")
				if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, filepath.Join(cut, "link.txt")); err != nil {
					t.Skip("cannot create symlinks")
				}
			},
		},
		{
			name: "file symlink pattern mismatch",
			setup: func(t *testing.T, root, cut string) {
				target := filepath.Join(root, "target.txt")
				if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, filepath.Join(cut, "link.txt")); err != nil {
					t.Skip("cannot create symlinks")
				}
			},
			includeFiles: true,
			pattern:      "*.go",
		},
		{
			name: "file symlink pattern match",
			setup: func(t *testing.T, root, cut string) {
				target := filepath.Join(root, "target.txt")
				if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, filepath.Join(cut, "link.txt")); err != nil {
					t.Skip("cannot create symlinks")
				}
			},
			includeFiles:  true,
			pattern:       "link.*",
			wantTruncated: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			cutPath := filepath.Join(root, "cut")
			if err := os.Mkdir(cutPath, 0o755); err != nil {
				t.Fatal(err)
			}
			tt.setup(t, root, cutPath)

			res, err := GetDirectoryTree(GetDirectoryTreeOptions{
				Path:         root,
				MaxDepth:     1,
				ShowHidden:   tt.showHidden,
				IncludeFiles: tt.includeFiles,
				Pattern:      tt.pattern,
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Tree.Children) == 0 {
				t.Fatal("cut directory missing from tree")
			}
			var cut *TreeNode
			for _, child := range res.Tree.Children {
				if child.Name == "cut" {
					cut = child
				}
			}
			if cut == nil {
				t.Fatal("cut directory missing from tree")
			}
			if cut.Truncated != tt.wantTruncated {
				t.Errorf("cut.truncated = %v, want %v", cut.Truncated, tt.wantTruncated)
			}
			wantCount := 0
			if tt.wantTruncated {
				wantCount = 1
			}
			if res.DepthLimited != wantCount {
				t.Errorf("depth_limited = %d, want %d", res.DepthLimited, wantCount)
			}
		})
	}
}

// An entry that vanishes during a boundary probe must be reported just as it is
// during the walk; it is not evidence of a visible child and must not count as
// a depth cut.
func TestGetDirectoryTreeDepthProbeReportsEntryInfoFailure(t *testing.T) {
	root := t.TempDir()
	cut := filepath.Join(root, "cut")
	if err := os.Mkdir(cut, 0o755); err != nil {
		t.Fatal(err)
	}
	orig := treeReadDir
	t.Cleanup(func() { treeReadDir = orig })
	treeReadDir = func(path string) ([]os.DirEntry, error) {
		switch path {
		case root:
			return os.ReadDir(path)
		case cut:
			return []os.DirEntry{vanishedEntry{name: "gone"}}, nil
		default:
			t.Fatalf("unexpected read of %s", path)
			return nil, nil
		}
	}

	res, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: root, MaxDepth: 1, IncludeFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Tree.Children[0].Truncated || res.DepthLimited != 0 {
		t.Errorf("failed entry probe counted as a cut: node=%+v depth_limited=%d", res.Tree.Children[0], res.DepthLimited)
	}
	want := filepath.Join(cut, "gone") + ": lstat: "
	if res.Skipped == nil || res.Skipped.Count != 1 || !strings.HasPrefix(res.Skipped.Paths[0], want) {
		t.Fatalf("skipped = %+v, want one entry starting %q", res.Skipped, want)
	}
}

// The command kept its own copy of the default to name the depth in its hint,
// and that copy could drift. Core reports the depth it walked instead, and the
// field stays out of the JSON because it is for the hint, not the caller.
func TestGetDirectoryTreeReportsTheEffectiveDepth(t *testing.T) {
	root := t.TempDir()
	for _, c := range []struct{ asked, want int }{{0, DefaultTreeDepth}, {1, 1}, {7, 7}} {
		result, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: root, MaxDepth: c.asked})
		if err != nil {
			t.Fatal(err)
		}
		if result.EffectiveDepth != c.want {
			t.Errorf("depth %d: EffectiveDepth = %d, want %d", c.asked, result.EffectiveDepth, c.want)
		}
		encoded, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		// Keys, not substrings: the temp path carries this test's name.
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &fields); err != nil {
			t.Fatal(err)
		}
		for key := range fields {
			if strings.Contains(strings.ToLower(key), "effective") {
				t.Errorf("depth %d: JSON prints the effective depth as %q: %s", c.asked, key, encoded)
			}
		}
	}
}
