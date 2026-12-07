package commands

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fileInfoDoc is the JSON body of get-file-info, with the symlink fields as
// pointers so a test can tell an absent key from a zero value.
type fileInfoDoc struct {
	Path     string  `json:"path"`
	Name     string  `json:"name"`
	Size     int64   `json:"size"`
	IsDir    bool    `json:"is_dir"`
	Mode     string  `json:"mode"`
	Modified string  `json:"modified"`
	Symlink  *bool   `json:"symlink"`
	Target   *string `json:"target"`
}

func fileInfoJSON(t *testing.T, args ...string) fileInfoDoc {
	t.Helper()
	stdout, _, code := runCLI(t, append([]string{"--format", "json", "get-file-info"}, args...)...)
	if code != -1 {
		t.Fatalf("exit = %d, want success: %q", code, stdout)
	}
	var doc fileInfoDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, stdout)
	}
	return doc
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

// get-file-info followed a link with os.Stat and described the target as if
// it were the path itself, so an agent asking about a link was never told it
// was one, nor where it pointed (epic 28). The size, mode and is_dir still
// describe what the link resolves to; the link is named on top of that.
func TestGetFileInfoNamesALiveFileLink(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "real.txt"), "hello")
	link := filepath.Join(dir, "link")
	mustSymlink(t, "real.txt", link)

	doc := fileInfoJSON(t, "--path", link)

	if doc.Symlink == nil || !*doc.Symlink {
		t.Errorf("symlink = %v, want true", doc.Symlink)
	}
	if doc.Target == nil || *doc.Target != "real.txt" {
		t.Errorf("target = %v, want the raw readlink value %q", doc.Target, "real.txt")
	}
	if doc.Size != 5 || doc.IsDir || !strings.HasPrefix(doc.Mode, "-") {
		t.Errorf("size/is_dir/mode = %d/%v/%q, want the target's 5/false/regular", doc.Size, doc.IsDir, doc.Mode)
	}

	stdout, _, code := runCLI(t, "--format", "text", "get-file-info", "--path", link)
	if code != -1 {
		t.Fatalf("text exit = %d: %q", code, stdout)
	}
	if !strings.HasPrefix(stdout, "File: ") || !strings.Contains(stdout, "\nSymlink: real.txt") {
		t.Errorf("text output does not name the link and its target: %q", stdout)
	}
}

// A link to a directory is still described as a directory (is_dir from
// os.Stat), and named as a link.
func TestGetFileInfoNamesADirectoryLink(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "dirlink")
	mustSymlink(t, sub, link)

	doc := fileInfoJSON(t, "--path", link)

	if doc.Symlink == nil || !*doc.Symlink {
		t.Errorf("symlink = %v, want true", doc.Symlink)
	}
	if doc.Target == nil || *doc.Target != sub {
		t.Errorf("target = %v, want %q", doc.Target, sub)
	}
	if !doc.IsDir {
		t.Error("is_dir = false, want the resolved directory's true")
	}

	stdout, _, code := runCLI(t, "--format", "text", "get-file-info", "--path", link)
	if code != -1 {
		t.Fatalf("text exit = %d: %q", code, stdout)
	}
	if !strings.HasPrefix(stdout, "Directory: ") || !strings.Contains(stdout, "\nSymlink: "+sub) {
		t.Errorf("text output does not name the directory link: %q", stdout)
	}
}

// A dangling link exists — list-directory shows it — but get-file-info
// answered "failed to stat: no such file or directory", telling the agent
// there was nothing there. It now describes the link itself (os.Lstat).
func TestGetFileInfoDescribesADanglingLink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "dangling")
	mustSymlink(t, "missing.txt", link)

	doc := fileInfoJSON(t, "--path", link)

	if doc.Symlink == nil || !*doc.Symlink {
		t.Errorf("symlink = %v, want true", doc.Symlink)
	}
	if doc.Target == nil || *doc.Target != "missing.txt" {
		t.Errorf("target = %v, want %q", doc.Target, "missing.txt")
	}
	if doc.Name != "dangling" || doc.IsDir || !strings.HasPrefix(doc.Mode, "L") {
		t.Errorf("name/is_dir/mode = %q/%v/%q, want the link's own lstat info", doc.Name, doc.IsDir, doc.Mode)
	}
	if _, err := os.Stat(filepath.Join(dir, *doc.Target)); err == nil {
		t.Error("the reported target resolves; this link was meant to dangle")
	}

	stdout, _, code := runCLI(t, "--format", "text", "get-file-info", "--path", link)
	if code != -1 {
		t.Fatalf("text exit = %d: %q", code, stdout)
	}
	if !strings.Contains(stdout, "\nSymlink: missing.txt") {
		t.Errorf("text output does not name the dangling link: %q", stdout)
	}
}

// Naming the target must not become a way to look outside the sandbox:
// ValidatePath resolves the link before anything is read, so a link inside
// --allowed-dirs that points outside stays refused, and nothing about the
// outside file (its target included) is printed.
func TestGetFileInfoRefusesAnAllowedLinkThatResolvesOutside(t *testing.T) {
	allowed, outside := symlinkJail(t)
	link := filepath.Join(allowed, "filelink")

	stdout, _, code := runCLI(t, "--allowed-dirs", allowed, "--format", "json",
		"get-file-info", "--path", link)

	if code == -1 || code == 0 {
		t.Fatalf("an escaping link was described with exit %d: %q", code, stdout)
	}
	if !strings.Contains(stdout, "not within allowed directories") {
		t.Errorf("want the sandbox refusal, got %q", stdout)
	}
	if strings.Contains(stdout, outside) || strings.Contains(stdout, `"symlink"`) {
		t.Errorf("the refusal leaked the outside target: %q", stdout)
	}
}

// A regular file's output must not change at all: no symlink or target key,
// no Symlink line. Pinned byte for byte in JSON and text.
func TestGetFileInfoRegularFileIsUnchanged(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.txt")
	mustWrite(t, f, "hello")
	if err := os.Chmod(f, 0o644); err != nil {
		t.Fatal(err)
	}
	mtime := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(f, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	modified := mtime.Local().Format(time.RFC3339)

	wantJSON := fmt.Sprintf(`{
  "is_dir": false,
  "mode": "-rw-r--r--",
  "modified": %q,
  "name": "a.txt",
  "path": %q,
  "size": 5
}
`, modified, f)
	wantText := fmt.Sprintf("File: %s\nSize: 5\nMode: -rw-r--r--\nModified: %s\n", f, modified)

	for format, want := range map[string]string{"json": wantJSON, "text": wantText} {
		stdout, _, code := runCLI(t, "--format", format, "get-file-info", "--path", f)
		if code != -1 {
			t.Fatalf("%s exit = %d: %q", format, code, stdout)
		}
		if stdout != want {
			t.Errorf("%s output changed\n got: %q\nwant: %q", format, stdout, want)
		}
	}
}

// Only a missing target makes a link dangling. The lstat fallback once took
// any stat failure, so a link whose target existed behind an unsearchable
// directory, or a link loop, exited 0 with the link's own size (the length of
// the target string) and mode — a success that described the wrong thing.
// Those must stay the stat error they were.
func TestGetFileInfoKeepsTheErrorForAnUnreachableLink(t *testing.T) {
	t.Run("loop", func(t *testing.T) {
		dir := t.TempDir()
		a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
		mustSymlink(t, b, a)
		mustSymlink(t, a, b)

		stdout, _, code := runCLI(t, "--format", "json", "get-file-info", "--path", a)

		if code == -1 || code == 0 {
			t.Fatalf("a link loop was described with exit %d: %q", code, stdout)
		}
		if !strings.Contains(stdout, "failed to stat") || strings.Contains(stdout, `"symlink"`) {
			t.Errorf("want the stat error, got %q", stdout)
		}
	})

	t.Run("target behind an unsearchable directory", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores directory permissions")
		}
		dir := t.TempDir()
		secret := filepath.Join(dir, "secret")
		if err := os.Mkdir(secret, 0o755); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, filepath.Join(secret, "f"), "hi")
		link := filepath.Join(dir, "link")
		mustSymlink(t, filepath.Join(secret, "f"), link)
		if err := os.Chmod(secret, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(secret, 0o755) })

		stdout, _, code := runCLI(t, "--format", "json", "get-file-info", "--path", link)

		if code == -1 || code == 0 {
			t.Fatalf("an unreachable target was described with exit %d: %q", code, stdout)
		}
		if !strings.Contains(stdout, "failed to stat") || strings.Contains(stdout, `"symlink"`) {
			t.Errorf("want the stat error, got %q", stdout)
		}
	})
}
