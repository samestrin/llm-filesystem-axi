//go:build !windows

package commands

import (
	"encoding/json"
	"testing"
)

// Epic 31 F1: `list-directory --path d` hung forever when d held a FIFO,
// because the access probe opened every entry. It must exit 0 inside the
// deadline, list the FIFO, and not report it readable or writable, since a
// non-regular entry is never opened to find out.
func TestListDirectoryListsAFIFOAndExitsZero(t *testing.T) {
	dir := t.TempDir()
	fifoIn(t, dir, "pipe")

	got := runCLIWithDeadline(t, "--format", "json", "list-directory", "--path", dir, "--full")
	// runCLI reports -1 when nothing called exitFunc, which is exit 0.
	if got.code != -1 && got.code != 0 {
		t.Fatalf("exit = %d, want 0: %s", got.code, got.stdout)
	}
	var doc struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatalf("not one JSON document: %v: %q", err, got.stdout)
	}
	if doc.Total != 1 || len(doc.Items) != 1 || doc.Items[0]["name"] != "pipe" {
		t.Fatalf("items = %v total = %d, want the FIFO listed alone", doc.Items, doc.Total)
	}
	if r, w := doc.Items[0]["is_readable"], doc.Items[0]["is_writable"]; r != false || w != false {
		t.Errorf("is_readable=%v is_writable=%v, want both false: the FIFO was never opened", r, w)
	}
}
