package core

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/samestrin/llm-filesystem-axi/pkg/pathvalidation"
)

// WriteFileOptions contains input parameters for WriteFile
type WriteFileOptions struct {
	Path        string
	Content     string
	CreateDirs  bool
	Append      bool
	AllowedDirs []string
}

// WriteFileResult represents the result of a write operation
type WriteFileResult struct {
	Path          string `json:"path"`
	Size          int64  `json:"size"`
	Created       bool   `json:"created"`
	Backup        string `json:"backup,omitempty"`
	Symlink       bool   `json:"symlink,omitempty"`
	TargetWritten string `json:"target_written,omitempty"`
	// InPlace is set when the write was not atomic; Message says why.
	InPlace bool   `json:"in_place,omitempty"`
	Message string `json:"message"`
}

// WriteFile writes content to a file
func WriteFile(opts WriteFileOptions) (*WriteFileResult, error) {
	if opts.Path == "" {
		return nil, usageErrorf("path is required")
	}
	if EndsInSeparator(opts.Path) {
		return nil, usageErrorf("path %q ends in a separator, which names a directory; name a file", opts.Path)
	}

	// Normalize and validate path
	normalizedPath, err := NormalizePath(opts.Path)
	if err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	if err := ValidatePath(normalizedPath, opts.AllowedDirs); err != nil {
		return nil, err
	}

	targetWritten, isSymlink, err := resolveWriteSymlink(normalizedPath)
	if err != nil {
		return nil, err
	}
	if err := refuseNonRegularWrite(normalizedPath, opts.Path); err != nil {
		return nil, err
	}

	// Create parent directories if needed
	if opts.CreateDirs {
		if err := os.MkdirAll(filepath.Dir(normalizedPath), 0755); err != nil {
			return nil, fmt.Errorf("failed to create directories: %w", err)
		}
	}

	// An edit renames a new file over this one, so an unlocked append could
	// land on the replaced inode and vanish while reporting success.
	appendLockNote := ""
	if opts.Append {
		lockPath := normalizedPath
		if resolved, resolveErr := ResolvePath(normalizedPath); resolveErr == nil {
			lockPath = resolved
		}
		var unlockAppend func()
		unlockAppend, appendLockNote = lockAppend(lockPath)
		defer unlockAppend()
	}

	// Determine if file exists (for created flag)
	info, err := os.Stat(normalizedPath)
	created := os.IsNotExist(err)

	if err == nil {
		if err := refuseHardLinks(normalizedPath, opts.Path, info, opts.AllowedDirs); err != nil {
			return nil, err
		}
	}

	// Set file flags based on mode
	flags := os.O_WRONLY | os.O_CREATE
	if opts.Append {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}

	// Write file
	file, err := os.OpenFile(normalizedPath, flags, 0644)
	if err != nil {
		return nil, fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	n, err := file.WriteString(opts.Content)
	if err != nil {
		return nil, fmt.Errorf("failed to write: %w", err)
	}

	return &WriteFileResult{
		Path:          normalizedPath,
		Size:          int64(n),
		Created:       created,
		Symlink:       isSymlink,
		TargetWritten: targetWritten,
		Message:       "File written successfully" + appendLockNote,
	}, nil
}

// resolveWriteSymlink names the file a write through a final symlink changes,
// including the not-yet-existing target of a dangling link.
func resolveWriteSymlink(path string) (target string, symlink bool, err error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("failed to inspect path: %w", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return "", false, nil
	}
	target, err = ResolvePath(path)
	if err != nil {
		return "", true, fmt.Errorf("failed to resolve symlink: %w", err)
	}
	return target, true, nil
}

// refuseNonRegularWrite refuses a destination that exists and is not a
// regular file, following a final symlink. Opening a FIFO for writing blocks
// until a reader connects, so write-file hung; large-write-file renamed a
// regular file over it and reported success (epic 39). A missing destination,
// or a dangling link, is left to the write. A directory is left to it too: the
// write already fails on one without changing it, saying it is a directory.
// shown is the path as the caller gave it. The hint names the destination
// rather than the flags, which were fine (epic 42); it rides only this refusal,
// so read and copy commands sharing errNotRegularFile keep the generic hint.
func refuseNonRegularWrite(path, shown string) error {
	info, err := os.Stat(path)
	if err != nil || info.Mode().IsRegular() || info.IsDir() {
		return nil
	}
	return &HintedError{
		Err:  fmt.Errorf("%w: %s", errNotRegularFile, shown),
		Hint: "Write to a regular file: a pipe, socket or device cannot be written",
	}
}

// refuseHardLinks refuses a write to a file with more than one name when
// --allowed-dirs is set. A hard link has no target to resolve, so with A
// allowed and A/hl a second name for a file outside A, the allowed-dirs check
// passed and write-file truncated or appended to the outside file in place
// (EST-8338). The other names cannot be found, so a file with more than one is
// refused rather than written through or silently unlinked. Edits write a
// linked file in place too (EST-8805), so they share this refusal. shown is
// the path as the caller gave it.
func refuseHardLinks(path, shown string, info os.FileInfo, allowedDirs []string) error {
	if len(allowedDirs) == 0 || !info.Mode().IsRegular() {
		return nil
	}
	if n := linkCount(path, info); n > 1 {
		return usageErrorf("path %q has %d hard links, and the others may be outside the allowed directories; writing would change them too", shown, n)
	}
	return nil
}

// EndsInSeparator reports whether a path ends in a separator. Such a path
// names a directory, but cleaning drops the separator, so a write to "newd/"
// created a FILE named newd (EST-8264).
func EndsInSeparator(path string) bool {
	return len(path) > 1 && os.IsPathSeparator(path[len(path)-1])
}

// WriteFileEntry represents a single file to write in a batch operation
type WriteFileEntry struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// WriteMultipleFilesOptions contains input parameters for WriteMultipleFiles
type WriteMultipleFilesOptions struct {
	Files       []WriteFileEntry
	AllowedDirs []string
}

// WriteMultipleFilesResult represents the result of writing multiple files
type WriteMultipleFilesResult struct {
	Files   []WriteFileResult `json:"files"`
	Success int               `json:"success"`
	Failed  int               `json:"failed"`
	Message string            `json:"message"`
	// FailedEntries numbers the entries that failed, from 1. Not serialized:
	// a failed entry's message already says why; this lets the caller name
	// the entries without guessing failure from the result's other fields.
	FailedEntries []int `json:"-"`
}

// WriteMultipleFiles writes multiple files sequentially with auto-mkdir
func WriteMultipleFiles(opts WriteMultipleFilesOptions) (*WriteMultipleFilesResult, error) {
	if len(opts.Files) == 0 {
		return nil, usageErrorf("files is required")
	}

	results := make([]WriteFileResult, len(opts.Files))
	success := 0
	failed := 0
	var failedEntries []int

	for i, entry := range opts.Files {
		result, err := WriteFile(WriteFileOptions{
			Path:        entry.Path,
			Content:     entry.Content,
			CreateDirs:  true,
			AllowedDirs: opts.AllowedDirs,
		})
		if err != nil {
			results[i] = WriteFileResult{
				Path:    entry.Path,
				Message: err.Error(),
			}
			failed++
			failedEntries = append(failedEntries, i+1)
		} else {
			results[i] = *result
			success++
		}
	}

	return &WriteMultipleFilesResult{
		Files:         results,
		Success:       success,
		Failed:        failed,
		Message:       fmt.Sprintf("Wrote %d files, %d failed", success, failed),
		FailedEntries: failedEntries,
	}, nil
}

// LargeWriteFileOptions contains input parameters for LargeWriteFile
type LargeWriteFileOptions struct {
	Path        string
	Content     string
	CreateDirs  bool
	Append      bool
	Backup      bool
	VerifyWrite bool
	AllowedDirs []string
}

// readBackWritten is --verify's read of the written file, a variable so a test
// can make it disagree with what was written, which no real filesystem does.
var readBackWritten = os.ReadFile

// LargeWriteFile writes large files with backup and verification
func LargeWriteFile(opts LargeWriteFileOptions) (*WriteFileResult, error) {
	if opts.Path == "" {
		return nil, usageErrorf("path is required")
	}
	if EndsInSeparator(opts.Path) {
		return nil, usageErrorf("path %q ends in a separator, which names a directory; name a file", opts.Path)
	}

	// Normalize and validate path
	normalizedPath, err := NormalizePath(opts.Path)
	if err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	if err := ValidatePath(normalizedPath, opts.AllowedDirs); err != nil {
		return nil, err
	}

	targetWritten, isSymlink, err := resolveWriteSymlink(normalizedPath)
	if err != nil {
		return nil, err
	}
	if err := refuseNonRegularWrite(normalizedPath, opts.Path); err != nil {
		return nil, err
	}

	// Create parent directories if needed
	if opts.CreateDirs {
		if err := os.MkdirAll(filepath.Dir(normalizedPath), 0755); err != nil {
			return nil, fmt.Errorf("failed to create directories: %w", err)
		}
	}

	unlockAppend := func() {}
	appendLockNote := ""
	if opts.Append {
		lockPath := normalizedPath
		if resolved, resolveErr := ResolvePath(normalizedPath); resolveErr == nil {
			lockPath = resolved
		}
		unlockAppend, appendLockNote = lockAppend(lockPath)
		defer unlockAppend()
	}

	// An existing file keeps its mode; a new one gets what os.Create would
	// have given it. The fixed path+".tmp" this wrote through made every
	// overwrite 0644 and let two writers to one path collide (EST-8806).
	data := []byte(opts.Content)
	mode := 0o666 &^ processUmask()
	info, err := os.Stat(normalizedPath)
	fileExists := err == nil
	if fileExists {
		if err := refuseHardLinks(normalizedPath, opts.Path, info, opts.AllowedDirs); err != nil {
			return nil, err
		}
		mode = fileMode(info)
		// The temp file held only the new content, so --append replaced
		// the file and reported success.
		if opts.Append {
			existing, err := os.ReadFile(normalizedPath)
			if err != nil {
				return nil, fmt.Errorf("failed to read file to append to: %w", err)
			}
			data = append(existing, data...)
		}
	}

	// A requested backup that cannot be written refuses the write: writing
	// anyway left the caller without the copy they asked for. An append
	// rewrites the whole file too, so it is backed up the same way; it used
	// to skip the backup and report none (EST-9125).
	var backupPath string
	if fileExists && opts.Backup {
		backupPath, err = createEditBackup(normalizedPath)
		if err != nil {
			return nil, fmt.Errorf("failed to create backup: %w", err)
		}
	}

	writePath := normalizedPath
	if isSymlink {
		writePath = targetWritten
	}
	inPlace, err := writeFileAtomic(writePath, data, mode)
	if err != nil {
		return nil, fmt.Errorf("failed to write file: %w", err)
	}

	// The file is already replaced, so a mismatch is reported, not undone,
	// and the error names the backup that still holds the old bytes.
	if opts.VerifyWrite {
		written, err := readBackWritten(normalizedPath)
		if err != nil || string(written) != string(data) {
			msg := fmt.Sprintf("write verification failed: %s does not hold the content written", normalizedPath)
			if backupPath != "" {
				msg += "; the previous content is in " + backupPath
			}
			return nil, errors.New(msg)
		}
	}

	result := &WriteFileResult{
		Path:          normalizedPath,
		Size:          int64(len(opts.Content)),
		Created:       !fileExists,
		Backup:        backupPath,
		Symlink:       isSymlink,
		TargetWritten: targetWritten,
		Message:       "File written successfully",
	}
	if inPlace != "" {
		result.InPlace = true
		result.Message += inPlaceNote(inPlace)
	}
	result.Message += appendLockNote
	return result, nil
}

// GetFileInfoOptions contains input parameters for GetFileInfo
type GetFileInfoOptions struct {
	Path        string
	AllowedDirs []string
}

// GetFileInfoResult represents file information
type GetFileInfoResult struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	IsDir    bool   `json:"is_dir"`
	Mode     string `json:"mode"`
	Modified string `json:"modified"`
	Symlink  bool   `json:"symlink,omitempty"`
	Target   string `json:"target,omitempty"`
}

// GetFileInfo gets detailed information about a file or directory. For a
// symlink it describes what the link resolves to and names the link and its
// raw target; a dangling link is described by its own lstat info rather than
// reported as missing.
func GetFileInfo(opts GetFileInfoOptions) (*GetFileInfoResult, error) {
	if opts.Path == "" {
		return nil, usageErrorf("path is required")
	}

	normalizedPath, err := NormalizePath(opts.Path)
	if err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	if err := ValidatePath(normalizedPath, opts.AllowedDirs); err != nil {
		return nil, err
	}

	// The stat error is kept for a path that is not a dangling link, so a
	// missing file reports exactly what it did before. Only a missing target
	// makes a link dangling: a loop or an unreachable target stays an error,
	// or the link's own size and mode would be reported as the file's.
	info, statErr := os.Stat(normalizedPath)
	linfo, lstatErr := os.Lstat(normalizedPath)
	isLink := lstatErr == nil && linfo.Mode()&os.ModeSymlink != 0
	if statErr != nil {
		if !isLink || !errors.Is(statErr, fs.ErrNotExist) {
			return nil, fmt.Errorf("failed to stat: %w", statErr)
		}
		info = linfo
	}

	result := &GetFileInfoResult{
		Path:     normalizedPath,
		Name:     info.Name(),
		Size:     info.Size(),
		IsDir:    info.IsDir(),
		Mode:     info.Mode().String(),
		Modified: info.ModTime().Format(time.RFC3339),
	}
	if isLink {
		target, err := os.Readlink(normalizedPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read link: %w", err)
		}
		result.Symlink = true
		result.Target = target
	}
	return result, nil
}

// CreateDirectoryOptions contains input parameters for CreateDirectory
type CreateDirectoryOptions struct {
	Path        string
	Recursive   bool
	AllowedDirs []string
}

// CreateDirectoryResult represents the result of creating a directory
type CreateDirectoryResult struct {
	Path    string `json:"path"`
	Created bool   `json:"created"`
	Exists  bool   `json:"exists"`
	Message string `json:"message"`
}

// CreateDirectory creates a directory
func CreateDirectory(opts CreateDirectoryOptions) (*CreateDirectoryResult, error) {
	if opts.Path == "" {
		return nil, usageErrorf("path is required")
	}

	// Check for unresolved template variables before normalizing
	if err := pathvalidation.ValidatePathForCreation(opts.Path); err != nil {
		return nil, err
	}

	normalizedPath, err := NormalizePath(opts.Path)
	if err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	if err := ValidatePath(normalizedPath, opts.AllowedDirs); err != nil {
		return nil, err
	}

	// MkdirAll is idempotent, so it cannot say whether it created anything.
	// Look first: "created" must mean this call made the directory.
	if info, statErr := os.Stat(normalizedPath); statErr == nil && info.IsDir() {
		return &CreateDirectoryResult{
			Path:    normalizedPath,
			Created: false,
			Exists:  true,
			Message: "Directory already exists",
		}, nil
	}

	if opts.Recursive {
		err = os.MkdirAll(normalizedPath, 0755)
	} else {
		err = os.Mkdir(normalizedPath, 0755)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to create directory: %w", err)
	}

	return &CreateDirectoryResult{
		Path:    normalizedPath,
		Created: true,
		Message: "Directory created successfully",
	}, nil
}
