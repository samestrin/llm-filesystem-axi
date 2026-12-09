package commands

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type symlinkTextCommandCase struct {
	name string
	args func(string, string) []string
}

func symlinkTextCommandCases() []symlinkTextCommandCase {
	return []symlinkTextCommandCase{
		{
			name: "write-file",
			args: func(link, content string) []string {
				return []string{"write-file", "--path", link, "--content", content}
			},
		},
		{
			name: "write-multiple-files",
			args: func(link, content string) []string {
				return []string{"write-multiple-files", "--files", fmt.Sprintf(`[{"path":%q,"content":%q}]`, link, content)}
			},
		},
		{
			name: "large-write-file",
			args: func(link, content string) []string {
				return []string{"large-write-file", "--path", link, "--content", content}
			},
		},
	}
}

// Text callers must see the resolved file changed by a write, just as JSON
// callers do. These cases cover both an existing target and a dangling link
// whose target the write creates; omitting the line reports only the link name.
func TestWriteCommandsTextNameSymlinkTargets(t *testing.T) {
	for _, tc := range symlinkTextCommandCases() {
		for _, live := range []bool{true, false} {
			state := "dangling"
			if live {
				state = "live"
			}
			t.Run(tc.name+"/"+state, func(t *testing.T) {
				dir := t.TempDir()
				target := filepath.Join(dir, "target.txt")
				link := filepath.Join(dir, "link.txt")
				if live {
					mustWrite(t, target, "old")
				}
				mustSymlink(t, filepath.Base(target), link)

				stdout, _, code := runCLI(t, append([]string{"--format", "text"}, tc.args(link, "new content")...)...)
				if code != -1 {
					t.Fatalf("command exit = %d, want success\n%s", code, stdout)
				}
				resolvedTarget, err := filepath.EvalSymlinks(target)
				if err != nil {
					t.Fatalf("resolve written target: %v", err)
				}
				if !strings.Contains(stdout, "\nSymlink: "+resolvedTarget) {
					t.Errorf("text output does not name the resolved target %q\n%s", resolvedTarget, stdout)
				}
				content, err := os.ReadFile(target)
				if err != nil {
					t.Fatalf("read target: %v", err)
				}
				if string(content) != "new content" {
					t.Errorf("target content = %q, want %q", content, "new content")
				}
				info, err := os.Lstat(link)
				if err != nil {
					t.Fatalf("lstat link: %v", err)
				}
				if info.Mode()&os.ModeSymlink == 0 {
					t.Error("write replaced the link with a regular file")
				}
			})
		}
	}
}
