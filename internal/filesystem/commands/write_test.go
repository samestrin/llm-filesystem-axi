package commands

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// large-write-file returned the no-lock warning in Message, but text output
// printed Message only for in-place writes. A successful unlocked append thus
// looked fully serialized to a human; the warning must appear exactly once.
func TestLargeWriteFileTextReportsAppendLockFailure(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires directory permissions to deny the lock open")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "log")
	if err := os.WriteFile(p, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o333); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	stdout, _, code := runCLI(t, "large-write-file", "--path", p, "--content", "new\n", "--append", "--format", "text")
	if code > 0 {
		t.Fatalf("large-write-file exited %d\n%s", code, stdout)
	}
	if got := strings.Count(stdout, "append lock not taken"); got != 1 {
		t.Errorf("text output contains the lock warning %d times, want 1\n%s", got, stdout)
	}
	content, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "old\nnew\n" {
		t.Errorf("file content = %q, want both writes", content)
	}
}

// write-file returned the same no-lock warning in Message, but its text output
// printed only the action line, so an unlocked append looked serialized to a
// human. The warning must appear exactly once, as large-write-file's does.
func TestWriteFileTextReportsAppendLockFailure(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires directory permissions to deny the lock open")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "log")
	if err := os.WriteFile(p, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o333); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	stdout, _, code := runCLI(t, "write-file", "--path", p, "--content", "new\n", "--append", "--format", "text")
	if code > 0 {
		t.Fatalf("write-file exited %d\n%s", code, stdout)
	}
	if got := strings.Count(stdout, "append lock not taken"); got != 1 {
		t.Errorf("text output contains the lock warning %d times, want 1\n%s", got, stdout)
	}
	content, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "old\nnew\n" {
		t.Errorf("file content = %q, want both writes", content)
	}
}

// Appending the lock note must not leak the default "File written
// successfully" message into an ordinary write's text output. This pins the
// exact bytes so the fix above cannot change what a normal write prints.
func TestWriteFileTextNormalOutputUnchanged(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.txt")

	stdout, _, code := runCLI(t, "write-file", "--path", p, "--content", "hello", "--format", "text")
	if code > 0 {
		t.Fatalf("create exited %d\n%s", code, stdout)
	}
	if want := "Created " + p + " (5 bytes)\n"; stdout != want {
		t.Errorf("create text = %q, want %q", stdout, want)
	}

	stdout, _, code = runCLI(t, "write-file", "--path", p, "--content", "more", "--append", "--format", "text")
	if code > 0 {
		t.Fatalf("append exited %d\n%s", code, stdout)
	}
	if want := "Updated " + p + " (4 bytes)\n"; stdout != want {
		t.Errorf("append text = %q, want %q", stdout, want)
	}
}

// TD #39: create-directory on a directory that already existed reported
// "Created directory" and created: true, claiming work that never happened.
// The core fix is tested in core/write_test.go, but the user-facing message is
// a separate branch in the command, and deleting it left every test green.
// This drives the real command twice and checks what a caller actually sees.
func TestCreateDirectoryReportsExistingDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "made")

	stdout, _, code := runCLI(t, "create-directory", "--path", dir)
	if code > 0 {
		t.Fatalf("first run exited %d\n%s", code, stdout)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("first run did not create the directory: %v", err)
	}
	if !hasTOONLine(stdout, "created: true") || !hasTOONLine(stdout, "exists: false") {
		t.Errorf("first run should report created: true / exists: false\n%s", stdout)
	}

	t.Run("text says it already existed", func(t *testing.T) {
		stdout, _, code := runCLI(t, "create-directory", "--path", dir, "--format", "text")
		if code > 0 {
			t.Fatalf("repeat run exited %d\n%s", code, stdout)
		}
		if !strings.Contains(stdout, "Directory already exists: ") {
			t.Errorf("want \"Directory already exists\"\n%s", stdout)
		}
		if strings.Contains(stdout, "Created directory") {
			t.Errorf("repeat run claims it created the directory\n%s", stdout)
		}
	})

	t.Run("toon reports created false, exists true", func(t *testing.T) {
		stdout, _, code := runCLI(t, "create-directory", "--path", dir)
		if code > 0 {
			t.Fatalf("repeat run exited %d\n%s", code, stdout)
		}
		if !hasTOONField(stdout, "created") || !hasTOONField(stdout, "exists") {
			t.Fatalf("missing created/exists fields\n%s", stdout)
		}
		if !hasTOONLine(stdout, "created: false") {
			t.Errorf("want created: false\n%s", stdout)
		}
		if !hasTOONLine(stdout, "exists: true") {
			t.Errorf("want exists: true\n%s", stdout)
		}
	})
}
