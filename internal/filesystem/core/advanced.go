package core

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// DiskUsageOptions contains input parameters for GetDiskUsage
type DiskUsageOptions struct {
	Path        string
	AllowedDirs []string
}

// DiskUsageResult represents disk usage information
type DiskUsageResult struct {
	Path       string `json:"path"`
	TotalSize  int64  `json:"total_size"`
	TotalFiles int    `json:"total_files"`
	TotalDirs  int    `json:"total_dirs"`
	// Skipped lists what the walk could not read below the root. It is nil
	// when nothing was skipped, so a clean total carries no marker.
	Skipped *SkipReport `json:"skipped,omitempty"`
	// Symlinks counts the links the walk left out of the totals. A link is
	// not followed, so counting it would add the size of its target text, a
	// file that is not there. Omitted when zero, as Skipped is.
	Symlinks int `json:"symlinks,omitempty"`
}

// GetDiskUsage calculates disk usage for a path
func GetDiskUsage(opts DiskUsageOptions) (*DiskUsageResult, error) {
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

	var totalSize int64
	var totalFiles, totalDirs, symlinks int
	var skipped SkipReport

	err = filepath.Walk(normalizedPath, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			if path == normalizedPath {
				return fmt.Errorf("path is not readable: %w", walkErr)
			}
			skipped.add(path, walkErr)
			// A directory whose listing failed was still seen: it counts,
			// only its contents are missing.
			if info != nil && info.IsDir() {
				totalDirs++
			}
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			symlinks++
			return nil
		}
		if info.IsDir() {
			totalDirs++
		} else {
			totalFiles++
			totalSize += info.Size()
		}
		return nil
	})

	if err != nil {
		return nil, err
	}

	return &DiskUsageResult{
		Path:       normalizedPath,
		TotalSize:  totalSize,
		TotalFiles: totalFiles,
		TotalDirs:  totalDirs,
		Skipped:    skipped.report(),
		Symlinks:   symlinks,
	}, nil
}

// LargeFileInfo represents a large file found
type LargeFileInfo struct {
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	ModTime string `json:"mod_time"`
}

// FindLargeFilesOptions contains input parameters for FindLargeFiles
type FindLargeFilesOptions struct {
	Path        string
	MinSize     int64
	Limit       int
	AllowedDirs []string
}

// FindLargeFilesResult represents find large files result
type FindLargeFilesResult struct {
	Path    string          `json:"path"`
	MinSize int64           `json:"min_size"`
	Files   []LargeFileInfo `json:"files"`
	// Total counts every match. Shown and Truncated are set only when Limit cut
	// the list, so an uncut result keeps its original shape.
	Total     int  `json:"total"`
	Shown     int  `json:"shown,omitempty"`
	Truncated bool `json:"truncated,omitempty"`
	// Skipped and Symlinks are as in DiskUsageResult.
	Skipped  *SkipReport `json:"skipped,omitempty"`
	Symlinks int         `json:"symlinks,omitempty"`
}

// FindLargeFiles finds files larger than a minimum size
func FindLargeFiles(opts FindLargeFilesOptions) (*FindLargeFilesResult, error) {
	if opts.Path == "" {
		return nil, usageErrorf("path is required")
	}
	// A negative threshold or limit documents no meaning, and was read as
	// unset while the result echoed it as honoured (epic 34 T2). 0 keeps its
	// meaning: no threshold, and the default limit.
	if err := refuseNegative("--min-size", opts.MinSize); err != nil {
		return nil, err
	}
	if err := refuseNegative("--limit", int64(opts.Limit)); err != nil {
		return nil, err
	}

	normalizedPath, err := NormalizePath(opts.Path)
	if err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	if err := ValidatePath(normalizedPath, opts.AllowedDirs); err != nil {
		return nil, err
	}

	limit := opts.Limit
	if limit == 0 {
		limit = 100
	}

	// Empty, not nil: nothing large renders as files[0]: / [], not null.
	files := []LargeFileInfo{}
	var skipped SkipReport
	var symlinks int

	err = filepath.Walk(normalizedPath, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			if path == normalizedPath {
				return fmt.Errorf("path is not readable: %w", walkErr)
			}
			skipped.add(path, walkErr)
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 {
			symlinks++
			return nil
		}
		if info.IsDir() {
			return nil
		}
		if info.Size() >= opts.MinSize {
			files = append(files, LargeFileInfo{
				Path:    path,
				Size:    info.Size(),
				ModTime: info.ModTime().Format("2006-01-02T15:04:05Z07:00"),
			})
		}
		return nil
	})

	if err != nil {
		return nil, err
	}

	// Sort by size descending
	sort.Slice(files, func(i, j int) bool {
		return files[i].Size > files[j].Size
	})

	total := len(files)
	truncated := limit > 0 && total > limit
	shown := 0
	if truncated {
		files = files[:limit]
		shown = len(files)
	}

	return &FindLargeFilesResult{
		Path:      normalizedPath,
		MinSize:   opts.MinSize,
		Files:     files,
		Total:     total,
		Shown:     shown,
		Truncated: truncated,
		Skipped:   skipped.report(),
		Symlinks:  symlinks,
	}, nil
}

// CompressFilesOptions contains input parameters for CompressFiles
type CompressFilesOptions struct {
	Paths       []string
	Output      string
	Format      string
	AllowedDirs []string
	// Confirm allows replacing an existing Output.
	Confirm bool
}

// CompressResult represents compression result.
//
// Success is Failed == 0, as in ExtractResult. A missing input, a Walk error
// and an add error were each skipped and the run still printed success: true.
// Failures is a sample of at most maxPlannedPaths "path: reason" lines; Failed
// is the true count. Overwritten is true when Output already existed.
//
// Skipped lists inputs that are not regular files (a FIFO, a socket, a
// device), which were never opened: opening a FIFO blocked until a writer
// connected, so the run hung (epic 31 T3). A skip is not a failure, so a run
// whose every input was skipped writes an empty archive and succeeds.
type CompressResult struct {
	Output      string      `json:"output"`
	Format      string      `json:"format"`
	Size        int64       `json:"size"`
	FilesAdded  int         `json:"files_added"`
	Overwritten bool        `json:"overwritten"`
	Failed      int         `json:"failed"`
	Failures    []string    `json:"failures,omitempty"`
	Skipped     *SkipReport `json:"skipped,omitempty"`
	Success     bool        `json:"success"`
}

// CompressFiles compresses files into an archive
func CompressFiles(opts CompressFilesOptions) (*CompressResult, error) {
	if len(opts.Paths) == 0 {
		return nil, usageErrorf("paths is required")
	}
	if opts.Output == "" {
		return nil, usageErrorf("output is required")
	}

	format := opts.Format
	if format == "" {
		format = "zip"
	}

	normalizedOutput, err := NormalizePath(opts.Output)
	if err != nil {
		return nil, fmt.Errorf("invalid output path: %w", err)
	}

	if err := ValidatePath(normalizedOutput, opts.AllowedDirs); err != nil {
		return nil, err
	}

	// Validate and normalize input paths
	paths := make([]string, len(opts.Paths))
	for i, p := range opts.Paths {
		normalized, err := NormalizePath(p)
		if err != nil {
			return nil, fmt.Errorf("invalid path: %w", err)
		}
		if err := ValidatePath(normalized, opts.AllowedDirs); err != nil {
			return nil, err
		}
		if err := checkTreeLinks(normalized, opts.AllowedDirs); err != nil {
			return nil, err
		}
		paths[i] = normalized
	}

	// Every input is checked before --output is touched. The create below
	// truncates it, so an existing archive plus one missing input was replaced
	// by a partial one (EST-8264). A missing input inside a directory input
	// is still a reported failure of a partial run.
	var missing []string
	var firstMissing error
	for _, p := range paths {
		if _, err := os.Stat(p); err != nil {
			missing = append(missing, err.Error())
			if firstMissing == nil {
				firstMissing = err
			}
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%d of %d inputs cannot be read, so nothing was written (%s): %w",
			len(missing), len(paths), strings.Join(missing, "; "), firstMissing)
	}

	// The create below truncates --output before any input is read, so an
	// output that is also an input destroys it and reports success.
	outInfo, outStatErr := os.Stat(normalizedOutput)
	for _, p := range paths {
		if p == normalizedOutput {
			return nil, fmt.Errorf("output %s is also an input; refusing to overwrite it", normalizedOutput)
		}
		if outStatErr == nil {
			if pi, err := os.Stat(p); err == nil && os.SameFile(outInfo, pi) {
				return nil, fmt.Errorf("output %s is also an input (%s); refusing to overwrite it", normalizedOutput, p)
			}
		}
	}

	var writeArchive func([]string, io.Writer, *extractTally, string) error
	switch format {
	case "zip":
		writeArchive = createZipArchive
	case "tar.gz", "tgz":
		writeArchive = createTarGzArchive
	default:
		return nil, fmt.Errorf("unsupported format: %s", format)
	}

	// Checked before the create truncates it. Only a file this run created or
	// replaced is removed if the archive cannot be finished: an --output that
	// names a device or a symlink is not ours to delete.
	prior, statErr := os.Lstat(normalizedOutput)
	overwritten := statErr == nil
	if overwritten && !opts.Confirm {
		return nil, &UsageError{
			msg:  fmt.Sprintf("--output %s already exists; replacing it requires --confirm", normalizedOutput),
			Hint: "Replace it: re-run the same command with --confirm (over MCP, pass confirm: true)",
		}
	}
	removable := !overwritten || prior.Mode().IsRegular()

	file, err := createArchiveFile(normalizedOutput)
	if err != nil {
		return nil, fmt.Errorf("failed to create archive: %w", err)
	}

	var tally extractTally
	err = writeArchive(paths, file, &tally, normalizedOutput)
	if closeErr := file.Close(); err == nil && closeErr != nil {
		err = fmt.Errorf("close: %w", closeErr)
	}
	if err != nil {
		if removable {
			_ = os.Remove(normalizedOutput)
		}
		return nil, fmt.Errorf("failed to create archive: %w", err)
	}

	var archiveSize int64
	if info, err := os.Stat(normalizedOutput); err == nil {
		archiveSize = info.Size()
	}

	return &CompressResult{
		Output:      normalizedOutput,
		Format:      format,
		Size:        archiveSize,
		FilesAdded:  tally.extracted,
		Overwritten: overwritten,
		Failed:      tally.failed,
		Failures:    tally.failures,
		Skipped:     tally.skipped.report(),
		Success:     tally.failed == 0,
	}, nil
}

// createArchiveFile is a variable so a test can make the archive's Close or
// writes fail, which no real test filesystem does.
var createArchiveFile = func(path string) (io.WriteCloser, error) {
	return os.Create(path)
}

// failInput records an input that was not added. The path is already the
// failure's name, so an *fs.PathError naming the same path is trimmed to its
// operation and cause rather than printing the path twice.
func failInput(tally *extractTally, path string, err error) {
	var pe *fs.PathError
	if errors.As(err, &pe) && pe.Path == path {
		err = fmt.Errorf("%s: %w", pe.Op, pe.Err)
	}
	tally.fail(path, err)
}

// addInputs walks every input and hands each regular file to add, under the
// name it takes in the archive. The tally's extracted count is files added.
// A missing input, a Walk error and an add error are each a reported failure:
// all three were once skipped while the run said success.
//
// skip is the archive being written. An --output inside a directory input was
// walked into the archive, so the archive held a truncated copy of itself and
// counted it as an added file.
//
// An input, or an entry met while walking one, that is not a regular file is
// listed in the tally's skipped and never handed to add. A directory symlink
// is the exception skipNonRegular leaves silent; here it still reaches add,
// which fails it as before rather than dropping it unreported.
func addInputs(paths []string, tally *extractTally, skip string, add func(filePath, name string) error) {
	nonRegular := func(path string, info os.FileInfo) bool {
		skip, reason := skipNonRegular(path, info)
		if skip && reason != "" {
			tally.skipped.add(path, errors.New(reason))
			return true
		}
		return false
	}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			failInput(tally, path, err)
			continue
		}

		if !info.IsDir() {
			if nonRegular(path, info) {
				continue
			}
			if err := add(path, filepath.Base(path)); err != nil {
				failInput(tally, path, err)
				continue
			}
			tally.extracted++
			continue
		}

		_ = filepath.Walk(path, func(filePath string, info os.FileInfo, err error) error {
			if err != nil {
				failInput(tally, filePath, err)
				return nil
			}
			if info.IsDir() {
				return nil
			}
			if skip != "" && filePath == skip {
				return nil
			}
			if nonRegular(filePath, info) {
				return nil
			}
			relPath, err := filepath.Rel(filepath.Dir(path), filePath)
			if err != nil {
				failInput(tally, filePath, err)
				return nil
			}
			if err := add(filePath, relPath); err != nil {
				failInput(tally, filePath, err)
				return nil
			}
			tally.extracted++
			return nil
		})
	}
}

// createZipArchive writes the archive to w. The zip writer's Close writes the
// central directory and flushes, so its error is the archive's.
func createZipArchive(paths []string, w io.Writer, tally *extractTally, skip string) error {
	zipWriter := zip.NewWriter(w)
	addInputs(paths, tally, skip, func(filePath, name string) error {
		return addToZip(zipWriter, filePath, name)
	})
	return zipWriter.Close()
}

// addToZip and addToTar open through openRegularFile, so a path replaced by a
// FIFO after addInputs checked it fails instead of blocking the open.
func addToZip(zipWriter *zip.Writer, filePath, name string) error {
	file, err := openRegularFile(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	w, err := zipWriter.Create(name)
	if err != nil {
		return err
	}

	_, err = io.Copy(w, file)
	return err
}

// createTarGzArchive writes the archive to w. The tar writer's Close writes
// the end-of-archive blocks and the gzip writer's writes the trailer; either
// failing leaves an archive extract-archive cannot read.
func createTarGzArchive(paths []string, w io.Writer, tally *extractTally, skip string) error {
	gzipWriter := gzip.NewWriter(w)
	tarWriter := tar.NewWriter(gzipWriter)
	addInputs(paths, tally, skip, func(filePath, name string) error {
		return addToTar(tarWriter, filePath, name)
	})
	if err := tarWriter.Close(); err != nil {
		_ = gzipWriter.Close()
		return err
	}
	return gzipWriter.Close()
}

func addToTar(tarWriter *tar.Writer, filePath, name string) error {
	file, err := openRegularFile(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return err
	}

	header := &tar.Header{
		Name: name,
		Mode: int64(info.Mode()),
		Size: info.Size(),
	}

	if err := tarWriter.WriteHeader(header); err != nil {
		return err
	}

	_, err = io.Copy(tarWriter, file)
	return err
}

// ExtractArchiveOptions contains input parameters for ExtractArchive
type ExtractArchiveOptions struct {
	Archive     string
	Destination string
	MaxBytes    int64 // total bytes written; 0 = DefaultExtractMaxBytes, <0 = no limit
	MaxEntries  int   // entries read; 0 = DefaultExtractMaxEntries, <0 = no limit
	AllowedDirs []string
	// Confirm allows replacing regular files that already exist in Destination.
	Confirm bool
}

// The decompression-bomb caps. Each entry used to be copied with an unbounded
// io.Copy, so a small archive that inflates to terabytes filled the disk, and
// one holding millions of entries exhausted inodes, with nothing to stop it.
// The defaults are generous for source trees and datasets; --max-bytes and
// --max-entries raise them.
const (
	DefaultExtractMaxBytes   int64 = 1 << 30 // 1 GiB
	DefaultExtractMaxEntries int   = 100000
)

// ExtractResult represents extraction result.
//
// Success is Failed == 0, as in SyncResult. An extract that refused an entry
// used to print files_extracted: 1, success: true, and the caller had no way
// to learn anything was dropped. Failed is the true count; Failures is a
// sample of at most maxPlannedPaths "name: reason" lines, because the names
// come from the archive and a hostile one can hold any number of them.
type ExtractResult struct {
	Archive        string   `json:"archive"`
	Destination    string   `json:"destination"`
	FilesExtracted int      `json:"files_extracted"`
	Overwritten    int      `json:"overwritten"`
	Failed         int      `json:"failed"`
	Failures       []string `json:"failures,omitempty"`
	// Truncated means a cap stopped the run: the entry that crossed it failed
	// and the entries after it were not read, so they are in no count.
	Truncated bool `json:"truncated,omitempty"`
	Success   bool `json:"success"`
}

// extractTally counts what an extraction did and did not do.
type extractTally struct {
	extracted   int
	overwritten int
	failed      int
	failures    []string

	// The extract caps; a negative cap is no limit. Compression leaves them
	// zero and never calls admit or the byte check.
	maxBytes   int64
	maxEntries int
	bytes      int64
	entries    int
	stopped    bool

	// Compression only: inputs that are not regular files, never opened.
	skipped SkipReport

	// Extraction only: whether an existing regular file may be replaced.
	confirm bool
}

// admit counts one archive entry against the entry cap. It returns false once
// the run has stopped, and stops it at the entry that would pass the cap,
// which fails. Every entry counts, directories included: a bomb of empty
// directories exhausts inodes as surely as one of files.
func (t *extractTally) admit(entry string) bool {
	if t.stopped {
		return false
	}
	t.entries++
	if t.maxEntries >= 0 && t.entries > t.maxEntries {
		t.fail(entry, fmt.Errorf("refused: more than %d entries (--max-entries); extraction stopped here", t.maxEntries))
		t.stopped = true
		return false
	}
	return true
}

func (t *extractTally) fail(entry string, err error) {
	t.failed++
	if len(t.failures) < maxPlannedPaths {
		t.failures = append(t.failures, entry+": "+err.Error())
	}
}

// ExtractArchive extracts an archive to a destination
func ExtractArchive(opts ExtractArchiveOptions) (*ExtractResult, error) {
	if opts.Archive == "" {
		return nil, usageErrorf("archive is required")
	}
	if opts.Destination == "" {
		return nil, usageErrorf("destination is required")
	}

	normalizedArchive, err := NormalizePath(opts.Archive)
	if err != nil {
		return nil, fmt.Errorf("invalid archive path: %w", err)
	}

	normalizedDest, err := NormalizePath(opts.Destination)
	if err != nil {
		return nil, fmt.Errorf("invalid destination path: %w", err)
	}

	if err := ValidatePath(normalizedArchive, opts.AllowedDirs); err != nil {
		return nil, err
	}
	if err := ValidatePath(normalizedDest, opts.AllowedDirs); err != nil {
		return nil, err
	}

	// The archive is checked before --dest is created, so a missing or
	// unreadable archive leaves nothing behind (EST-8264).
	if info, err := os.Stat(normalizedArchive); err != nil {
		return nil, fmt.Errorf("cannot read archive: %w", err)
	} else if info.IsDir() {
		return nil, fmt.Errorf("archive %s is a directory", normalizedArchive)
	}

	// Create destination directory
	if err := os.MkdirAll(normalizedDest, 0755); err != nil {
		return nil, fmt.Errorf("failed to create destination directory: %w", err)
	}
	// Entries are checked against where --dest really is, so a --dest that is
	// itself a link is not mistaken for an escape.
	realDest, err := filepath.EvalSymlinks(normalizedDest)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve destination directory: %w", err)
	}

	tally := extractTally{maxBytes: opts.MaxBytes, maxEntries: opts.MaxEntries, confirm: opts.Confirm}
	if tally.maxBytes == 0 {
		tally.maxBytes = DefaultExtractMaxBytes
	}
	if tally.maxEntries == 0 {
		tally.maxEntries = DefaultExtractMaxEntries
	}

	if !opts.Confirm {
		n, sample, err := extractReplacements(normalizedArchive, normalizedDest, realDest, tally.maxEntries, tally.maxBytes)
		if err != nil {
			return nil, fmt.Errorf("failed to extract archive: %w", err)
		}
		if n > 0 {
			return nil, &UsageError{
				msg: fmt.Sprintf("extract would replace %d existing file(s) in the destination (%s), which requires --confirm",
					n, strings.Join(sample, ", ")),
				Hint: "Replace them: re-run the same command with --confirm (over MCP, pass confirm: true)",
			}
		}
	}

	// Detect format
	if strings.HasSuffix(normalizedArchive, ".zip") {
		err = extractZip(normalizedArchive, normalizedDest, realDest, &tally)
	} else if strings.HasSuffix(normalizedArchive, ".tar.gz") || strings.HasSuffix(normalizedArchive, ".tgz") {
		err = extractTarGz(normalizedArchive, normalizedDest, realDest, &tally)
	} else {
		return nil, fmt.Errorf("unsupported archive format")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to extract archive: %w", err)
	}

	return &ExtractResult{
		Archive:        normalizedArchive,
		Destination:    normalizedDest,
		FilesExtracted: tally.extracted,
		Overwritten:    tally.overwritten,
		Failed:         tally.failed,
		Failures:       tally.failures,
		Truncated:      tally.stopped,
		Success:        tally.failed == 0,
	}, nil
}

// extractReplacementScan is the read-only pass over an archive's entry list.
// It applies both caps and target resolution exactly as extraction does, but
// counts only regular files that already exist at the resolved target.
type extractReplacementScan struct {
	destination string
	realDest    string
	entries     extractTally
	files       int
	sample      []string
}

// note accounts for one regular file entry and reports whether the real run
// would continue past it. The entry that crosses the byte cap is where both the
// scan and extraction stop; its declared size is enough, without reading it.
func (s *extractReplacementScan) note(name string, size uint64) bool {
	path, isDest, err := entryTarget(s.destination, s.realDest, name)
	if err != nil || isDest {
		return true
	}
	if s.entries.maxBytes >= 0 {
		remaining := uint64(s.entries.maxBytes - s.entries.bytes)
		if size > remaining {
			return false
		}
		s.entries.bytes += int64(size)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return true
	}
	s.files++
	if len(s.sample) < 5 {
		rel, err := filepath.Rel(s.destination, path)
		if err == nil {
			s.sample = append(s.sample, rel)
		}
	}
	return true
}

// extractReplacements reads the archive without opening or writing any file
// entry. A malformed tar stream is left for the real run to report, as before;
// replacements found before that point still make the unconfirmed run unsafe.
func extractReplacements(archive, destination, realDest string, maxEntries int, maxBytes int64) (int, []string, error) {
	scan := extractReplacementScan{
		destination: destination,
		realDest:    realDest,
		entries:     extractTally{maxEntries: maxEntries, maxBytes: maxBytes},
	}

	switch {
	case strings.HasSuffix(archive, ".zip"):
		reader, err := zip.OpenReader(archive)
		if err != nil {
			return 0, nil, err
		}
		defer reader.Close()
		for _, file := range reader.File {
			if !scan.entries.admit(file.Name) {
				break
			}
			if file.FileInfo().IsDir() || file.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if !scan.note(file.Name, file.UncompressedSize64) {
				break
			}
		}
	case strings.HasSuffix(archive, ".tar.gz"), strings.HasSuffix(archive, ".tgz"):
		file, err := os.Open(archive)
		if err != nil {
			return 0, nil, err
		}
		defer file.Close()
		gzipReader, err := gzip.NewReader(file)
		if err != nil {
			return 0, nil, err
		}
		defer gzipReader.Close()
		tarReader := tar.NewReader(gzipReader)
		for {
			header, err := tarReader.Next()
			if err != nil {
				break
			}
			if header.Typeflag == tar.TypeXGlobalHeader {
				continue
			}
			if !scan.entries.admit(header.Name) {
				break
			}
			if header.Typeflag == tar.TypeReg && !scan.note(header.Name, uint64(header.Size)) {
				break
			}
		}
	}
	return scan.files, scan.sample, nil
}

var errEntryEscapes = errors.New("refused: resolves outside the destination")

// errEntryIsDest refuses a file entry that names the destination directory
// itself. It once failed at create; the parent check would now refuse it as an
// escape, which is the wrong reason.
var errEntryIsDest = errors.New("refused: names the destination directory")

// entryTarget resolves an archive entry name under destination. isDest is true
// for an entry that names the destination itself, such as the `./` that
// `tar czf x.tgz -C dir .` writes: that is not an escape. The old guard
// compared against destination+"/", which the destination itself fails, so
// once every refusal is reported an ordinary archive would have read as broken.
//
// The name check is lexical, so the entry's parent is also resolved against
// realDest: a directory link planted in the destination (dest/sub -> outside)
// passed it, and MkdirAll and os.Create both follow such a link.
func entryTarget(destination, realDest, name string) (path string, isDest bool, err error) {
	path = filepath.Join(destination, name)
	rel, err := filepath.Rel(destination, path)
	if err != nil || escapes(rel) {
		return "", false, errEntryEscapes
	}
	if rel == "." {
		return path, true, nil
	}
	if err := resolvesInside(realDest, filepath.Dir(path)); err != nil {
		return "", false, err
	}
	return path, false, nil
}

func escapes(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// resolvesInside resolves dir through every symlink and refuses it when it lands
// outside realDest. A dir that does not exist yet is judged by its nearest
// existing ancestor, because that is where MkdirAll would follow a link to
// create it.
func resolvesInside(realDest, dir string) error {
	for {
		resolved, err := filepath.EvalSymlinks(dir)
		if err == nil {
			rel, relErr := filepath.Rel(realDest, resolved)
			if relErr != nil || escapes(rel) {
				return errEntryEscapes
			}
			return nil
		}
		parent := filepath.Dir(dir)
		if !os.IsNotExist(err) || parent == dir {
			return err
		}
		dir = parent
	}
}

// createExtractedFile is a variable so a test can make Close fail, which no
// real test filesystem does. Extraction calls it only for a new temp path;
// exclusive creation with 0666 gives the installed file os.Create's mode.
var createExtractedFile = func(path string) (io.WriteCloser, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
}

func createExtractedTempFile(target string) (io.WriteCloser, string, error) {
	path := filepath.Join(filepath.Dir(target), ".llmfs-extract-"+rand.Text())
	out, err := createExtractedFile(path)
	return out, path, err
}

// Tests inject an Lstat failure to prove that an unconfirmed recheck fails the
// entry instead of proceeding to os.Create with an unknown destination state.
var extractDestinationLstat = os.Lstat
var linkExtractedTempFile = os.Link
var renameExtractedTempFile = os.Rename
var chmodExtractedTempFile = os.Chmod

func extractHardLinkUnsupported(err error) bool {
	return errors.Is(err, syscall.ENOTSUP) || errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.EPERM)
}

func installUnconfirmedExtractedFile(tmpName, path string) error {
	err := linkExtractedTempFile(tmpName, path)
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("destination %s already exists; replacing it requires --confirm", path)
	}
	if !extractHardLinkUnsupported(err) {
		return err
	}

	// Some filesystems cannot hard-link. The immediate recheck is the
	// pre-existing race mitigation; rename alone would replace a late file.
	_, statErr := extractDestinationLstat(path)
	if statErr == nil {
		return fmt.Errorf("destination %s already exists; replacing it requires --confirm", path)
	}
	if !os.IsNotExist(statErr) {
		return fmt.Errorf("cannot recheck destination %s: %w", path, statErr)
	}
	return renameExtractedTempFile(tmpName, path)
}

// writeEntry writes one regular file and counts it. Every error is the
// entry's failure: mkdir, create, copy and close were each discarded once, and
// a dropped Close error is how a write that never reached the disk got counted.
//
// A symlink already at the target path is refused rather than followed.
// entryTarget only compares names lexically, so a link planted in the
// destination once made the entry write outside it. The parent is resolved
// again once MkdirAll has made it, so it is the directory that now exists, not
// the one entryTarget saw, that must be inside realDest.
//
// The entry is complete in a beside-the-target temp file before it is moved
// into place. Without confirmation, os.Link installs it exclusively: a target
// that appeared after the scan wins, and this entry fails instead of replacing
// it. Filesystems without hard links use an immediate Lstat recheck before
// rename, the narrower race window the previous implementation used.
func writeEntry(path, entry, realDest string, r io.Reader, tally *extractTally) {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		tally.fail(entry, err)
		return
	}
	if err := resolvesInside(realDest, filepath.Dir(path)); err != nil {
		tally.fail(entry, err)
		return
	}

	prior, statErr := extractDestinationLstat(path)
	existed := statErr == nil
	if existed && prior.Mode()&os.ModeSymlink != 0 {
		tally.fail(entry, fmt.Errorf("refused: destination path is a symlink"))
		return
	}
	if existed && !prior.Mode().IsRegular() {
		if prior.IsDir() {
			// The confirmed case keeps its os.Create failure. The unconfirmed
			// case uses it too: --confirm cannot make a directory writable.
			_, err := os.Create(path)
			tally.fail(entry, err)
		} else {
			tally.fail(entry, fmt.Errorf("open %s: not a regular file", path))
		}
		return
	}
	if !tally.confirm && existed {
		tally.fail(entry, fmt.Errorf("destination %s already exists; replacing it requires --confirm", path))
		return
	}
	if statErr != nil && !os.IsNotExist(statErr) {
		tally.fail(entry, fmt.Errorf("cannot recheck destination %s: %w", path, statErr))
		return
	}

	out, tmpName, err := createExtractedTempFile(path)
	if err != nil {
		tally.fail(entry, err)
		return
	}
	defer func() { _ = os.Remove(tmpName) }()

	// One byte past what is left shows the entry would cross the byte cap
	// without inflating any more of it than that.
	src := r
	if tally.maxBytes >= 0 {
		left := tally.maxBytes - tally.bytes
		if left < math.MaxInt64 {
			left++
		}
		src = io.LimitReader(r, left)
	}
	n, err := io.Copy(out, src)
	tally.bytes += n
	if err != nil {
		_ = out.Close()
		tally.fail(entry, fmt.Errorf("copy: %w", err))
		return
	}
	if tally.maxBytes >= 0 && tally.bytes > tally.maxBytes {
		_ = out.Close()
		tally.fail(entry, fmt.Errorf("refused: more than %d bytes in total (--max-bytes); extraction stopped here", tally.maxBytes))
		tally.stopped = true
		return
	}
	if err := out.Close(); err != nil {
		tally.fail(entry, fmt.Errorf("close: %w", err))
		return
	}

	if existed {
		if err := chmodExtractedTempFile(tmpName, prior.Mode().Perm()); err != nil {
			tally.fail(entry, fmt.Errorf("chmod: %w", err))
			return
		}
	}
	if !tally.confirm {
		if err := installUnconfirmedExtractedFile(tmpName, path); err != nil {
			tally.fail(entry, err)
			return
		}
	} else if err := renameExtractedTempFile(tmpName, path); err != nil {
		tally.fail(entry, err)
		return
	}
	if existed {
		tally.overwritten++
	}
	tally.extracted++
}

func extractZip(archive, destination, realDest string, tally *extractTally) error {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer reader.Close()

	for _, file := range reader.File {
		if !tally.admit(file.Name) {
			break
		}
		// Prevent zip slip vulnerability
		path, isDest, err := entryTarget(destination, realDest, file.Name)
		if err != nil {
			tally.fail(file.Name, err)
			continue
		}

		if file.FileInfo().IsDir() {
			if isDest {
				continue
			}
			if err := os.MkdirAll(path, file.Mode()); err != nil {
				tally.fail(file.Name, err)
			}
			continue
		}

		if isDest {
			tally.fail(file.Name, errEntryIsDest)
			continue
		}
		// A symlink entry carries its link target as the entry body and a
		// symlink mode. Writing it out made a plain file holding that text and
		// counted it in files_extracted, while the same tar entry was refused.
		if file.Mode()&os.ModeSymlink != 0 {
			tally.fail(file.Name, fmt.Errorf("refused: unsupported entry type (symlink)"))
			continue
		}
		rc, err := file.Open()
		if err != nil {
			tally.fail(file.Name, fmt.Errorf("open: %w", err))
			continue
		}
		writeEntry(path, file.Name, realDest, rc, tally)
		// The read side: a bad checksum or a damaged stream surfaces in the
		// copy, which writeEntry has already reported.
		_ = rc.Close()
	}

	return nil
}

// tarTypeNames names the entry types extract-archive does not write.
var tarTypeNames = map[byte]string{
	tar.TypeSymlink: "symlink",
	tar.TypeLink:    "hard link",
	tar.TypeChar:    "character device",
	tar.TypeBlock:   "block device",
	tar.TypeFifo:    "fifo",
}

func extractTarGz(archive, destination, realDest string, tally *extractTally) error {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()

	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer gzipReader.Close()

	tarReader := tar.NewReader(gzipReader)

	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			// A damaged stream ends the run, but what was already written is
			// still reported rather than thrown away with the error.
			tally.fail(filepath.Base(archive), fmt.Errorf("read: %w", err))
			break
		}

		// A pax global header is metadata for the archive, not an entry.
		// `git archive` writes one into every tarball.
		if header.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if !tally.admit(header.Name) {
			break
		}

		// Prevent tar slip vulnerability
		path, isDest, err := entryTarget(destination, realDest, header.Name)
		if err != nil {
			tally.fail(header.Name, err)
			continue
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if isDest {
				continue
			}
			if err := os.MkdirAll(path, os.FileMode(header.Mode)); err != nil {
				tally.fail(header.Name, err)
			}
		case tar.TypeReg:
			if isDest {
				tally.fail(header.Name, errEntryIsDest)
				continue
			}
			writeEntry(path, header.Name, realDest, tarReader, tally)
		default:
			kind, ok := tarTypeNames[header.Typeflag]
			if !ok {
				kind = fmt.Sprintf("type %q", header.Typeflag)
			}
			tally.fail(header.Name, fmt.Errorf("refused: unsupported entry type (%s)", kind))
		}
	}

	return nil
}

// SyncDirectoriesOptions contains input parameters for SyncDirectories
type SyncDirectoriesOptions struct {
	Source      string
	Destination string
	AllowedDirs []string
	DryRun      bool
	// Confirm allows replacing files that already exist in Destination.
	Confirm bool
}

// maxPlannedPaths bounds the preview. A sync of 50,000 files must not answer
// with 50,000 strings; files_copied stays the authoritative count, and planned
// is a sample of what would be written.
const maxPlannedPaths = 100

// Test hooks put a source change after the replacement gate and inject an
// error into the destination recheck without depending on scheduler timing.
var syncReplacementGate = syncReplacements
var syncDestinationLstat = os.Lstat

// SyncResult represents sync result.
//
// DryRun is the discriminator, and it carries the same field names in both
// modes so the shape never forks. safe-edit and search-and-replace once marked
// a preview only in their TEXT renderer, which left a dry run indistinguishable
// from a real one in TOON and JSON — the default and the machine format. They
// now carry dry_run too.
type SyncResult struct {
	Source      string   `json:"source"`
	Destination string   `json:"destination"`
	FilesCopied int      `json:"files_copied"`
	DirsCreated int      `json:"dirs_created"`
	Success     bool     `json:"success"`
	Failed      int      `json:"failed,omitempty"`
	Failures    []string `json:"failures,omitempty"`
	DryRun      bool     `json:"dry_run,omitempty"`
	Planned     []string `json:"planned,omitempty"`
	// Skipped lists the non-regular source entries (a FIFO, a socket, a
	// device) left uncopied by design, as "relpath: not a regular file", and
	// any entry whose destination is the same file as the source (a hard
	// link). They are not failures, so they do not touch Success. Nil when
	// none.
	Skipped *SkipReport `json:"skipped,omitempty"`
}

// checkSyncTreeDestRegular checks only destination paths the sync would write.
// Non-regular source entries remain policy skips, but an error walking any part
// of the source still refuses the whole run before planning or writing.
func checkSyncTreeDestRegular(src, dst string) error {
	real, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	return filepath.Walk(real, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			if skip, reason := skipNonRegular(p, info); skip && reason != "" {
				return nil
			}
		}
		rel, err := filepath.Rel(real, p)
		if err != nil {
			return nil
		}
		return refuseNonRegularDest(filepath.Join(dst, rel))
	})
}

// SyncDirectories synchronizes two directories
func SyncDirectories(opts SyncDirectoriesOptions) (*SyncResult, error) {
	if opts.Source == "" {
		return nil, usageErrorf("source is required")
	}
	if opts.Destination == "" {
		return nil, usageErrorf("destination is required")
	}

	normalizedSrc, err := NormalizePath(opts.Source)
	if err != nil {
		return nil, fmt.Errorf("invalid source path: %w", err)
	}

	normalizedDst, err := NormalizePath(opts.Destination)
	if err != nil {
		return nil, fmt.Errorf("invalid destination path: %w", err)
	}

	if err := ValidatePath(normalizedSrc, opts.AllowedDirs); err != nil {
		return nil, err
	}
	if err := ValidatePath(normalizedDst, opts.AllowedDirs); err != nil {
		return nil, err
	}

	// A source that is missing or is not a directory used to walk nothing and
	// report success with zero files. filepath.Walk hands the callback an error
	// for an unreadable root, and the callback discarded it.
	srcInfo, err := os.Stat(normalizedSrc)
	if err != nil {
		return nil, fmt.Errorf("source is not readable: %w", err)
	}
	if !srcInfo.IsDir() {
		return nil, fmt.Errorf("source is not a directory: %s", normalizedSrc)
	}
	// Before the tree preflights, as in CopyFile: whatever they would meet in
	// the tree, a sync into itself is a usage error first (epic 59 T2).
	if err := CheckNotIntoItself(normalizedSrc, normalizedDst); err != nil {
		return nil, err
	}
	if err := checkTreeLinks(normalizedSrc, opts.AllowedDirs); err != nil {
		return nil, err
	}
	if err := checkTreeDest(normalizedSrc, normalizedDst, opts.AllowedDirs); err != nil {
		return nil, err
	}
	if err := checkSyncTreeDestRegular(normalizedSrc, normalizedDst); err != nil {
		return nil, err
	}
	if !opts.DryRun && !opts.Confirm {
		if n, sample := syncReplacementGate(normalizedSrc, normalizedDst); n > 0 {
			return nil, &UsageError{
				msg: fmt.Sprintf("sync would replace %d existing file(s) in the destination (%s), which requires --confirm",
					n, strings.Join(sample, ", ")),
				Hint: "Preview it with --dry-run, or replace them: re-run the same command with --confirm (over MCP, pass confirm: true)",
			}
		}
	}

	var filesCopied, dirsCreated int
	var planned []string
	var failures []string
	var failed int
	var skipped SkipReport

	// dirs_created counts directories CREATED, not directories visited:
	// MkdirAll returns nil for one that already exists, so a sync into a
	// populated destination used to claim work it had not done. The preview
	// models the same rule against the destination and remembers what it has
	// already predicted, because nothing it reports as created is on disk yet.
	// A preview that does not match the apply is worse than no preview.
	predictedCreated := make(map[string]bool)
	willCreate := func(dstPath string) bool {
		if _, statErr := os.Lstat(dstPath); statErr == nil || !os.IsNotExist(statErr) {
			return false
		}
		return !predictedCreated[dstPath]
	}

	// A dry run walks the same tree and counts the same way, skipping only the
	// two calls that write.
	//
	// It predicts rather than guarantees. It opens each source, so a source the
	// copy cannot open is a failure in both; a copy that fails after the open
	// (a full disk, a destination it cannot write) is known only to the real
	// run.
	// Every failure is recorded rather than discarded. A bare `return nil` here
	// is what let a sync destroy data and still report success: the copy failed,
	// nobody counted it, and Success stayed true regardless.
	note := func(relPath string, err error) {
		failed++
		if len(failures) < maxPlannedPaths {
			failures = append(failures, relPath+": "+err.Error())
		}
	}

	err = filepath.Walk(normalizedSrc, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			rel, _ := filepath.Rel(normalizedSrc, path)
			note(rel, walkErr)
			return nil
		}

		relPath, _ := filepath.Rel(normalizedSrc, path)
		dstPath := filepath.Join(normalizedDst, relPath)

		if info.IsDir() {
			missing := willCreate(dstPath)
			if !opts.DryRun {
				if mkErr := os.MkdirAll(dstPath, info.Mode()); mkErr != nil {
					note(relPath, mkErr)
					// Skip the subtree: returning nil would descend and every
					// copy below would fail into a directory that is not there.
					return filepath.SkipDir
				}
				if missing {
					dirsCreated++
				}
			} else if missing {
				predictedCreated[dstPath] = true
				dirsCreated++
			}
		} else {
			// A FIFO blocks copyFile's open until a writer connects, so a sync
			// over a tree holding one hung (epic 31 T2). A non-regular entry,
			// or a link to one, is listed under skipped and never opened. A
			// link to a directory (reason "") still reaches copyFile, which
			// refuses it as a failure, as before.
			if skip, reason := skipNonRegular(path, info); skip && reason != "" {
				skipped.add(relPath, errors.New(reason))
				return nil
			}
			// A destination hard-linked to its source is the source: copyFile's
			// temp-file rename split the link and the sync counted it as
			// copied. It is refused as copy-file refuses it, and listed under
			// skipped rather than failed (epic 36 T3).
			if reason := sameFileReason(path, dstPath); reason != "" {
				skipped.add(relPath, errors.New(reason))
				return nil
			}
			if !opts.DryRun {
				// copyFile renames over a pipe, socket or device at the
				// destination; it is refused as this entry's failure (epic 43).
				if rErr := refuseNonRegularDest(dstPath); rErr != nil {
					note(relPath, rErr)
					return nil
				}
				// The replacement gate predates this walk, so a source whose type changed
				// can reach the copy with a destination the gate never counted. Recheck
				// after the source is opened. This mitigates the race but is not an atomic
				// guarantee: a destination can still appear before the final rename.
				var recheck func() error
				if !opts.Confirm {
					recheck = func() error {
						_, err := syncDestinationLstat(dstPath)
						if err == nil {
							return fmt.Errorf("destination %s already exists; replacing it requires --confirm", dstPath)
						}
						if !os.IsNotExist(err) {
							return fmt.Errorf("cannot recheck destination %s: %w", dstPath, err)
						}
						return nil
					}
				}
				// copyFile takes (src, dst). This passed (dst, src), so it
				// opened a destination that did not exist yet and failed.
				if cpErr := copyFileWithGuard(path, dstPath, recheck); cpErr != nil {
					note(relPath, cpErr)
					return nil
				}
			} else {
				// The preview opens each source as the copy would, and closes
				// it unread. It never opened one, so a mode-000 file was
				// planned, counted and reported as success while the real run
				// failed it and exited 1 (epic 48 T2).
				srcFile, openErr := openRegularPath(path)
				if openErr != nil {
					note(relPath, openErr)
					return nil
				}
				srcFile.Close()
				if len(planned) < maxPlannedPaths {
					planned = append(planned, relPath)
				}
			}
			filesCopied++
		}
		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("failed to sync directories: %w", err)
	}

	return &SyncResult{
		Source:      normalizedSrc,
		Destination: normalizedDst,
		FilesCopied: filesCopied,
		DirsCreated: dirsCreated,
		Success:     failed == 0,
		Failed:      failed,
		Failures:    failures,
		DryRun:      opts.DryRun,
		Planned:     planned,
		Skipped:     skipped.report(),
	}, nil
}

// syncReplacements counts the source files whose destination already exists,
// with a sample of their relative paths. A sync replaced them, a newer file
// with older content included, with no --confirm (EST-8264). A non-regular
// source entry is skipped by the sync, so it replaces nothing and is not
// counted; nor is a destination that is the source itself (a hard link).
func syncReplacements(src, dst string) (int, []string) {
	n := 0
	var sample []string
	_ = filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		if skip, reason := skipNonRegular(path, info); skip && reason != "" {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return nil
		}
		if sameFileReason(path, filepath.Join(dst, rel)) != "" {
			return nil
		}
		if _, err := os.Lstat(filepath.Join(dst, rel)); err == nil {
			n++
			if len(sample) < 5 {
				sample = append(sample, rel)
			}
		}
		return nil
	})
	return n, sample
}

// sameFileReason is the skip reason for a sync entry whose destination is the
// same file as its source, "" otherwise. It is CheckNotSameFile's test, as
// copy-file applies it, without the paths: the skip entry names the path.
func sameFileReason(src, dst string) string {
	if CheckNotSameFile(src, dst, "copied", true) == nil {
		return ""
	}
	return "same file as the destination (a hard link); nothing was copied"
}

// ListAllowedDirectoriesResult represents the allowed directories
type ListAllowedDirectoriesResult struct {
	AllowedDirectories []string `json:"allowed_directories"`
}

// ListAllowedDirectories returns the list of allowed directories
func ListAllowedDirectories(allowedDirs []string) *ListAllowedDirectoriesResult {
	return &ListAllowedDirectoriesResult{
		AllowedDirectories: allowedDirs,
	}
}
