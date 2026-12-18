package commands

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// multiEditArgs turns "a\nb\n" into "x\nb\n" through edit-multiple-blocks.
func multiEditArgs(path string, backup bool) []string {
	flag := "--backup=false"
	if backup {
		flag = "--backup"
	}
	return []string{"edit-multiple-blocks", "--path", path, "--edits", `[{"old_text":"a","new_text":"x"}]`, flag}
}

// Debt f7455447d8073157, edit-multiple-blocks' share (epic 37 T2): an edit
// through a symlink changed the target and said nothing about the link. Every
// format must carry symlink: true and the resolved target, as the other edit
// commands do since T1.
func TestEditMultipleBlocksThroughSymlinkNamesTheTarget(t *testing.T) {
	for _, format := range []string{"toon", "json", "text"} {
		t.Run(format, func(t *testing.T) {
			_, target, link := linkedFile(t)
			resolved, err := filepath.EvalSymlinks(target)
			if err != nil {
				t.Fatal(err)
			}

			stdout, stderr, code := runCLI(t, append([]string{"--format", format}, multiEditArgs(link, false)...)...)
			if code != -1 {
				t.Fatalf("exit = %d, want success\n%s%s", code, stdout, stderr)
			}
			assertLinkKept(t, target, link)

			switch format {
			case "toon":
				lines := strings.Split(stdout, "\n")
				if !containsLine(lines, "symlink: true") {
					t.Errorf("TOON output lacks symlink: true\n%s", stdout)
				}
				if !containsLine(lines, "target_written: "+resolved) {
					t.Errorf("TOON output does not name the target %q\n%s", resolved, stdout)
				}
			case "json":
				var got map[string]any
				if err := json.Unmarshal([]byte(stdout), &got); err != nil {
					t.Fatalf("decode JSON: %v\n%s", err, stdout)
				}
				if got["symlink"] != true {
					t.Errorf("symlink = %v, want true\n%s", got["symlink"], stdout)
				}
				if got["target_written"] != resolved {
					t.Errorf("target_written = %v, want %q\n%s", got["target_written"], resolved, stdout)
				}
			case "text":
				if !strings.Contains(stdout, "\nSymlink: "+resolved) {
					t.Errorf("text output does not name the target %q\n%s", resolved, stdout)
				}
			}
		})
	}
}

// The backup is named after the path given, so through a link it lands beside
// the link, not the target. --backup is on by default here, so this is the
// common case, and the result has to say where the safety copy is.
func TestEditMultipleBlocksBackupThroughSymlinkSitsBesideTheLink(t *testing.T) {
	dir, target, link := linkedFile(t)
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code := runCLI(t, append([]string{"--format", "json"}, multiEditArgs(link, true)...)...)
	if code != -1 {
		t.Fatalf("exit = %d, want success\n%s%s", code, stdout, stderr)
	}
	assertLinkKept(t, target, link)

	var got struct {
		BackupCreated string `json:"backup_created"`
		Message       string `json:"message"`
		Symlink       bool   `json:"symlink"`
		TargetWritten string `json:"target_written"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, stdout)
	}
	if !got.Symlink || got.TargetWritten != resolved {
		t.Errorf("symlink = %v, target_written = %q; want true, %q", got.Symlink, got.TargetWritten, resolved)
	}

	// On disk: one backup, beside the link, holding the old bytes, and none
	// beside the target.
	if filepath.Dir(got.BackupCreated) != dir || !strings.HasPrefix(filepath.Base(got.BackupCreated), "link.txt.bak.") {
		t.Errorf("backup_created = %q, want link.txt.bak.* in %s", got.BackupCreated, dir)
	}
	backup, err := os.ReadFile(got.BackupCreated)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if string(backup) != "a\nb\n" {
		t.Errorf("backup content = %q, want %q", backup, "a\nb\n")
	}
	if info, err := os.Lstat(got.BackupCreated); err != nil || !info.Mode().IsRegular() {
		t.Errorf("backup is not a regular file: %v", err)
	}
	if stray, _ := filepath.Glob(filepath.Join(dir, "real", "target.txt.bak.*")); len(stray) != 0 {
		t.Errorf("backup made beside the target too: %v", stray)
	}

	want := "Applied 1 of 1 edits; the backup " + got.BackupCreated + " is beside the symlink " + link + ", not beside its target " + resolved
	if got.Message != want {
		t.Errorf("message = %q, want %q", got.Message, want)
	}
}

// A dangling link names no file the edit can read, so it keeps the read error
// it always had and nothing is created at the link's target.
func TestEditMultipleBlocksThroughDanglingSymlinkKeepsItsError(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link.txt")
	mustSymlink(t, "missing.txt", link)

	stdout, _, code := runCLI(t, append([]string{"--format", "json"}, multiEditArgs(link, true)...)...)
	if code != 1 {
		t.Fatalf("exit = %d, want 1\n%s", code, stdout)
	}
	want := "failed to read file: open " + link + ": no such file or directory"
	if !strings.Contains(stdout, want) {
		t.Errorf("output lacks %q\n%s", want, stdout)
	}
	if strings.Contains(stdout, "target_written") {
		t.Errorf("a failed edit names a target written\n%s", stdout)
	}
	if _, err := os.Lstat(filepath.Join(dir, "missing.txt")); !os.IsNotExist(err) {
		t.Errorf("the edit created the link's target: %v", err)
	}
}

var multiEditTimestamp = regexp.MustCompile(`"?timestamp"?: "[^"]*"`)

// A regular file's output must not change: the new fields and the backup
// sentence are for links only. The expected text is main's output before epic
// 37 with the file's path as PATH, the backup's as BACKUP and the timestamp,
// which changes every run, masked. The one deliberate change since is the
// success field epic 47 T1 added, true here because the only edit applied.
func TestEditMultipleBlocksRegularFileOutputUnchanged(t *testing.T) {
	const results = "edit_results[1]{changes_made,edit_index,mode,new_text_preview,old_text_preview,status}:\n  1,1,replace,x,a,success\n"
	const tail = "new_lines: 3\noriginal_lines: 3\npath: PATH\nreplacements: 1\nsize: 4\nsize_readable: 4 B\nsuccess: true\nsuccessful_edits: 1\ntimestamp: TS\ntotal_changes: 1\ntotal_edits: 1\n"
	jsonBody := func(backup string, enabled bool) string {
		e := "false"
		if enabled {
			e = "true"
		}
		return "{\n  \"backup_created\": " + backup + ",\n  \"backup_enabled\": " + e + ",\n  \"edit_results\": [\n    {\n      \"changes_made\": 1,\n      \"edit_index\": 1,\n      \"mode\": \"replace\",\n      \"new_text_preview\": \"x\",\n      \"old_text_preview\": \"a\",\n      \"status\": \"success\"\n    }\n  ],\n  \"message\": \"Applied 1 of 1 edits\",\n  \"new_lines\": 3,\n  \"original_lines\": 3,\n  \"path\": \"PATH\",\n  \"replacements\": 1,\n  \"size\": 4,\n  \"size_readable\": \"4 B\",\n  \"success\": true,\n  \"successful_edits\": 1,\n  \"timestamp\": TS,\n  \"total_changes\": 1,\n  \"total_edits\": 1\n}\n"
	}
	want := map[string]string{
		"toon":        "backup_created: null\nbackup_enabled: false\n" + results + "message: Applied 1 of 1 edits\n" + tail,
		"toon/backup": "backup_created: BACKUP\nbackup_enabled: true\n" + results + "message: Applied 1 of 1 edits\n" + tail,
		"json":        jsonBody("null", false),
		"json/backup": jsonBody(`"BACKUP"`, true),
		"text":        "Edited PATH: 1 change(s)\n",
		"text/backup": "Edited PATH: 1 change(s)\nBackup: BACKUP\n",
	}
	for _, format := range []string{"toon", "json", "text"} {
		for _, backup := range []bool{false, true} {
			key := format
			if backup {
				key += "/backup"
			}
			t.Run(key, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "f.txt")
				mustWrite(t, path, "a\nb\n")

				stdout, stderr, code := runCLI(t, append([]string{"--format", format}, multiEditArgs(path, backup)...)...)
				if code != -1 {
					t.Fatalf("exit = %d, want success\n%s%s", code, stdout, stderr)
				}
				exp := want[key]
				if backup {
					made, _ := filepath.Glob(path + ".bak.*")
					if len(made) != 1 {
						t.Fatalf("backups beside the file = %v, want one", made)
					}
					exp = strings.ReplaceAll(exp, "BACKUP", made[0])
				}
				exp = strings.ReplaceAll(exp, "PATH", path)
				got := multiEditTimestamp.ReplaceAllStringFunc(stdout, func(m string) string {
					return m[:strings.Index(m, ": ")+2] + "TS"
				})
				if got != exp {
					t.Errorf("output changed\n got: %q\nwant: %q", got, exp)
				}
			})
		}
	}
}
