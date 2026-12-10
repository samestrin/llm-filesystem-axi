package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// symlinkReplaceTree lays out root/tree, the directory search-and-replace runs
// on, and root/outside beside it:
//
//	tree/a-in.txt   -> real/in.txt          (a link to a file inside the tree)
//	tree/b-out.txt  -> ../outside/o.txt     (a link to a file outside it)
//	tree/c-dangling.txt -> missing.txt      (a dangling link)
//	tree/d-dir      -> real                 (a directory link)
//	tree/real/in.txt, outside/o.txt         both "foo\n"
//
// The links sort before real/, so the walk reaches a-in.txt before the file it
// names and the replacement is made, and reported, through the link.
func symlinkReplaceTree(t *testing.T) (tree, in, out string) {
	t.Helper()
	root := t.TempDir()
	tree = filepath.Join(root, "tree")
	in = filepath.Join(tree, "real", "in.txt")
	out = filepath.Join(root, "outside", "o.txt")
	mustWrite(t, in, "foo\n")
	mustWrite(t, out, "foo\n")
	mustSymlink(t, filepath.Join("real", "in.txt"), filepath.Join(tree, "a-in.txt"))
	mustSymlink(t, filepath.Join("..", "outside", "o.txt"), filepath.Join(tree, "b-out.txt"))
	mustSymlink(t, "missing.txt", filepath.Join(tree, "c-dangling.txt"))
	mustSymlink(t, "real", filepath.Join(tree, "d-dir"))
	return tree, in, out
}

// assertReplacedThroughLinks checks the disk: both targets rewritten, both
// links still links with their own text, and nothing created for the dangling
// link.
func assertReplacedThroughLinks(t *testing.T, tree, in, out string) {
	t.Helper()
	assertFileContent(t, in, "bar\n")
	assertFileContent(t, out, "bar\n")
	for name, text := range map[string]string{
		"a-in.txt":       filepath.Join("real", "in.txt"),
		"b-out.txt":      filepath.Join("..", "outside", "o.txt"),
		"c-dangling.txt": "missing.txt",
		"d-dir":          "real",
	} {
		link := filepath.Join(tree, name)
		info, err := os.Lstat(link)
		if err != nil {
			t.Fatalf("lstat %s: %v", name, err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("%s is no longer a symlink", name)
			continue
		}
		if got, _ := os.Readlink(link); got != text {
			t.Errorf("%s link text = %q, want %q", name, got, text)
		}
	}
	if _, err := os.Lstat(filepath.Join(tree, "missing.txt")); !os.IsNotExist(err) {
		t.Errorf("the replace created the dangling link's target: %v", err)
	}
}

// Epic 37 T3: search-and-replace follows a link to a regular file, inside the
// tree or outside it, and rewrites the target, but its result entry named only
// the link. A caller could not tell that a file outside the directory it asked
// to change had been changed. Each such entry now carries symlink: true and the
// resolved target, in every format; a dangling link keeps its skipped entry and
// a directory link its silent skip.
func TestSearchAndReplaceThroughSymlinksNamesTheTargets(t *testing.T) {
	run := func(t *testing.T, format string) (tree, in, out, stdout string) {
		t.Helper()
		tree, in, out = symlinkReplaceTree(t)
		stdout, stderr, code := runCLI(t, "--format", format,
			"search-and-replace", "--path", tree, "--pattern", "foo", "--replacement", "bar")
		if code != -1 {
			t.Fatalf("exit = %d, want success\n%s%s", code, stdout, stderr)
		}
		assertReplacedThroughLinks(t, tree, in, out)
		return tree, in, out, stdout
	}
	resolve := func(t *testing.T, p string) string {
		t.Helper()
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	t.Run("json", func(t *testing.T) {
		tree, in, out, stdout := run(t, "json")
		var got struct {
			FilesModified int `json:"files_modified"`
			TotalChanges  int `json:"total_changes"`
			Results       []struct {
				Path          string `json:"path"`
				Changes       int    `json:"changes"`
				Symlink       bool   `json:"symlink"`
				TargetWritten string `json:"target_written"`
			} `json:"results"`
			Skipped []struct {
				Path   string `json:"path"`
				Reason string `json:"reason"`
			} `json:"skipped"`
		}
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("decode JSON: %v\n%s", err, stdout)
		}
		if got.FilesModified != 2 || got.TotalChanges != 2 || len(got.Results) != 2 {
			t.Fatalf("files_modified = %d, total_changes = %d, results = %+v; want the two links\n%s",
				got.FilesModified, got.TotalChanges, got.Results, stdout)
		}
		wants := []struct{ path, target string }{
			{filepath.Join(tree, "a-in.txt"), resolve(t, in)},
			{filepath.Join(tree, "b-out.txt"), resolve(t, out)},
		}
		for i, w := range wants {
			r := got.Results[i]
			if r.Path != w.path || r.Changes != 1 || !r.Symlink || r.TargetWritten != w.target {
				t.Errorf("results[%d] = %+v, want path %s, 1 change, symlink true, target_written %s", i, r, w.path, w.target)
			}
		}
		dangling := filepath.Join(tree, "c-dangling.txt")
		if len(got.Skipped) != 1 || got.Skipped[0].Path != dangling || !strings.Contains(got.Skipped[0].Reason, "no such file or directory") {
			t.Errorf("skipped = %+v, want the dangling link alone with its open error", got.Skipped)
		}
	})

	t.Run("toon", func(t *testing.T) {
		tree, in, out, stdout := run(t, "toon")
		for _, w := range []struct{ link, target string }{
			{filepath.Join(tree, "a-in.txt"), resolve(t, in)},
			{filepath.Join(tree, "b-out.txt"), resolve(t, out)},
		} {
			// One results row per link, its columns in key order:
			// changes,message,path,success,symlink,target_written.
			if !strings.Contains(stdout, "\n  1,Modified,"+w.link+",true,true,"+w.target+"\n") {
				t.Errorf("TOON does not pair %s with symlink true and target %s\n%s", w.link, w.target, stdout)
			}
		}
		if !hasTOONField(stdout, "skipped") || !strings.Contains(stdout, filepath.Join(tree, "c-dangling.txt")) {
			t.Errorf("TOON does not list the dangling link under skipped\n%s", stdout)
		}
		if strings.Contains(stdout, filepath.Join(tree, "d-dir")) {
			t.Errorf("TOON mentions the directory link, which is a silent skip\n%s", stdout)
		}
	})

	t.Run("text", func(t *testing.T) {
		tree, in, out, stdout := run(t, "text")
		for _, w := range []struct{ link, target string }{
			{filepath.Join(tree, "a-in.txt"), resolve(t, in)},
			{filepath.Join(tree, "b-out.txt"), resolve(t, out)},
		} {
			if want := "\nSymlink: " + w.link + " -> " + w.target; !strings.Contains(stdout, want) {
				t.Errorf("text lacks %q\n%s", want, stdout)
			}
		}
		if !strings.HasPrefix(stdout, "Modified 2 files, 2 total changes") || !strings.Contains(stdout, "(1 skipped)") {
			t.Errorf("text summary wrong\n%s", stdout)
		}
		if strings.Contains(stdout, filepath.Join(tree, "d-dir")) {
			t.Errorf("text mentions the directory link, which is a silent skip\n%s", stdout)
		}
	})
}

// The fields are for links only: a tree of regular files prints exactly what
// main printed before epic 37, with the file's path as PATH and the tree's as
// DIR.
func TestSearchAndReplaceRegularFileOutputUnchanged(t *testing.T) {
	want := map[string]string{
		"toon": "files_modified: 1\npath: DIR\nresults[1]{changes,message,path,success}:\n  1,Modified,PATH,true\ntotal_changes: 1\n",
		"json": "{\n  \"files_modified\": 1,\n  \"path\": \"DIR\",\n  \"results\": [\n    {\n      \"changes\": 1,\n      \"message\": \"Modified\",\n      \"path\": \"PATH\",\n      \"success\": true\n    }\n  ],\n  \"total_changes\": 1\n}\n",
		"text": "Modified 1 files, 1 total changes\n",
	}
	for _, format := range []string{"toon", "json", "text"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "f.txt")
			mustWrite(t, path, "foo\n")

			stdout, stderr, code := runCLI(t, "--format", format,
				"search-and-replace", "--path", dir, "--pattern", "foo", "--replacement", "bar")
			if code != -1 {
				t.Fatalf("exit = %d, want success\n%s%s", code, stdout, stderr)
			}
			assertFileContent(t, path, "bar\n")
			exp := strings.NewReplacer("PATH", path, "DIR", dir).Replace(want[format])
			if stdout != exp {
				t.Errorf("output changed\n got: %q\nwant: %q", stdout, exp)
			}
		})
	}
}
