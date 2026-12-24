package core

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// FileOpResult represents the result of a file operation
type FileOpResult struct {
	Path        string `json:"path"`
	Source      string `json:"source,omitempty"`
	Destination string `json:"destination,omitempty"`
	Success     bool   `json:"success"`
	Operation   string `json:"operation"`
	Message     string `json:"message"`
	// Deleted and Existed are set by a delete only, so a delete of a path that
	// was already gone (a success, not an error) cannot be read as a deletion.
	Deleted *bool `json:"deleted,omitempty"`
	Existed *bool `json:"existed,omitempty"`
	// SourceSymlink and Followed are set by a copy whose source is a link:
	// the link's target was copied, not the link, and Followed names it.
	SourceSymlink bool   `json:"source_symlink,omitempty"`
	Followed      string `json:"followed,omitempty"`
	// Symlink and Target are set by a move whose source is a link: the link
	// itself was moved, and Target is its text, unchanged. A relative text
	// moved to another directory resolves against the new one, which
	// RelativeTargetMayBreak warns of.
	Symlink                bool   `json:"symlink,omitempty"`
	Target                 string `json:"target,omitempty"`
	RelativeTargetMayBreak bool   `json:"relative_target_may_break,omitempty"`
	// A delete of a link sets Symlink and Target too: the link was removed,
	// and TargetUntouched says what it pointed at is still there, or Dangling
	// that nothing was. A target that cannot be checked for another reason (a
	// loop, a permission) sets neither.
	TargetUntouched bool `json:"target_untouched,omitempty"`
	Dangling        bool `json:"dangling,omitempty"`
	// Removed, Remaining and Uninspected report the paths after a recursive
	// delete failed.
	Removed     []string `json:"removed,omitempty"`
	Remaining   []string `json:"remaining,omitempty"`
	Uninspected []string `json:"uninspected,omitempty"`
}

// CopyFileOptions contains input parameters for CopyFile
type CopyFileOptions struct {
	Source      string
	Destination string
	AllowedDirs []string
}

// CopyFile copies a file or directory
func CopyFile(opts CopyFileOptions) (*FileOpResult, error) {
	if opts.Source == "" {
		return nil, usageErrorf("source is required")
	}
	if opts.Destination == "" {
		return nil, usageErrorf("destination is required")
	}

	// Normalize and validate paths
	srcPath, err := NormalizePath(opts.Source)
	if err != nil {
		return nil, fmt.Errorf("invalid source path: %w", err)
	}

	dstPath, err := NormalizePath(opts.Destination)
	if err != nil {
		return nil, fmt.Errorf("invalid destination path: %w", err)
	}

	if err := ValidatePath(srcPath, opts.AllowedDirs); err != nil {
		return nil, err
	}
	if err := ValidatePath(dstPath, opts.AllowedDirs); err != nil {
		return nil, err
	}

	// Check source exists. A link that does not resolve stays refused, but the
	// error names the dead target as well as the link: "stat <link>" alone
	// sends the caller looking for a link that is in fact there. Every stat
	// failure counts, not only ENOENT: a target under a regular file fails
	// with ENOTDIR and a loop with ELOOP.
	srcInfo, err := os.Stat(srcPath)
	linkTarget, linkErr := os.Readlink(srcPath)
	isLink := linkErr == nil
	if err != nil {
		if isLink {
			return nil, fmt.Errorf("source does not exist: %s is a symlink to %q, which does not resolve (dead target %s): %w", srcPath, linkTarget, lastLinkTarget(srcPath), err)
		}
		return nil, fmt.Errorf("source does not exist: %w", err)
	}
	var followed string
	if isLink {
		if followed, err = evalSymlinks(srcPath); err != nil {
			return nil, fmt.Errorf("failed to resolve source link: %w", err)
		}
	}
	if err := CheckNotIntoItself(srcPath, dstPath); err != nil {
		return nil, err
	}
	if err := CheckNotSameFile(srcPath, dstPath, "copied", true); err != nil {
		return nil, err
	}
	if err := refuseNonRegularDest(dstPath); err != nil {
		return nil, err
	}

	if srcInfo.IsDir() {
		if err := checkTreeLinks(srcPath, opts.AllowedDirs); err != nil {
			return nil, err
		}
		if err := checkTreeRegular(srcPath); err != nil {
			return nil, err
		}
		if err := checkTreeDest(srcPath, dstPath, opts.AllowedDirs); err != nil {
			return nil, err
		}
		if err := checkTreeDestRegular(srcPath, dstPath); err != nil {
			return nil, err
		}
	}

	// Create destination directory if needed. A copy that then fails removes
	// the directories made here, with whatever else it created.
	created, err := mkdirAllTracked(filepath.Dir(dstPath))
	if err != nil {
		removeCreatedDirs(created)
		return nil, fmt.Errorf("failed to create destination directory: %w", err)
	}

	if srcInfo.IsDir() {
		rec := &copyRecord{}
		if err := copyDirTracked(srcPath, dstPath, rec); err != nil {
			return nil, fmt.Errorf("failed to copy directory: %w%s", err, undoPartialMove(srcPath, dstPath, rec, created))
		}
	} else {
		if err := copyFile(srcPath, dstPath); err != nil {
			removeCreatedDirs(created)
			return nil, fmt.Errorf("failed to copy file: %w", err)
		}
	}

	return &FileOpResult{
		Source:        srcPath,
		Destination:   dstPath,
		Success:       true,
		Operation:     "copy",
		Message:       "Copy completed successfully",
		SourceSymlink: isLink,
		Followed:      followed,
	}, nil
}

// refuseNonRegularDest refuses a copy or move whose destination entry is a
// pipe, socket or device. A rename over one replaced it and reported success,
// so a FIFO a reader was waiting on was destroyed (epic 41). Lstat, not Stat:
// a symlink destination is replaced as a link, whatever it points at. A
// missing destination, a regular file or a directory is left to the copy or
// move, which already handles each.
func refuseNonRegularDest(dst string) error {
	info, err := os.Lstat(dst)
	if err != nil {
		return nil
	}
	mode := info.Mode()
	if mode.IsRegular() || mode.IsDir() || mode&os.ModeSymlink != 0 {
		return nil
	}
	return fmt.Errorf("%w: %s", errNotRegularFile, dst)
}

// lastLinkTarget follows a chain of links from path and returns the first
// path that is not itself a link: for A -> B -> missing it is missing, not B,
// which is there. A loop stops after a fixed number of hops at a link.
func lastLinkTarget(path string) string {
	for i := 0; i < 40; i++ {
		target, err := os.Readlink(path)
		if err != nil {
			return path
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = target
	}
	return path
}

// copyFile copies src over dst atomically.
//
// It writes to a temporary file alongside the destination and renames it into
// place. os.Create TRUNCATES its target before any bytes are copied, so a copy
// that failed part-way — EISDIR, ENOSPC, EIO, a permission change — destroyed
// whatever was already at the destination and left nothing to recover. A rename
// either replaces the destination completely or not at all.
func copyFile(src, dst string) error {
	return copyFileWithGuard(src, dst, nil)
}

// copyFileWithGuard runs guard after opening the source and before writing
// anything at the destination.
func copyFileWithGuard(src, dst string, guard func() error) error {
	// The guarded open refuses anything but a regular file: a FIFO would block
	// here waiting for a writer, and a symlink to a directory arrives classed as
	// a file because os.ReadDir does not follow links.
	srcFile, err := openRegularPath(src)
	if err != nil {
		return err
	}
	defer srcFile.Close()

	if guard != nil {
		if err := guard(); err != nil {
			return err
		}
	}

	srcInfo, err := srcFile.Stat()
	if err != nil {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".llmfs-copy-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()

	if _, err := io.Copy(tmp, srcFile); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, srcInfo.Mode()); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

func copyDir(src, dst string) error {
	return copyDirTracked(src, dst, &copyRecord{})
}

// copyRecord is what a tree copy changed at its destination, in the order it
// happened: the paths it created, and the existing files it replaced.
type copyRecord struct {
	created     []string
	overwritten []string
}

// copyDirTracked is copyDir that records in rec every path it creates and
// every existing file it replaces, so a caller whose copy fails can remove
// exactly what the copy made. A path is recorded as created only when it was
// absent just before this call wrote it.
func copyDirTracked(src, dst string, rec *copyRecord) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return err
	}

	if _, err := os.Lstat(dst); os.IsNotExist(err) {
		// A directory another process made since the Lstat is used, not
		// claimed, as in mkdirAllTracked.
		if err := makeDir(dst, srcInfo.Mode()); err == nil {
			rec.created = append(rec.created, dst)
		} else if info, serr := os.Stat(dst); !errors.Is(err, fs.ErrExist) || serr != nil || !info.IsDir() {
			return err
		}
	} else if err := os.MkdirAll(dst, srcInfo.Mode()); err != nil {
		return err
	}

	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())

		if entry.IsDir() {
			if err := copyDirTracked(srcPath, dstPath, rec); err != nil {
				return err
			}
		} else {
			// Only a file Lstat found is recorded as overwritten; one whose
			// state cannot be read is refused before anything is written,
			// rather than guessed at.
			_, lerr := os.Lstat(dstPath)
			if lerr != nil && !os.IsNotExist(lerr) {
				return lerr
			}
			// The preflight's backstop: a pipe, socket or device that
			// appeared since is refused, not renamed over.
			if err := refuseNonRegularDest(dstPath); err != nil {
				return err
			}
			if err := copyTreeFile(srcPath, dstPath); err != nil {
				return err
			}
			if os.IsNotExist(lerr) {
				rec.created = append(rec.created, dstPath)
			} else {
				rec.overwritten = append(rec.overwritten, dstPath)
			}
		}
	}

	return nil
}

// undoPartialMove removes what a failed tree copy into dst created (the
// copy's own paths, newest first, then the parents mkdirAllTracked made) and
// returns the clauses an error must add: any file the copy overwrote, which
// is kept because its old content is gone, and anything the cleanup could not
// remove. Nothing that existed before the move or copy is removed.
func undoPartialMove(src, dst string, rec *copyRecord, parents []string) string {
	paths := make([]string, 0, len(rec.created)+len(parents))
	for i := len(rec.created) - 1; i >= 0; i-- {
		paths = append(paths, rec.created[i])
	}
	paths = append(paths, parents...)
	var left int
	var firstErr error
	for _, p := range paths {
		if err := removePath(p); err != nil {
			left++
			if firstErr == nil {
				firstErr = err
			}
		}
	}

	msg := "; the source is intact at " + src
	if n := len(rec.overwritten); n > 0 {
		msg += fmt.Sprintf("; %d existing file(s) were overwritten by the copy and cannot be restored, so they are kept with the new content: %s", n, strings.Join(rec.overwritten, ", "))
	}
	if left > 0 {
		noun := "paths"
		if left == 1 {
			noun = "path"
		}
		msg += fmt.Sprintf("; the partial copy at %s could not be fully removed, %d %s left behind (first: %v)", dst, left, noun, firstErr)
	}
	return msg
}

// copyTreeFile is copyFile as a tree copy calls it, swappable so a test can
// fail a tree copy part-way, after some files are already written.
var copyTreeFile = copyFile

// removePath is os.Remove as a failed move's cleanup calls it, swappable so a
// test can make that cleanup fail.
var removePath = os.Remove

// removeAll is os.RemoveAll, swappable so a test can change the tree during a
// delete and verify the partial-failure report against the resulting disk.
var removeAll = os.RemoveAll

// walkDir is filepath.WalkDir, swappable so a test can reproduce a directory
// vanishing between its first visit and its read.
var walkDir = filepath.WalkDir

// renamePath is os.Rename, swappable so a test can force the copy fallback a
// cross-filesystem move takes.
var renamePath = os.Rename

// evalSymlinks is filepath.EvalSymlinks, swappable so a test can reach
// CopyFile's resolve failure, which follows a Stat that succeeded, and
// MoveFile's lexical fallback when a directory cannot be resolved.
var evalSymlinks = filepath.EvalSymlinks

// makeDir is os.Mkdir, swappable so a test can fail or race directory
// creation part-way through a chain of missing parents.
var makeDir = os.Mkdir

// MoveFileOptions contains input parameters for MoveFile
type MoveFileOptions struct {
	Source      string
	Destination string
	AllowedDirs []string
}

// MoveFile moves or renames a file or directory
func MoveFile(opts MoveFileOptions) (*FileOpResult, error) {
	if opts.Source == "" {
		return nil, usageErrorf("source is required")
	}
	if opts.Destination == "" {
		return nil, usageErrorf("destination is required")
	}

	// Normalize and validate paths
	srcPath, err := NormalizePath(opts.Source)
	if err != nil {
		return nil, fmt.Errorf("invalid source path: %w", err)
	}

	dstPath, err := NormalizePath(opts.Destination)
	if err != nil {
		return nil, fmt.Errorf("invalid destination path: %w", err)
	}

	// No-follow on the source: a rename moves a final link, not its target.
	if err := ValidatePathNoFollow(srcPath, opts.AllowedDirs); err != nil {
		return nil, err
	}
	if err := ValidatePath(dstPath, opts.AllowedDirs); err != nil {
		return nil, err
	}

	// Check source exists
	srcInfo, err := os.Stat(srcPath)
	if err != nil {
		return nil, fmt.Errorf("source does not exist: %w", err)
	}
	linkTarget, linkErr := os.Readlink(srcPath)
	isLink := linkErr == nil
	if err := CheckNotIntoItself(srcPath, dstPath); err != nil {
		return nil, err
	}
	if err := CheckNotSameFile(srcPath, dstPath, "moved", false); err != nil {
		return nil, err
	}
	if err := refuseNonRegularDest(dstPath); err != nil {
		return nil, err
	}

	// Create destination directory if needed. A move that then fails or is
	// refused removes the directories made here that are still empty.
	created, err := mkdirAllTracked(filepath.Dir(dstPath))
	if err != nil {
		removeCreatedDirs(created)
		return nil, fmt.Errorf("failed to create destination directory: %w", err)
	}

	// Try rename first (works across same filesystem)
	if err := renamePath(srcPath, dstPath); err != nil {
		// Fallback to copy + delete (cross-filesystem). A link is recreated,
		// not copied through: copying would leave its target's content at the
		// destination where a rename leaves the link.
		if isLink {
			if err := moveLink(srcPath, dstPath, linkTarget); err != nil {
				removeCreatedDirs(created)
				return nil, fmt.Errorf("failed to move symlink: %w", err)
			}
		} else if srcInfo.IsDir() {
			if err := checkTreeRegular(srcPath); err != nil {
				removeCreatedDirs(created)
				return nil, err
			}
			if err := checkTreeDestRegular(srcPath, dstPath); err != nil {
				removeCreatedDirs(created)
				return nil, err
			}
			// The destination root is made here rather than by copyDir, so
			// it is claimed only when this mkdir made it: an entry another
			// process put there is used or refused, never removed.
			if err := makeDir(dstPath, srcInfo.Mode()); err == nil {
				created = append([]string{dstPath}, created...)
			} else if info, serr := os.Stat(dstPath); !errors.Is(err, fs.ErrExist) || serr != nil || !info.IsDir() {
				removeCreatedDirs(created)
				return nil, fmt.Errorf("failed to move directory: %w", err)
			}
			rec := &copyRecord{}
			if err := copyDirTracked(srcPath, dstPath, rec); err != nil {
				return nil, fmt.Errorf("failed to move directory: %w%s", err, undoPartialMove(srcPath, dstPath, rec, created))
			}
			// RemoveAll empties what it can before it fails, so all that can
			// be promised is that what remains of the source is still there.
			if err := os.RemoveAll(srcPath); err != nil {
				return nil, fmt.Errorf("move incomplete: %s holds a complete copy of the directory, but the source could not be fully removed and what remains of it is still at %s, so both exist: %w", dstPath, srcPath, err)
			}
		} else {
			if err := copyFile(srcPath, dstPath); err != nil {
				removeCreatedDirs(created)
				return nil, fmt.Errorf("failed to move file: %w", err)
			}
			// The copy is kept: the data is safe in both places, and deleting
			// one of them is the caller's decision, not this call's.
			if err := os.Remove(srcPath); err != nil {
				return nil, fmt.Errorf("move incomplete: %s holds a complete copy, but the source could not be removed, so the source is still in place at %s and both exist: %w", dstPath, srcPath, err)
			}
		}
	}

	return &FileOpResult{
		Source:      srcPath,
		Destination: dstPath,
		Success:     true,
		Operation:   "move",
		Message:     "Move completed successfully",
		Symlink:     isLink,
		Target:      linkTarget,
		RelativeTargetMayBreak: isLink && !targetIsRooted(linkTarget, runtime.GOOS == "windows") &&
			resolvedDir(srcPath) != resolvedDir(dstPath),
	}, nil
}

// resolvedDir is the parent directory of path with its links resolved, so a
// move into an alias of the same directory compares equal. It falls back to
// the lexical parent when that directory cannot be resolved.
func resolvedDir(path string) string {
	dir := filepath.Dir(path)
	if resolved, err := evalSymlinks(dir); err == nil {
		return resolved
	}
	return dir
}

// targetIsRooted reports whether a link's text names a path from a root, so
// it means the same thing whichever directory the link sits in. It works on
// the string alone, under Windows rules when windows is set, so every runner
// can test both: on Windows a leading separator (`\x`, a UNC `\\server\x`) or
// a drive with a separator (`C:\x`) is rooted, and filepath.IsAbs would call
// `\x` relative. A drive-relative `C:x` is not rooted.
func targetIsRooted(target string, windows bool) bool {
	if !windows {
		return strings.HasPrefix(target, "/")
	}
	isSep := func(c byte) bool { return c == '\\' || c == '/' }
	if len(target) > 0 && isSep(target[0]) {
		return true
	}
	if len(target) >= 3 && target[1] == ':' && isSep(target[2]) {
		c := target[0] | 0x20
		return c >= 'a' && c <= 'z'
	}
	return false
}

// mkdirAllTracked is os.MkdirAll that returns the directories it created,
// deepest first, so a caller that then fails can remove exactly those. Each
// missing component is made with its own mkdir and recorded only when that
// mkdir succeeds, so a path another process made meanwhile is never claimed.
// On error it returns the ones made before the failure.
func mkdirAllTracked(dir string) ([]string, error) {
	var missing []string
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(d); err == nil || !os.IsNotExist(err) {
			break
		}
		missing = append(missing, d)
		if filepath.Dir(d) == d {
			break
		}
	}
	var created []string
	for i := len(missing) - 1; i >= 0; i-- {
		d := missing[i]
		if err := makeDir(d, 0755); err != nil {
			// Made by someone else since the Lstat: usable, but not ours.
			if info, serr := os.Stat(d); errors.Is(err, fs.ErrExist) && serr == nil && info.IsDir() {
				continue
			}
			return created, err
		}
		created = append([]string{d}, created...)
	}
	// An existing component that is not a directory (or the path under one)
	// stops the walk above without an error; report it as MkdirAll does.
	info, err := os.Stat(dir)
	if err != nil {
		return created, err
	}
	if !info.IsDir() {
		return created, &fs.PathError{Op: "mkdir", Path: dir, Err: errors.New("not a directory")}
	}
	return created, nil
}

// removeCreatedDirs removes the directories mkdirAllTracked made, deepest
// first. os.Remove leaves a directory that is not empty, so anything a failed
// copy wrote, or another process put there, is kept.
func removeCreatedDirs(dirs []string) {
	for _, d := range dirs {
		os.Remove(d)
	}
}

// moveLink recreates the link src, whose text is target, at dst and removes
// src. The new link is made under a temp name beside dst and renamed over it,
// so a confirmed move replaces an existing destination as copyFile does.
func moveLink(src, dst, target string) error {
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".llmfs-link-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	tmp.Close()
	os.Remove(tmpName)
	if err := os.Symlink(target, tmpName); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Remove(src); err != nil {
		return fmt.Errorf("linked %s but could not remove the source link: %w", dst, err)
	}
	return nil
}

// PartialDeleteError reports the disk state after a recursive delete stopped.
// Uninspected names directories whose contents could not be read, so no claim
// is made about the paths below them.
type PartialDeleteError struct {
	Removed     []string
	Remaining   []string
	Uninspected []string
	Err         error
}

func (e *PartialDeleteError) Error() string {
	msg := fmt.Sprintf("failed to delete directory: %v; %s; %s",
		e.Err, formatDeletePaths("removed", e.Removed), formatDeletePaths("remaining", e.Remaining))
	if len(e.Uninspected) > 0 {
		msg += "; " + formatDeletePaths("uninspected", e.Uninspected)
	}
	return msg
}

func (e *PartialDeleteError) Unwrap() error { return e.Err }

// DiagnosticFields lets the CLI retain the lists in its structured error.
func (e *PartialDeleteError) DiagnosticFields() map[string]interface{} {
	fields := map[string]interface{}{"removed": e.Removed, "remaining": e.Remaining}
	if len(e.Uninspected) > 0 {
		fields["uninspected"] = e.Uninspected
	}
	return fields
}

// deleteMessageSample caps each list in the message; a large tree would
// otherwise make it megabytes. DiagnosticFields still carries every path.
const deleteMessageSample = 10

func formatDeletePaths(label string, paths []string) string {
	switch {
	case len(paths) == 0:
		return label + ": none"
	case len(paths) <= deleteMessageSample:
		return label + ": " + strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s (%d): %s, and %d more", label, len(paths),
		strings.Join(paths[:deleteMessageSample], ", "), len(paths)-deleteMessageSample)
}

// removeDirectoryTracked always attempts the delete. Both inspections are
// best-effort: an unreadable directory is reported, never allowed to turn the
// delete into a no-op or to discard the report after the delete fails. The
// first walk cannot wait for a failure, since only it knows what was there;
// it and the report are linear in the size of the tree.
func removeDirectoryTracked(root string) error {
	before, beforeUninspected := directoryPaths(root)
	if err := removeAll(root); err != nil {
		after, afterUninspected := directoryPaths(root)
		remaining := make(map[string]struct{}, len(after))
		for _, path := range after {
			remaining[path] = struct{}{}
		}
		uninspected := make([]string, 0, len(beforeUninspected)+len(afterUninspected))
		uninspectedSet := make(map[string]struct{}, cap(uninspected))
		for _, paths := range [][]string{beforeUninspected, afterUninspected} {
			for _, path := range paths {
				_, stillThere := remaining[path]
				_, listed := uninspectedSet[path]
				if stillThere && !listed {
					uninspectedSet[path] = struct{}{}
					uninspected = append(uninspected, path)
				}
			}
		}
		removed := make([]string, 0, len(before))
		for _, path := range before {
			if _, stillThere := remaining[path]; stillThere {
				continue
			}
			if !belowAnyOf(path, uninspectedSet) {
				removed = append(removed, path)
			}
		}
		return &PartialDeleteError{Removed: removed, Remaining: after, Uninspected: uninspected, Err: err}
	}
	return nil
}

// directoryPaths lists what it can read and the directories it cannot. A path
// that vanishes during the walk is left out; WalkDir does not follow links.
func directoryPaths(root string) (paths, uninspected []string) {
	paths = make([]string, 0)
	uninspected = make([]string, 0)
	seen := make(map[string]struct{})
	unreadable := make(map[string]struct{})
	_ = walkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			if len(paths) > 0 && paths[len(paths)-1] == path {
				paths = paths[:len(paths)-1]
				delete(seen, path)
			}
			return nil
		}
		if _, dup := seen[path]; !dup {
			seen[path] = struct{}{}
			paths = append(paths, path)
		}
		if _, dup := unreadable[path]; err != nil && !dup {
			unreadable[path] = struct{}{}
			uninspected = append(uninspected, path)
		}
		return nil
	})
	return paths, uninspected
}

// belowAnyOf reports whether path or one of its ancestors is in dirs, in time
// proportional to the depth of path rather than the number of dirs.
func belowAnyOf(path string, dirs map[string]struct{}) bool {
	if len(dirs) == 0 {
		return false
	}
	for {
		if _, ok := dirs[path]; ok {
			return true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
}

// DeleteFileOptions contains input parameters for DeleteFile
type DeleteFileOptions struct {
	Path        string
	Recursive   bool
	AllowedDirs []string
}

// DeleteFile deletes a file or directory
func DeleteFile(opts DeleteFileOptions) (*FileOpResult, error) {
	if opts.Path == "" {
		return nil, usageErrorf("path is required")
	}

	// Normalize and validate path
	normalizedPath, err := NormalizePath(opts.Path)
	if err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	// No-follow: a delete removes a final link, not what it points to.
	if err := ValidatePathNoFollow(normalizedPath, opts.AllowedDirs); err != nil {
		return nil, err
	}
	if err := CheckDeletable(normalizedPath); err != nil {
		return nil, err
	}

	// Lstat, not Stat: a dangling symlink exists and is deleted, rather than
	// being reported as already gone.
	info, err := os.Lstat(normalizedPath)
	if errors.Is(err, fs.ErrNotExist) {
		// The state asked for already holds, so this is a no-op success. A
		// missing parent is not: the path is more likely a typo than a file
		// deleted earlier, and acknowledging it would hide that.
		parent, perr := os.Stat(filepath.Dir(normalizedPath))
		if perr != nil || !parent.IsDir() {
			return nil, fmt.Errorf("path does not exist, and neither does its parent directory: %w", err)
		}
		no := false
		return &FileOpResult{
			Path:      normalizedPath,
			Success:   true,
			Operation: "delete",
			Message:   "Path does not exist; nothing to delete",
			Deleted:   &no,
			Existed:   &no,
		}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot stat path: %w", err)
	}

	// A link is removed by the os.Remove below, never followed. Its target is
	// checked first, while the link still names it. Only ErrNotExist makes it
	// dangling, as in GetFileInfo.
	var linkTarget string
	var targetUntouched, dangling bool
	isLink := info.Mode()&os.ModeSymlink != 0
	if isLink {
		if linkTarget, err = os.Readlink(normalizedPath); err != nil {
			return nil, fmt.Errorf("cannot read symlink: %w", err)
		}
		_, statErr := os.Stat(normalizedPath)
		targetUntouched = statErr == nil
		dangling = errors.Is(statErr, fs.ErrNotExist)
	}

	yes := true
	if info.IsDir() {
		if opts.Recursive {
			if err := removeDirectoryTracked(normalizedPath); err != nil {
				return nil, err
			}
		} else {
			if err := os.Remove(normalizedPath); err != nil {
				return nil, fmt.Errorf("failed to delete directory (use recursive=true for non-empty): %w", err)
			}
		}
	} else {
		if err := os.Remove(normalizedPath); err != nil {
			return nil, fmt.Errorf("failed to delete file: %w", err)
		}
	}

	return &FileOpResult{
		Path:            normalizedPath,
		Success:         true,
		Operation:       "delete",
		Message:         "Delete completed successfully",
		Deleted:         &yes,
		Existed:         &yes,
		Symlink:         isLink,
		Target:          linkTarget,
		TargetUntouched: targetUntouched,
		Dangling:        dangling,
	}, nil
}

// BatchOperation represents a single batch operation
type BatchOperation struct {
	Operation   string `json:"operation"`
	Source      string `json:"source"`
	Destination string `json:"destination,omitempty"`
	Recursive   bool   `json:"recursive,omitempty"`
}

// BatchFileOperationsOptions contains input parameters for BatchFileOperations
type BatchFileOperationsOptions struct {
	Operations  []BatchOperation
	AllowedDirs []string
}

// BatchOpResult represents the result of batch operations
type BatchOpResult struct {
	Success    int            `json:"success"`
	Failed     int            `json:"failed"`
	Operations []FileOpResult `json:"operations"`
}

// BatchFileOperations performs multiple file operations
func BatchFileOperations(opts BatchFileOperationsOptions) (*BatchOpResult, error) {
	var results []FileOpResult
	success := 0
	failed := 0

	for _, op := range opts.Operations {
		var result *FileOpResult
		var err error

		switch op.Operation {
		case "copy":
			result, err = CopyFile(CopyFileOptions{
				Source:      op.Source,
				Destination: op.Destination,
				AllowedDirs: opts.AllowedDirs,
			})
		case "move":
			result, err = MoveFile(MoveFileOptions{
				Source:      op.Source,
				Destination: op.Destination,
				AllowedDirs: opts.AllowedDirs,
			})
		case "delete":
			result, err = DeleteFile(DeleteFileOptions{
				Path:        op.Source,
				Recursive:   op.Recursive,
				AllowedDirs: opts.AllowedDirs,
			})
		default:
			err = fmt.Errorf("unknown operation: %s", op.Operation)
		}

		opResult := FileOpResult{
			Operation: op.Operation,
		}

		if err != nil {
			opResult.Success = false
			opResult.Message = err.Error()
			var partial *PartialDeleteError
			if errors.As(err, &partial) {
				opResult.Removed = partial.Removed
				opResult.Remaining = partial.Remaining
				opResult.Uninspected = partial.Uninspected
			}
			failed++
		} else {
			opResult = *result
			success++
		}

		results = append(results, opResult)
	}

	return &BatchOpResult{
		Success:    success,
		Failed:     failed,
		Operations: results,
	}, nil
}
