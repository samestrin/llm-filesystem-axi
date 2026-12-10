package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type editSymlinkCase struct {
	name string
	args func(path string) []string
}

// Each edit turns "a\nb\n" into "x\nb\n". safe-edit runs without a backup
// here; its backup has a test of its own.
func editSymlinkCases() []editSymlinkCase {
	return []editSymlinkCase{
		{"edit-block", func(p string) []string {
			return []string{"edit-block", "--path", p, "--old", "a", "--new", "x"}
		}},
		{"edit-blocks", func(p string) []string {
			return []string{"edit-blocks", "--path", p, "--edits", `[{"old_string":"a","new_string":"x"}]`}
		}},
		{"edit-file", func(p string) []string {
			return []string{"edit-file", "--path", p, "--operation", "replace", "--line", "1", "--content", "x"}
		}},
		{"safe-edit", func(p string) []string {
			return []string{"safe-edit", "--path", p, "--old", "a", "--new", "x", "--backup=false"}
		}},
	}
}

// linkedFile makes dir/real/target.txt holding "a\nb\n" and dir/link.txt, a
// relative link to it. The target sits in another directory so "beside the
// link" and "beside the target" are different places.
func linkedFile(t *testing.T) (dir, target, link string) {
	t.Helper()
	dir = t.TempDir()
	target = filepath.Join(dir, "real", "target.txt")
	link = filepath.Join(dir, "link.txt")
	mustWrite(t, target, "a\nb\n")
	mustSymlink(t, filepath.Join("real", "target.txt"), link)
	return dir, target, link
}

// assertLinkKept checks the edit changed the target's bytes and left the link a
// link with the same text: an atomic rename onto the link itself would replace
// it with a regular file and leave the target unedited.
func assertLinkKept(t *testing.T, target, link string) {
	t.Helper()
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read target: %v", err)
	}
	if string(got) != "x\nb\n" {
		t.Errorf("target content = %q, want %q", got, "x\nb\n")
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat link: %v", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the edit replaced the link with a regular file")
	}
	if text, _ := os.Readlink(link); text != filepath.Join("real", "target.txt") {
		t.Errorf("link text = %q, want %q", text, filepath.Join("real", "target.txt"))
	}
}

// Debt f7455447d8073157: an edit through a symlink changed the target and
// printed plain success with no word about the link, so a caller could not
// tell which file it had changed. Every format must now carry symlink: true
// and the resolved target, as the write commands do since epic 32.
func TestEditCommandsThroughSymlinkNameTheTarget(t *testing.T) {
	for _, tc := range editSymlinkCases() {
		for _, format := range []string{"toon", "json", "text"} {
			t.Run(tc.name+"/"+format, func(t *testing.T) {
				_, target, link := linkedFile(t)
				resolved, err := filepath.EvalSymlinks(target)
				if err != nil {
					t.Fatal(err)
				}

				stdout, stderr, code := runCLI(t, append([]string{"--format", format}, tc.args(link)...)...)
				if code != -1 {
					t.Fatalf("exit = %d, want success\n%s%s", code, stdout, stderr)
				}
				assertLinkKept(t, target, link)

				switch format {
				case "toon":
					lines := strings.Split(stdout, "\n")
					if !containsLine(lines, "symlink: true") {
						t.Errorf("TOON output lacks symlink: true\n%s", stdout)
					}
					if !containsLine(lines, "target_written: "+resolved) {
						t.Errorf("TOON output does not name the target %q\n%s", resolved, stdout)
					}
				case "json":
					var got map[string]any
					if err := json.Unmarshal([]byte(stdout), &got); err != nil {
						t.Fatalf("decode JSON: %v\n%s", err, stdout)
					}
					if got["symlink"] != true {
						t.Errorf("symlink = %v, want true\n%s", got["symlink"], stdout)
					}
					if got["target_written"] != resolved {
						t.Errorf("target_written = %v, want %q\n%s", got["target_written"], resolved, stdout)
					}
				case "text":
					if !strings.Contains(stdout, "\nSymlink: "+resolved) {
						t.Errorf("text output does not name the target %q\n%s", resolved, stdout)
					}
				}
			})
		}
	}
}

func containsLine(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}
	return false
}

// safe-edit's backup is named after the path given, so through a link it lands
// beside the link, not the target. The result has to say so: a caller looking
// for the safety copy next to the file that changed would not find it.
func TestSafeEditBackupThroughSymlinkSitsBesideTheLink(t *testing.T) {
	dir, target, link := linkedFile(t)
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code := runCLI(t, "--format", "json", "safe-edit", "--path", link, "--old", "a", "--new", "x", "--backup")
	if code != -1 {
		t.Fatalf("exit = %d, want success\n%s%s", code, stdout, stderr)
	}
	assertLinkKept(t, target, link)

	var got struct {
		Backup        string `json:"backup"`
		Message       string `json:"message"`
		Symlink       bool   `json:"symlink"`
		TargetWritten string `json:"target_written"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, stdout)
	}
	if !got.Symlink || got.TargetWritten != resolved {
		t.Errorf("symlink = %v, target_written = %q; want true, %q", got.Symlink, got.TargetWritten, resolved)
	}

	// On disk: one backup, beside the link, holding the old bytes, and none
	// beside the target.
	if filepath.Dir(got.Backup) != dir || !strings.HasPrefix(filepath.Base(got.Backup), "link.txt.bak.") {
		t.Errorf("backup = %q, want link.txt.bak.* in %s", got.Backup, dir)
	}
	backup, err := os.ReadFile(got.Backup)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if string(backup) != "a\nb\n" {
		t.Errorf("backup content = %q, want %q", backup, "a\nb\n")
	}
	if info, err := os.Lstat(got.Backup); err != nil || !info.Mode().IsRegular() {
		t.Errorf("backup is not a regular file: %v", err)
	}
	if stray, _ := filepath.Glob(filepath.Join(dir, "real", "target.txt.bak.*")); len(stray) != 0 {
		t.Errorf("backup made beside the target too: %v", stray)
	}

	want := "the backup " + got.Backup + " is beside the symlink " + link + ", not beside its target " + resolved
	if !strings.Contains(got.Message, want) {
		t.Errorf("message = %q, want it to contain %q", got.Message, want)
	}
}

// A dangling link names no file the edit can read, so it keeps the read error
// it always had and nothing is created at the link's target.
func TestEditCommandsThroughDanglingSymlinkKeepTheirError(t *testing.T) {
	for _, tc := range editSymlinkCases() {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			link := filepath.Join(dir, "link.txt")
			mustSymlink(t, "missing.txt", link)

			stdout, _, code := runCLI(t, append([]string{"--format", "json"}, tc.args(link)...)...)
			if code != 1 {
				t.Fatalf("exit = %d, want 1\n%s", code, stdout)
			}
			want := "failed to read file: open " + link + ": no such file or directory"
			if !strings.Contains(stdout, want) {
				t.Errorf("output lacks %q\n%s", want, stdout)
			}
			if strings.Contains(stdout, "target_written") {
				t.Errorf("a failed edit names a target written\n%s", stdout)
			}
			if _, err := os.Lstat(filepath.Join(dir, "missing.txt")); !os.IsNotExist(err) {
				t.Errorf("the edit created the link's target: %v", err)
			}
		})
	}
}

// A regular file's output must not change at all: the new fields are for
// links only. The expected text is main's output before epic 37, with the
// file's path as PATH.
func TestEditCommandsRegularFileOutputUnchanged(t *testing.T) {
	want := map[string]string{
		"edit-block/toon":  "changes: 1\nmessage: Edit completed successfully\npath: PATH\nreplacements: 1\nsuccess: true\n",
		"edit-blocks/toon": "changes: 1\nmessage: Applied 1 of 1 edits\npath: PATH\nreplacements: 1\nsuccess: true\n",
		"edit-file/toon":   "changes: 1\nmessage: Operation 'replace' completed successfully\npath: PATH\nsuccess: true\n",
		"safe-edit/toon":   "changes: 1\nmessage: Edit completed successfully\nnew_content: \"x\\nb\\n\"\nold_content: \"a\\nb\\n\"\npath: PATH\nreplacements: 1\nsuccess: true\n",
		"edit-block/json":  "{\n  \"changes\": 1,\n  \"message\": \"Edit completed successfully\",\n  \"path\": \"PATH\",\n  \"replacements\": 1,\n  \"success\": true\n}\n",
		"edit-blocks/json": "{\n  \"changes\": 1,\n  \"message\": \"Applied 1 of 1 edits\",\n  \"path\": \"PATH\",\n  \"replacements\": 1,\n  \"success\": true\n}\n",
		"edit-file/json":   "{\n  \"changes\": 1,\n  \"message\": \"Operation 'replace' completed successfully\",\n  \"path\": \"PATH\",\n  \"success\": true\n}\n",
		"safe-edit/json":   "{\n  \"changes\": 1,\n  \"message\": \"Edit completed successfully\",\n  \"new_content\": \"x\\nb\\n\",\n  \"old_content\": \"a\\nb\\n\",\n  \"path\": \"PATH\",\n  \"replacements\": 1,\n  \"success\": true\n}\n",
		"edit-block/text":  "Edited PATH: 1 change(s)\n",
		"edit-blocks/text": "Edited PATH: 1 change(s)\n",
		"edit-file/text":   "replace at line 1: Operation 'replace' completed successfully\n",
		"safe-edit/text":   "Edited PATH: 1 change(s)\n",
	}
	for _, tc := range editSymlinkCases() {
		for _, format := range []string{"toon", "json", "text"} {
			key := tc.name + "/" + format
			t.Run(key, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "f.txt")
				mustWrite(t, path, "a\nb\n")

				stdout, stderr, code := runCLI(t, append([]string{"--format", format}, tc.args(path)...)...)
				if code != -1 {
					t.Fatalf("exit = %d, want success\n%s%s", code, stdout, stderr)
				}
				if exp := strings.ReplaceAll(want[key], "PATH", path); stdout != exp {
					t.Errorf("output changed\n got: %q\nwant: %q", stdout, exp)
				}
			})
		}
	}
}

// safe-edit's backup sentence is for a link only: a regular file's backup sits
// beside the file it protects, and its message stays as it was.
func TestSafeEditBackupOfRegularFileMessageUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	mustWrite(t, path, "a\nb\n")

	stdout, stderr, code := runCLI(t, "--format", "json", "safe-edit", "--path", path, "--old", "a", "--new", "x", "--backup")
	if code != -1 {
		t.Fatalf("exit = %d, want success\n%s%s", code, stdout, stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, stdout)
	}
	if got["message"] != "Edit completed successfully" {
		t.Errorf("message = %v, want %q", got["message"], "Edit completed successfully")
	}
	if _, ok := got["symlink"]; ok {
		t.Errorf("a regular file reports symlink\n%s", stdout)
	}
	if _, ok := got["target_written"]; ok {
		t.Errorf("a regular file reports target_written\n%s", stdout)
	}
	if backup, _ := got["backup"].(string); filepath.Dir(backup) != filepath.Dir(path) {
		t.Errorf("backup = %q, want it beside %s", backup, path)
	}
}
