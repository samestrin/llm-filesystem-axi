package commands

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// syncPair builds a small source tree and an empty destination.
func syncPair(t *testing.T) (src, dst string) {
	t.Helper()

	src = filepath.Join(t.TempDir(), "src")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "b.txt"), []byte("world"), 0o600); err != nil {
		t.Fatal(err)
	}
	return src, t.TempDir()
}

// AC11: a preview has to be distinguishable from a real run in the formats a
// machine reads, not only in the human text.
//
// The two existing --dry-run commands mark a preview by prefixing their TEXT
// renderer, which leaves a dry run byte-identical to an applied one in TOON and
// JSON — the default format and the one a script parses. An agent could not tell
// whether the files had actually moved. That bug is not copied here, and this is
// what stops it being copied later.
func TestSyncDryRunIsVisibleInMachineFormats(t *testing.T) {
	t.Run("toon", func(t *testing.T) {
		src, dst := syncPair(t)

		stdout, _, _ := runCLI(t, "sync-directories",
			"--source", src, "--dest", dst, "--dry-run")

		if !hasTOONField(stdout, "dry_run") {
			t.Errorf("a TOON preview is indistinguishable from a real run: %q", stdout)
		}
		if !hasTOONField(stdout, "planned") {
			t.Errorf("a preview must name what it would write: %q", stdout)
		}
		assertDestinationEmpty(t, dst)
	})

	t.Run("json", func(t *testing.T) {
		src, dst := syncPair(t)

		stdout, _, _ := runCLI(t, "--format", "json", "sync-directories",
			"--source", src, "--dest", dst, "--dry-run")

		var got struct {
			DryRun      bool     `json:"dry_run"`
			Planned     []string `json:"planned"`
			FilesCopied int      `json:"files_copied"`
		}
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Fatalf("a preview must be one JSON document: %v", err)
		}
		if !got.DryRun {
			t.Error("dry_run missing from a JSON preview")
		}
		if len(got.Planned) == 0 {
			t.Error("planned missing from a JSON preview")
		}
		if got.FilesCopied != 2 {
			t.Errorf("files_copied = %d, want 2", got.FilesCopied)
		}
		assertDestinationEmpty(t, dst)
	})

	// The other direction: a real run must not claim to be a preview, or the
	// flag is useless as a discriminator.
	t.Run("a real run carries no dry_run", func(t *testing.T) {
		src, dst := syncPair(t)

		stdout, _, _ := runCLI(t, "sync-directories", "--source", src, "--dest", dst)

		if hasTOONField(stdout, "dry_run") {
			t.Errorf("a real run reported dry_run: %q", stdout)
		}
		if _, err := os.Stat(filepath.Join(dst, "a.txt")); err != nil {
			t.Errorf("the real run copied nothing: %v", err)
		}
	})
}

// The human format keeps its own marker. This is the idiom the two existing
// --dry-run commands use, and the only one they got right, so it must survive
// alongside the structured fields rather than be replaced by them.
func TestSyncDryRunMarksTheTextOutput(t *testing.T) {
	src, dst := syncPair(t)

	stdout, _, _ := runCLI(t, "--format", "text", "sync-directories",
		"--source", src, "--dest", dst, "--dry-run")

	if !strings.Contains(stdout, "[DRY RUN]") {
		t.Errorf("text output does not mark the preview: %q", stdout)
	}
	assertDestinationEmpty(t, dst)
}

// A sync the sandbox forbids must report a tool failure, not a cheerful zero.
// Reporting success for work that was refused is the defect this command
// already had once.
func TestSyncDirectoriesReportsASandboxRefusal(t *testing.T) {
	src, dst := syncPair(t)
	elsewhere := t.TempDir()

	stdout, _, code := runCLI(t, "--allowed-dirs", elsewhere,
		"sync-directories", "--source", src, "--dest", dst)

	if code == -1 || code == 0 {
		t.Errorf("a forbidden sync exited %d: %q", code, stdout)
	}
	if !strings.Contains(stdout, "error: true") {
		t.Errorf("a refusal must carry a structured error body: %q", stdout)
	}
	if _, err := os.Stat(filepath.Join(dst, "a.txt")); err == nil {
		t.Error("a forbidden sync copied a file anyway")
	}
}

// hasTOONField reports whether the output carries a top-level field of this
// name, matching the start of a line rather than the substring anywhere.
//
// The loose form was a real CI failure. t.TempDir() embeds the TEST NAME in the
// path it creates, so a subtest called "a real run carries no dry_run" produced
// a destination path containing "dry_run" — and the output prints that path.
// The assertion matched its own temp directory and reported a field that was
// never there. It passed locally only because Go 1.26 names temp directories
// differently from the Go 1.24 used in CI.
func hasTOONField(out, field string) bool {
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, field+":") || strings.HasPrefix(line, field+"[") {
			return true
		}
	}
	return false
}

// Reconstructs the CI failure deterministically.
//
// The original bug cannot reproduce on this machine: Go 1.26 names temp
// directories differently from the Go 1.24 used in CI, so the loose assertion
// passed locally and failed there. Feeding the helper the exact shape of output
// that broke it makes the fix provable on any platform, which is the property
// the original assertion lacked.
func TestHasTOONFieldIgnoresAFieldNameInsideAPath(t *testing.T) {
	out := "destination: /tmp/TestSyncDryRuna_real_run_carries_no_dry_run369885382/002\n" +
		"dirs_created: 2\n" +
		"files_copied: 2\n" +
		"success: true\n"

	if hasTOONField(out, "dry_run") {
		t.Error("matched a field name that only appears inside a path")
	}
	if !hasTOONField(out, "files_copied") {
		t.Error("missed a real field")
	}
	if !hasTOONField("planned[2]: a.txt,b.txt\n", "planned") {
		t.Error("missed an array field, which TOON writes as name[n]:")
	}
}

// find-large-files printed the limit as its total and gave no sign that matches
// had been cut. Every output format must report the true total and kept count;
// the help line must name --limit, the flag that actually raises this cap.
func TestFindLargeFilesCappedShowsExactTotalMarkerAndHint(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "d.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("xxxx"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"find-large-files", "--path", dir, "--min-size", "0", "--limit", "2"}

	out, _, code := runCLI(t, args...)
	if code > 0 {
		t.Fatalf("exit = %d\n%s", code, out)
	}
	for _, want := range []string{"total: 4", "shown: 2", "truncated: true"} {
		if !hasTOONLine(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if !helpNames(out, "--limit") {
		t.Errorf("no help line names --limit:\n%s", tail(out, 6))
	}

	js, _, _ := runCLI(t, append(args, "--format", "json")...)
	var payload map[string]any
	if err := json.Unmarshal([]byte(js), &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, js)
	}
	if payload["total"] != float64(4) || payload["shown"] != float64(2) || payload["truncated"] != true {
		t.Errorf("json total=%v shown=%v truncated=%v; want 4, 2, true", payload["total"], payload["shown"], payload["truncated"])
	}
	files, ok := payload["files"].([]any)
	if !ok || len(files) != 2 {
		t.Errorf("json listed %d files, want the limit of 2", len(files))
	}
	if !strings.Contains(fmt.Sprint(payload["next_steps"]), "--limit") {
		t.Errorf("json next_steps do not name --limit: %v", payload["next_steps"])
	}

	text, _, _ := runCLI(t, append(args, "--format", "text")...)
	if !strings.Contains(firstLines(text, 1), "Found 4 files") || !strings.Contains(firstLines(text, 1), " (showing 2)") {
		t.Errorf("text header does not give 2 of 4: %q", firstLines(text, 1))
	}
	if !strings.Contains(text, "--limit") {
		t.Errorf("text output does not name --limit:\n%s", tail(text, 6))
	}
}

// A run under --limit must stay byte-compatible in its header and keep the new
// optional fields absent, rather than advertising a cut that never happened.
func TestFindLargeFilesUnderLimitOutputUnchanged(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "d.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("xxxx"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"find-large-files", "--path", dir, "--min-size", "0", "--limit", "10"}

	toon, _, _ := runCLI(t, args...)
	if !hasTOONLine(toon, "total: 4") {
		t.Errorf("uncut TOON total changed:\n%s", toon)
	}
	for _, field := range []string{"truncated", "shown"} {
		if hasTOONField(toon, field) {
			t.Errorf("uncut TOON gained %s:\n%s", field, toon)
		}
	}
	if helpNames(toon, "--limit") {
		t.Errorf("uncut TOON gained a cap hint:\n%s", toon)
	}

	js, _, _ := runCLI(t, append(args, "--format", "json")...)
	var payload map[string]any
	if err := json.Unmarshal([]byte(js), &payload); err != nil {
		t.Fatalf("json: %v\n%s", err, js)
	}
	if payload["total"] != float64(4) {
		t.Errorf("uncut JSON total = %v, want 4", payload["total"])
	}
	for _, field := range []string{"truncated", "shown"} {
		if _, present := payload[field]; present {
			t.Errorf("uncut JSON gained %s: %v", field, payload[field])
		}
	}

	text, _, _ := runCLI(t, append(args, "--format", "text")...)
	wantHeader := "Found 4 files >= 0 bytes in " + dir
	if firstLines(text, 1) != wantHeader {
		t.Errorf("uncut text header = %q, want %q", firstLines(text, 1), wantHeader)
	}
	if strings.Contains(text, "showing") || strings.Contains(text, "--limit") {
		t.Errorf("uncut text gained a cap marker or hint:\n%s", text)
	}
}

func assertDestinationEmpty(t *testing.T, dst string) {
	t.Helper()

	entries, err := os.ReadDir(dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("a dry run wrote %d entries into the destination", len(entries))
	}
}

// writeArchive builds a zip or tar.gz in t.TempDir() from name -> body pairs,
// in order. A name ending "/" is a directory entry. The core package has the
// full fixture set; this is the minimum the command layer needs.
func writeArchive(t *testing.T, format string, entries [][2]string) string {
	t.Helper()

	var buf bytes.Buffer
	switch format {
	case "zip":
		zw := zip.NewWriter(&buf)
		for _, e := range entries {
			w, err := zw.Create(e[0])
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(w, e[1]); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
	case "tar.gz":
		gw := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gw)
		for _, e := range entries {
			hdr := &tar.Header{Name: e[0], Mode: 0o644, Size: int64(len(e[1])), Typeflag: tar.TypeReg}
			if strings.HasSuffix(e[0], "/") {
				hdr.Typeflag, hdr.Mode = tar.TypeDir, 0o755
			}
			if err := tw.WriteHeader(hdr); err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(tw, e[1]); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gw.Close(); err != nil {
			t.Fatal(err)
		}
	}

	path := filepath.Join(t.TempDir(), "fixture."+format)
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func hasTOONLine(out, line string) bool {
	for _, l := range strings.Split(out, "\n") {
		if l == line {
			return true
		}
	}
	return false
}

// extract-archive printed files_extracted: 1, success: true and exited 0 for an
// archive whose `../` entry it had refused. A partial run now says so in every
// format, and exits 1 (owner decision Q2) — after printing the result, so the
// caller still learns which entry was dropped and why.
func TestExtractArchiveReportsAPartialRun(t *testing.T) {
	for _, archiveFmt := range []string{"zip", "tar.gz"} {
		t.Run(archiveFmt, func(t *testing.T) {
			archive := writeArchive(t, archiveFmt, [][2]string{{"ok.txt", "ok"}, {"../escape.txt", "x"}})

			t.Run("toon", func(t *testing.T) {
				out, _, code := runCLI(t, "extract-archive", "--archive", archive, "--dest", t.TempDir())

				if code != 1 {
					t.Errorf("a partial run exited %d, want 1", code)
				}
				for _, want := range []string{"files_extracted: 1", "failed: 1", "success: false"} {
					if !hasTOONLine(out, want) {
						t.Errorf("TOON output lacks %q:\n%s", want, out)
					}
				}
				if !hasTOONField(out, "failures") {
					t.Errorf("TOON output lacks failures[]:\n%s", out)
				}
				// The help[] block, not only the payload, names the entry.
				i := strings.Index(out, "\nhelp[")
				if i < 0 || !strings.Contains(out[i:], "../escape.txt") {
					t.Errorf("the help[] block does not name the failed entry:\n%s", out)
				}
			})

			t.Run("json", func(t *testing.T) {
				out, _, code := runCLI(t, "--format", "json", "extract-archive", "--archive", archive, "--dest", t.TempDir())

				if code != 1 {
					t.Errorf("a partial run exited %d, want 1", code)
				}
				var doc struct {
					FilesExtracted int      `json:"files_extracted"`
					Failed         int      `json:"failed"`
					Failures       []string `json:"failures"`
					Success        *bool    `json:"success"`
					NextSteps      []string `json:"next_steps"`
				}
				if err := json.Unmarshal([]byte(out), &doc); err != nil {
					t.Fatalf("not JSON: %v\n%s", err, out)
				}
				if doc.FilesExtracted != 1 || doc.Failed != 1 || doc.Success == nil || *doc.Success {
					t.Errorf("want files_extracted 1, failed 1, success false; got %s", out)
				}
				if len(doc.Failures) != 1 || !strings.HasPrefix(doc.Failures[0], "../escape.txt: ") {
					t.Errorf("failures = %q, want the entry name and a reason", doc.Failures)
				}
				if !strings.Contains(strings.Join(doc.NextSteps, "\n"), "../escape.txt") {
					t.Errorf("next_steps = %q, want the failed entry named", doc.NextSteps)
				}
			})

			t.Run("text", func(t *testing.T) {
				out, _, code := runCLI(t, "--format", "text", "extract-archive", "--archive", archive, "--dest", t.TempDir())

				if code != 1 {
					t.Errorf("a partial run exited %d, want 1", code)
				}
				if !strings.Contains(out, "1 failed") || !strings.Contains(out, "../escape.txt") {
					t.Errorf("text output hides the failure:\n%s", out)
				}
			})
		})
	}
}

// The other side of the partial-run exit: a clean run — including the `./`
// entry `tar czf x.tgz -C dir .` writes — must still exit 0 with failed: 0, or
// exit 1 stops meaning anything. Epic 50 gates an overwrite behind --confirm,
// then reports it rather than counting it as failed.
func TestExtractArchiveCleanRunExitsZero(t *testing.T) {
	for _, archiveFmt := range []string{"zip", "tar.gz"} {
		t.Run(archiveFmt, func(t *testing.T) {
			archive := writeArchive(t, archiveFmt, [][2]string{{"./", ""}, {"./a.txt", "a"}})
			dest := t.TempDir()
			if err := os.WriteFile(filepath.Join(dest, "a.txt"), []byte("old"), 0o644); err != nil {
				t.Fatal(err)
			}

			out, _, code := runCLI(t, "extract-archive", "--archive", archive, "--dest", dest, "--confirm")

			if code != -1 && code != 0 {
				t.Errorf("a clean run exited %d:\n%s", code, out)
			}
			for _, want := range []string{"failed: 0", "success: true", "overwritten: 1"} {
				if !hasTOONLine(out, want) {
					t.Errorf("TOON output lacks %q:\n%s", want, out)
				}
			}
			if hasTOONField(out, "failures") {
				t.Errorf("a clean run carries failures[]:\n%s", out)
			}
			if got, _ := os.ReadFile(filepath.Join(dest, "a.txt")); string(got) != "a" {
				t.Errorf("a.txt = %q, want the archive's content", got)
			}
		})
	}
}

// With no --allowed-dirs, checkTreeLinks returned before walking, so an
// unreadable subdirectory was discovered only while the archive was being
// written. The command must refuse during preflight and leave no partial archive.
func TestCompressFilesRefusesUnreadableTreeBeforeWriting(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read a mode-000 directory")
	}

	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	locked := filepath.Join(src, "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "readable.txt"), []byte("readable"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "hidden.txt"), []byte("hidden"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	if _, err := os.ReadDir(locked); err == nil {
		t.Skip("running as a user that can read a mode-000 directory")
	}
	output := filepath.Join(dir, "output.zip")

	out, _, code := runCLI(t, "compress-files", "--paths", src, "--output", output)

	if code != 1 {
		t.Errorf("an unreadable tree exited %d, want 1:\n%s", code, out)
	}
	if !strings.Contains(out, locked) || !strings.Contains(out, "permission denied") {
		t.Errorf("the refusal does not name the unreadable directory and reason:\n%s", out)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Errorf("archive exists after the preflight refusal, or stat failed unexpectedly: %v", err)
	}
}

// compress-files --paths ok.txt,missing.txt printed files_added: 1,
// success: true and exited 0. A partial run now says so in every format and
// exits 1 (owner decision Q2), after printing the result.
//
// The missing file is a dangling link inside a directory input. A missing
// top-level input is now refused before --output is touched (EST-8264, see
// TestCompressChecksInputsAndGatesAnExistingOutput), so it no longer makes a
// partial run; a file lost while walking a directory input still does.
func TestCompressFilesReportsAPartialRun(t *testing.T) {
	dir := t.TempDir()
	ok := filepath.Join(dir, "ok.txt")
	if err := os.WriteFile(ok, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(dir, "tree")
	if err := os.Mkdir(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(tree, "missing.txt")
	if err := os.Symlink(filepath.Join(dir, "gone"), missing); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	paths := ok + "," + tree

	t.Run("toon", func(t *testing.T) {
		out, _, code := runCLI(t, "compress-files", "--paths", paths, "--output", filepath.Join(t.TempDir(), "o.zip"))

		if code != 1 {
			t.Errorf("a partial run exited %d, want 1", code)
		}
		for _, want := range []string{"files_added: 1", "failed: 1", "success: false", "overwritten: false"} {
			if !hasTOONLine(out, want) {
				t.Errorf("TOON output lacks %q:\n%s", want, out)
			}
		}
		i := strings.Index(out, "\nhelp[")
		if i < 0 || !strings.Contains(out[i:], "missing.txt") {
			t.Errorf("the help[] block does not name the missing input:\n%s", out)
		}
	})

	// compress-files owns a local --format (T3 renames it), so JSON is reached
	// through --json here.
	t.Run("json", func(t *testing.T) {
		out, _, code := runCLI(t, "--json", "compress-files", "--paths", paths, "--output", filepath.Join(t.TempDir(), "o.zip"))

		if code != 1 {
			t.Errorf("a partial run exited %d, want 1", code)
		}
		var doc struct {
			FilesAdded int      `json:"files_added"`
			Failed     int      `json:"failed"`
			Failures   []string `json:"failures"`
			Success    *bool    `json:"success"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("not JSON: %v\n%s", err, out)
		}
		if doc.FilesAdded != 1 || doc.Failed != 1 || doc.Success == nil || *doc.Success {
			t.Errorf("want files_added 1, failed 1, success false; got %s", out)
		}
		if len(doc.Failures) != 1 || !strings.HasPrefix(doc.Failures[0], missing+": ") {
			t.Errorf("failures = %q, want the missing path and a reason", doc.Failures)
		}
	})

	// The text renderer is the only place a human reads the failed count.
	// The local --format shadows the global one until T3, so text is reached
	// through the legacy --min.
	t.Run("text", func(t *testing.T) {
		out, _, code := runCLI(t, "--min", "compress-files", "--paths", paths, "--output", filepath.Join(t.TempDir(), "o.zip"))

		if code != 1 {
			t.Errorf("a partial run exited %d, want 1", code)
		}
		if !strings.Contains(out, "1 files added, 1 failed") {
			t.Errorf("text output hides the failed count:\n%s", out)
		}
		if !strings.Contains(out, "Not added (1): "+missing+": ") {
			t.Errorf("text output does not name the missing input:\n%s", out)
		}
	})
}

// failures[] is capped at maxPlannedPaths, so the help[] step must say how many
// more were left out, or a run with 105 missing inputs reads as 100. They are
// dangling links inside a directory input: a missing top-level input is now
// refused before anything is written (EST-8264).
func TestCompressFilesHelpCountsFailuresBeyondTheSample(t *testing.T) {
	dir := t.TempDir()
	ok := filepath.Join(dir, "ok.txt")
	if err := os.WriteFile(ok, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	tree := filepath.Join(dir, "tree")
	if err := os.Mkdir(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 105; i++ {
		if err := os.Symlink(filepath.Join(dir, "gone"), filepath.Join(tree, fmt.Sprintf("missing%d.txt", i))); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	paths := []string{ok, tree}

	out, _, code := runCLI(t, "--min", "compress-files", "--paths", strings.Join(paths, ","), "--output", filepath.Join(t.TempDir(), "o.zip"))

	if code != 1 {
		t.Errorf("a partial run exited %d, want 1", code)
	}
	if !strings.Contains(out, "Not added (105): ") || !strings.Contains(out, "; and 5 more") {
		t.Errorf("the help step does not count the failures beyond the sample:\n%s", out)
	}
}

// An existing --output is replaced and reported, and a clean run exits 0.
// Replacing it takes --confirm since EST-8264.
func TestCompressFilesReportsAnOverwriteAndExitsZero(t *testing.T) {
	in := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(in, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "o.zip")
	if err := os.WriteFile(output, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, _, code := runCLI(t, "compress-files", "--paths", in, "--output", output, "--confirm")

	if code != -1 && code != 0 {
		t.Errorf("a clean run exited %d:\n%s", code, out)
	}
	for _, want := range []string{"overwritten: true", "failed: 0", "success: true"} {
		if !hasTOONLine(out, want) {
			t.Errorf("TOON output lacks %q:\n%s", want, out)
		}
	}
	if got, _ := os.ReadFile(output); string(got) == "old" {
		t.Errorf("the output still holds the old content")
	}

	out, _, _ = runCLI(t, "--min", "compress-files", "--paths", in, "--output", output, "--confirm")
	if !strings.Contains(out, "(zip format, replaced the existing file)") || !strings.Contains(out, "1 files added, 0 failed") {
		t.Errorf("text output does not report the overwrite:\n%s", out)
	}
}

// An archive that cannot be finished is an error and exits 1. /dev/full
// accepts the open and fails the flush, so the zip writer's Close is where the
// write error surfaces: before T2 that Close was a defer, and this printed
// success: true. /dev/full is not a regular file, so it must also survive the
// cleanup that removes an unfinished archive.
func TestCompressFilesExitsOneWhenTheArchiveCannotBeFinished(t *testing.T) {
	if _, err := os.Stat("/dev/full"); err != nil {
		t.Skip("no /dev/full on this platform")
	}
	in := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(in, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}

	// --confirm: /dev/full exists, and replacing an existing --output is gated.
	out, _, code := runCLI(t, "compress-files", "--paths", in, "--output", "/dev/full", "--archive-format", "zip", "--confirm")

	if code != 1 {
		t.Errorf("an unfinished archive exited %d, want 1:\n%s", code, out)
	}
	if hasTOONLine(out, "success: true") {
		t.Errorf("an unfinished archive reported success:\n%s", out)
	}
	if _, err := os.Stat("/dev/full"); err != nil {
		t.Errorf("cleanup removed a device it did not create: %v", err)
	}
}

// compress-files took its archive type from a local --format that shadowed the
// global output format, so `--format json` was impossible on it. The type now
// comes from --output's extension (or --archive-format), and --format keeps its
// global meaning. These defend each rule from the T3 contract.
func TestCompressFilesArchiveTypeSelection(t *testing.T) {
	in := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(in, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	gzMagic := func(t *testing.T, p string) bool {
		t.Helper()
		b, err := os.ReadFile(p)
		return err == nil && len(b) > 2 && b[0] == 0x1f && b[1] == 0x8b
	}

	for _, ext := range []string{"a.tar.gz", "a.tgz"} {
		t.Run("extension "+ext, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), ext)
			text, _, code := runCLI(t, "compress-files", "--paths", in, "--output", out)
			if (code != 0 && code != -1) || !gzMagic(t, out) {
				t.Errorf("%s: exit %d, gzip=%v:\n%s", ext, code, gzMagic(t, out), text)
			}
		})
	}

	t.Run("global --format json prints JSON", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "a.zip")
		text, _, code := runCLI(t, "compress-files", "--paths", in, "--output", out, "--format", "json")
		var doc map[string]interface{}
		if (code != 0 && code != -1) || json.Unmarshal([]byte(text), &doc) != nil {
			t.Errorf("exit %d, not JSON:\n%s", code, text)
		}
	})

	t.Run("deprecated --format tar.gz still selects tar.gz", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "a.tar.gz")
		text, _, code := runCLI(t, "compress-files", "--paths", in, "--output", out, "--format", "tar.gz")
		if (code != 0 && code != -1) || !gzMagic(t, out) {
			t.Errorf("exit %d, gzip=%v:\n%s", code, gzMagic(t, out), text)
		}
	})

	// tgz and tar.gz are one format. Without normalisation, tgz against a
	// .tar.gz output would be refused as a contradiction.
	t.Run("--archive-format tgz agrees with a .tar.gz output", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "a.tar.gz")
		text, _, code := runCLI(t, "compress-files", "--paths", in, "--output", out, "--archive-format", "tgz")
		if (code != 0 && code != -1) || !gzMagic(t, out) {
			t.Errorf("exit %d, gzip=%v:\n%s", code, gzMagic(t, out), text)
		}
	})

	t.Run("deprecated --format tgz still selects tar.gz", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "a.tgz")
		text, _, code := runCLI(t, "compress-files", "--paths", in, "--output", out, "--format", "tgz")
		if (code != 0 && code != -1) || !gzMagic(t, out) {
			t.Errorf("exit %d, gzip=%v:\n%s", code, gzMagic(t, out), text)
		}
	})

	t.Run("--archive-format selects the type for an unknown extension", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "out")
		text, _, code := runCLI(t, "compress-files", "--paths", in, "--output", out, "--archive-format", "tar.gz")
		if (code != 0 && code != -1) || !gzMagic(t, out) {
			t.Errorf("exit %d, gzip=%v:\n%s", code, gzMagic(t, out), text)
		}
	})

	// Exit 2 means nothing was touched, so the file must not exist.
	refusals := []struct {
		name string
		args []string
		file string
	}{
		{"contradicting --archive-format", []string{"--archive-format", "tar.gz"}, "a.zip"},
		{"contradicting deprecated --format", []string{"--format", "tar.gz"}, "a.zip"},
		{"no extension and no --archive-format", nil, "out"},
		{"unsupported --archive-format", []string{"--archive-format", "rar"}, "out"},
	}
	for _, r := range refusals {
		t.Run(r.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), r.file)
			args := append([]string{"compress-files", "--paths", in, "--output", out}, r.args...)
			text, _, code := runCLI(t, args...)
			if code != 2 {
				t.Errorf("exit %d, want 2:\n%s", code, text)
			}
			if _, err := os.Stat(out); err == nil {
				t.Errorf("a refused run wrote %s", out)
			}
		})
	}

	t.Run("no-extension refusal names the accepted extensions", func(t *testing.T) {
		text, _, _ := runCLI(t, "compress-files", "--paths", in, "--output", filepath.Join(t.TempDir(), "out"))
		for _, want := range []string{".zip", ".tar.gz", ".tgz"} {
			if !strings.Contains(text, want) {
				t.Errorf("diagnostic lacks %q:\n%s", want, text)
			}
		}
	})
}

// sync-directories printed the result and exited 0 while success was false and
// failures[] was set, though extract-archive and compress-files exit 1 in the
// same case (owner decision, epic 04 Q2). The three commands agree now, and the
// result is still printed first so the caller learns what was left out.
func TestSyncDirectoriesExitsOneOnAPartialRun(t *testing.T) {
	build := func(t *testing.T) (src, dst string) {
		t.Helper()
		src = t.TempDir()
		dst = t.TempDir()
		for name, body := range map[string]string{"a.txt": "a", "b.txt": "b"} {
			if err := os.WriteFile(filepath.Join(src, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		// A directory where the destination file belongs makes that one copy
		// fail, so the run is partial without needing permissions withheld.
		// It also exists, so the run needs --confirm (EST-8264).
		if err := os.Mkdir(filepath.Join(dst, "b.txt"), 0o755); err != nil {
			t.Fatal(err)
		}
		return src, dst
	}

	t.Run("toon", func(t *testing.T) {
		src, dst := build(t)

		out, _, code := runCLI(t, "sync-directories", "--source", src, "--dest", dst, "--confirm")

		if code != 1 {
			t.Errorf("a partial run exited %d, want 1:\n%s", code, out)
		}
		for _, want := range []string{"files_copied: 1", "failed: 1", "success: false"} {
			if !hasTOONLine(out, want) {
				t.Errorf("TOON output lacks %q:\n%s", want, out)
			}
		}
		// The good file still landed: the exit code reports the partial run,
		// it does not undo it.
		if _, err := os.Stat(filepath.Join(dst, "a.txt")); err != nil {
			t.Errorf("the file that could be copied was not: %v", err)
		}
	})

	t.Run("text names the failure", func(t *testing.T) {
		src, dst := build(t)

		out, _, code := runCLI(t, "--format", "text", "sync-directories", "--source", src, "--dest", dst, "--confirm")

		if code != 1 {
			t.Errorf("a partial run exited %d, want 1:\n%s", code, out)
		}
		if !strings.Contains(out, "1 failed") || !strings.Contains(out, "b.txt") {
			t.Errorf("text output hides the failure:\n%s", out)
		}
	})
}

// The other side of that exit: a clean sync, and its preview, still exit 0 — or
// exit 1 stops meaning anything.
func TestSyncDirectoriesCleanRunExitsZero(t *testing.T) {
	for _, args := range [][]string{
		{"sync-directories"},
		{"sync-directories", "--dry-run"},
	} {
		t.Run(strings.Join(args[1:], " "), func(t *testing.T) {
			src, dst := syncPair(t)

			out, _, code := runCLI(t, append(args, "--source", src, "--dest", dst)...)

			if code != -1 && code != 0 {
				t.Errorf("a clean run exited %d:\n%s", code, out)
			}
			if hasTOONLine(out, "success: false") {
				t.Errorf("a clean run reported success: false\n%s", out)
			}
		})
	}
}
