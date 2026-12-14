//go:build !windows

package commands

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 42 T2 (debt row fdc3e744175befa6): the binary note put the path into
// its xxd command bare, so a path with a space split into two arguments and
// one with a $ expanded. The command must reach the shell as the one path it
// names. xxd is swapped for a shell function that prints its one argument's
// bytes, so the test checks the quoting, not whether xxd is installed.
func TestBinaryNoteCommandRunsForAnAwkwardPath(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh:", err)
	}
	dir := filepath.Join(t.TempDir(), "my dir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "it's $HOME.bin")
	content := []byte("ab\x00cd")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}

	out, stderr, code := runCLI(t, "--format", "json", "read-file", "--path", path)
	if code > 0 {
		t.Fatalf("read-file exited %d: %s%s", code, stderr, out)
	}
	var doc struct {
		Note string `json:"note"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	const lead = "Inspect it with a hex dump: "
	i := strings.Index(doc.Note, lead)
	if i < 0 || !strings.HasPrefix(doc.Note[i+len(lead):], "xxd ") {
		t.Fatalf("note = %q, want an xxd command after %q", doc.Note, lead)
	}
	command := doc.Note[i+len(lead):]

	script := `xxd() { [ "$#" -eq 1 ] || { echo "xxd got $# arguments" >&2; exit 3; }; cat -- "$1"; }; ` + command
	got, err := exec.Command(sh, "-c", script).Output()
	if err != nil {
		t.Fatalf("command %q did not run: %v", command, err)
	}
	if string(got) != string(content) {
		t.Errorf("command %q printed %q, want the file's bytes %q", command, got, content)
	}
}
