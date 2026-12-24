//go:build !windows

package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

type partialDeleteFixture struct {
	root      string
	removed   []string
	remaining []string
}

func newPartialDeleteFixture(t *testing.T) partialDeleteFixture {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores the read-only directory permissions used to stop this delete")
	}
	root := filepath.Join(t.TempDir(), "dd")
	aaa := filepath.Join(root, "aaa")
	zzz := filepath.Join(root, "zzz")
	removedFile := filepath.Join(aaa, "f1")
	remainingFile := filepath.Join(zzz, "f2")
	for _, dir := range []string{aaa, zzz} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{removedFile: "one", remainingFile: "two"} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(zzz, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(zzz, 0o755) })
	return partialDeleteFixture{
		root:      root,
		removed:   []string{aaa, removedFile},
		remaining: []string{root, zzz, remainingFile},
	}
}

func assertPartialDeleteDisk(t *testing.T, fixture partialDeleteFixture) {
	t.Helper()
	for _, path := range fixture.removed {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("reported-removed path still exists or cannot be checked: %s: %v", path, err)
		}
	}
	for _, path := range fixture.remaining {
		if _, err := os.Lstat(path); err != nil {
			t.Errorf("reported-remaining path is not there: %s: %v", path, err)
		}
	}
}

func assertPartialDeleteMessage(t *testing.T, message string, fixture partialDeleteFixture) {
	t.Helper()
	for _, part := range []string{"removed", "remaining"} {
		if !strings.Contains(message, part) {
			t.Errorf("error does not name the %s paths: %q", part, message)
		}
	}
	for _, path := range append(append([]string{}, fixture.removed...), fixture.remaining...) {
		if !strings.Contains(message, path) {
			t.Errorf("error does not name %s: %q", path, message)
		}
	}
}

// Epic 48 T1: RemoveAll deleted dd/aaa and f1 before the read-only dd/zzz
// stopped it, but the error named only f2. A partial delete must exit 1 and
// name every removed and remaining path in its message and structured result,
// and those lists must agree with the disk.
func TestDeleteFilePartialFailureNamesRemovedAndRemaining(t *testing.T) {
	for _, format := range []string{"json", "toon", "text"} {
		t.Run(format, func(t *testing.T) {
			fixture := newPartialDeleteFixture(t)
			stdout, _, code := runCLI(t, "delete-file", "--path", fixture.root, "--recursive", "--confirm", "--format", format)
			if code != 1 {
				t.Fatalf("exit = %d, want 1\n%s", code, stdout)
			}
			assertPartialDeleteMessage(t, stdout, fixture)
			assertPartialDeleteDisk(t, fixture)
			if format != "json" {
				if !strings.Contains(stdout, "removed") || !strings.Contains(stdout, "remaining") {
					t.Errorf("structured/text output lacks the removal report:\n%s", stdout)
				}
				return
			}
			var doc struct {
				Error     bool     `json:"error"`
				Message   string   `json:"message"`
				Removed   []string `json:"removed"`
				Remaining []string `json:"remaining"`
			}
			if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
				t.Fatalf("not one JSON error document: %v\n%s", err, stdout)
			}
			if !doc.Error {
				t.Errorf("error = false in a failed delete:\n%s", stdout)
			}
			if !reflect.DeepEqual(doc.Removed, fixture.removed) {
				t.Errorf("removed = %q, want %q", doc.Removed, fixture.removed)
			}
			if !reflect.DeepEqual(doc.Remaining, fixture.remaining) {
				t.Errorf("remaining = %q, want %q", doc.Remaining, fixture.remaining)
			}
		})
	}
}

// Epic 48 T1 refinement: batch-file-operations reaches the same DeleteFile.
// Its failed operation must retain the removal report instead of flattening
// the detailed error into a message and losing the structured paths.
func TestBatchDeletePartialFailureKeepsRemovedAndRemaining(t *testing.T) {
	fixture := newPartialDeleteFixture(t)
	operations := `[{"operation":"delete","source":` + strconv.Quote(fixture.root) + `,"recursive":true}]`
	stdout, _, code := runCLI(t, "batch-file-operations", "--operations", operations, "--confirm", "--format", "json")
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, stdout)
	}
	var doc struct {
		Operations []struct {
			Success   bool     `json:"success"`
			Message   string   `json:"message"`
			Removed   []string `json:"removed"`
			Remaining []string `json:"remaining"`
		} `json:"operations"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("not one JSON result: %v\n%s", err, stdout)
	}
	if len(doc.Operations) != 1 || doc.Operations[0].Success {
		t.Fatalf("operations = %+v, want one failed delete", doc.Operations)
	}
	op := doc.Operations[0]
	assertPartialDeleteMessage(t, op.Message, fixture)
	if !reflect.DeepEqual(op.Removed, fixture.removed) {
		t.Errorf("removed = %q, want %q", op.Removed, fixture.removed)
	}
	if !reflect.DeepEqual(op.Remaining, fixture.remaining) {
		t.Errorf("remaining = %q, want %q", op.Remaining, fixture.remaining)
	}
	assertPartialDeleteDisk(t, fixture)
}

// Epic 48 T1: tracking a partial failure must not change a clean recursive
// delete's success payload, message, exit code, or side effect.
func TestDeleteFileCleanRecursiveDeleteIsUnchanged(t *testing.T) {
	root := filepath.Join(t.TempDir(), "dd")
	if err := os.MkdirAll(filepath.Join(root, "aaa"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "aaa", "f1"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, _, code := runCLI(t, "delete-file", "--path", root, "--recursive", "--confirm", "--format", "json")
	if code != -1 {
		t.Fatalf("exit = %d, want 0\n%s", code, stdout)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, stdout)
	}
	if doc["success"] != true || doc["operation"] != "delete" || doc["message"] != "Delete completed successfully" || doc["deleted"] != true || doc["existed"] != true {
		t.Errorf("clean delete result changed:\n%s", stdout)
	}
	if _, present := doc["removed"]; present {
		t.Errorf("clean delete gained a removed failure field:\n%s", stdout)
	}
	if _, present := doc["remaining"]; present {
		t.Errorf("clean delete gained a remaining failure field:\n%s", stdout)
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Errorf("cleanly deleted root still exists or cannot be checked: %v", err)
	}
}

// Review of epic 48 T1: a directory mode 000 made the before snapshot abort
// the delete, leaving even readable siblings untouched. The delete must still
// remove what it can and report the unreadable directory as uninspected rather
// than dropping the structured partial-failure report with the after walk.
func TestDeleteFileWithUnreadableDirectoryStillDeletesAndReports(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-000 directory")
	}
	root := filepath.Join(t.TempDir(), "dd")
	aaa := filepath.Join(root, "aaa")
	zzz := filepath.Join(root, "zzz")
	removedFile := filepath.Join(aaa, "f1")
	remainingFile := filepath.Join(zzz, "f2")
	for _, dir := range []string{aaa, zzz} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{removedFile, remainingFile} {
		if err := os.WriteFile(path, []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(zzz, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(zzz, 0o755) })

	stdout, _, code := runCLI(t, "delete-file", "--path", root, "--recursive", "--confirm", "--format", "json")
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, stdout)
	}
	if err := os.Chmod(zzz, 0o755); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Message     string   `json:"message"`
		Removed     []string `json:"removed"`
		Remaining   []string `json:"remaining"`
		Uninspected []string `json:"uninspected"`
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, stdout)
	}
	if want := []string{aaa, removedFile}; !reflect.DeepEqual(doc.Removed, want) {
		t.Errorf("removed = %q, want %q", doc.Removed, want)
	}
	if want := []string{root, zzz}; !reflect.DeepEqual(doc.Remaining, want) {
		t.Errorf("remaining = %q, want %q", doc.Remaining, want)
	}
	if want := []string{zzz}; !reflect.DeepEqual(doc.Uninspected, want) {
		t.Errorf("uninspected = %q, want %q", doc.Uninspected, want)
	}
	for _, part := range []string{"removed", "remaining", "uninspected", zzz} {
		if !strings.Contains(doc.Message, part) {
			t.Errorf("message %q does not name %q", doc.Message, part)
		}
	}
	if _, err := os.Lstat(removedFile); !os.IsNotExist(err) {
		t.Errorf("readable sibling was not deleted: %v", err)
	}
	if _, err := os.Lstat(aaa); !os.IsNotExist(err) {
		t.Errorf("readable sibling directory was not deleted: %v", err)
	}
	if _, err := os.Lstat(remainingFile); err != nil {
		t.Errorf("file under the unreadable directory is not still there: %v", err)
	}
}

// Review of epic 48 T1: os.RemoveAll removes an empty mode-000 directory
// through its writable parent. Inspecting it first must not turn this clean
// recursive delete into a failure or leave the tree behind.
func TestDeleteFileCleanlyRemovesEmptyUnreadableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a mode-000 directory")
	}
	root := filepath.Join(t.TempDir(), "dd")
	zzz := filepath.Join(root, "zzz")
	if err := os.MkdirAll(zzz, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(zzz, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(zzz, 0o755) })

	stdout, _, code := runCLI(t, "delete-file", "--path", root, "--recursive", "--confirm", "--format", "json")
	if code != -1 {
		t.Fatalf("exit = %d, want 0\n%s", code, stdout)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, stdout)
	}
	if doc["success"] != true || doc["message"] != "Delete completed successfully" {
		t.Errorf("clean delete result changed:\n%s", stdout)
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Errorf("cleanly deleted root still exists or cannot be checked: %v", err)
	}
}
