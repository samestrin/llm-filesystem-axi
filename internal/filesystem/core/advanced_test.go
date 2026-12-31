package core

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Both walks discarded every callback error, including the root's Lstat or
// ReadDir failure, and returned a zero-filled result. A missing or unreadable
// root must instead be distinguishable from an empty directory.
func TestSizeWalksRejectAnUnreadableRoot(t *testing.T) {
	commands := []struct {
		name string
		run  func(string) (any, error)
	}{
		{
			name: "get-disk-usage",
			run: func(path string) (any, error) {
				return GetDiskUsage(DiskUsageOptions{Path: path})
			},
		},
		{
			name: "find-large-files",
			run: func(path string) (any, error) {
				return FindLargeFiles(FindLargeFilesOptions{Path: path})
			},
		},
	}

	for _, command := range commands {
		t.Run(command.name, func(t *testing.T) {
			t.Run("missing", func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "missing")
				res, err := command.run(path)
				assertUnreadableRoot(t, res, err)
			})

			t.Run("mode 000", func(t *testing.T) {
				if os.Getuid() == 0 {
					t.Skip("running as root; permission bits would not be enforced")
				}
				path := t.TempDir()
				if err := os.Chmod(path, 0o000); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(path, 0o755) })

				res, err := command.run(path)
				assertUnreadableRoot(t, res, err)
			})
		})
	}
}

func assertUnreadableRoot(t *testing.T, res any, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("an unreadable root returned a zero-filled result instead of an error: %+v", res)
	}
	if !strings.HasPrefix(err.Error(), "path is not readable: ") {
		t.Errorf("error = %q, want the path-is-not-readable reason", err)
	}
}

// Only the root's own failure is fatal. An unreadable directory below a
// readable root must not abort the whole walk, and must not vanish either: both
// walks dropped it with a bare return nil, so a total over a tree they could not
// fully read answered as if it had (epic 23 T3). The readable files are still
// counted, and the locked directory is named in Skipped.
func TestSizeWalksSurviveAnUnreadableSubdirectory(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root; permission bits would not be enforced")
	}
	content := []byte("large enough")
	root := t.TempDir()
	file := filepath.Join(root, "readable.txt")
	if err := os.WriteFile(file, content, 0o644); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(root, "locked")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "hidden.txt"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	t.Run("get-disk-usage", func(t *testing.T) {
		res, err := GetDiskUsage(DiskUsageOptions{Path: root})
		if err != nil {
			t.Fatalf("an unreadable subdirectory aborted the walk: %v", err)
		}
		if res.TotalFiles != 1 || res.TotalSize != int64(len(content)) {
			t.Errorf("result = %+v, want the one readable file counted", res)
		}
		// The locked directory was seen, only its contents were not: it is a
		// directory under root like any other, so it counts as well as being
		// listed under Skipped. It used to be listed but left out of
		// total_dirs (epic 27 T1), unlike get-directory-tree, which counts it.
		if res.TotalDirs != 2 {
			t.Errorf("total_dirs = %d, want 2 (root and the locked directory)", res.TotalDirs)
		}
		assertSkippedOnly(t, res.Skipped, locked)
	})

	t.Run("find-large-files", func(t *testing.T) {
		res, err := FindLargeFiles(FindLargeFilesOptions{Path: root, MinSize: 1})
		if err != nil {
			t.Fatalf("an unreadable subdirectory aborted the walk: %v", err)
		}
		if res.Total != 1 || len(res.Files) != 1 || res.Files[0].Path != file {
			t.Errorf("result = %+v, want the one readable file listed", res)
		}
		assertSkippedOnly(t, res.Skipped, locked)
	})
}

// assertSkippedOnly checks that s names exactly one skipped entry, path, with a
// reason after it.
func assertSkippedOnly(t *testing.T, s *SkipReport, path string) {
	t.Helper()
	if s == nil {
		t.Fatalf("skipped is nil; want %s reported as not read", path)
	}
	if s.Count != 1 || len(s.Paths) != 1 || !strings.HasPrefix(s.Paths[0], path+": ") {
		t.Errorf("skipped = %+v, want exactly %s: <reason>", s, path)
	}
}

// The other half: a walk that read everything carries no Skipped, so a clean
// total is not marked as partial.
func TestSizeWalksOnAReadableTreeSkipNothing(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	du, err := GetDiskUsage(DiskUsageOptions{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	if du.Skipped != nil {
		t.Errorf("get-disk-usage skipped = %+v on a readable tree, want nil", du.Skipped)
	}
	lf, err := FindLargeFiles(FindLargeFilesOptions{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	if lf.Skipped != nil {
		t.Errorf("find-large-files skipped = %+v on a readable tree, want nil", lf.Skipped)
	}
}

// FindLargeFiles collected every match and then overwrote Total with the kept
// count, so a capped answer looked complete. Total must count every match, and
// a cut list must carry both the shown count and the truncation marker.
func TestFindLargeFilesLimitReportsTrueTotalAndShown(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "d.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("xxxx"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	result, err := FindLargeFiles(FindLargeFilesOptions{Path: root, MinSize: 0, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 4 || len(result.Files) != 2 {
		t.Errorf("total = %d and listed = %d, want 4 matches and the 2 kept by the limit", result.Total, len(result.Files))
	}

	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["truncated"] != true || fields["shown"] != float64(2) {
		t.Errorf("truncated = %v and shown = %v, want true and 2: %s", fields["truncated"], fields["shown"], encoded)
	}
}

// An uncut result keeps its original shape and total: the optional cap fields
// must not appear merely because the caller supplied a limit larger than the
// match count.
func TestFindLargeFilesUnderLimitHasNoTruncationFields(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "d.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("xxxx"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	result, err := FindLargeFiles(FindLargeFilesOptions{Path: root, MinSize: 0, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 4 || len(result.Files) != 4 {
		t.Errorf("total = %d and listed = %d, want the original 4 and 4", result.Total, len(result.Files))
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"truncated", "shown"} {
		if _, present := fields[field]; present {
			t.Errorf("uncut result gained %s: %s", field, encoded)
		}
	}
}

// Root validation must not copy search-files' rejection of regular files:
// these commands historically accept one and count it as their only file.
func TestSizeWalksCountARegularFileRoot(t *testing.T) {
	content := []byte("large enough")
	path := filepath.Join(t.TempDir(), "root.txt")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("get-disk-usage", func(t *testing.T) {
		res, err := GetDiskUsage(DiskUsageOptions{Path: path})
		if err != nil {
			t.Fatalf("a regular-file root failed: %v", err)
		}
		if res.TotalFiles != 1 || res.TotalDirs != 0 || res.TotalSize != int64(len(content)) {
			t.Errorf("result = %+v, want one file and %d bytes", res, len(content))
		}
	})

	t.Run("find-large-files", func(t *testing.T) {
		res, err := FindLargeFiles(FindLargeFilesOptions{Path: path, MinSize: 1})
		if err != nil {
			t.Fatalf("a regular-file root failed: %v", err)
		}
		if res.Total != 1 || len(res.Files) != 1 || res.Files[0].Path != path || res.Files[0].Size != int64(len(content)) {
			t.Errorf("result = %+v, want the regular-file root counted once", res)
		}
	})
}

// AC11: sync-directories copies unconditionally, so the only way to find out
// what it would clobber was to let it.
//
// Both halves matter. The first proves the destination is untouched; the second
// proves the preview MATCHED the run that followed. A stub returning zero counts
// and writing nothing would satisfy the first half and fail the second, which is
// what stops "dry run" from being implemented as "do nothing and report
// nothing".
func TestSyncDirectoriesDryRunChangesNothing(t *testing.T) {
	src := mkTree(t)
	dst := t.TempDir()

	preview, err := SyncDirectories(SyncDirectoriesOptions{
		Source:      src,
		Destination: dst,
		DryRun:      true,
		AllowedDirs: []string{src, dst},
	})
	if err != nil {
		t.Fatalf("dry run failed: %v", err)
	}

	if !preview.DryRun {
		t.Error("dry_run not set on a preview; in TOON and JSON that is the only thing distinguishing it from a real run")
	}
	if preview.FilesCopied == 0 {
		t.Fatal("the preview reported nothing to do for a tree with files in it")
	}

	entries, err := os.ReadDir(dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("a dry run wrote %d entries into the destination", len(entries))
	}

	applied, err := SyncDirectories(SyncDirectoriesOptions{
		Source:      src,
		Destination: dst,
		AllowedDirs: []string{src, dst},
	})
	if err != nil {
		t.Fatalf("real sync failed: %v", err)
	}

	if applied.DryRun {
		t.Error("dry_run set on a real run")
	}
	if preview.FilesCopied != applied.FilesCopied {
		t.Errorf("preview said %d files, the real run copied %d", preview.FilesCopied, applied.FilesCopied)
	}
	if preview.DirsCreated != applied.DirsCreated {
		t.Errorf("preview said %d dirs, the real run created %d", preview.DirsCreated, applied.DirsCreated)
	}
	// planned is a bounded sample, not a full manifest — a sync of 50,000 files
	// must not answer with 50,000 strings. So it must be non-empty and never
	// claim more than files_copied, which stays the authoritative count.
	if len(preview.Planned) == 0 {
		t.Error("the preview named no paths at all, so it says nothing about what would be written")
	}
	if len(preview.Planned) > preview.FilesCopied {
		t.Errorf("planned lists %d paths but only %d files would be copied",
			len(preview.Planned), preview.FilesCopied)
	}

	// The real run must actually have written, or the comparison above would be
	// two matching descriptions of nothing.
	entries, err = os.ReadDir(dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Error("the real run wrote nothing")
	}
}

// sync-directories reported success while copying nothing.
//
// SyncDirectories called copyFile(dstPath, path), but the signature is
// copyFile(src, dst) — the three call sites in fileops.go all pass (src, dst).
// It opened a destination that did not exist, failed, and the walk discarded the
// error with a bare `return nil`. So files_copied stayed 0 and success stayed
// true. Directories WERE created, which left the destination looking plausibly
// populated. The defect predates this branch (fba7f40) and survived because no
// test covered SyncDirectories at all.
//
// This asserts file CONTENT on disk rather than the counters. A counter can be
// wrong in the same direction as the bug that produced it; bytes cannot.
func TestSyncDirectoriesActuallyCopiesFileContent(t *testing.T) {
	src := mkTree(t)
	dst := t.TempDir()

	res, err := SyncDirectories(SyncDirectoriesOptions{
		Source:      src,
		Destination: dst,
		AllowedDirs: []string{src, dst},
	})
	if err != nil {
		t.Fatalf("sync failed: %v", err)
	}

	// mkTree writes b.txt ("bb"), a.go ("package x") and sub/deep.go ("x").
	for rel, want := range map[string]string{
		"b.txt":       "bb",
		"a.go":        "package x",
		"sub/deep.go": "x",
	} {
		got, readErr := os.ReadFile(filepath.Join(dst, filepath.FromSlash(rel)))
		if readErr != nil {
			t.Errorf("%s did not reach the destination: %v", rel, readErr)
			continue
		}
		if string(got) != want {
			t.Errorf("%s = %q, want %q", rel, got, want)
		}
	}

	if res.FilesCopied != 3 {
		t.Errorf("files_copied = %d, want 3", res.FilesCopied)
	}
	if !res.Success {
		t.Error("success = false after a sync that worked")
	}
}

// The refusal paths. A sync that cannot run must say so rather than report a
// cheerful zero — which is the shape of the bug fixed above, and the reason
// these are worth pinning rather than leaving to the happy path.
func TestSyncDirectoriesRefusesBadInput(t *testing.T) {
	dir := mkTree(t)

	cases := []struct {
		name string
		opts SyncDirectoriesOptions
	}{
		{"no source", SyncDirectoriesOptions{Destination: dir}},
		{"no destination", SyncDirectoriesOptions{Source: dir}},
		{
			"destination outside the sandbox",
			SyncDirectoriesOptions{
				Source:      dir,
				Destination: filepath.Join(t.TempDir(), "elsewhere"),
				AllowedDirs: []string{dir},
			},
		},
		{
			"source outside the sandbox",
			SyncDirectoriesOptions{
				Source:      t.TempDir(),
				Destination: dir,
				AllowedDirs: []string{dir},
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := SyncDirectories(c.opts)

			if err == nil {
				t.Fatalf("expected a refusal, got result %+v", res)
			}
			if res != nil {
				t.Errorf("a refusal must not also return a result: %+v", res)
			}
		})
	}
}

// A copy that fails part-way must not leave the destination worse than it found
// it, and must not be reported as a success.
//
// copyFile calls os.Create — which TRUNCATES — before io.Copy. filepath.Walk
// uses Lstat, so a symlink pointing at a directory is classed as a file: the
// open succeeds, the destination is truncated to zero, io.Copy then fails EISDIR,
// and the walk discards the error with a bare `return nil`. Existing destination
// data is destroyed, files_copied does not count it, and success stays true.
func TestSyncDirectoriesDoesNotDestroyOnACopyFailure(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()

	realDir := filepath.Join(src, "realdir")
	if err := os.Mkdir(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, filepath.Join(src, "trap")); err != nil {
		t.Skip("symlinks unavailable on this filesystem")
	}

	precious := filepath.Join(dst, "trap")
	if err := os.WriteFile(precious, []byte("IRREPLACEABLE DESTINATION DATA"), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := SyncDirectories(SyncDirectoriesOptions{
		Source:      src,
		Destination: dst,
		AllowedDirs: []string{src, dst},
	})

	got, rerr := os.ReadFile(precious)
	if rerr == nil && len(got) == 0 {
		t.Error("an existing destination file was truncated by a copy that then failed")
	}
	if rerr == nil && string(got) != "IRREPLACEABLE DESTINATION DATA" {
		t.Errorf("destination content changed to %q despite the copy failing", got)
	}

	// Whatever the outcome, a failure must be visible to the caller.
	if err == nil && res != nil && res.Success && res.Failed == 0 {
		t.Error("a sync containing a failed copy reported success with zero failures")
	}
}

// A sync that cannot create its destination must not report success. MkdirAll
// fails, the walk continues (a directory visitor must return SkipDir to skip —
// nil descends), every copy then fails into a directory that does not exist, and
// none of it is reported.
func TestSyncDirectoriesReportsAnUncreatableDestination(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root; permission bits would not be enforced")
	}

	src := mkTree(t)
	parent := t.TempDir()
	dst := filepath.Join(parent, "sub")

	if err := os.Chmod(parent, 0o555); err != nil {
		t.Skip("cannot make the parent read-only")
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })

	res, err := SyncDirectories(SyncDirectoriesOptions{
		Source:      src,
		Destination: dst,
		AllowedDirs: []string{src, parent},
	})

	if err == nil && res != nil && res.Success {
		t.Errorf("a sync that created nothing reported success: %+v", res)
	}
}

// A real run must not carry preview metadata, or a consumer cannot use the
// presence of planned[] to tell the two apart.
func TestSyncDirectoriesRealRunCarriesNoPlan(t *testing.T) {
	src := mkTree(t)
	dst := t.TempDir()

	res, err := SyncDirectories(SyncDirectoriesOptions{
		Source:      src,
		Destination: dst,
		AllowedDirs: []string{src, dst},
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(res.Planned) != 0 {
		t.Errorf("a real run returned a plan of %d entries", len(res.Planned))
	}
}

// archiveEntry describes one entry of a fixture archive built in t.TempDir().
// The fixtures are built entry by entry rather than with a real archiver
// because the cases that matter here — a `../` name, a bad checksum, a stream
// cut short — are exactly the ones a well-behaved archiver refuses to write.
type archiveEntry struct {
	name    string
	body    string
	dir     bool
	tarTyp  byte   // tar only; 0 means a regular file, or a directory when dir is set
	method  uint16 // zip only; an unregistered method makes Open fail
	badCRC  bool   // zip only; a wrong checksum makes the copy fail
	symlink string // zip only; a symlink-mode entry whose body is this link target
}

func buildZip(t *testing.T, entries []archiveEntry) string {
	t.Helper()

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	// Registered on the writer only, so the reader does not know it: the
	// entry is written fine and fails at Open, which is the case under test.
	zw.RegisterCompressor(99, func(w io.Writer) (io.WriteCloser, error) {
		return nopWriteCloser{w}, nil
	})
	for _, e := range entries {
		switch {
		case e.dir:
			if _, err := zw.Create(e.name); err != nil {
				t.Fatal(err)
			}
		case e.symlink != "":
			// `zip -y` writes the link target as the entry's body and sets the
			// symlink mode bit. Header.SetMode is what sets it.
			hdr := &zip.FileHeader{Name: e.name, Method: zip.Store}
			hdr.SetMode(os.ModeSymlink | 0o777)
			w, err := zw.CreateHeader(hdr)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(w, e.symlink); err != nil {
				t.Fatal(err)
			}
		case e.badCRC:
			w, err := zw.CreateRaw(&zip.FileHeader{
				Name:               e.name,
				Method:             zip.Store,
				CRC32:              0xdeadbeef,
				CompressedSize64:   uint64(len(e.body)),
				UncompressedSize64: uint64(len(e.body)),
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(w, e.body); err != nil {
				t.Fatal(err)
			}
		default:
			w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: e.method})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(w, e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "fixture.zip")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// buildTarGz writes the entries as a gzipped tar. truncateAt > 0 cuts the
// uncompressed tar stream to that many bytes before compressing it, which is
// how a copy failure is produced: the header promises more data than follows.
func buildTarGz(t *testing.T, entries []archiveEntry, truncateAt int) string {
	t.Helper()

	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, Mode: 0o644, Typeflag: tar.TypeReg, Size: int64(len(e.body))}
		switch {
		case e.dir:
			hdr.Typeflag, hdr.Mode, hdr.Size = tar.TypeDir, 0o755, 0
		case e.tarTyp == tar.TypeXGlobalHeader:
			// What `git archive` writes: the commit id as a pax comment. The
			// writer accepts nothing but PAXRecords on a global header.
			hdr = &tar.Header{Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "0123456789abcdef"}}
		case e.tarTyp == tar.TypeSymlink:
			hdr.Typeflag, hdr.Linkname, hdr.Size = tar.TypeSymlink, "/etc/passwd", 0
		case e.tarTyp != 0:
			hdr.Typeflag, hdr.Size = e.tarTyp, 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if hdr.Size > 0 {
			if _, err := io.WriteString(tw, e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	raw := tarBuf.Bytes()
	if truncateAt > 0 {
		raw = raw[:truncateAt]
	}

	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	if _, err := gw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "fixture.tar.gz")
	if err := os.WriteFile(path, gzBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// archiveFormats runs a case against both extractors, so neither guard can be
// fixed while the other is forgotten.
var archiveFormats = []struct {
	name  string
	build func(t *testing.T, entries []archiveEntry) string
}{
	{"zip", buildZip},
	{"tar.gz", func(t *testing.T, e []archiveEntry) string { return buildTarGz(t, e, 0) }},
}

func extract(t *testing.T, archive, dest string) *ExtractResult {
	t.Helper()

	res, err := ExtractArchive(ExtractArchiveOptions{Archive: archive, Destination: dest})
	if err != nil {
		t.Fatalf("ExtractArchive: %v", err)
	}
	return res
}

// assertFailureNamed checks that the run is a reported partial failure and that
// failures[] names the entry. Success is checked against Failed rather than
// assumed, because a refused entry that left success: true is the bug.
func assertFailureNamed(t *testing.T, res *ExtractResult, entry string) {
	t.Helper()

	if res.Success {
		t.Errorf("a run that did not write %q reported success: %+v", entry, res)
	}
	if res.Failed == 0 {
		t.Errorf("failed = 0 for a run that did not write %q", entry)
	}
	for _, f := range res.Failures {
		if strings.HasPrefix(f, entry+": ") {
			return
		}
	}
	t.Errorf("failures %q do not name %q with a reason", res.Failures, entry)
}

// extract-archive refused a `../` entry, which is correct, and then reported
// files_extracted: 1, success: true with no word about it: both guards used a
// bare `continue`. The caller had no way to learn an entry was dropped.
func TestExtractArchiveReportsAnEscapingEntry(t *testing.T) {
	for _, f := range archiveFormats {
		t.Run(f.name, func(t *testing.T) {
			root := t.TempDir()
			dest := filepath.Join(root, "out")
			archive := f.build(t, []archiveEntry{
				{name: "ok.txt", body: "ok"},
				{name: "../escape.txt", body: "escaped"},
			})

			res := extract(t, archive, dest)

			if res.FilesExtracted != 1 || res.Failed != 1 {
				t.Errorf("files_extracted = %d, failed = %d, want 1 and 1", res.FilesExtracted, res.Failed)
			}
			assertFailureNamed(t, res, "../escape.txt")
			if _, err := os.Stat(filepath.Join(root, "escape.txt")); err == nil {
				t.Error("the escaping entry was written outside the destination")
			}
			if got, _ := os.ReadFile(filepath.Join(dest, "ok.txt")); string(got) != "ok" {
				t.Errorf("ok.txt = %q, want the good entry extracted", got)
			}
		})
	}
}

// `tar czf x.tgz -C dir .` writes a `./` directory entry. It resolves to the
// destination itself, which is not an escape, and must not turn an ordinary
// archive into a reported failure. The guard compared against dest+"/", which
// the destination itself does not match.
func TestExtractArchiveTreatsTheDestinationEntryAsANoOp(t *testing.T) {
	for _, f := range archiveFormats {
		t.Run(f.name, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "out")
			archive := f.build(t, []archiveEntry{
				{name: "./", dir: true},
				{name: "./a.txt", body: "a"},
			})

			res := extract(t, archive, dest)

			if !res.Success || res.Failed != 0 || res.FilesExtracted != 1 {
				t.Errorf("want success, failed 0, 1 extracted; got %+v", res)
			}
		})
	}

	// The same archive from the real tool, where one is installed, so the
	// fixture above cannot drift from what tar actually writes.
	t.Run("tar -C dir .", func(t *testing.T) {
		tarBin, err := exec.LookPath("tar")
		if err != nil {
			t.Skip("tar not installed")
		}
		src := t.TempDir()
		if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o644); err != nil {
			t.Fatal(err)
		}
		archive := filepath.Join(t.TempDir(), "x.tgz")
		// COPYFILE_DISABLE stops macOS tar adding ._ AppleDouble entries for
		// provenance xattrs, which the one-file count below does not expect.
		tarCmd := exec.Command(tarBin, "czf", archive, "-C", src, ".")
		tarCmd.Env = append(os.Environ(), "COPYFILE_DISABLE=1")
		if out, err := tarCmd.CombinedOutput(); err != nil {
			t.Fatalf("tar: %v: %s", err, out)
		}

		res := extract(t, archive, filepath.Join(t.TempDir(), "out"))

		if !res.Success || res.Failed != 0 || res.FilesExtracted != 1 {
			t.Errorf("want success, failed 0, 1 extracted; got %+v", res)
		}
	})
}

// os.Create truncated an existing file without a word. Epic 04 reported that
// overwrite; epic 50 now requires confirmation first. With confirmation the
// count still has to be there — and a new file must not inflate it.
func TestExtractArchiveCountsOverwrites(t *testing.T) {
	for _, f := range archiveFormats {
		t.Run(f.name, func(t *testing.T) {
			dest := t.TempDir()
			if err := os.WriteFile(filepath.Join(dest, "ok.txt"), []byte("old"), 0o644); err != nil {
				t.Fatal(err)
			}
			archive := f.build(t, []archiveEntry{
				{name: "ok.txt", body: "new"},
				{name: "fresh.txt", body: "fresh"},
			})

			res, err := ExtractArchive(ExtractArchiveOptions{Archive: archive, Destination: dest, Confirm: true})
			if err != nil {
				t.Fatalf("ExtractArchive with confirmation: %v", err)
			}

			if res.Overwritten != 1 {
				t.Errorf("overwritten = %d, want 1 (ok.txt existed, fresh.txt did not)", res.Overwritten)
			}
			if !res.Success || res.FilesExtracted != 2 {
				t.Errorf("an overwrite is not a failure; got %+v", res)
			}
			if got, _ := os.ReadFile(filepath.Join(dest, "ok.txt")); string(got) != "new" {
				t.Errorf("ok.txt = %q, want the archive's content", got)
			}
		})
	}
}

// Every tar entry that was not a directory or a regular file — a symlink, a
// hard link, a device — fell out of the type switch and vanished.
func TestExtractArchiveReportsAnUnsupportedTarEntry(t *testing.T) {
	dest := t.TempDir()
	archive := buildTarGz(t, []archiveEntry{
		{name: "ok.txt", body: "ok"},
		{name: "link", tarTyp: tar.TypeSymlink},
		{name: "fifo", tarTyp: tar.TypeFifo},
	}, 0)

	res := extract(t, archive, dest)

	if res.FilesExtracted != 1 || res.Failed != 2 {
		t.Errorf("files_extracted = %d, failed = %d, want 1 and 2", res.FilesExtracted, res.Failed)
	}
	assertFailureNamed(t, res, "link")
	assertFailureNamed(t, res, "fifo")
	if _, err := os.Lstat(filepath.Join(dest, "link")); err == nil {
		t.Error("an unsupported entry was written anyway")
	}
}

// A directory that cannot be made — here because a FILE is in its place — was
// ignored for a directory entry and silently skipped for a file entry.
func TestExtractArchiveReportsAMkdirFailure(t *testing.T) {
	for _, f := range archiveFormats {
		t.Run(f.name, func(t *testing.T) {
			dest := t.TempDir()
			if err := os.WriteFile(filepath.Join(dest, "blocker"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			archive := f.build(t, []archiveEntry{
				{name: "blocker/sub/", dir: true},
				{name: "blocker/x.txt", body: "x"},
			})

			res := extract(t, archive, dest)

			if res.Failed != 2 {
				t.Errorf("failed = %d, want 2", res.Failed)
			}
			assertFailureNamed(t, res, "blocker/sub/")
			assertFailureNamed(t, res, "blocker/x.txt")
		})
	}
}

// os.Create on a path that is a directory fails, and the entry was skipped
// without a word.
func TestExtractArchiveReportsACreateFailure(t *testing.T) {
	for _, f := range archiveFormats {
		t.Run(f.name, func(t *testing.T) {
			dest := t.TempDir()
			if err := os.Mkdir(filepath.Join(dest, "d.txt"), 0o755); err != nil {
				t.Fatal(err)
			}
			archive := f.build(t, []archiveEntry{{name: "d.txt", body: "x"}})

			res := extract(t, archive, dest)

			if res.FilesExtracted != 0 {
				t.Errorf("files_extracted = %d for an entry that could not be created", res.FilesExtracted)
			}
			assertFailureNamed(t, res, "d.txt")
			if res.Overwritten != 0 {
				t.Errorf("overwritten = %d; nothing was replaced", res.Overwritten)
			}
		})
	}
}

// A zip entry that cannot be opened — here an unknown compression method — was
// skipped without a word.
func TestExtractArchiveReportsAZipOpenFailure(t *testing.T) {
	dest := t.TempDir()
	archive := buildZip(t, []archiveEntry{
		{name: "ok.txt", body: "ok"},
		{name: "odd.bin", body: "x", method: 99},
	})

	res := extract(t, archive, dest)

	if res.FilesExtracted != 1 {
		t.Errorf("files_extracted = %d, want 1", res.FilesExtracted)
	}
	assertFailureNamed(t, res, "odd.bin")
}

// io.Copy's error was discarded, so a corrupt entry was COUNTED as extracted:
// a bad zip checksum, or a tar stream that ends before the entry does.
func TestExtractArchiveReportsACopyFailure(t *testing.T) {
	t.Run("zip", func(t *testing.T) {
		archive := buildZip(t, []archiveEntry{{name: "bad.txt", body: "corrupt", badCRC: true}})

		res := extract(t, archive, t.TempDir())

		if res.FilesExtracted != 0 {
			t.Errorf("files_extracted = %d for an entry that failed its checksum", res.FilesExtracted)
		}
		assertFailureNamed(t, res, "bad.txt")
	})

	t.Run("tar.gz", func(t *testing.T) {
		// 512 header bytes plus 10 of the 2000 the header promises.
		archive := buildTarGz(t, []archiveEntry{{name: "cut.txt", body: strings.Repeat("x", 2000)}}, 522)

		res := extract(t, archive, t.TempDir())

		if res.FilesExtracted != 0 {
			t.Errorf("files_extracted = %d for an entry cut short", res.FilesExtracted)
		}
		assertFailureNamed(t, res, "cut.txt")
	})
}

type failingClose struct{ io.Writer }

func (failingClose) Close() error { return errors.New("injected close failure") }

// outFile.Close() was discarded, and on a full or remote filesystem Close is
// where a write error surfaces. Nothing on a test filesystem fails Close, so
// the file opener is swapped for one whose Close does.
func TestExtractArchiveReportsACloseFailure(t *testing.T) {
	prev := createExtractedFile
	createExtractedFile = func(path string) (io.WriteCloser, error) {
		f, err := os.Create(path)
		if err != nil {
			return nil, err
		}
		_ = f.Close()
		return failingClose{io.Discard}, nil
	}
	t.Cleanup(func() { createExtractedFile = prev })

	for _, f := range archiveFormats {
		t.Run(f.name, func(t *testing.T) {
			dest := t.TempDir()
			res := extract(t, f.build(t, []archiveEntry{{name: "a.txt", body: "a"}}), dest)

			if res.FilesExtracted != 0 {
				t.Errorf("files_extracted = %d for an entry whose close failed", res.FilesExtracted)
			}
			assertFailureNamed(t, res, "a.txt")
			if !strings.Contains(strings.Join(res.Failures, "\n"), "injected close failure") {
				t.Errorf("failures %q do not carry the reason", res.Failures)
			}
			entries, err := os.ReadDir(dest)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 0 {
				t.Errorf("a failed close left destination entries %v; want neither an entry nor a temp file", entries)
			}
		})
	}
}

// failures[] echoes archive-supplied names, so a hostile archive with 50,000
// bad entries must not answer with 50,000 strings. failed stays the true count;
// a bound on it would make a partial run look smaller than it was.
func TestExtractArchiveBoundsFailures(t *testing.T) {
	var entries []archiveEntry
	for i := 0; i < maxPlannedPaths+50; i++ {
		entries = append(entries, archiveEntry{name: fmt.Sprintf("../e%d.txt", i), body: "x"})
	}

	res := extract(t, buildZip(t, entries), t.TempDir())

	if res.Failed != maxPlannedPaths+50 {
		t.Errorf("failed = %d, want the true count %d", res.Failed, maxPlannedPaths+50)
	}
	if len(res.Failures) != maxPlannedPaths {
		t.Errorf("len(failures) = %d, want it bounded at %d", len(res.Failures), maxPlannedPaths)
	}
}

// The `./` no-op is for a DIRECTORY entry. A file entry that resolves to the
// destination cannot be written over a directory, and that must be a reported
// failure rather than a second no-op.
func TestExtractArchiveReportsAFileEntryNamingTheDestination(t *testing.T) {
	for _, f := range archiveFormats {
		t.Run(f.name, func(t *testing.T) {
			res := extract(t, f.build(t, []archiveEntry{{name: ".", body: "x"}}), t.TempDir())

			if res.FilesExtracted != 0 {
				t.Errorf("files_extracted = %d", res.FilesExtracted)
			}
			assertFailureNamed(t, res, ".")
			if len(res.Failures) != 1 || !strings.Contains(res.Failures[0], "names the destination directory") {
				t.Errorf("failures = %q, want the reason to say the entry names --dest", res.Failures)
			}
		})
	}
}

// Input the command cannot act on is an error, never a result: a result with
// files_extracted: 0 and success: true would say an empty archive was extracted.
func TestExtractArchiveRefusesBadInput(t *testing.T) {
	dir := t.TempDir()
	notGzip := filepath.Join(dir, "plain.tgz")
	if err := os.WriteFile(notGzip, []byte("not gzip"), 0o644); err != nil {
		t.Fatal(err)
	}
	good := buildZip(t, []archiveEntry{{name: "a.txt", body: "a"}})

	cases := []struct {
		name string
		opts ExtractArchiveOptions
	}{
		{"no archive", ExtractArchiveOptions{Destination: dir}},
		{"no destination", ExtractArchiveOptions{Archive: good}},
		{"unknown extension", ExtractArchiveOptions{Archive: filepath.Join(dir, "x.rar"), Destination: dir}},
		{"missing zip", ExtractArchiveOptions{Archive: filepath.Join(dir, "missing.zip"), Destination: dir}},
		{"missing tar.gz", ExtractArchiveOptions{Archive: filepath.Join(dir, "missing.tar.gz"), Destination: dir}},
		{"not gzip", ExtractArchiveOptions{Archive: notGzip, Destination: dir}},
		{"archive outside the sandbox", ExtractArchiveOptions{Archive: good, Destination: dir, AllowedDirs: []string{dir}}},
		{"destination outside the sandbox", ExtractArchiveOptions{Archive: good, Destination: dir, AllowedDirs: []string{filepath.Dir(good)}}},
		{"destination is a file", ExtractArchiveOptions{Archive: good, Destination: notGzip}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := ExtractArchive(c.opts)
			if err == nil {
				t.Errorf("want an error, got %+v", res)
			}
		})
	}
}

// `git archive` writes a pax_global_header entry into every tarball. It is
// metadata for the archive, not an entry, and reporting it as an unsupported
// type turned every `git archive` tarball into failed: 1, exit 1 with nothing
// wrong.
func TestExtractArchiveSkipsAPaxGlobalHeader(t *testing.T) {
	archive := buildTarGz(t, []archiveEntry{
		{name: "pax_global_header", tarTyp: tar.TypeXGlobalHeader},
		{name: "a.txt", body: "a"},
	}, 0)

	res := extract(t, archive, t.TempDir())

	if !res.Success || res.Failed != 0 || res.FilesExtracted != 1 {
		t.Errorf("want success, failed 0, 1 extracted; got %+v", res)
	}
}

// compressFormats are the archive types compress-files writes. Each compress
// test runs against both, because the zip and tar.gz paths were separate copies
// of the same silent loop.
var compressFormats = []string{"zip", "tar.gz"}

func compress(t *testing.T, format, output string, paths ...string) *CompressResult {
	t.Helper()
	res, err := CompressFiles(CompressFilesOptions{Paths: paths, Output: output, Format: format})
	if err != nil {
		t.Fatalf("CompressFiles: %v", err)
	}
	return res
}

// compress-files --paths ok.txt,missing.txt printed files_added: 1 and
// success: true. The missing input was skipped at os.Stat and nothing said so.
// Since EST-8264 a missing top-level input is refused before --output is
// touched, because the create truncated an existing archive first; the error
// names the input, and nothing is written.
func TestCompressFilesReportsAMissingInput(t *testing.T) {
	for _, format := range compressFormats {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			ok := filepath.Join(dir, "ok.txt")
			if err := os.WriteFile(ok, []byte("ok"), 0o644); err != nil {
				t.Fatal(err)
			}
			missing := filepath.Join(dir, "missing.txt")
			out := filepath.Join(t.TempDir(), "out."+format)

			res, err := CompressFiles(CompressFilesOptions{Paths: []string{ok, missing}, Output: out, Format: format})
			if err == nil || !strings.Contains(err.Error(), missing) {
				t.Errorf("want an error naming %s; got %v, %+v", missing, err, res)
			}
			if _, statErr := os.Lstat(out); statErr == nil {
				t.Errorf("an archive was written despite the missing input")
			}
		})
	}
}

// A Walk error inside a directory input was answered `return nil` and dropped.
// The readability preflight now returns that error before creating an archive.
// A mode-000 subdirectory supplies a real walk error on non-root runners.
func TestCompressFilesRefusesWalkErrorsBeforeWriting(t *testing.T) {
	for _, format := range compressFormats {
		t.Run(format, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "src")
			locked := filepath.Join(src, "locked")
			if err := os.MkdirAll(locked, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(locked, "hidden.txt"), []byte("h"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(locked, 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
			if _, err := os.ReadDir(locked); err == nil {
				t.Skip("running as a user that can read a mode-000 directory")
			}
			out := filepath.Join(t.TempDir(), "out."+format)

			res, err := CompressFiles(CompressFilesOptions{Paths: []string{src}, Output: out, Format: format})
			if err == nil || res != nil {
				t.Fatalf("CompressFiles returned result %+v and error %v for an unreadable tree", res, err)
			}
			if !strings.Contains(err.Error(), locked) || !strings.Contains(err.Error(), "permission denied") {
				t.Errorf("error %q does not name %s and the permission reason", err, locked)
			}
			if _, statErr := os.Lstat(out); !os.IsNotExist(statErr) {
				t.Errorf("archive exists after the preflight refusal, or stat failed unexpectedly: %v", statErr)
			}
		})
	}
}

// An add error inside a readable directory is still a reported partial run: the
// readable file is archived and the dangling link is named in failures.
func TestCompressFilesReportsAddErrors(t *testing.T) {
	for _, format := range compressFormats {
		t.Run(format, func(t *testing.T) {
			src := filepath.Join(t.TempDir(), "src")
			if err := os.MkdirAll(src, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("a"), 0o644); err != nil {
				t.Fatal(err)
			}
			dangling := filepath.Join(src, "dangling")
			if err := os.Symlink(filepath.Join(src, "nowhere"), dangling); err != nil {
				t.Fatal(err)
			}

			res := compress(t, format, filepath.Join(t.TempDir(), "out."+format), src)

			if res.FilesAdded != 1 || res.Failed != 1 || res.Success {
				t.Errorf("want files_added 1, failed 1, success false; got %+v", res)
			}
			if len(res.Failures) != 1 || !strings.HasPrefix(res.Failures[0], dangling+": ") {
				t.Errorf("failures %q do not name %s", res.Failures, dangling)
			}
		})
	}
}

// os.Create truncated an existing --output without a word. The result says so
// (owner decision Q5). Since EST-8264 replacing it also takes Confirm; without
// it the run is refused and the old output kept.
func TestCompressFilesReportsAnOverwrittenOutput(t *testing.T) {
	for _, format := range compressFormats {
		t.Run(format, func(t *testing.T) {
			in := filepath.Join(t.TempDir(), "a.txt")
			if err := os.WriteFile(in, []byte("a"), 0o644); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(t.TempDir(), "out."+format)

			if res := compress(t, format, out, in); res.Overwritten {
				t.Errorf("overwritten = true for an output that did not exist")
			}
			var usage *UsageError
			if _, err := CompressFiles(CompressFilesOptions{Paths: []string{in}, Output: out, Format: format}); !errors.As(err, &usage) {
				t.Errorf("replacing an existing output without Confirm: want a usage error, got %v", err)
			}
			res, err := CompressFiles(CompressFilesOptions{Paths: []string{in}, Output: out, Format: format, Confirm: true})
			if err != nil {
				t.Fatal(err)
			}
			if !res.Overwritten || !res.Success || res.Failed != 0 {
				t.Errorf("want overwritten true, success true, failed 0; got %+v", res)
			}
		})
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("injected write failure") }
func (failingWriter) Close() error              { return nil }

// The zip, gzip and tar writers were closed only by defer, so the error that
// finishes the archive (the zip central directory, the gzip trailer, the final
// flush of the file) was never seen, and a truncated archive read as a
// success. The output is created for real, then swapped for a sink that fails,
// so the test can also prove the unfinished file is removed.
func TestCompressFilesFailsWhenTheArchiveCannotBeFinished(t *testing.T) {
	sinks := map[string]func() io.WriteCloser{
		"close fails": func() io.WriteCloser { return failingClose{io.Discard} },
		"write fails": func() io.WriteCloser { return failingWriter{} },
	}
	for sinkName, sink := range sinks {
		for _, format := range compressFormats {
			t.Run(sinkName+"/"+format, func(t *testing.T) {
				prev := createArchiveFile
				createArchiveFile = func(path string) (io.WriteCloser, error) {
					f, err := os.Create(path)
					if err != nil {
						return nil, err
					}
					_ = f.Close()
					return sink(), nil
				}
				t.Cleanup(func() { createArchiveFile = prev })

				in := filepath.Join(t.TempDir(), "a.txt")
				if err := os.WriteFile(in, []byte("a"), 0o644); err != nil {
					t.Fatal(err)
				}
				out := filepath.Join(t.TempDir(), "out."+format)

				res, err := CompressFiles(CompressFilesOptions{Paths: []string{in}, Output: out, Format: format})

				if err == nil {
					t.Fatalf("an archive that could not be finished returned no error: %+v", res)
				}
				if !strings.Contains(err.Error(), "injected") {
					t.Errorf("error %q does not carry the cause", err)
				}
				if _, statErr := os.Lstat(out); !os.IsNotExist(statErr) {
					t.Errorf("the unfinished archive was left at %s (stat: %v)", out, statErr)
				}
			})
		}
	}
}

// failures[] is bounded like extract's, and failed stays the true count.
//
// The failures are dangling links inside a directory input: a missing
// top-level input is refused before anything is written (EST-8264).
func TestCompressFilesBoundsFailures(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < maxPlannedPaths+5; i++ {
		if err := os.Symlink(filepath.Join(dir, "gone"), filepath.Join(dir, fmt.Sprintf("missing%d.txt", i))); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}

	res := compress(t, "zip", filepath.Join(t.TempDir(), "out.zip"), dir)

	if res.Failed != maxPlannedPaths+5 || len(res.Failures) != maxPlannedPaths || res.Success {
		t.Errorf("want failed %d, %d failures, success false; got failed %d, %d failures, success %v",
			maxPlannedPaths+5, maxPlannedPaths, res.Failed, len(res.Failures), res.Success)
	}
}

// The other side: a clean run of a file and a directory still says success,
// and the archive it wrote holds both, so failed: 0 is not bought by adding
// nothing.
func TestCompressFilesCleanRunRoundTrips(t *testing.T) {
	for _, format := range compressFormats {
		t.Run(format, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "d", "sub"), 0o755); err != nil {
				t.Fatal(err)
			}
			for name, body := range map[string]string{"f.txt": "f", "d/sub/g.txt": "g"} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			out := filepath.Join(t.TempDir(), "out."+format)

			res := compress(t, format, out, filepath.Join(root, "f.txt"), filepath.Join(root, "d"))

			if res.FilesAdded != 2 || res.Failed != 0 || !res.Success || res.Failures != nil {
				t.Errorf("want files_added 2, failed 0, success true, no failures; got %+v", res)
			}
			if res.Size == 0 {
				t.Errorf("size = 0 for a written archive")
			}
			dest := t.TempDir()
			if x := extract(t, out, dest); x.FilesExtracted != 2 || x.Failed != 0 {
				t.Fatalf("extracting the archive: %+v", x)
			}
			for name, body := range map[string]string{"f.txt": "f", "d/sub/g.txt": "g"} {
				if got, _ := os.ReadFile(filepath.Join(dest, name)); string(got) != body {
					t.Errorf("%s = %q, want %q", name, got, body)
				}
			}
		})
	}
}

// Each refusal is an error with no result, and none of them leaves a file at
// --output: an unsupported format used to be checked only after the paths, and
// a refusal that still created the archive would be success by side effect.
func TestCompressFilesRefusesBadInput(t *testing.T) {
	in := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(in, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	out := filepath.Join(outDir, "out.zip")
	other := t.TempDir()

	cases := map[string]CompressFilesOptions{
		"no paths":           {Output: out},
		"no output":          {Paths: []string{in}},
		"unsupported format": {Paths: []string{in}, Output: out, Format: "rar"},
		"output not allowed": {Paths: []string{in}, Output: out, AllowedDirs: []string{other}},
		"input not allowed":  {Paths: []string{in}, Output: filepath.Join(other, "o.zip"), AllowedDirs: []string{other}},
		"output uncreatable": {Paths: []string{in}, Output: filepath.Join(outDir, "no", "such", "dir", "o.zip")},
	}
	for name, opts := range cases {
		t.Run(name, func(t *testing.T) {
			res, err := CompressFiles(opts)
			if err == nil {
				t.Fatalf("no error; result %+v", res)
			}
			if res != nil {
				t.Errorf("a refusal returned a result: %+v", res)
			}
			for _, p := range []string{out, filepath.Join(other, "o.zip")} {
				if _, statErr := os.Lstat(p); !os.IsNotExist(statErr) {
					t.Errorf("a refusal left %s behind", p)
				}
			}
		})
	}
}

// SyncResult.Failed was len(failures), and failures is a sample capped at
// maxPlannedPaths, so 150 failed copies reported "failed: 100". The count is
// the contract; only the sample is bounded. Each destination name is a
// directory, so every copy fails without needing permissions to be withheld.
func TestSyncDirectoriesCountsEveryFailurePastTheSampleCap(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()
	const n = maxPlannedPaths + 50
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("f%03d.txt", i)
		if err := os.WriteFile(filepath.Join(src, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dst, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Confirm: every destination name exists, which the gate refuses
	// without it (EST-8264).
	res, err := SyncDirectories(SyncDirectoriesOptions{
		Source:      src,
		Destination: dst,
		AllowedDirs: []string{src, dst},
		Confirm:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Success {
		t.Error("a sync where every copy failed reported success")
	}
	if res.Failed != n {
		t.Errorf("failed = %d, want %d", res.Failed, n)
	}
	if len(res.Failures) != maxPlannedPaths {
		t.Errorf("sample = %d entries, want it capped at %d", len(res.Failures), maxPlannedPaths)
	}
}

// compress-files truncated its input when --output named the same file, then
// reported files_added 1 and success with the original gone. It must refuse,
// and the input must be untouched afterwards.
func TestCompressFilesRefusesAnOutputThatIsAnInput(t *testing.T) {
	for _, format := range compressFormats {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			in := filepath.Join(dir, "a."+format)
			if err := os.WriteFile(in, []byte("PRECIOUS"), 0o644); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(dir, "link."+format)
			if err := os.Symlink(in, link); err != nil {
				t.Skip("symlinks unavailable on this filesystem")
			}

			for _, out := range []string{in, filepath.Join(dir, ".", "a."+format), link} {
				res, err := CompressFiles(CompressFilesOptions{
					Paths:       []string{in},
					Output:      out,
					Format:      format,
					AllowedDirs: []string{dir},
				})
				if err == nil {
					t.Errorf("output %s: expected a refusal, got %+v", out, res)
				}
				got, rerr := os.ReadFile(in)
				if rerr != nil || string(got) != "PRECIOUS" {
					t.Errorf("output %s: input was modified: %q, %v", out, got, rerr)
				}
			}
		})
	}
}

// An --output inside a directory input was walked into the archive, so the
// archive held a truncated copy of itself and files_added counted it. The
// output is skipped while walking: the archive holds the directory's real
// contents and nothing else.
func TestCompressFilesSkipsItsOwnOutputInsideAnInputDirectory(t *testing.T) {
	for _, format := range compressFormats {
		t.Run(format, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "dir")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(dir, "self."+format)

			res := compress(t, format, out, dir)

			if res.FilesAdded != 1 || res.Failed != 0 || !res.Success {
				t.Errorf("want files_added 1, failed 0, success true; got %+v", res)
			}

			// The archive's own content, not the counter, says whether it
			// swallowed itself: a partial copy of a zip is still an entry.
			dest := t.TempDir()
			extract(t, out, dest)
			var names []string
			walkErr := filepath.Walk(dest, func(p string, info os.FileInfo, err error) error {
				if err != nil {
					return err
				}
				if info.IsDir() {
					return nil
				}
				rel, relErr := filepath.Rel(dest, p)
				if relErr != nil {
					return relErr
				}
				names = append(names, filepath.ToSlash(rel))
				return nil
			})
			if walkErr != nil {
				t.Fatal(walkErr)
			}
			if len(names) != 1 || names[0] != "dir/a.txt" {
				t.Errorf("the archive holds %q, want only dir/a.txt", names)
			}
			if got, _ := os.ReadFile(filepath.Join(dest, "dir", "a.txt")); string(got) != "a" {
				t.Errorf("dir/a.txt = %q, want %q", got, "a")
			}
		})
	}
}

// os.Create follows a symlink, and entryTarget only compared names lexically,
// so an entry named like a link already sitting in --dest wrote OUTSIDE the
// destination. The link must be reported and left alone.
func TestExtractArchiveRefusesAnExistingSymlinkAtTheTarget(t *testing.T) {
	for _, f := range archiveFormats {
		t.Run(f.name, func(t *testing.T) {
			outside := filepath.Join(t.TempDir(), "outside.txt")
			if err := os.WriteFile(outside, []byte("ORIGINAL"), 0o644); err != nil {
				t.Fatal(err)
			}
			dest := t.TempDir()
			link := filepath.Join(dest, "a.txt")
			if err := os.Symlink(outside, link); err != nil {
				t.Skip("symlinks unavailable on this filesystem")
			}
			archive := f.build(t, []archiveEntry{{name: "a.txt", body: "pwned"}})

			res := extract(t, archive, dest)

			if got, err := os.ReadFile(outside); err != nil || string(got) != "ORIGINAL" {
				t.Errorf("the entry was written through the symlink: outside.txt = %q, %v", got, err)
			}
			assertFailureNamed(t, res, "a.txt")
			if res.FilesExtracted != 0 {
				t.Errorf("files_extracted = %d for an entry it did not write", res.FilesExtracted)
			}
			if res.Overwritten != 0 {
				t.Errorf("overwritten = %d for a file it did not replace", res.Overwritten)
			}
			info, statErr := os.Lstat(link)
			if statErr != nil || info.Mode()&os.ModeSymlink == 0 {
				t.Errorf("the destination link was replaced rather than refused: %v", statErr)
			}
		})
	}
}

// The leaf check above did not cover a link one level up: with dest/sub linked
// outside, the entry sub/a.txt passed the lexical check, its own path was not a
// link, and os.Create followed sub to overwrite the outside file while the run
// reported failed=0. The parent is now resolved and must stay under --dest. An
// entry one level deeper must not even create its directory out there, and an
// ordinary nested entry still extracts.
func TestExtractArchiveRefusesASymlinkedParentDirectory(t *testing.T) {
	for _, f := range archiveFormats {
		t.Run(f.name, func(t *testing.T) {
			outsideDir := t.TempDir()
			outside := filepath.Join(outsideDir, "a.txt")
			if err := os.WriteFile(outside, []byte("ORIGINAL"), 0o644); err != nil {
				t.Fatal(err)
			}
			dest := t.TempDir()
			if err := os.Symlink(outsideDir, filepath.Join(dest, "sub")); err != nil {
				t.Skip("symlinks unavailable on this filesystem")
			}
			archive := f.build(t, []archiveEntry{
				{name: "sub/a.txt", body: "pwned"},
				{name: "sub/new/b.txt", body: "pwned"},
				{name: "d/e/f.txt", body: "nested"},
			})

			res := extract(t, archive, dest)

			if got, err := os.ReadFile(outside); err != nil || string(got) != "ORIGINAL" {
				t.Errorf("the entry was written through the linked parent: a.txt = %q, %v", got, err)
			}
			if _, err := os.Lstat(filepath.Join(outsideDir, "new")); err == nil {
				t.Error("a directory was created outside --dest through the linked parent")
			}
			assertFailureNamed(t, res, "sub/a.txt")
			assertFailureNamed(t, res, "sub/new/b.txt")
			if res.Failed != 2 || res.FilesExtracted != 1 || res.Overwritten != 0 {
				t.Errorf("failed = %d, files_extracted = %d, overwritten = %d, want 2, 1, 0",
					res.Failed, res.FilesExtracted, res.Overwritten)
			}
			if got, err := os.ReadFile(filepath.Join(dest, "d", "e", "f.txt")); err != nil || string(got) != "nested" {
				t.Errorf("d/e/f.txt = %q, %v, want %q", got, err, "nested")
			}
		})
	}
}

// entryTarget checks the parent before it exists, so writeEntry checks it again
// after MkdirAll: a link that appears in between (another archive entry, another
// process) must still be refused, not written through.
func TestWriteEntryRechecksTheParentAfterMkdirAll(t *testing.T) {
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "a.txt")
	if err := os.WriteFile(outside, []byte("ORIGINAL"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if err := os.Symlink(outsideDir, filepath.Join(dest, "sub")); err != nil {
		t.Skip("symlinks unavailable on this filesystem")
	}
	realDest, err := filepath.EvalSymlinks(dest)
	if err != nil {
		t.Fatal(err)
	}
	var tally extractTally

	writeEntry(filepath.Join(dest, "sub", "a.txt"), "sub/a.txt", realDest, strings.NewReader("pwned"), &tally)

	if got, err := os.ReadFile(outside); err != nil || string(got) != "ORIGINAL" {
		t.Errorf("the entry was written through the linked parent: a.txt = %q, %v", got, err)
	}
	if tally.failed != 1 || tally.extracted != 0 || len(tally.failures) != 1 ||
		!strings.HasPrefix(tally.failures[0], "sub/a.txt: ") {
		t.Errorf("tally = %+v, want one failure naming sub/a.txt", tally)
	}
}

// Resolving the parent must not refuse links that stay inside: a --dest that is
// itself a symlink (macOS /tmp is one) and a link from one directory of --dest
// to another are both still the destination.
func TestExtractArchiveFollowsSymlinksThatStayInsideTheDestination(t *testing.T) {
	for _, f := range archiveFormats {
		t.Run(f.name, func(t *testing.T) {
			root := t.TempDir()
			real := filepath.Join(root, "real")
			if err := os.MkdirAll(filepath.Join(real, "target"), 0o755); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(root, "dest")
			if err := os.Symlink(real, dest); err != nil {
				t.Skip("symlinks unavailable on this filesystem")
			}
			if err := os.Symlink(filepath.Join(real, "target"), filepath.Join(real, "inner")); err != nil {
				t.Fatal(err)
			}
			archive := f.build(t, []archiveEntry{
				{name: "a.txt", body: "a"},
				{name: "inner/b.txt", body: "b"},
			})

			res := extract(t, archive, dest)

			if !res.Success || res.Failed != 0 || res.FilesExtracted != 2 {
				t.Errorf("success = %v, failed = %d, files_extracted = %d, want true, 0, 2: %v",
					res.Success, res.Failed, res.FilesExtracted, res.Failures)
			}
			if got, err := os.ReadFile(filepath.Join(real, "target", "b.txt")); err != nil || string(got) != "b" {
				t.Errorf("target/b.txt = %q, %v, want %q", got, err, "b")
			}
		})
	}
}

// A zip entry whose mode says symlink was written as a regular file holding the
// link target as its text and counted in files_extracted, while the same entry
// in a tar was reported as a failure. Zip refuses it now too.
func TestExtractArchiveReportsAZipSymlinkEntry(t *testing.T) {
	dest := t.TempDir()
	archive := buildZip(t, []archiveEntry{
		{name: "ok.txt", body: "ok"},
		{name: "link", symlink: "/etc/passwd"},
	})

	res := extract(t, archive, dest)

	assertFailureNamed(t, res, "link")
	if res.FilesExtracted != 1 {
		t.Errorf("files_extracted = %d, want 1 (the regular entry only)", res.FilesExtracted)
	}
	if got, err := os.ReadFile(filepath.Join(dest, "link")); err == nil {
		t.Errorf("the symlink entry was written as a file holding %q", got)
	}
	if info, err := os.Lstat(filepath.Join(dest, "link")); err == nil && info.Mode()&os.ModeSymlink != 0 {
		t.Error("the symlink entry was created as a symlink instead of refused")
	}
}

// dirs_created counted directories VISITED, not created, because MkdirAll
// returns nil for one that already existed: a sync into a populated
// destination claimed work it did not do. The preview models the real
// algorithm, so both numbers move together.
func TestSyncDirectoriesCountsOnlyCreatedDirectories(t *testing.T) {
	newSrc := func(t *testing.T) string {
		t.Helper()
		src := t.TempDir()
		if err := os.MkdirAll(filepath.Join(src, "sub", "deep"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, "sub", "deep", "f.txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return src
	}
	run := func(t *testing.T, src, dst string, dryRun bool) *SyncResult {
		t.Helper()
		res, err := SyncDirectories(SyncDirectoriesOptions{
			Source:      src,
			Destination: dst,
			DryRun:      dryRun,
			AllowedDirs: []string{src, filepath.Dir(dst)},
		})
		if err != nil {
			t.Fatalf("sync (dry run %v): %v", dryRun, err)
		}
		return res
	}

	t.Run("every directory created", func(t *testing.T) {
		src := newSrc(t)
		dst := filepath.Join(t.TempDir(), "dst")

		preview := run(t, src, dst, true)
		if _, err := os.Stat(dst); !os.IsNotExist(err) {
			t.Fatalf("the preview created the destination: %v", err)
		}
		applied := run(t, src, dst, false)

		// The destination itself, sub and sub/deep.
		for name, got := range map[string]int{"preview": preview.DirsCreated, "apply": applied.DirsCreated} {
			if got != 3 {
				t.Errorf("%s dirs_created = %d, want 3", name, got)
			}
		}
	})

	t.Run("only the missing directories count", func(t *testing.T) {
		src := newSrc(t)
		dst := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dst, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}

		preview := run(t, src, dst, true)
		applied := run(t, src, dst, false)

		// dst and dst/sub already exist; only dst/sub/deep is created.
		if preview.DirsCreated != 1 || applied.DirsCreated != 1 {
			t.Errorf("dirs_created = %d (preview) and %d (apply), want 1 each",
				preview.DirsCreated, applied.DirsCreated)
		}
		if got, err := os.ReadFile(filepath.Join(dst, "sub", "deep", "f.txt")); err != nil || string(got) != "x" {
			t.Errorf("the file under the created directory did not arrive: %q, %v", got, err)
		}
	})
}

// The removable guard decides whether an unfinished archive is deleted: only a
// file this run created or replaced is ours to remove, so an --output that is a
// symlink must survive. The /dev/full test proved this only for a non-root
// reader, where deleting the device fails anyway, so deleting the guard left it
// green. This needs neither root nor /dev/full.
func TestCompressFilesLeavesANonRegularOutputInPlace(t *testing.T) {
	prev := createArchiveFile
	createArchiveFile = func(string) (io.WriteCloser, error) { return failingWriter{}, nil }
	t.Cleanup(func() { createArchiveFile = prev })

	in := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(in, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("a symlink output survives", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "target.zip")
		if err := os.WriteFile(target, []byte("not ours"), 0o644); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(t.TempDir(), "link.zip")
		if err := os.Symlink(target, link); err != nil {
			t.Skip("symlinks unavailable on this filesystem")
		}

		// Confirm, so the run reaches the write rather than the gate.
		if res, err := CompressFiles(CompressFilesOptions{Paths: []string{in}, Output: link, Format: "zip", Confirm: true}); err == nil {
			t.Fatalf("an archive that could not be finished returned no error: %+v", res)
		}

		info, err := os.Lstat(link)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("cleanup removed an --output it did not create: %v", err)
		}
		if got, _ := os.ReadFile(target); string(got) != "not ours" {
			t.Errorf("the symlink's target changed to %q", got)
		}
	})

	t.Run("a regular output is removed", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "out.zip")
		if err := os.WriteFile(out, []byte("old"), 0o644); err != nil {
			t.Fatal(err)
		}

		if res, err := CompressFiles(CompressFilesOptions{Paths: []string{in}, Output: out, Format: "zip", Confirm: true}); err == nil {
			t.Fatalf("an archive that could not be finished returned no error: %+v", res)
		}

		if _, err := os.Lstat(out); !os.IsNotExist(err) {
			t.Errorf("an unfinished archive was left behind: %v", err)
		}
	})
}
