//go:build !windows

package commands

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// listedEntry is the part of a --full JSON listing these tests compare.
type listedEntry struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	IsDir    bool   `json:"is_dir"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

// listFullJSON lists dir in --full JSON, keyed by entry name.
func listFullJSON(t *testing.T, args ...string) map[string]listedEntry {
	t.Helper()
	out, stderr, code := runCLI(t, append([]string{"--format", "json", "--full", "list-directory"}, args...)...)
	// exitFunc is not called on success, so runCLI reports -1.
	if code > 0 {
		t.Fatalf("list-directory exited %d: %s%s", code, stderr, out)
	}
	var doc struct {
		Items []listedEntry `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, out)
	}
	byName := map[string]listedEntry{}
	for _, e := range doc.Items {
		byName[e.Name] = e
	}
	return byName
}

// Epic 39 T2 at the CLI: list-directory named a FIFO, a socket and a device
// "file" in every format, and text printed no kind at all, so a pipe read as
// a regular file a caller could write to -- and a write to a FIFO blocks.
// Each format must name the real kind, and the lines for the regular file and
// directory beside them must be exactly what they were before.
func TestListDirectoryNamesPipeSocketAndDevice(t *testing.T) {
	sock := socketIn(t, "sock")
	dir := filepath.Dir(sock)
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o600); err != nil {
		t.Skip("mkfifo unavailable:", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat("/dev/null"); err != nil {
		t.Skip("no /dev/null:", err)
	}
	// A device node cannot be made without root, so the device is the real
	// /dev/null, listed from /dev.
	type listing struct {
		args  []string
		kinds map[string]string
	}
	listings := []listing{
		{[]string{"--path", dir}, map[string]string{"fifo": "pipe", "sock": "socket"}},
		{[]string{"--path", "/dev", "--pattern", "null"}, map[string]string{"null": "device"}},
	}

	for _, l := range listings {
		full := listFullJSON(t, l.args...)
		for name, kind := range l.kinds {
			if got := full[name].Type; got != kind {
				t.Errorf("json: %s type = %q, want %q", name, got, kind)
			}
		}

		toon, _, _ := runCLI(t, append([]string{"--format", "toon", "list-directory"}, l.args...)...)
		text, _, _ := runCLI(t, append([]string{"--format", "text", "list-directory"}, l.args...)...)
		toonRows := strings.Split(toon, "\n")
		textRows := strings.Split(text, "\n")
		for name, e := range full {
			// The kind a pipe, socket or device must show; any other entry
			// keeps the type the JSON listing gave it.
			wantType := e.Type
			if kind, special := l.kinds[name]; special {
				wantType = kind
			}
			wantRow := fmt.Sprintf("  %s,", quoteTOON(name))
			var row string
			for _, r := range toonRows {
				if strings.HasPrefix(r, wantRow) {
					row = r
				}
			}
			if !strings.HasSuffix(row, ","+wantType) {
				t.Errorf("toon: row for %s = %q, want it to end with type %s", name, row, wantType)
			}

			// The text line as it was before the kind was added; only a
			// pipe, socket or device may differ from it.
			indicator := " "
			if e.IsDir {
				indicator = "/"
			}
			if kind, special := l.kinds[e.Name]; special {
				indicator = " [" + kind + "]"
			}
			wantLine := fmt.Sprintf("%s%s  %d  %s", e.Name, indicator, e.Size, e.Modified)
			if !containsLine(textRows, wantLine) {
				t.Errorf("text: no line %q in\n%s", wantLine, text)
			}
		}
	}
}

// quoteTOON quotes a name the way the TOON encoder does for the values these
// tests list: "null" would read as the null literal.
func quoteTOON(name string) string {
	if name == "null" {
		return `"null"`
	}
	return name
}
