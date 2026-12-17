package core

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// FileSearchResult represents a found file
type FileSearchResult struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	IsDir   bool   `json:"is_dir"`
	ModTime string `json:"mod_time"`
}

// SearchFilesOptions contains input parameters for SearchFiles
type SearchFilesOptions struct {
	Path        string
	Pattern     string
	Recursive   bool
	ShowHidden  bool
	MaxResults  int
	AllowedDirs []string
}

// SearchFilesResult represents the result of a file search
type SearchFilesResult struct {
	Pattern string             `json:"pattern"`
	Path    string             `json:"path"`
	Matches []FileSearchResult `json:"matches"`
	// Total counts every match, including those past MaxResults that were
	// counted but not stored. Shown and Truncated are set only when the cap
	// cut results, so an uncut search carries no marker.
	Total     int  `json:"total"`
	Shown     int  `json:"shown,omitempty"`
	Truncated bool `json:"truncated,omitempty"`
	// Skipped lists the directories the walk could not read. It is nil when
	// nothing was skipped, so a clean search carries no marker.
	Skipped *SkipReport `json:"skipped,omitempty"`
}

// SkipReport is what a walk could not read. A walk error and an unopenable
// file were each dropped with no trace, so a search over a tree it could not
// fully read answered as if it had (epic 14 T2). Count is exact; Paths is a
// sample of at most maxPlannedPaths "path: reason" lines, as failures is.
type SkipReport struct {
	Count int      `json:"count"`
	Paths []string `json:"paths"`
}

func (s *SkipReport) add(path string, err error) {
	s.Count++
	if len(s.Paths) < maxPlannedPaths {
		s.Paths = append(s.Paths, path+": "+skipReason(err))
	}
}

// report is s when anything was skipped and nil otherwise.
func (s *SkipReport) report() *SkipReport {
	if s.Count == 0 {
		return nil
	}
	return s
}

// skipReason drops the path a *PathError repeats, so an entry reads
// "dir: open: permission denied", not "dir: open dir: permission denied".
func skipReason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Op + ": " + pe.Err.Error()
	}
	return err.Error()
}

// searchCap resolves MaxResults for both searches: 0 keeps the default cap of
// 1000, a negative value means no limit (the sentinel --max-size uses), and
// anything else is the caller's cap. No limit is MaxInt rather than a special
// case so the cap comparisons below and searchInFile's keep budget stay plain
// arithmetic. A negative cap used to store nothing and report matches[0] with
// truncated: true — success with an empty list (epic 14 T1).
func searchCap(maxResults int) int {
	if maxResults == 0 {
		return 1000
	}
	if maxResults < 0 {
		return math.MaxInt
	}
	return maxResults
}

// SearchFiles searches for files by name pattern
func SearchFiles(opts SearchFilesOptions) (*SearchFilesResult, error) {
	if opts.Path == "" {
		return nil, usageErrorf("path is required")
	}
	if opts.Pattern == "" {
		return nil, usageErrorf("pattern is required")
	}

	// Normalize and validate path
	normalizedPath, err := NormalizePath(opts.Path)
	if err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	if err := ValidatePath(normalizedPath, opts.AllowedDirs); err != nil {
		return nil, err
	}

	// NormalizePath only expands ~, cleans and absolutizes; ValidatePath answers
	// "is this inside the sandbox", not "is this there". Without this, a missing
	// path walked nothing and returned a clean zero — and "I found nothing" and
	// "that directory does not exist" are answers an agent must tell apart.
	if info, statErr := os.Stat(normalizedPath); statErr != nil {
		return nil, fmt.Errorf("search path is not readable: %w", statErr)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("search path is not a directory: %s", normalizedPath)
	}

	maxResults := searchCap(opts.MaxResults)

	// Empty, not nil: no match renders as matches[0]: / [], not null.
	matches := []FileSearchResult{}
	total := 0
	var skipped SkipReport

	walkFn := func(filePath string, info os.FileInfo, err error) error {
		if err != nil {
			// Walk passes the error for an entry it could not lstat or a
			// directory it could not list, then carries on past it.
			skipped.add(filePath, err)
			return nil
		}

		name := info.Name()

		// Skip hidden unless requested
		if !opts.ShowHidden && strings.HasPrefix(name, ".") {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		// Skip directories in non-recursive mode
		if !opts.Recursive && info.IsDir() && filePath != normalizedPath {
			return filepath.SkipDir
		}

		// Match pattern against filename
		matched, _ := filepath.Match(opts.Pattern, name)
		if !matched {
			return nil
		}

		// The cap limits what is stored, not what is counted: stopping here
		// once reported the cap itself as the total (epic 10 T4).
		total++
		if len(matches) >= maxResults {
			return nil
		}

		matches = append(matches, FileSearchResult{
			Path:    filePath,
			Name:    name,
			Size:    info.Size(),
			IsDir:   info.IsDir(),
			ModTime: info.ModTime().Format("2006-01-02T15:04:05Z07:00"),
		})

		return nil
	}

	if err := filepath.Walk(normalizedPath, walkFn); err != nil {
		return nil, fmt.Errorf("failed to search files: %w", err)
	}

	result := &SearchFilesResult{
		Pattern: opts.Pattern,
		Path:    normalizedPath,
		Matches: matches,
		Total:   total,
		Skipped: skipped.report(),
	}
	if total > len(matches) {
		result.Shown = len(matches)
		result.Truncated = true
	}
	return result, nil
}

// CodeMatch represents a single code match
type CodeMatch struct {
	File    string   `json:"file"`
	Line    int      `json:"line"`
	Content string   `json:"content"`
	Context []string `json:"context,omitempty"`
}

// SearchCodeOptions contains input parameters for SearchCode
type SearchCodeOptions struct {
	Path            string
	Pattern         string
	CaseInsensitive bool
	Regex           bool
	ContextLines    int
	FileTypes       []string
	MaxResults      int
	ShowHidden      bool
	AllowedDirs     []string
}

// SearchCodeResult represents the result of a code search
type SearchCodeResult struct {
	Pattern string      `json:"pattern"`
	Path    string      `json:"path"`
	Matches []CodeMatch `json:"matches"`
	// TotalFiles and TotalMatches count everything that matched, including
	// matches past MaxResults that were counted but not stored. Shown and
	// Truncated are set only when the cap cut results.
	TotalFiles   int  `json:"total_files"`
	TotalMatches int  `json:"total_matches"`
	Shown        int  `json:"shown,omitempty"`
	Truncated    bool `json:"truncated,omitempty"`
	// ContentTruncated reports that a stored match line was cut to keep the
	// stored Content and context within maxMatchContentBytes (epic 19 T3). It
	// is distinct from Truncated, which reports the match-count cap: here
	// total_matches stays exact, but a line is never presented as whole.
	ContentTruncated bool `json:"content_truncated,omitempty"`
	// Skipped lists the files and directories the search could not read; nil
	// when it read everything.
	Skipped *SkipReport `json:"skipped,omitempty"`
}

// SearchCode searches for patterns in file contents
func SearchCode(opts SearchCodeOptions) (*SearchCodeResult, error) {
	if opts.Path == "" {
		return nil, usageErrorf("path is required")
	}
	if opts.Pattern == "" {
		return nil, usageErrorf("pattern is required")
	}
	// A negative context returned matches with no context and no note, as if
	// unset (epic 34 T1). 0 keeps its meaning, no context.
	if err := refuseNegative("--context", int64(opts.ContextLines)); err != nil {
		return nil, err
	}

	// Normalize and validate path
	normalizedPath, err := NormalizePath(opts.Path)
	if err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	if err := ValidatePath(normalizedPath, opts.AllowedDirs); err != nil {
		return nil, err
	}

	// NormalizePath only expands ~, cleans and absolutizes; ValidatePath answers
	// "is this inside the sandbox", not "is this there". Without this, a missing
	// path walked nothing and returned a clean zero — and "I found nothing" and
	// "that directory does not exist" are answers an agent must tell apart.
	if info, statErr := os.Stat(normalizedPath); statErr != nil {
		return nil, fmt.Errorf("search path is not readable: %w", statErr)
	} else if !info.IsDir() {
		return nil, fmt.Errorf("search path is not a directory: %s", normalizedPath)
	}

	maxResults := searchCap(opts.MaxResults)

	// Prepare search pattern
	var searchFn func(line string) bool

	if opts.Regex {
		flags := ""
		if opts.CaseInsensitive {
			flags = "(?i)"
		}
		re, err := regexp.Compile(flags + opts.Pattern)
		if err != nil {
			return nil, fmt.Errorf("invalid regex pattern: %w", err)
		}
		searchFn = func(line string) bool {
			return re.MatchString(line)
		}
	} else {
		searchPattern := opts.Pattern
		if opts.CaseInsensitive {
			searchPattern = strings.ToLower(opts.Pattern)
			searchFn = func(line string) bool {
				return strings.Contains(strings.ToLower(line), searchPattern)
			}
		} else {
			searchFn = func(line string) bool {
				return strings.Contains(line, opts.Pattern)
			}
		}
	}

	// Empty, not nil: no match renders as matches[0]: / [], not null.
	matches := []CodeMatch{}
	totalMatches, totalFiles := 0, 0
	mem := &matchMemory{}
	var skipped SkipReport

	walkFn := func(filePath string, info os.FileInfo, err error) error {
		if err != nil {
			skipped.add(filePath, err)
			return nil
		}
		if info.IsDir() {
			return nil
		}

		name := info.Name()

		// Skip hidden unless requested
		if !opts.ShowHidden && strings.HasPrefix(name, ".") {
			return nil
		}

		// Check file type filter
		if len(opts.FileTypes) > 0 {
			ext := filepath.Ext(name)
			matched := false
			for _, ft := range opts.FileTypes {
				if ext == ft || "."+ext == ft || ext == "."+ft {
					matched = true
					break
				}
			}
			if !matched {
				return nil
			}
		}

		// Resolve symlinks and skip anything that is not a regular file. A FIFO
		// blocks os.Open until a writer connects, so opening one hangs a search
		// over a tree that holds it (epic 19 T2); it is listed, not dropped. A
		// directory symlink keeps the walk's silent policy.
		if skip, reason := skipNonRegular(filePath, info); skip {
			if reason != "" {
				skipped.add(filePath, errors.New(reason))
			}
			return nil
		}

		// A link whose target is outside the allowed directories is listed and
		// not read, with search-and-replace's reason: the root passing the
		// check says nothing about where a link below it leads (epic 46 T1).
		// The resolved target is what is read, so retargeting the link after
		// the check cannot move the read past it.
		target := filePath
		if info.Mode()&os.ModeSymlink != 0 {
			target, _, err = resolveEditTarget(filePath, filePath, opts.AllowedDirs)
			if err != nil {
				skipped.add(filePath, errors.New(strings.TrimPrefix(skipReason(err), fmt.Sprintf("symlink %q ", filePath))))
				return nil
			}
		}

		// Skip binary files (simple heuristic)
		binary, err := isBinaryFileAt(filePath, target)
		if err != nil {
			skipped.add(filePath, err)
			return nil
		}
		if binary {
			return nil
		}

		// Search in file. The cap limits what is stored, not what is counted:
		// stopping at it once reported the cap itself as total_matches (epic
		// 10 T4), so files past it are still read, only to count.
		// A file searchInFile could not finish still returns the matches it
		// found before the error; they are kept and counted, and the file is
		// listed under skipped for the part it never read.
		fileMatches, count, err := searchInFile(target, searchFn, opts.ContextLines, maxResults-len(matches), mem)
		if err != nil {
			skipped.add(filePath, err)
		}

		for _, m := range fileMatches {
			m.File = filePath
			matches = append(matches, m)
		}
		totalMatches += count
		if count > 0 {
			totalFiles++
		}

		return nil
	}

	if err := filepath.Walk(normalizedPath, walkFn); err != nil {
		return nil, fmt.Errorf("failed to search code: %w", err)
	}

	result := &SearchCodeResult{
		Pattern:          opts.Pattern,
		Path:             normalizedPath,
		Matches:          matches,
		TotalFiles:       totalFiles,
		TotalMatches:     totalMatches,
		ContentTruncated: mem.truncated,
		Skipped:          skipped.report(),
	}
	if totalMatches > len(matches) {
		result.Shown = len(matches)
		result.Truncated = true
	}
	return result, nil
}

// maxSearchLine is the longest line searchInFile reads. The default Scanner
// stopped at 64 KB, so one minified bundle or one-line JSON dump dropped its
// whole file; no cap at all would read a multi-GB single-line file into memory
// (epic 14 T3, board decision 2026-11-26).
const maxSearchLine = 16 << 20

// maxMatchContentBytes bounds the total bytes of stored match Content and
// context a single search keeps in memory. The match-count cap alone does not
// bound memory: up to 1000 stored matches could each carry a 16 MiB line, twice
// with --context — about 16 GB worst case. The byte budget, not the count cap,
// is what stops that (epic 19 T3).
const maxMatchContentBytes = 8 << 20 // 8 MiB

// maxStoredLineBytes is the longest line a match stores whole, in Content or a
// context line. A longer line is cut to this length and marked, so a near-cap
// line is never retained verbatim while a match's own text survives for any
// ordinary line.
const maxStoredLineBytes = 1 << 20 // 1 MiB

// matchTruncationMarker is appended to a stored line that was cut, so a
// shortened line is visibly incomplete rather than silently whole.
const matchTruncationMarker = "…[truncated]"

// matchMemory tracks how many bytes of stored match Content and context a
// search has kept, enforcing the per-line cap and the total byte budget.
type matchMemory struct {
	used      int
	truncated bool
}

// line fits one stored line to the per-line cap. A longer line is cut at a rune
// boundary and marked, so the cut never splits a UTF-8 sequence.
func (m *matchMemory) line(s string) string {
	if len(s) <= maxStoredLineBytes {
		return s
	}
	m.truncated = true
	return cutToBytes(s, maxStoredLineBytes) + matchTruncationMarker
}

// store returns the match to retain, enforcing the total budget. The location
// (File, Line) is always kept so the match is still listed and counted; once
// maxMatchContentBytes is reached, the Content and context bytes are dropped.
func (m *matchMemory) store(match CodeMatch) CodeMatch {
	cost := len(match.Content)
	for _, c := range match.Context {
		cost += len(c)
	}
	if m.used+cost > maxMatchContentBytes {
		m.truncated = true
		// The location is kept so the match is still listed and counted, and
		// the marker stands in for the dropped bytes so the empty line is
		// never mistaken for a match on a genuinely blank line.
		match.Content = matchTruncationMarker
		match.Context = nil
		return match
	}
	m.used += cost
	return match
}

// cutToBytes returns the longest prefix of s of at most n bytes that ends on a
// rune boundary, so slicing it never splits a UTF-8 sequence. Callers guarantee
// len(s) > n: the per-line cap calls it only past the cap, and any shorter
// string is returned whole by m.line before it reaches here.
func cutToBytes(s string, n int) string {
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

var errNotRegularFile = errors.New("not a regular file")

// openRegularFile closes the stat/open race left by skipNonRegular. The open
// itself cannot wait for a FIFO writer, and Stat describes the descriptor that
// will be read even when the path was replaced after the walk checked it.
var openRegularFile = func(path string) (*os.File, error) {
	file, err := openNonBlocking(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, errNotRegularFile
	}
	return file, nil
}

// searchInFile returns at most keep matches and the count of every match in the
// file. Matches past keep are counted but never built, so a search past its cap
// costs a scan, not memory. On a read error, including a line over
// maxSearchLine, it returns the matches found before it along with the error.
func searchInFile(filePath string, matchFn func(string) bool, contextLines int, keep int, mem *matchMemory) ([]CodeMatch, int, error) {
	file, err := openRegularFile(filePath)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()

	var matches []CodeMatch
	count := 0
	scanner := bufio.NewScanner(file)
	// The token limit includes the newline, so +1 lets a line of exactly
	// maxSearchLine bytes through.
	scanner.Buffer(make([]byte, 0, 64<<10), maxSearchLine+1)
	lineNum := 0
	scanErr := func() error {
		err := scanner.Err()
		if errors.Is(err, bufio.ErrTooLong) {
			return fmt.Errorf("line %d is longer than %d MiB; matches before it are counted", lineNum+1, maxSearchLine>>20)
		}
		return err
	}

	// Read all lines only if context is needed for a match that will be kept
	if contextLines > 0 && keep > 0 {
		var lines []string
		for scanner.Scan() {
			lineNum++
			lines = append(lines, scanner.Text())
		}
		err := scanErr()

		for i, line := range lines {
			if !matchFn(line) {
				continue
			}
			count++
			if len(matches) >= keep {
				continue
			}
			start := max(0, i-contextLines)
			end := min(len(lines), i+contextLines+1)
			content := mem.line(line)
			context := make([]string, 0, end-start)
			for j := start; j < end; j++ {
				context = append(context, mem.line(lines[j]))
			}
			matches = append(matches, mem.store(CodeMatch{
				Line:    i + 1,
				Content: content,
				Context: context,
			}))
		}
		if err != nil {
			return matches, count, err
		}
	} else {
		for scanner.Scan() {
			lineNum++
			line := scanner.Text()
			if !matchFn(line) {
				continue
			}
			count++
			if len(matches) < keep {
				matches = append(matches, mem.store(CodeMatch{
					Line:    lineNum,
					Content: mem.line(line),
				}))
			}
		}
		if err := scanErr(); err != nil {
			return matches, count, err
		}
	}

	return matches, count, nil
}

// skipNonRegular reports whether path is not a regular file a search may open,
// after resolving symlinks, and the reason to list it under skipped ("" means
// skip silently). Opening a FIFO blocks os.Open until a writer connects, so a
// search over a tree holding one hung (epic 19 T2); a FIFO, a socket or a
// device is listed as "not a regular file", not dropped. A symlink is resolved
// first: to a regular file it is opened as before, to a directory it keeps the
// walk's silent policy (Walk never follows one, and opening one fails to read,
// so it is not a file the search could not read), and to any other non-regular
// file it is listed. A dangling symlink cannot be resolved, so it is left to
// isBinaryFile, whose open error is the honest reason.
func skipNonRegular(path string, info os.FileInfo) (skip bool, reason string) {
	if info.Mode().IsRegular() {
		return false, ""
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return true, "not a regular file"
	}
	target, err := os.Stat(path)
	if err != nil {
		return false, "" // dangling symlink: isBinaryFile lists its open error
	}
	if target.IsDir() {
		return true, "" // walk's silent policy on a directory symlink
	}
	if target.Mode().IsRegular() {
		return false, ""
	}
	return true, "not a regular file"
}

// isBinaryFile reports whether path looks binary. A file it cannot open or read
// is an error, not binary: assuming binary dropped every unreadable file as if
// it had been looked at (epic 14 T2).
func isBinaryFile(path string) (bool, error) {
	return isBinaryFileAt(path, path)
}

// isBinaryFileAt is isBinaryFile for a link the caller reads through its
// resolved target: the extension list judges name, the path the caller sees,
// and the content is read from path. Judging the target's name dropped a text
// link.txt -> real.exe as binary and searched link.exe (epic 46 T1).
func isBinaryFileAt(name, path string) (bool, error) {
	// Check common binary extensions
	ext := strings.ToLower(filepath.Ext(name))
	binaryExts := map[string]bool{
		".exe": true, ".dll": true, ".so": true, ".dylib": true,
		".bin": true, ".dat": true, ".db": true, ".sqlite": true,
		".zip": true, ".tar": true, ".gz": true, ".bz2": true,
		".png": true, ".jpg": true, ".jpeg": true, ".gif": true,
		".pdf": true, ".doc": true, ".docx": true,
		".mp3": true, ".mp4": true, ".avi": true, ".mov": true,
	}
	if binaryExts[ext] {
		return true, nil
	}

	// The content check is the one the reads use (isBinaryContent), so read and
	// search agree on what binary content is (epic 35 T1).
	head, err := readSniff(path)
	if err != nil {
		return false, err
	}
	// An empty file has nothing to match.
	if len(head) == 0 {
		return true, nil
	}
	return hasBinaryContent(head), nil
}
