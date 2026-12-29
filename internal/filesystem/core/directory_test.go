package core

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mkTree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("bb"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package x"), 0o644); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "deep.go"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestListDirectoryStructure(t *testing.T) {
	dir := mkTree(t)
	res, err := ListDirectory(ListDirectoryOptions{Path: dir})
	if err != nil {
		t.Fatalf("ListDirectory: %v", err)
	}
	if res.Path != dir {
		t.Errorf("Path = %q, want %q", res.Path, dir)
	}
	if res.Total != 3 {
		t.Errorf("Total = %d, want 3 (a.go, b.txt, sub)", res.Total)
	}
	byName := map[string]DirectoryEntry{}
	for _, e := range res.Items {
		byName[e.Name] = e
	}
	if e, ok := byName["a.go"]; !ok {
		t.Error("a.go missing")
	} else {
		if e.Type != "file" || e.IsDir {
			t.Errorf("a.go type=%q is_dir=%v, want file/false", e.Type, e.IsDir)
		}
		if e.SizeReadable == "" {
			t.Error("a.go size_readable empty")
		}
	}
	if e, ok := byName["sub"]; !ok {
		t.Error("sub missing")
	} else if e.Type != "directory" || !e.IsDir {
		t.Errorf("sub type=%q is_dir=%v, want directory/true", e.Type, e.IsDir)
	}
}

func TestListDirectoryPatternFilter(t *testing.T) {
	dir := mkTree(t)
	res, err := ListDirectory(ListDirectoryOptions{Path: dir, Pattern: "*.go"})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range res.Items {
		if !e.IsDir && filepath.Ext(e.Name) != ".go" {
			t.Errorf("pattern *.go returned non-go file: %s", e.Name)
		}
	}
}

func TestListDirectorySortBySize(t *testing.T) {
	dir := mkTree(t)
	res, err := ListDirectory(ListDirectoryOptions{Path: dir, SortBy: "size"})
	if err != nil {
		t.Fatal(err)
	}
	// Ascending by size: each entry's size >= the previous.
	for i := 1; i < len(res.Items); i++ {
		if res.Items[i].Size < res.Items[i-1].Size {
			t.Errorf("not sorted by size ascending at %d: %d < %d", i, res.Items[i].Size, res.Items[i-1].Size)
		}
	}
}

func TestListDirectoryRejectsMissingPath(t *testing.T) {
	if _, err := ListDirectory(ListDirectoryOptions{Path: filepath.Join(t.TempDir(), "nope")}); err == nil {
		t.Error("expected error for missing directory")
	}
}

func TestGetDirectoryTreeNesting(t *testing.T) {
	dir := mkTree(t)
	res, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: dir, IncludeFiles: true})
	if err != nil {
		t.Fatalf("GetDirectoryTree: %v", err)
	}
	if res.Tree == nil {
		t.Fatal("Tree is nil")
	}
	if res.TotalDirs < 1 {
		t.Errorf("TotalDirs = %d, want >=1", res.TotalDirs)
	}
	// The "sub" directory must appear as a child with its own children slice.
	var sub *TreeNode
	for _, c := range res.Tree.Children {
		if c.Name == "sub" {
			sub = c
		}
	}
	if sub == nil {
		t.Fatal("sub directory not found in tree children")
	}
	if !sub.IsDir {
		t.Error("sub node is_dir=false, want true")
	}
}

// An unreadable root must not be reported as a successful empty tree: the walk
// could not inspect anything, so GetDirectoryTree has to return the read error.
func TestGetDirectoryTreeRejectsUnreadableRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read a mode-000 directory")
	}

	root := t.TempDir()
	if err := os.Chmod(root, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	if _, err := os.ReadDir(root); err == nil {
		t.Skip("running as a user that can read a mode-000 directory")
	}

	res, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: root})
	if err == nil {
		t.Fatalf("GetDirectoryTree returned a successful empty tree for an unreadable root: %+v", res)
	}
	if !strings.Contains(err.Error(), "path is not readable:") {
		t.Errorf("error = %q, want path is not readable reason", err)
	}
}

// Missing roots stay errors and regular-file roots stay valid single-node
// trees while the unreadable-directory case is tightened.
func TestGetDirectoryTreeRootInputBehavior(t *testing.T) {
	t.Run("missing path", func(t *testing.T) {
		res, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: filepath.Join(t.TempDir(), "missing")})
		if err == nil {
			t.Fatalf("GetDirectoryTree returned success for a missing root: %+v", res)
		}
		if !strings.Contains(err.Error(), "failed to stat:") {
			t.Errorf("error = %q, want failed to stat reason", err)
		}
	})

	t.Run("regular file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "root.txt")
		if err := os.WriteFile(path, []byte("contents"), 0o600); err != nil {
			t.Fatal(err)
		}

		res, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: path, IncludeFiles: true})
		if err != nil {
			t.Fatalf("GetDirectoryTree rejected a regular-file root: %v", err)
		}
		if res.Tree == nil || res.Tree.IsDir || res.Tree.Path != "." {
			t.Errorf("tree = %+v, want a single file node at .", res.Tree)
		}
		if res.TotalFiles != 1 || res.TotalDirs != 0 || res.TotalSize != int64(len("contents")) {
			t.Errorf("totals = files %d, dirs %d, size %d; want 1, 0, 8", res.TotalFiles, res.TotalDirs, res.TotalSize)
		}
	})
}

// TestAXIProjectionContract locks the JSON field names that the CLI's minimal
// projection specs depend on (internal/filesystem/commands). If core renames a
// field, the projection would silently drop it — this test fails loudly instead.
func TestAXIProjectionContract(t *testing.T) {
	dir := mkTree(t)

	assertKeys := func(name string, v interface{}, arrayKey string, keys ...string) {
		b, _ := json.Marshal(v)
		var generic map[string]interface{}
		if err := json.Unmarshal(b, &generic); err != nil {
			t.Fatalf("%s: unmarshal: %v", name, err)
		}
		arr, ok := generic[arrayKey].([]interface{})
		if !ok || len(arr) == 0 {
			t.Fatalf("%s: %q is not a non-empty array: %v", name, arrayKey, generic[arrayKey])
		}
		item := arr[0].(map[string]interface{})
		for _, k := range keys {
			if _, present := item[k]; !present {
				t.Errorf("%s: projection key %q missing from %s item (have %v)", name, k, arrayKey, keysOf(item))
			}
		}
	}

	ld, err := ListDirectory(ListDirectoryOptions{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	assertKeys("list-directory", ld, "items", "name", "type", "size_readable")

	sf, err := SearchFiles(SearchFilesOptions{Path: dir, Pattern: "*.go", Recursive: true})
	if err != nil {
		t.Fatal(err)
	}
	assertKeys("search-files", sf, "matches", "path", "name", "size")

	sc, err := SearchCode(SearchCodeOptions{Path: dir, Pattern: "package", MaxResults: 10})
	if err != nil {
		t.Fatal(err)
	}
	assertKeys("search-code", sc, "matches", "file", "line", "content")
}

func keysOf(m map[string]interface{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// lockedDir makes a mode-000 directory under parent, or skips the test when the
// caller can still read it (root ignores permission bits).
func lockedDir(t *testing.T, parent, name string) string {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root can read a mode-000 directory")
	}
	p := filepath.Join(parent, name)
	if err := os.Mkdir(p, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
	if _, err := os.ReadDir(p); err == nil {
		t.Skip("running as a user that can read a mode-000 directory")
	}
	return p
}

// Epic 23 T4: a subdirectory the walk could not read sat in the tree as an
// empty directory and the command exited 0, so a partial tree read as a whole
// one. It must be listed under skipped, with its path and the reason.
func TestGetDirectoryTreeReportsUnreadableSubdirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "ok"), 0o755); err != nil {
		t.Fatal(err)
	}
	locked := lockedDir(t, root, "locked")

	res, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: root})
	if err != nil {
		t.Fatalf("GetDirectoryTree: %v", err)
	}
	if res.Skipped == nil || res.Skipped.Count != 1 || len(res.Skipped.Paths) != 1 {
		t.Fatalf("skipped = %+v, want exactly the locked directory", res.Skipped)
	}
	if !strings.HasPrefix(res.Skipped.Paths[0], locked+": ") || !strings.Contains(res.Skipped.Paths[0], "permission denied") {
		t.Errorf("skipped entry = %q, want %s: <permission denied>", res.Skipped.Paths[0], locked)
	}
}

// A fully readable tree must carry no skipped field at all, so a clean walk
// is not marked as partial.
func TestGetDirectoryTreeCleanTreeHasNoSkipped(t *testing.T) {
	res, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: mkTree(t), IncludeFiles: true})
	if err != nil {
		t.Fatalf("GetDirectoryTree: %v", err)
	}
	if res.Skipped != nil {
		t.Errorf("skipped = %+v, want nil for a readable tree", res.Skipped)
	}
	js, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(js), `"skipped"`) {
		t.Errorf("json carries a skipped field for a readable tree: %s", js)
	}
}

// A boundary directory must be probed to distinguish a depth cut from an empty
// directory. If that read fails, the tree is partial: name it under skipped,
// but do not claim that a depth limit cut a directory whose contents are unknown.
func TestGetDirectoryTreeUnreadableDepthLimitIsSkipped(t *testing.T) {
	root := t.TempDir()
	locked := lockedDir(t, root, "locked")

	res, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: root, MaxDepth: 1})
	if err != nil {
		t.Fatalf("GetDirectoryTree: %v", err)
	}
	if res.Skipped == nil || res.Skipped.Count != 1 || len(res.Skipped.Paths) != 1 ||
		!strings.HasPrefix(res.Skipped.Paths[0], locked+": ") {
		t.Errorf("skipped = %+v, want the unreadable boundary directory", res.Skipped)
	}
	if res.DepthLimited != 0 || len(res.Tree.Children) != 1 || res.Tree.Children[0].Truncated {
		t.Errorf("unreadable boundary counted as depth-limited: result=%+v", res)
	}
}

// A dangling symlink was dropped from the tree with no trace (epic 23), then
// listed under skipped as if the walk had failed to read it. It was read: it
// is a link to nothing, so it is a symlink leaf and nothing is skipped
// (epic 28 T3).
func TestGetDirectoryTreeShowsDanglingSymlinkAsLeaf(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(root, "dangling")
	if err := os.Symlink(filepath.Join(root, "missing"), link); err != nil {
		t.Skip("cannot create symlinks")
	}

	for _, includeFiles := range []bool{false, true} {
		res, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: root, IncludeFiles: includeFiles})
		if err != nil {
			t.Fatalf("include-files=%v: GetDirectoryTree: %v", includeFiles, err)
		}
		if res.Skipped != nil {
			t.Errorf("include-files=%v: skipped = %+v, want nil: a dangling link is not unreadable", includeFiles, res.Skipped)
		}
		if len(res.Tree.Children) != 1 {
			t.Fatalf("include-files=%v: children = %+v, want the one link", includeFiles, res.Tree.Children)
		}
		c := res.Tree.Children[0]
		if c.Name != "dangling" || c.Type != "symlink" || c.IsDir {
			t.Errorf("include-files=%v: child = %+v, want dangling as a symlink with is_dir false", includeFiles, c)
		}
		if res.TotalDirs != 1 || res.TotalFiles != 0 {
			t.Errorf("include-files=%v: total_dirs=%d total_files=%d, want 1 and 0: a link is not counted", includeFiles, res.TotalDirs, res.TotalFiles)
		}
	}
}

// symlinkTree builds root/{real/inner.txt, live -> real, dangling -> missing,
// up -> root}. live and up are directory links; up points at an ancestor, so a
// walk that follows it loops until the depth limit.
func symlinkTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "real", "inner.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{
		"live":     filepath.Join(root, "real"),
		"dangling": filepath.Join(root, "missing"),
		"up":       root,
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Skip("cannot create symlinks")
		}
	}
	return root
}

// collectNodes flattens a tree into the nodes found at each relative path.
func collectNodes(n *TreeNode, out map[string][]*TreeNode) {
	out[n.Path] = append(out[n.Path], n)
	for _, c := range n.Children {
		collectNodes(c, out)
	}
}

// get-directory-tree followed a directory link, so a link back to an ancestor
// walked the tree again until the depth limit and counted every repeat in
// total_dirs, and without --include-files every link vanished. Each link must
// appear exactly once as an unfollowed symlink leaf, uncounted, in both modes.
func TestGetDirectoryTreeShowsDirectoryLinksAsUnfollowedLeaves(t *testing.T) {
	root := symlinkTree(t)

	for _, includeFiles := range []bool{false, true} {
		res, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: root, IncludeFiles: includeFiles})
		if err != nil {
			t.Fatalf("include-files=%v: GetDirectoryTree: %v", includeFiles, err)
		}
		nodes := map[string][]*TreeNode{}
		collectNodes(res.Tree, nodes)

		for _, name := range []string{"live", "dangling", "up"} {
			got := nodes[name]
			if len(got) != 1 {
				t.Errorf("include-files=%v: %s appears %d times, want once", includeFiles, name, len(got))
				continue
			}
			n := got[0]
			if n.Type != "symlink" || n.IsDir || len(n.Children) != 0 {
				t.Errorf("include-files=%v: %s = %+v, want an unfollowed symlink leaf", includeFiles, name, n)
			}
		}
		for path := range nodes {
			if strings.HasPrefix(path, "live/") || strings.HasPrefix(path, "up/") {
				t.Errorf("include-files=%v: walked through a link to %s", includeFiles, path)
			}
		}
		if res.TotalDirs != 2 {
			t.Errorf("include-files=%v: total_dirs = %d, want 2 (root and real): a link is not a directory", includeFiles, res.TotalDirs)
		}
		wantFiles := 0
		if includeFiles {
			wantFiles = 1 // real/inner.txt
		}
		if res.TotalFiles != wantFiles {
			t.Errorf("include-files=%v: total_files = %d, want %d", includeFiles, res.TotalFiles, wantFiles)
		}
		if res.Skipped != nil {
			t.Errorf("include-files=%v: skipped = %+v, want nil", includeFiles, res.Skipped)
		}
		if real := nodes["real"]; len(real) != 1 || real[0].Type != "" {
			t.Errorf("include-files=%v: real = %+v, want one plain directory with no type", includeFiles, real)
		}
	}
}

// A file link is a file as far as the tree's filters go: hidden without
// --include-files and subject to --pattern. With them, it is a symlink leaf
// that does not count toward total_files or total_size.
func TestGetDirectoryTreeFileLinkFollowsFileFilters(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "data.txt")
	if err := os.WriteFile(target, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "alias.txt")); err != nil {
		t.Skip("cannot create symlinks")
	}

	res, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tree.Children) != 0 {
		t.Errorf("without include-files: children = %+v, want none: a file link is a file", res.Tree.Children)
	}

	res, err = GetDirectoryTree(GetDirectoryTreeOptions{Path: root, IncludeFiles: true, Pattern: "alias*"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tree.Children) != 1 || res.Tree.Children[0].Name != "alias.txt" ||
		res.Tree.Children[0].Type != "symlink" || res.Tree.Children[0].IsDir {
		t.Fatalf("pattern alias*: children = %+v, want only alias.txt as a symlink", res.Tree.Children)
	}
	if res.TotalFiles != 0 || res.TotalSize != 0 {
		t.Errorf("total_files=%d total_size=%d, want 0 and 0: the link is not counted", res.TotalFiles, res.TotalSize)
	}

	res, err = GetDirectoryTree(GetDirectoryTreeOptions{Path: root, IncludeFiles: true, Pattern: "data*"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tree.Children) != 1 || res.Tree.Children[0].Name != "data.txt" {
		t.Errorf("pattern data*: children = %+v, want only data.txt", res.Tree.Children)
	}
}

// vanishedEntry is a directory entry whose Info fails, as one does when the
// entry is removed between ReadDir and Info.
type vanishedEntry struct{ name string }

func (e vanishedEntry) Name() string      { return e.name }
func (e vanishedEntry) IsDir() bool       { return false }
func (e vanishedEntry) Type() fs.FileMode { return 0 }
func (e vanishedEntry) Info() (fs.FileInfo, error) {
	return nil, &fs.PathError{Op: "lstat", Path: e.name, Err: fs.ErrNotExist}
}

// An entry whose Info failed was dropped with a bare continue, so it vanished
// from the tree with no trace. It must be listed under skipped by its full
// path. A real filesystem cannot stage that race, so treeReadDir is swapped.
func TestGetDirectoryTreeReportsEntryInfoFailure(t *testing.T) {
	root := t.TempDir()
	orig := treeReadDir
	t.Cleanup(func() { treeReadDir = orig })
	treeReadDir = func(path string) ([]os.DirEntry, error) {
		if path != root {
			return nil, errors.New("unexpected read of " + path)
		}
		return []os.DirEntry{vanishedEntry{name: "gone"}}, nil
	}

	res, err := GetDirectoryTree(GetDirectoryTreeOptions{Path: root, IncludeFiles: true})
	if err != nil {
		t.Fatalf("GetDirectoryTree: %v", err)
	}
	want := filepath.Join(root, "gone") + ": lstat: "
	if res.Skipped == nil || res.Skipped.Count != 1 || !strings.HasPrefix(res.Skipped.Paths[0], want) {
		t.Fatalf("skipped = %+v, want one entry starting %q", res.Skipped, want)
	}
}

// A symlink was listed as type file because de.Info() is an lstat, which is
// neither a directory nor anything else the old two-way switch knew. A
// directory link read as a file, and a dangling one as a readable-looking
// file. Each must say symlink, and total must count all three.
func TestListDirectoryNamesSymlinks(t *testing.T) {
	dir := mkTree(t)
	links := map[string]string{
		"file-link": filepath.Join(dir, "b.txt"),
		"dir-link":  filepath.Join(dir, "sub"),
		"dangling":  filepath.Join(dir, "no-such-target"),
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}

	res, err := ListDirectory(ListDirectoryOptions{Path: dir})
	if err != nil {
		t.Fatalf("ListDirectory: %v", err)
	}
	// b.txt, a.go, sub, plus the three links.
	if res.Total != 6 || len(res.Items) != 6 {
		t.Fatalf("total = %d, items = %d, want 6", res.Total, len(res.Items))
	}
	types := map[string]string{}
	for _, e := range res.Items {
		types[e.Name] = e.Type
	}
	for name := range links {
		if types[name] != "symlink" {
			t.Errorf("%s: type = %q, want symlink", name, types[name])
		}
	}
	// The non-links keep their types.
	if types["b.txt"] != "file" || types["a.go"] != "file" || types["sub"] != "directory" {
		t.Errorf("non-link types changed: %v", types)
	}
	if res.Skipped != nil {
		t.Errorf("skipped = %+v, want none", res.Skipped)
	}
}

// One live link has two honest sizes: list-directory lstats, so it reports
// the link's own length, len(target); get-file-info stats, so it reports the
// target file's size. Neither was pinned, so a change to either side could
// make the two commands disagree silently (epic 29 T2). The target is sized
// unlike its path, so the test cannot pass with the two swapped.
func TestListedSymlinkSizeIsLinkLengthAndFileInfoIsTargetSize(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	content := strings.Repeat("x", len(target)+100)
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	res, err := ListDirectory(ListDirectoryOptions{Path: dir})
	if err != nil {
		t.Fatalf("ListDirectory: %v", err)
	}
	var listed *DirectoryEntry
	for i := range res.Items {
		if res.Items[i].Name == "link" {
			listed = &res.Items[i]
		}
	}
	if listed == nil {
		t.Fatalf("link not listed: %+v", res.Items)
	}
	if listed.Size != int64(len(target)) {
		t.Errorf("list-directory size = %d, want %d (the link's own length, len(target))", listed.Size, len(target))
	}

	info, err := GetFileInfo(GetFileInfoOptions{Path: link})
	if err != nil {
		t.Fatalf("GetFileInfo: %v", err)
	}
	if info.Size != int64(len(content)) {
		t.Errorf("get-file-info size = %d, want %d (the target file's size)", info.Size, len(content))
	}
}

// An entry whose Info failed was dropped with a bare continue, so the listing
// answered as if the directory held one fewer entry and said nothing. It must
// be reported under skipped by full path, and total must not count it. A real
// filesystem cannot stage that race, so listReadDir is swapped.
func TestListDirectoryReportsEntryInfoFailure(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "kept.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := listReadDir
	t.Cleanup(func() { listReadDir = orig })
	listReadDir = func(path string) ([]os.DirEntry, error) {
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		return append(entries, vanishedEntry{name: "gone"}), nil
	}

	res, err := ListDirectory(ListDirectoryOptions{Path: root})
	if err != nil {
		t.Fatalf("ListDirectory: %v", err)
	}
	if res.Total != 1 || len(res.Items) != 1 || res.Items[0].Name != "kept.txt" {
		t.Fatalf("total = %d, items = %+v, want only kept.txt", res.Total, res.Items)
	}
	want := filepath.Join(root, "gone") + ": lstat: "
	if res.Skipped == nil || res.Skipped.Count != 1 || !strings.HasPrefix(res.Skipped.Paths[0], want) {
		t.Fatalf("skipped = %+v, want one entry starting %q", res.Skipped, want)
	}
}
