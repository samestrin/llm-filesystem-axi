package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// escapingLink lays out root/in, the allowed dir, and root/out beside it:
//
//	in/l      -> ../out/o.txt   (a link whose target is outside in)
//	in/k      -> real/k.txt     (a link whose target is inside in)
//	in/real/k.txt, out/o.txt    both "a\nb\n"
func escapingLink(t *testing.T) (in, link, out, inLink, inTarget string) {
	t.Helper()
	root := t.TempDir()
	in = filepath.Join(root, "in")
	out = filepath.Join(root, "out", "o.txt")
	inTarget = filepath.Join(in, "real", "k.txt")
	mustWrite(t, out, "a\nb\n")
	mustWrite(t, inTarget, "a\nb\n")
	link = filepath.Join(in, "l")
	inLink = filepath.Join(in, "k")
	mustSymlink(t, filepath.Join("..", "out", "o.txt"), link)
	mustSymlink(t, filepath.Join("real", "k.txt"), inLink)
	return in, link, out, inLink, inTarget
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Epic 37 T4: with --allowed-dirs in and in/l -> ../out/o.txt, an edit of in/l
// was refused only by the generic check on the link's path, whose message named
// in/l alone, so a caller could not see that the link led outside or where to.
// The refusal now names the link and the target it resolves to, the edit exits
// non-zero, and out/o.txt is byte-identical afterwards.
//
// search-and-replace given the link itself as --path is refused the same way.
func TestEditCommandsRefuseLinkOutsideAllowedDirs(t *testing.T) {
	cases := append(editSymlinkCases(), editSymlinkCase{"edit-multiple-blocks", func(p string) []string {
		return multiEditArgs(p, false)
	}}, editSymlinkCase{"search-and-replace", func(p string) []string {
		return []string{"search-and-replace", "--path", p, "--pattern", "a", "--replacement", "x"}
	}})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, link, out, _, _ := escapingLink(t)
			stdout, stderr, code := runCLI(t, append([]string{"--allowed-dirs", in}, tc.args(link)...)...)
			if code != 2 {
				t.Fatalf("exit = %d, want 2, a refusal\n%s%s", code, stdout, stderr)
			}
			assertFileContent(t, out, "a\nb\n")
			msg := stdout + stderr
			if !strings.Contains(msg, link) || !strings.Contains(msg, realPath(t, out)) {
				t.Errorf("refusal does not name the link %s and its target %s\n%s", link, realPath(t, out), msg)
			}
			if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Errorf("the link is no longer a link: %v", err)
			}
		})
	}
}

// The refusal is for links that lead outside: a link whose target is inside
// --allowed-dirs edits its target as before.
func TestEditCommandsEditLinkInsideAllowedDirs(t *testing.T) {
	cases := append(editSymlinkCases(), editSymlinkCase{"edit-multiple-blocks", func(p string) []string {
		return multiEditArgs(p, false)
	}}, editSymlinkCase{"search-and-replace", func(p string) []string {
		return []string{"search-and-replace", "--path", p, "--pattern", "a", "--replacement", "x"}
	}})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, _, out, inLink, inTarget := escapingLink(t)
			stdout, stderr, code := runCLI(t, append([]string{"--allowed-dirs", in}, tc.args(inLink)...)...)
			if code != -1 {
				t.Fatalf("exit = %d, want success\n%s%s", code, stdout, stderr)
			}
			assertFileContent(t, inTarget, "x\nb\n")
			assertFileContent(t, out, "a\nb\n")
		})
	}
}

// Epic 37 T4: search-and-replace checked only its root against --allowed-dirs,
// so a link in the tree to a file outside it was written through and the
// outside file changed. Such a link is now listed under skipped, naming the
// target, and not written; a link inside the allowed dir is still replaced
// through.
func TestSearchAndReplaceSkipsLinkOutsideAllowedDirs(t *testing.T) {
	for _, dryRun := range []bool{false, true} {
		name := "write"
		if dryRun {
			name = "dry-run"
		}
		t.Run(name, func(t *testing.T) {
			in, link, out, inLink, inTarget := escapingLink(t)
			args := []string{"--allowed-dirs", in, "--format", "json",
				"search-and-replace", "--path", in, "--pattern", "a", "--replacement", "x"}
			if dryRun {
				args = append(args, "--dry-run")
			}
			stdout, stderr, code := runCLI(t, args...)
			if code != -1 {
				t.Fatalf("exit = %d, want success\n%s%s", code, stdout, stderr)
			}
			assertFileContent(t, out, "a\nb\n")
			if !dryRun {
				assertFileContent(t, inTarget, "x\nb\n")
			}

			var got struct {
				Results []struct {
					Path string `json:"path"`
				} `json:"results"`
				Skipped []struct {
					Path   string `json:"path"`
					Reason string `json:"reason"`
				} `json:"skipped"`
			}
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatalf("decode JSON: %v\n%s", err, stdout)
			}
			var skipped bool
			for _, s := range got.Skipped {
				if s.Path == link {
					skipped = true
					if !strings.Contains(s.Reason, realPath(t, out)) || !strings.Contains(s.Reason, "allowed directories") {
						t.Errorf("skipped reason %q does not name the target %s and the allowed dirs", s.Reason, realPath(t, out))
					}
				}
			}
			if !skipped {
				t.Errorf("skipped = %+v, want %s listed", got.Skipped, link)
			}
			var inside bool
			for _, r := range got.Results {
				if r.Path == link {
					t.Errorf("results list the refused link %s", link)
				}
				inside = inside || r.Path == inLink
			}
			if !inside {
				t.Errorf("results = %+v, want the inside link %s", got.Results, inLink)
			}
		})
	}
}
