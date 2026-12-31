//go:build !windows

package commands

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 51 T2: an unreadable source subtree must be a whole-run preflight error,
// not a partial sync that has already copied the entries before it. The dry run
// used to report a per-entry failure too, so asserting the top-level Error body
// is what makes both modes fail without checkTreeDestRegular.
func TestSyncDirectoriesRefusesAnUnreadableSourceTreeBeforeWriting(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	for _, run := range []struct {
		name string
		args []string
	}{
		{name: "dry run", args: []string{"--dry-run"}},
		{name: "real run", args: []string{"--confirm"}},
	} {
		t.Run(run.name, func(t *testing.T) {
			src, dst, locked, fifo := unreadableSourceTrees(t, 0o000)
			args := append([]string{"--format", "text", "sync-directories", "--source", src, "--dest", dst}, run.args...)

			stdout, _, code := runCLI(t, args...)
			if code != 1 {
				t.Errorf("exit = %d, want 1: %s", code, stdout)
			}
			if !strings.HasPrefix(stdout, "Error: ") {
				t.Errorf("output = %q, want a whole-run preflight error rather than a partial sync result", stdout)
			}
			if !strings.Contains(stdout, locked) {
				t.Errorf("output %q does not name the unreadable path %s", stdout, locked)
			}
			assertUnreadableTreeRefusalLeftDestination(t, src, dst, fifo)
		})
	}
}

// Epic 51 T2: a nested destination FIFO refuses the entire sync in both modes,
// before the replacement gate as well as before any write. The write-loop
// refusal remains only as a backstop for a destination that changes later.
func TestSyncDirectoriesRefusesANestedDestinationFIFOBeforeWriting(t *testing.T) {
	for _, run := range []struct {
		name string
		args []string
	}{
		{name: "dry run", args: []string{"--dry-run"}},
		{name: "real run without confirm"},
		{name: "real run with confirm", args: []string{"--confirm"}},
	} {
		t.Run(run.name, func(t *testing.T) {
			root := t.TempDir()
			src := filepath.Join(root, "src")
			dst := filepath.Join(root, "dst")
			for _, dir := range []string{filepath.Join(src, "sub"), filepath.Join(dst, "sub")} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{"a.txt", filepath.Join("sub", "pipe"), "z.txt"} {
				if err := os.WriteFile(filepath.Join(src, name), []byte("new"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			fifo := fifoIn(t, filepath.Join(dst, "sub"), "pipe")
			args := append([]string{"--format", "text", "sync-directories", "--source", src, "--dest", dst}, run.args...)

			stdout, _, code := runCLI(t, args...)
			if code != 1 {
				t.Errorf("exit = %d, want 1: %s", code, stdout)
			}
			if !strings.HasPrefix(stdout, "Error: ") || !strings.Contains(stdout, "not a regular file: "+fifo) {
				t.Errorf("output = %q, want a preflight error naming %s", stdout, fifo)
			}
			for _, name := range []string{"a.txt", "z.txt"} {
				if _, err := os.Lstat(filepath.Join(dst, name)); !os.IsNotExist(err) {
					t.Errorf("%s was written by a refused sync (lstat err = %v)", name, err)
				}
			}
			if info, err := os.Lstat(fifo); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
				t.Errorf("destination FIFO was not preserved (info = %v, err = %v)", info, err)
			}
		})
	}
}

// Epic 59 T2: a sync into its own source is a malformed request, exit 2, as the
// docs promise. The tree preflights ran first, so whatever else they met at the
// destination answered instead: a pipe where a file would be written reported
// "not a regular file" and exit 1, and never said the destination was the
// caller's own source.
func TestSyncDirectoriesIntoItselfIsAUsageErrorWhateverIsAtTheDestination(t *testing.T) {
	for _, tc := range []struct {
		name  string
		plant func(t *testing.T, dst string)
	}{
		{"a pipe at a destination path", func(t *testing.T, dst string) {
			fifoIn(t, dst, "a.txt")
		}},
		{"an unreadable directory", func(t *testing.T, dst string) {
			if os.Geteuid() == 0 {
				t.Skip("root ignores directory permissions")
			}
			locked := filepath.Join(dst, "locked")
			if err := os.Mkdir(locked, 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(locked, 0o755) })
		}},
		{"a link out of the allowed directories", func(t *testing.T, dst string) {
			if err := os.Symlink(t.TempDir(), filepath.Join(dst, "out")); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		for _, run := range []struct {
			name string
			args []string
		}{
			{name: "dry run", args: []string{"--dry-run"}},
			{name: "real run without confirm"},
			{name: "real run with confirm", args: []string{"--confirm"}},
		} {
			t.Run(tc.name+"/"+run.name, func(t *testing.T) {
				src := filepath.Join(t.TempDir(), "src")
				dst := filepath.Join(src, "inner")
				mustWrite(t, filepath.Join(src, "a.txt"), "new")
				mustWrite(t, filepath.Join(src, "z.txt"), "new")
				mustWrite(t, filepath.Join(dst, "z.txt"), "old")
				tc.plant(t, dst)
				before := treeModes(t, src)

				args := append([]string{"--allowed-dirs", src, "--format", "text", "sync-directories", "--source", src, "--dest", dst}, run.args...)
				stdout, _, code := runCLI(t, args...)
				if code != 2 {
					t.Errorf("exit = %d, want 2: %s", code, stdout)
				}
				if !strings.Contains(stdout, "a directory cannot be copied into itself") {
					t.Errorf("output = %q, want the into-itself refusal", stdout)
				}
				if after := treeModes(t, src); !maps.Equal(after, before) {
					t.Errorf("the refused sync changed the tree: %v, was %v", after, before)
				}
				if got, err := os.ReadFile(filepath.Join(dst, "z.txt")); err != nil || string(got) != "old" {
					t.Errorf("z.txt = %q (err = %v), want it kept as %q", got, err, "old")
				}
			})
		}
	}
}

// treeModes maps every path under root to its mode, so an added, removed or
// replaced entry shows, a pipe swapped for a regular file included.
func treeModes(t *testing.T, root string) map[string]os.FileMode {
	t.Helper()
	modes := map[string]os.FileMode{}
	filepath.Walk(root, func(p string, info os.FileInfo, _ error) error {
		if info != nil {
			modes[p] = info.Mode()
		}
		return nil
	})
	return modes
}
