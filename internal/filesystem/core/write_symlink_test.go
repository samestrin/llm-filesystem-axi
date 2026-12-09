package core

import (
	"os"
	"path/filepath"
	"testing"
)

type symlinkWriteCase struct {
	name  string
	write func(*testing.T, string, string) (*WriteFileResult, error)
}

func symlinkWriteCases() []symlinkWriteCase {
	return []symlinkWriteCase{
		{
			name: "write-file",
			write: func(t *testing.T, path, content string) (*WriteFileResult, error) {
				return WriteFile(WriteFileOptions{Path: path, Content: content})
			},
		},
		{
			name: "write-multiple-files",
			write: func(t *testing.T, path, content string) (*WriteFileResult, error) {
				result, err := WriteMultipleFiles(WriteMultipleFilesOptions{
					Files: []WriteFileEntry{{Path: path, Content: content}},
				})
				if err != nil {
					return nil, err
				}
				if result.Success != 1 || result.Failed != 0 || len(result.Files) != 1 {
					t.Errorf("WriteMultipleFiles() result = %+v, want one successful file", result)
				}
				return &result.Files[0], nil
			},
		},
		{
			name: "large-write-file",
			write: func(t *testing.T, path, content string) (*WriteFileResult, error) {
				return LargeWriteFile(LargeWriteFileOptions{Path: path, Content: content, VerifyWrite: true})
			},
		},
	}
}

// Every write result must distinguish the path the caller named from the file
// actually changed. A live symlink otherwise looks like an ordinary overwrite
// even though the bytes landed at its resolved target.
func TestWritesThroughLiveSymlinkNameTheTarget(t *testing.T) {
	for _, tc := range symlinkWriteCases() {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "target.txt")
			link := filepath.Join(dir, "link.txt")
			if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Base(target), link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}

			result, err := tc.write(t, link, "new content")
			if err != nil {
				t.Fatalf("write through live symlink: %v", err)
			}
			assertContent(t, target, "new content")
			assertSymlinkWriteResult(t, result, target)
			assertStillSymlink(t, link)
		})
	}
}

// A dangling symlink is still followed by a write, which creates its target.
// The result must name that creation rather than report a bare success; an
// atomic write must not replace the link with a regular file.
func TestWritesThroughDanglingSymlinkNameTheCreatedTarget(t *testing.T) {
	for _, tc := range symlinkWriteCases() {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "created.txt")
			link := filepath.Join(dir, "link.txt")
			if err := os.Symlink(filepath.Base(target), link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}

			result, err := tc.write(t, link, "created content")
			if err != nil {
				t.Fatalf("write through dangling symlink: %v", err)
			}
			assertContent(t, target, "created content")
			assertSymlinkWriteResult(t, result, target)
			if !result.Created {
				t.Error("Created = false, want true for the newly created target")
			}
			assertStillSymlink(t, link)
		})
	}
}

// Ordinary files must not acquire symlink metadata. Removing the non-symlink
// guard otherwise makes every existing file report itself as a resolved link,
// a false success detail that the link-only tests cannot catch.
func TestOrdinaryWritesDoNotNameASymlinkTarget(t *testing.T) {
	for _, tc := range symlinkWriteCases() {
		t.Run(tc.name, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "ordinary.txt")
			if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
				t.Fatal(err)
			}

			result, err := tc.write(t, target, "new content")
			if err != nil {
				t.Fatalf("write ordinary file: %v", err)
			}
			assertContent(t, target, "new content")
			if result.Symlink {
				t.Error("Symlink = true for an ordinary file, want false")
			}
			if result.TargetWritten != "" {
				t.Errorf("TargetWritten = %q for an ordinary file, want empty", result.TargetWritten)
			}
		})
	}
}

func assertSymlinkWriteResult(t *testing.T, result *WriteFileResult, target string) {
	t.Helper()
	if !result.Symlink {
		t.Error("Symlink = false, want true")
	}
	resolvedTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatalf("resolve written target: %v", err)
	}
	if result.TargetWritten != resolvedTarget {
		t.Errorf("TargetWritten = %q, want %q", result.TargetWritten, resolvedTarget)
	}
}

func assertStillSymlink(t *testing.T, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("Lstat(%s): %v", path, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("%s was replaced by a regular file", path)
	}
}
