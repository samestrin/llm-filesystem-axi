package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 33 T2: copy-file with the source as its own destination exited 0 with
// "Copied a to a", having copied nothing. Without --confirm the overwrite gate
// offered a --confirm re-run, which then "succeeded" at nothing — and onto a
// hard link split the link. It is a malformed request, so exit 2 naming the
// same file, with no --confirm hint either way, and the bytes left as they were.
func TestCopyFileOntoTheSameFileIsRefused(t *testing.T) {
	cases := []struct {
		name string
		// setup returns the source and destination to pass.
		setup func(t *testing.T, d string) (src, dst string)
	}{
		{"same path", func(t *testing.T, d string) (string, string) {
			f := filepath.Join(d, "f.txt")
			return f, f
		}},
		{"same cleaned path", func(t *testing.T, d string) (string, string) {
			if err := os.Mkdir(filepath.Join(d, "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(d, "f.txt"), d + "/./sub/../f.txt"
		}},
		{"hard link", func(t *testing.T, d string) (string, string) {
			f, h := filepath.Join(d, "f.txt"), filepath.Join(d, "h.txt")
			if err := os.Link(f, h); err != nil {
				t.Skip("hard links unavailable:", err)
			}
			return f, h
		}},
		{"symlink source onto its target", func(t *testing.T, d string) (string, string) {
			f, l := filepath.Join(d, "f.txt"), filepath.Join(d, "l.txt")
			if err := os.Symlink(f, l); err != nil {
				t.Skip("symlinks unavailable:", err)
			}
			return l, f
		}},
	}
	for _, tc := range cases {
		for _, confirm := range []bool{false, true} {
			name := tc.name
			if confirm {
				// Not "--confirm": the test name lands in the temp path the
				// output prints, and the hint check below would match it.
				name += " confirmed"
			}
			t.Run(name, func(t *testing.T) {
				d := t.TempDir()
				mustWrite(t, filepath.Join(d, "f.txt"), "keep me")
				src, dst := tc.setup(t, d)
				before := countEntries(t, d)
				args := []string{"copy-file", "--source", src, "--dest", dst}
				if confirm {
					args = append(args, "--confirm")
				}

				stdout, stderr, code := runCLI(t, args...)
				out := stdout + stderr
				if code != 2 {
					t.Errorf("exit %d, want 2\n%s", code, out)
				}
				if !strings.Contains(out, "are the same file") || !strings.Contains(out, "nothing was copied") {
					t.Errorf("message does not say they are the same file and nothing was copied:\n%s", out)
				}
				if strings.Contains(out, "--confirm") {
					t.Errorf("offered a --confirm re-run, which would also copy nothing:\n%s", out)
				}
				for _, p := range []string{src, dst} {
					b, err := os.ReadFile(p)
					if err != nil {
						t.Errorf("%s is gone: %v", p, err)
					} else if string(b) != "keep me" {
						t.Errorf("%s holds %q, want the original bytes", p, b)
					}
				}
				if after := countEntries(t, d); after != before {
					t.Errorf("%d entries, was %d: the refusal wrote first", after, before)
				}
			})
		}
	}
}

// A directory source onto itself was already refused, and keeps its message:
// with --confirm it is the into-itself error, without it the overwrite gate.
// The same-file check must not take either over.
func TestCopyFileDirectoryOntoItselfKeepsItsMessage(t *testing.T) {
	d := filepath.Join(t.TempDir(), "d")
	mustWrite(t, filepath.Join(d, "f.txt"), "x")

	stdout, stderr, code := runCLI(t, "copy-file", "--source", d, "--dest", d, "--confirm")
	out := stdout + stderr
	if code != 2 || !strings.Contains(out, "a directory cannot be copied into itself") {
		t.Errorf("exit %d, want 2 with the into-itself refusal:\n%s", code, out)
	}
	if strings.Contains(out, "are the same file") {
		t.Errorf("the same-file refusal replaced the into-itself one:\n%s", out)
	}

	stdout, stderr, code = runCLI(t, "copy-file", "--source", d, "--dest", d)
	out = stdout + stderr
	if code != 2 || !strings.Contains(out, "would overwrite an existing destination") {
		t.Errorf("exit %d, want 2 from the overwrite gate:\n%s", code, out)
	}
}

// The refusal is for the same file only. A destination that is a different
// file — fresh, an existing file under --confirm, or a symlink to the source
// (a distinct entry, replaced by a regular file as before) — still copies.
func TestCopyFileOntoADifferentFileStillCopies(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(t *testing.T, d, src string) string
		confirm bool
	}{
		{"fresh destination", func(t *testing.T, d, src string) string {
			return filepath.Join(d, "new.txt")
		}, false},
		{"existing destination", func(t *testing.T, d, src string) string {
			dst := filepath.Join(d, "other.txt")
			mustWrite(t, dst, "replace me")
			return dst
		}, true},
		{"symlink to the source", func(t *testing.T, d, src string) string {
			dst := filepath.Join(d, "link.txt")
			if err := os.Symlink(src, dst); err != nil {
				t.Skip("symlinks unavailable:", err)
			}
			return dst
		}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := t.TempDir()
			src := filepath.Join(d, "f.txt")
			mustWrite(t, src, "copied")
			dst := tc.setup(t, d, src)
			args := []string{"copy-file", "--source", src, "--dest", dst}
			if tc.confirm {
				args = append(args, "--confirm")
			}

			stdout, stderr, code := runCLI(t, args...)
			if code != -1 {
				t.Fatalf("exit %d, want success\n%s%s", code, stdout, stderr)
			}
			if b, _ := os.ReadFile(src); string(b) != "copied" {
				t.Errorf("source holds %q after the copy", b)
			}
			info, err := os.Lstat(dst)
			if err != nil {
				t.Fatal(err)
			}
			if !info.Mode().IsRegular() {
				t.Errorf("destination is %v, want a regular file", info.Mode())
			}
			if b, _ := os.ReadFile(dst); string(b) != "copied" {
				t.Errorf("destination holds %q, want the source's bytes", b)
			}
		})
	}
}
