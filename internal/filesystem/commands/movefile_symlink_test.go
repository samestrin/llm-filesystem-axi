package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// moveResultDoc is the JSON body of move-file, with the symlink fields as
// pointers so a test can tell an absent key from a zero value.
type moveResultDoc struct {
	Source                 string  `json:"source"`
	Destination            string  `json:"destination"`
	Success                bool    `json:"success"`
	Symlink                *bool   `json:"symlink"`
	Target                 *string `json:"target"`
	RelativeTargetMayBreak *bool   `json:"relative_target_may_break"`
}

func moveFileJSON(t *testing.T, source, dest string) moveResultDoc {
	t.Helper()
	stdout, _, code := runCLI(t, "--format", "json", "move-file", "--source", source, "--dest", dest)
	if code != -1 {
		t.Fatalf("exit = %d, want success: %q", code, stdout)
	}
	var doc moveResultDoc
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, stdout)
	}
	return doc
}

// assertMovedLink checks the link itself was moved: the source is gone, the
// destination is a link, and its text is exactly what the source held.
func assertMovedLink(t *testing.T, src, dst, text string) {
	t.Helper()
	if _, err := os.Lstat(src); !os.IsNotExist(err) {
		t.Errorf("source still present after the move (lstat err = %v)", err)
	}
	info, err := os.Lstat(dst)
	if err != nil {
		t.Fatalf("destination missing: %v", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("destination mode = %v, want a symlink", info.Mode())
	}
	if got, err := os.Readlink(dst); err != nil || got != text {
		t.Errorf("moved link text = %q (err %v), want %q", got, err, text)
	}
}

func assertMoveSymlinkFields(t *testing.T, doc moveResultDoc, text string, mayBreak bool) {
	t.Helper()
	if doc.Symlink == nil || !*doc.Symlink {
		t.Errorf("symlink = %v, want true", doc.Symlink)
	}
	if doc.Target == nil || *doc.Target != text {
		t.Errorf("target = %v, want %q", doc.Target, text)
	}
	if mayBreak {
		if doc.RelativeTargetMayBreak == nil || !*doc.RelativeTargetMayBreak {
			t.Errorf("relative_target_may_break = %v, want true", doc.RelativeTargetMayBreak)
		}
	} else if doc.RelativeTargetMayBreak != nil {
		t.Errorf("relative_target_may_break = %v, want absent", *doc.RelativeTargetMayBreak)
	}
}

// Epic 32 T3: move-file of a link moved the link and said only "Move completed
// successfully", so an agent could not tell a link was moved rather than a
// file. A rename in the same directory keeps a relative link pointing where it
// did, so the result names the link text and raises no warning.
func TestMoveFileOfAFileLinkInTheSameDirectoryNamesTheLink(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "real.txt"), "target bytes")
	link := filepath.Join(dir, "link.txt")
	mustSymlink(t, "real.txt", link)
	dst := filepath.Join(dir, "renamed.txt")

	doc := moveFileJSON(t, link, dst)

	assertMoveSymlinkFields(t, doc, "real.txt", false)
	assertMovedLink(t, link, dst, "real.txt")
	assertFileContent(t, filepath.Join(dir, "real.txt"), "target bytes")
}

// Epic 32 T3: a relative link moved to another directory keeps its text, which
// now resolves against the new directory: real.txt beside the link is not
// real.txt in sub/. The result says the target may break.
func TestMoveFileOfAFileLinkToAnotherDirectoryWarnsTheTargetMayBreak(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "real.txt"), "target bytes")
	link := filepath.Join(dir, "link.txt")
	mustSymlink(t, "real.txt", link)
	dst := filepath.Join(dir, "sub", "link.txt")

	doc := moveFileJSON(t, link, dst)

	assertMoveSymlinkFields(t, doc, "real.txt", true)
	assertMovedLink(t, link, dst, "real.txt")
	assertFileContent(t, filepath.Join(dir, "real.txt"), "target bytes")
}

// Epic 32 T3: an absolute link resolves the same from anywhere, so a move to
// another directory raises no warning.
func TestMoveFileOfAnAbsoluteLinkToAnotherDirectoryDoesNotWarn(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.txt")
	mustWrite(t, real, "target bytes")
	link := filepath.Join(dir, "link.txt")
	mustSymlink(t, real, link)
	dst := filepath.Join(dir, "sub", "link.txt")

	doc := moveFileJSON(t, link, dst)

	assertMoveSymlinkFields(t, doc, real, false)
	assertMovedLink(t, link, dst, real)
}

// Epic 32 T3: a link to a directory is moved as a link, not as the directory;
// the directory and its contents stay where they were.
func TestMoveFileOfADirectoryLinkInTheSameDirectoryNamesTheLink(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "realdir")
	if err := os.Mkdir(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(realDir, "a.txt"), "alpha")
	link := filepath.Join(dir, "dirlink")
	mustSymlink(t, "realdir", link)
	dst := filepath.Join(dir, "renamedlink")

	doc := moveFileJSON(t, link, dst)

	assertMoveSymlinkFields(t, doc, "realdir", false)
	assertMovedLink(t, link, dst, "realdir")
	assertFileContent(t, filepath.Join(realDir, "a.txt"), "alpha")
}

// Epic 32 T3: a relative directory link moved to another directory warns.
func TestMoveFileOfADirectoryLinkToAnotherDirectoryWarnsTheTargetMayBreak(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "realdir")
	if err := os.Mkdir(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(realDir, "a.txt"), "alpha")
	link := filepath.Join(dir, "dirlink")
	mustSymlink(t, "realdir", link)
	dst := filepath.Join(dir, "elsewhere", "dirlink")

	doc := moveFileJSON(t, link, dst)

	assertMoveSymlinkFields(t, doc, "realdir", true)
	assertMovedLink(t, link, dst, "realdir")
	assertFileContent(t, filepath.Join(realDir, "a.txt"), "alpha")
}

// Epic 32 T3: a plain source must not carry the symlink fields, or every move
// would claim a link was moved.
func TestMoveFileOfARegularFileHasNoSymlinkFields(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "plain.txt")
	mustWrite(t, src, "plain")
	dst := filepath.Join(dir, "sub", "plain.txt")

	doc := moveFileJSON(t, src, dst)

	if doc.Symlink != nil || doc.Target != nil || doc.RelativeTargetMayBreak != nil {
		t.Errorf("symlink fields = %v %v %v, want all absent", doc.Symlink, doc.Target, doc.RelativeTargetMayBreak)
	}
	assertFileContent(t, dst, "plain")
}

// Epic 32 T3, AC1: the fields reach TOON and text as well as JSON.
func TestMoveFileOfALinkNamesItInTOONAndText(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "real.txt"), "x")
	first := filepath.Join(dir, "first.txt")
	mustSymlink(t, "real.txt", first)

	toonDst := filepath.Join(dir, "sub", "first.txt")
	toon, _, code := runCLI(t, "move-file", "--source", first, "--dest", toonDst)
	if code != -1 {
		t.Fatalf("toon exit = %d: %s", code, toon)
	}
	for _, line := range []string{"symlink: true", "target: real.txt", "relative_target_may_break: true"} {
		field := line[:strings.Index(line, ":")]
		if !hasTOONField(toon, field) || !strings.Contains(toon, line) {
			t.Errorf("toon lacks %q:\n%s", line, toon)
		}
	}
	assertMovedLink(t, first, toonDst, "real.txt")

	second := filepath.Join(dir, "second.txt")
	mustSymlink(t, "real.txt", second)
	textDst := filepath.Join(dir, "other", "second.txt")
	text, _, code := runCLI(t, "--format", "text", "move-file", "--source", second, "--dest", textDst)
	if code != -1 {
		t.Fatalf("text exit = %d: %s", code, text)
	}
	if !strings.Contains(text, "symlink") || !strings.Contains(text, "real.txt") || !strings.Contains(text, "may") {
		t.Errorf("text = %q, want it to say the source was a symlink to real.txt that may break", text)
	}
	assertMovedLink(t, second, textDst, "real.txt")
}

// Epic 32 T3: a dangling source stays refused, as before, and is not moved.
func TestMoveFileOfADanglingLinkIsStillRefused(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "dead.txt")
	mustSymlink(t, "nowhere.txt", link)
	dst := filepath.Join(dir, "moved.txt")

	stdout, _, code := runCLI(t, "--format", "json", "move-file", "--source", link, "--dest", dst)

	if code != 1 {
		t.Errorf("exit = %d, want 1: %s", code, stdout)
	}
	if !strings.Contains(stdout, "source does not exist") {
		t.Errorf("body = %s, want the source-does-not-exist refusal", stdout)
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Errorf("destination exists after a refused move (lstat err = %v)", err)
	}
	if got, err := os.Readlink(link); err != nil || got != "nowhere.txt" {
		t.Errorf("source link = %q (err %v), want it left in place", got, err)
	}
}

// Epic 32 T3 review: a link renamed in its own directory takes the plain
// symlink branch of the text output, not the may-break one. That branch must
// name the link and its target and must not warn that the target may break.
func TestMoveFileOfALinkInTheSameDirectoryNamesItInText(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "real.txt"), "x")
	link := filepath.Join(dir, "link.txt")
	mustSymlink(t, "real.txt", link)
	dst := filepath.Join(dir, "renamed.txt")

	text, _, code := runCLI(t, "--format", "text", "move-file", "--source", link, "--dest", dst)
	if code != -1 {
		t.Fatalf("text exit = %d: %s", code, text)
	}
	if !strings.Contains(text, "symlink to real.txt") {
		t.Errorf("text = %q, want it to say the source was a symlink to real.txt", text)
	}
	if strings.Contains(text, "may break") {
		t.Errorf("text = %q, want no may-break warning for a same-directory move", text)
	}
	assertMovedLink(t, link, dst, "real.txt")
}
