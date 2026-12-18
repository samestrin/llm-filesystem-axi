package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// partialEditCommands are the two multi-edit commands, each given one edit
// that matches and one that does not.
var partialEditCommands = []struct {
	name string
	args func(file string) []string
}{
	{"edit-blocks", func(file string) []string {
		return []string{"edit-blocks", "--path", file, "--edits",
			`[{"old_string":"alpha","new_string":"beta"},{"old_string":"nowhere","new_string":"x"}]`}
	}},
	{"edit-multiple-blocks", func(file string) []string {
		return []string{"edit-multiple-blocks", "--path", file, "--backup=false", "--edits",
			`[{"old_text":"alpha","new_text":"beta"},{"old_text":"nowhere","new_text":"x"}]`}
	}},
}

func partialEditFixture(t *testing.T) string {
	t.Helper()

	file := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(file, []byte("keep alpha here\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// A multi-edit that left an edit undone used to exit 0 with success: true (or,
// for edit-multiple-blocks, no success field at all), so a caller that checks
// the exit code assumed every edit landed (epic 47 T1). It must exit 1 and say
// success: false, while still reporting which edit applied and keeping that
// edit on disk: the owner chose a partial write over all-or-nothing.
func TestMultiEditWithAnUnmatchedEditFails(t *testing.T) {
	for _, command := range partialEditCommands {
		t.Run(command.name+"/json", func(t *testing.T) {
			file := partialEditFixture(t)

			stdout, _, code := runCLI(t, append(command.args(file), "--format", "json")...)
			if code != 1 {
				t.Errorf("exit = %d, want 1\n%s", code, stdout)
			}

			var got map[string]any
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatalf("output is not JSON: %v\n%s", err, stdout)
			}
			if success, ok := got["success"].(bool); !ok || success {
				t.Errorf("success = %v, want false\n%s", got["success"], stdout)
			}
			if got["unmatched"] != float64(1) {
				t.Errorf("unmatched = %v, want 1\n%s", got["unmatched"], stdout)
			}
			if got["message"] == nil {
				t.Errorf("message missing\n%s", stdout)
			}
			assertPartialEditReport(t, command.name, got, stdout)
			assertFileContent(t, file, "keep beta here\n")
		})

		t.Run(command.name+"/toon", func(t *testing.T) {
			file := partialEditFixture(t)

			stdout, _, code := runCLI(t, append(command.args(file), "--format", "toon")...)
			if code != 1 {
				t.Errorf("exit = %d, want 1\n%s", code, stdout)
			}
			if !hasTOONLine(stdout, "success: false") {
				t.Errorf("TOON output lacks success: false\n%s", stdout)
			}
			if !hasTOONLine(stdout, "unmatched: 1") {
				t.Errorf("TOON output lacks unmatched: 1\n%s", stdout)
			}
			assertFileContent(t, file, "keep beta here\n")
		})

		// Text has no success or unmatched field, so it printed only "Edited
		// PATH: 1 change(s)" and read as a success while the exit code said
		// failure (epic 47 F1b). It must say how many edits were left undone.
		t.Run(command.name+"/text", func(t *testing.T) {
			file := partialEditFixture(t)

			stdout, _, code := runCLI(t, append(command.args(file), "--format", "text")...)
			if code != 1 {
				t.Errorf("exit = %d, want 1\n%s", code, stdout)
			}
			if !strings.Contains(stdout, "Not applied: 1 of 2 edits") {
				t.Errorf("text output does not say an edit was left undone\n%s", stdout)
			}
			assertFileContent(t, file, "keep beta here\n")
		})
	}
}

// assertPartialEditReport checks the per-edit report each command already
// gave, which this change keeps: edit-blocks counts changes, and
// edit-multiple-blocks lists each edit with its status.
func assertPartialEditReport(t *testing.T, name string, got map[string]any, stdout string) {
	t.Helper()

	switch name {
	case "edit-blocks":
		if got["changes"] != float64(1) {
			t.Errorf("changes = %v, want 1\n%s", got["changes"], stdout)
		}
	case "edit-multiple-blocks":
		if got["total_edits"] != float64(2) || got["successful_edits"] != float64(1) {
			t.Errorf("total_edits/successful_edits = %v/%v, want 2/1\n%s", got["total_edits"], got["successful_edits"], stdout)
		}
		results, _ := got["edit_results"].([]any)
		if len(results) != 2 {
			t.Fatalf("edit_results has %d entries, want 2\n%s", len(results), stdout)
		}
		for i, want := range []string{"success", "not_found"} {
			entry, _ := results[i].(map[string]any)
			if entry["status"] != want {
				t.Errorf("edit %d status = %v, want %s\n%s", i+1, entry["status"], want, stdout)
			}
		}
	}
}

// The other half: a batch where every edit applied is still a success. Without
// this, failing every multi-edit would satisfy the test above.
func TestMultiEditWithEveryEditAppliedSucceeds(t *testing.T) {
	allApplied := map[string][]string{
		"edit-blocks": {"--edits",
			`[{"old_string":"alpha","new_string":"beta"},{"old_string":"here","new_string":"there"}]`},
		"edit-multiple-blocks": {"--backup=false", "--edits",
			`[{"old_text":"alpha","new_text":"beta"},{"old_text":"here","new_text":"there"}]`},
	}
	for name, flags := range allApplied {
		for _, format := range []string{"json", "toon", "text"} {
			t.Run(name+"/"+format, func(t *testing.T) {
				file := partialEditFixture(t)

				args := append([]string{name, "--path", file, "--format", format}, flags...)
				stdout, _, code := runCLI(t, args...)
				if code > 0 {
					t.Errorf("exit = %d, want 0\n%s", code, stdout)
				}
				if format == "json" {
					var got map[string]any
					if err := json.Unmarshal([]byte(stdout), &got); err != nil {
						t.Fatalf("output is not JSON: %v\n%s", err, stdout)
					}
					if got["success"] != true {
						t.Errorf("success = %v, want true\n%s", got["success"], stdout)
					}
				} else if format == "toon" && !hasTOONLine(stdout, "success: true") {
					t.Errorf("TOON output lacks success: true\n%s", stdout)
				} else if format == "text" && strings.Contains(stdout, "Not applied") {
					t.Errorf("text output reports an undone edit when every edit applied\n%s", stdout)
				}
				assertFileContent(t, file, "keep beta there\n")
			})
		}
	}
}
