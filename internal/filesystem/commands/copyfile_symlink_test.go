package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// copyResultDoc is the JSON body of copy-file, with the symlink fields as
// pointers so a test can tell an absent key from a zero value.
type copyResultDoc struct {
	Source        string  `json:"source"`
	Destination   string  `json:"destination"`
	Success       bool    `json:"success"`
	SourceSymlink *bool   `json:"source_symlink"`
	Followed      *string `json:"followed"`
}

func copyFileJSON(t *testing.T, source, dest string) copyResultDoc {
	t.Helper()
	stdout, _, code := runCLI(t, "--format", "json", "copy-file", "--source", source, "--dest", dest)
	if code != -1 {
		t.Fatalf("exit = %d, want success: %q", code, stdout)
	}
	var doc copyResultDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, stdout)
	}
	return doc
}

func mustEvalSymlinks(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// Epic 32 T2: copy-file of a link copied the target's bytes and said only
// "Copy completed successfully", so an agent could not tell that a link was
// followed rather than copied. The result now says so and names the file
// whose content was copied; the destination is a regular file, not a link.
func TestCopyFileFromAFileLinkNamesTheFollowedTarget(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "real.txt"), "target bytes")
	link := filepath.Join(dir, "link.txt")
	mustSymlink(t, "real.txt", link)
	dst := filepath.Join(dir, "copy.txt")

	doc := copyFileJSON(t, link, dst)

	if doc.SourceSymlink == nil || !*doc.SourceSymlink {
		t.Errorf("source_symlink = %v, want true", doc.SourceSymlink)
	}
	want := mustEvalSymlinks(t, filepath.Join(dir, "real.txt"))
	if doc.Followed == nil || *doc.Followed != want {
		t.Errorf("followed = %v, want %q", doc.Followed, want)
	}
	info, err := os.Lstat(dst)
	if err != nil {
		t.Fatalf("destination missing: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Errorf("destination mode = %v, want a regular file", info.Mode())
	}
	assertFileContent(t, dst, "target bytes")
	// The link itself is untouched.
	if got, err := os.Readlink(link); err != nil || got != "real.txt" {
		t.Errorf("link text = %q (err %v), want %q", got, err, "real.txt")
	}
}

// Epic 32 T2: a link to a directory copies the directory's contents. The
// destination is a real directory holding the entries, and the result names
// the directory that was followed.
func TestCopyFileFromADirectoryLinkNamesTheFollowedTarget(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "realdir")
	if err := os.Mkdir(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(realDir, "a.txt"), "alpha")
	link := filepath.Join(dir, "dirlink")
	mustSymlink(t, "realdir", link)
	dst := filepath.Join(dir, "copied")

	doc := copyFileJSON(t, link, dst)

	if doc.SourceSymlink == nil || !*doc.SourceSymlink {
		t.Errorf("source_symlink = %v, want true", doc.SourceSymlink)
	}
	want := mustEvalSymlinks(t, realDir)
	if doc.Followed == nil || *doc.Followed != want {
		t.Errorf("followed = %v, want %q", doc.Followed, want)
	}
	info, err := os.Lstat(dst)
	if err != nil {
		t.Fatalf("destination missing: %v", err)
	}
	if !info.IsDir() {
		t.Errorf("destination mode = %v, want a real directory", info.Mode())
	}
	assertFileContent(t, filepath.Join(dst, "a.txt"), "alpha")
}

// Epic 32 T2: a plain source must not carry the symlink fields, or every copy
// would claim a link was followed.
func TestCopyFileFromARegularFileHasNoSymlinkFields(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "plain.txt")
	mustWrite(t, src, "plain")
	dst := filepath.Join(dir, "copy.txt")

	doc := copyFileJSON(t, src, dst)

	if doc.SourceSymlink != nil {
		t.Errorf("source_symlink = %v, want absent", *doc.SourceSymlink)
	}
	if doc.Followed != nil {
		t.Errorf("followed = %q, want absent", *doc.Followed)
	}
	assertFileContent(t, dst, "plain")
}

// Epic 32 T2, AC1: the fields reach TOON and text as well as JSON.
func TestCopyFileFromALinkNamesTheTargetInTOONAndText(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "real.txt"), "x")
	link := filepath.Join(dir, "link.txt")
	mustSymlink(t, "real.txt", link)
	want := mustEvalSymlinks(t, filepath.Join(dir, "real.txt"))

	toon, _, code := runCLI(t, "copy-file", "--source", link, "--dest", filepath.Join(dir, "t.txt"))
	if code != -1 {
		t.Fatalf("toon exit = %d: %s", code, toon)
	}
	if !hasTOONField(toon, "source_symlink") || !strings.Contains(toon, "source_symlink: true") {
		t.Errorf("toon lacks source_symlink: true:\n%s", toon)
	}
	if !hasTOONField(toon, "followed") || !strings.Contains(toon, want) {
		t.Errorf("toon lacks followed %q:\n%s", want, toon)
	}

	text, _, code := runCLI(t, "--format", "text", "copy-file", "--source", link, "--dest", filepath.Join(dir, "x.txt"))
	if code != -1 {
		t.Fatalf("text exit = %d: %s", code, text)
	}
	if !strings.Contains(text, "symlink") || !strings.Contains(text, want) {
		t.Errorf("text = %q, want it to say the source was a symlink and name %q", text, want)
	}
}

// Epic 32 T2: a dangling source was refused as "source does not exist: stat
// <link>", which names the link and not the target that is missing. The
// refusal stays; the message now names the dead target too, and nothing is
// created at the destination.
func TestCopyFileFromADanglingLinkNamesTheDeadTarget(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "dead.txt")
	mustSymlink(t, "nowhere.txt", link)
	dst := filepath.Join(dir, "copy.txt")

	stdout, _, code := runCLI(t, "--format", "json", "copy-file", "--source", link, "--dest", dst)

	if code != 1 {
		t.Errorf("exit = %d, want 1: %s", code, stdout)
	}
	if !strings.Contains(stdout, link) {
		t.Errorf("body = %s, want the link %s named", stdout, link)
	}
	if !strings.Contains(stdout, "nowhere.txt") {
		t.Errorf("body = %s, want the dead target nowhere.txt named", stdout)
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Errorf("destination exists after a refused copy (lstat err = %v)", err)
	}
}

// assertDeadLinkRefusal checks a refused copy of an unresolvable link: exit 1,
// every name in want appears in the message, and nothing was created.
func assertDeadLinkRefusal(t *testing.T, link, dst string, want ...string) {
	t.Helper()
	stdout, _, code := runCLI(t, "--format", "json", "copy-file", "--source", link, "--dest", dst)
	if code != 1 {
		t.Errorf("exit = %d, want 1: %s", code, stdout)
	}
	for _, w := range append([]string{link}, want...) {
		if !strings.Contains(stdout, w) {
			t.Errorf("body = %s, want %q named", stdout, w)
		}
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Errorf("destination exists after a refused copy (lstat err = %v)", err)
	}
}

// Epic 32 T2 review: a link whose target sits under a regular file fails stat
// with ENOTDIR, not ENOENT, and fell through to "stat <link>: not a
// directory", naming neither the link as a link nor its dead target.
func TestCopyFileFromALinkUnderAFileNamesTheDeadTarget(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "a"), "file, not a directory")
	link := filepath.Join(dir, "e")
	mustSymlink(t, "a/child", link)

	assertDeadLinkRefusal(t, link, filepath.Join(dir, "copy.txt"), "a/child", "symlink")
}

// Epic 32 T2 review: in a chain A -> B -> missing the message said B "does
// not exist", though B is a link that is there. The target that is actually
// missing is named.
func TestCopyFileFromADanglingChainNamesTheFinalDeadTarget(t *testing.T) {
	dir := t.TempDir()
	mustSymlink(t, "missing.txt", filepath.Join(dir, "b"))
	link := filepath.Join(dir, "a")
	mustSymlink(t, "b", link)

	assertDeadLinkRefusal(t, link, filepath.Join(dir, "copy.txt"), filepath.Join(dir, "missing.txt"))
}

// Epic 32 T2 review: a link loop is refused and still names the link as one.
func TestCopyFileFromALinkLoopIsRefused(t *testing.T) {
	dir := t.TempDir()
	mustSymlink(t, "b", filepath.Join(dir, "a"))
	mustSymlink(t, "a", filepath.Join(dir, "b"))

	assertDeadLinkRefusal(t, filepath.Join(dir, "a"), filepath.Join(dir, "copy.txt"), "symlink")
}
