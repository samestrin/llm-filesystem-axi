package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// deleteResultDoc is one delete result, with the symlink fields as pointers so
// a test can tell an absent key from a zero value.
type deleteResultDoc struct {
	Path            string  `json:"path"`
	Success         bool    `json:"success"`
	Symlink         *bool   `json:"symlink"`
	Target          *string `json:"target"`
	TargetUntouched *bool   `json:"target_untouched"`
	Dangling        *bool   `json:"dangling"`
}

// deleteLinkCase is a link to delete: what it points at, and whether that
// exists, so the test knows which of target_untouched and dangling to expect.
type deleteLinkCase struct {
	name     string
	text     string
	make     func(t *testing.T, dir string)
	check    func(t *testing.T, dir string)
	dangling bool
}

func deleteLinkCases() []deleteLinkCase {
	return []deleteLinkCase{
		{
			name: "file link",
			text: "real.txt",
			make: func(t *testing.T, dir string) { mustWrite(t, filepath.Join(dir, "real.txt"), "target bytes") },
			check: func(t *testing.T, dir string) {
				assertFileContent(t, filepath.Join(dir, "real.txt"), "target bytes")
			},
		},
		{
			name: "directory link",
			text: "realdir",
			make: func(t *testing.T, dir string) {
				if err := os.Mkdir(filepath.Join(dir, "realdir"), 0o755); err != nil {
					t.Fatal(err)
				}
				mustWrite(t, filepath.Join(dir, "realdir", "a.txt"), "alpha")
			},
			check: func(t *testing.T, dir string) {
				assertFileContent(t, filepath.Join(dir, "realdir", "a.txt"), "alpha")
			},
		},
		{
			name:     "dangling link",
			text:     "missing.txt",
			make:     func(t *testing.T, dir string) {},
			check:    func(t *testing.T, dir string) {},
			dangling: true,
		},
	}
}

func assertDeleteSymlinkFields(t *testing.T, doc deleteResultDoc, tc deleteLinkCase) {
	t.Helper()
	if !doc.Success {
		t.Errorf("success = false, want true")
	}
	if doc.Symlink == nil || !*doc.Symlink {
		t.Errorf("symlink = %v, want true", doc.Symlink)
	}
	if doc.Target == nil || *doc.Target != tc.text {
		t.Errorf("target = %v, want %q", doc.Target, tc.text)
	}
	if tc.dangling {
		if doc.Dangling == nil || !*doc.Dangling {
			t.Errorf("dangling = %v, want true", doc.Dangling)
		}
		if doc.TargetUntouched != nil {
			t.Errorf("target_untouched = %v, want absent: there is no target", *doc.TargetUntouched)
		}
	} else {
		if doc.TargetUntouched == nil || !*doc.TargetUntouched {
			t.Errorf("target_untouched = %v, want true", doc.TargetUntouched)
		}
		if doc.Dangling != nil {
			t.Errorf("dangling = %v, want absent: the target exists", *doc.Dangling)
		}
	}
}

func assertLinkGone(t *testing.T, link string) {
	t.Helper()
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Errorf("the link is still there (lstat err = %v)", err)
	}
}

// Epic 32 T4: delete-file of a link removed the link and said only "Deleted
// <path>", so an agent could not tell a link had gone rather than a file, nor
// whether what it pointed at survived. The result names the link text, and
// says the target was left alone when there is one, or that there was none.
func TestDeleteFileOfASymlinkNamesTheLinkAndItsTarget(t *testing.T) {
	for _, tc := range deleteLinkCases() {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.make(t, dir)
			link := filepath.Join(dir, "link")
			mustSymlink(t, tc.text, link)

			stdout, _, code := runCLI(t, "--format", "json", "delete-file", "--path", link, "--confirm")
			if code != -1 {
				t.Fatalf("exit = %d, want success: %q", code, stdout)
			}
			var doc deleteResultDoc
			if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
				t.Fatalf("not JSON: %v\n%s", err, stdout)
			}

			assertDeleteSymlinkFields(t, doc, tc)
			assertLinkGone(t, link)
			tc.check(t, dir)
		})
	}
}

// Epic 32 T4: the text format is read by people and agents alike, so the same
// facts appear there: that it was a link, its text, and whether the target
// survived or never existed. The path is stripped first, because t.TempDir puts
// the test name in it.
func TestDeleteFileOfASymlinkSaysSoInText(t *testing.T) {
	for _, tc := range deleteLinkCases() {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			tc.make(t, dir)
			link := filepath.Join(dir, "link")
			mustSymlink(t, tc.text, link)

			stdout, _, code := runCLI(t, "--format", "text", "delete-file", "--path", link, "--confirm")
			if code != -1 {
				t.Fatalf("exit = %d, want success: %q", code, stdout)
			}
			body := strings.ReplaceAll(stdout, link, "<link>")
			if !strings.Contains(body, "symlink") || !strings.Contains(body, `"`+tc.text+`"`) {
				t.Errorf("text does not name the link and its target %q:\n%s", tc.text, stdout)
			}
			want, notWant := "target untouched", "dangling"
			if tc.dangling {
				want, notWant = notWant, want
			}
			if !strings.Contains(body, want) || strings.Contains(body, notWant) {
				t.Errorf("text should say %q and not %q:\n%s", want, notWant, stdout)
			}
			assertLinkGone(t, link)
			tc.check(t, dir)
		})
	}
}

// Epic 32 T4: a plain file is not a link, and its delete carries none of the
// link fields, so symlink: true cannot be read off every delete.
func TestDeleteFileOfARegularFileCarriesNoSymlinkFields(t *testing.T) {
	f := newTempFile(t)

	stdout, _, code := runCLI(t, "--format", "json", "delete-file", "--path", f, "--confirm")
	if code != -1 {
		t.Fatalf("exit = %d: %q", code, stdout)
	}
	for _, key := range []string{`"symlink"`, `"target"`, `"target_untouched"`, `"dangling"`} {
		if strings.Contains(stdout, key) {
			t.Errorf("a regular-file delete carries %s:\n%s", key, stdout)
		}
	}
}

// Epic 32 T4: batch-file-operations routes delete entries to the same
// DeleteFile, and each entry carries its result, so a batch delete of a link
// says what delete-file says. All three kinds of link run in one batch so a
// result attached to the wrong entry is caught.
func TestBatchDeleteOfSymlinksNamesEachLinkAndItsTarget(t *testing.T) {
	dir := t.TempDir()
	cases := deleteLinkCases()
	var ops []map[string]string
	for i, tc := range cases {
		tc.make(t, dir)
		link := filepath.Join(dir, "link"+string(rune('a'+i)))
		mustSymlink(t, tc.text, link)
		ops = append(ops, map[string]string{"operation": "delete", "source": link})
	}
	raw, err := json.Marshal(ops)
	if err != nil {
		t.Fatal(err)
	}

	stdout, _, code := runCLI(t, "--format", "json", "batch-file-operations", "--operations", string(raw), "--confirm")
	if code != -1 {
		t.Fatalf("exit = %d, want success: %q", code, stdout)
	}
	var doc struct {
		Success    int               `json:"success"`
		Failed     int               `json:"failed"`
		Operations []deleteResultDoc `json:"operations"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, stdout)
	}
	if doc.Success != len(cases) || len(doc.Operations) != len(cases) {
		t.Fatalf("success = %d, entries = %d, want %d\n%s", doc.Success, len(doc.Operations), len(cases), stdout)
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertDeleteSymlinkFields(t, doc.Operations[i], tc)
			assertLinkGone(t, ops[i]["source"])
			tc.check(t, dir)
		})
	}

	// The text summary names each deleted link too, or the text format alone
	// would report "3 success" and nothing about the links.
	dir2 := t.TempDir()
	var ops2 []map[string]string
	for i, tc := range cases {
		tc.make(t, dir2)
		link := filepath.Join(dir2, "link"+string(rune('a'+i)))
		mustSymlink(t, tc.text, link)
		ops2 = append(ops2, map[string]string{"operation": "delete", "source": link})
	}
	raw, err = json.Marshal(ops2)
	if err != nil {
		t.Fatal(err)
	}
	stdout, _, code = runCLI(t, "--format", "text", "batch-file-operations", "--operations", string(raw), "--confirm")
	if code != -1 {
		t.Fatalf("text: exit = %d: %q", code, stdout)
	}
	body := strings.ReplaceAll(stdout, dir2, "<dir>")
	for i, tc := range cases {
		want := "target untouched"
		if tc.dangling {
			want = "dangling"
		}
		line := ""
		for _, l := range strings.Split(body, "\n") {
			if strings.Contains(l, filepath.Base(ops2[i]["source"])+" ") {
				line = l
			}
		}
		if !strings.Contains(line, `"`+tc.text+`"`) || !strings.Contains(line, want) {
			t.Errorf("text for %s should name %q and say %q:\n%s", tc.name, tc.text, want, stdout)
		}
	}
}
