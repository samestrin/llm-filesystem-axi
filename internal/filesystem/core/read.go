package core

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// DefaultMaxSize is the default maximum JSON output size in characters (70K)
// This accounts for Claude's ~75K character limit on tool responses
const DefaultMaxSize = 70000

// EstimateJSONStringSize estimates the size of a string after JSON encoding
// JSON escapes: \n, \t, \r, ", \, and control characters
func EstimateJSONStringSize(s string) int {
	size := len(s)
	for _, c := range s {
		switch c {
		case '"', '\\':
			size++ // These become \" or \\
		case '\n', '\t', '\r':
			size++ // These become \n, \t, \r
		default:
			// Control characters (< 0x20) become \uXXXX (6 chars)
			if c < 0x20 {
				size += 5 // Original char counts as 1, \uXXXX is 6, so add 5
			}
		}
	}
	return size
}

// SizeExceededError, TotalSizeExceededError and FileSizeEntry lived here.
//
// Reads truncate rather than refuse (AXI principle 3), so size stopped being an
// error class and the types lost their last caller. They were deleted with the
// behaviour they described rather than left behind as vestigial API.

// ReadFileOptions contains input parameters for ReadFile
type ReadFileOptions struct {
	Path             string
	StartOffset      int
	MaxSize          int
	LineStart        int
	LineCount        int
	AllowedDirs      []string
	SizeCheckMaxSize int64 // Maximum allowed JSON output size (0 = use default, -1 = no limit, >0 = custom)
}

// ReadFileResult represents the result of a file read operation.
//
// Size keeps its original meaning — bytes actually returned — so nothing shifts
// under an existing consumer. TotalSize is the file's real size, and the gap
// between the two is the size hint AXI principle 3 asks for. NextOffset is the
// exact --start-offset that resumes where this read stopped, so the agent does
// no arithmetic. All three are omitempty: their absence means a complete read.
//
// A line window cut by the size budget sets Truncated and TotalSize too, but
// never NextOffset, which is a byte offset: it resumes from the first line not
// returned in full, which Lines counts up to, and Note says how far it got
// (epic 54 T1).
//
// A read that starts at or past the end returns size 0, which on its own reads
// as an empty file. Note says the start was past the end, and TotalSize (byte
// offset) or TotalLines (line start) gives the file's real extent, so the agent
// can tell the two apart and re-aim without another round trip. Both are absent
// on any read that starts inside the file.
//
// Binary marks a file with a NUL in its first 512 bytes. Its bytes are not
// returned, since as a string they come back rewritten as U+FFFD; Content is
// empty, Size is the file's size rather than bytes returned, and Note says how
// to inspect it (epic 35 T2). Absent on every text read.
//
// Lossy marks content holding invalid UTF-8, which Content carries raw but the
// JSON and TOON encoders rewrite as one U+FFFD per invalid byte. Replaced is
// that count, and Note says where the first one is (epic 38 T1). Both are
// absent when the content is valid UTF-8, so such output is unchanged.
type ReadFileResult struct {
	Path       string `json:"path"`
	Content    string `json:"content"`
	Size       int64  `json:"size"`
	Binary     bool   `json:"binary,omitempty"`
	Lossy      bool   `json:"lossy,omitempty"`
	Replaced   int    `json:"replaced,omitempty"`
	Lines      int    `json:"lines,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	TotalSize  int64  `json:"total_size,omitempty"`
	TotalLines int    `json:"total_lines,omitempty"`
	NextOffset int64  `json:"next_offset,omitempty"`
	Note       string `json:"note,omitempty"`
	Error      string `json:"error,omitempty"`
}

// ReadFile reads a file with optional line range or byte offset
func ReadFile(opts ReadFileOptions) (*ReadFileResult, error) {
	if opts.Path == "" {
		return nil, usageErrorf("path is required")
	}
	// A negative window documents no meaning, and was read as unset: line 1,
	// the whole file, or the whole file marked truncated, with nothing said
	// (epic 34 T1). 0 keeps its meaning, unset.
	if err := refuseNegative("--start-offset", int64(opts.StartOffset)); err != nil {
		return nil, err
	}
	if err := refuseNegative("--line-start", int64(opts.LineStart)); err != nil {
		return nil, err
	}
	if err := refuseNegative("--line-count", int64(opts.LineCount)); err != nil {
		return nil, err
	}
	// The line window won and the offset was dropped without a word (epic 55 T2).
	var lineFlags []string
	if opts.LineStart > 0 {
		lineFlags = append(lineFlags, "--line-start")
	}
	if opts.LineCount > 0 {
		lineFlags = append(lineFlags, "--line-count")
	}
	if opts.StartOffset > 0 && len(lineFlags) > 0 {
		return nil, usageErrorf("--start-offset cannot be combined with %s", strings.Join(lineFlags, " and "))
	}

	// Resolve symlinks and normalize path
	path := opts.Path
	resolved, err := ResolveSymlink(path)
	if err == nil {
		path = resolved
	}

	// Validate path against allowed directories
	if err := ValidatePath(path, opts.AllowedDirs); err != nil {
		return nil, err
	}

	// Get file info
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("failed to stat file: %w", err)
	}

	if info.IsDir() {
		return nil, fmt.Errorf("path is a directory, not a file")
	}

	// The verdict is of the file's first 512 bytes whatever window was asked
	// for, so a window into a binary file is reported binary too (epic 35 T2).
	binary, err := isBinaryRegular(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open file: %w", err)
	}
	if binary {
		return &ReadFileResult{
			Path:   path,
			Size:   info.Size(),
			Binary: true,
			Note:   binaryNote(path),
		}, nil
	}

	// Determine max size limit (0 = use default, -1 = no limit, >0 = custom)
	maxSize := opts.SizeCheckMaxSize
	if maxSize == 0 {
		maxSize = DefaultMaxSize
	}
	// maxSize is now: DefaultMaxSize, -1 (no limit), or custom value

	totalSize := info.Size()

	// An over-budget file used to be REFUSED here. AXI principle 3 asks for a
	// truncated read with a size hint instead: a refusal tells an agent nothing
	// about the file, while a prefix plus total_size tells it everything it
	// needs to decide what to do next.
	//
	// Bounding the read itself is load-bearing, not tidiness. Reading a 5GB file
	// whole and then slicing it would exhaust the agent's own process, which is
	// the one thing the old fail-fast pre-check got right. Only the whole-file
	// path needs it — a caller-supplied line range or byte window is bounded
	// already.
	lineRangeRead := opts.LineStart > 0 || opts.LineCount > 0
	byteWindowRead := !lineRangeRead && (opts.StartOffset > 0 || opts.MaxSize > 0)

	// Bytes to read on the byte-oriented paths. An explicit --max-size wins;
	// otherwise the size budget bounds the read. This is what stops the resume
	// command from loading the whole file: --start-offset previously arrived
	// here with no byte limit at all.
	//
	// JSON escaping only ever grows a string, so maxSize BYTES is a safe upper
	// bound on what fits in maxSize CHARS; fitToBudget trims the remainder when
	// escaping pushes it back over.
	byteBudget := opts.MaxSize
	if byteBudget <= 0 && maxSize > 0 {
		byteBudget = int(maxSize)
	}

	var content string
	var lines, scanned int

	switch {
	case lineRangeRead:
		content, lines, scanned, err = readFileByLines(path, opts.LineStart, opts.LineCount)
	case byteWindowRead:
		content, err = readFileByBytes(path, opts.StartOffset, byteBudget)
		lines = strings.Count(content, "\n")
	case maxSize > 0 && totalSize > maxSize:
		content, err = readFileByBytes(path, 0, int(maxSize))
		lines = strings.Count(content, "\n")
	default:
		content, lines, err = readEntireFile(path)
	}

	if err != nil {
		return nil, err
	}

	// Fit to the estimated-JSON budget, which catches escape-heavy content that
	// fits in bytes but not in encoded characters.
	var lineWindowCut bool
	windowLines := lines
	if maxSize > 0 {
		if kept, cut := fitToBudget(content, maxSize); cut {
			lineWindowCut = lineRangeRead
			content = kept
			lines = strings.Count(content, "\n")
		}
	}

	// Truncated means bytes remain past what was returned. Derived from the file
	// rather than from which branch ran, so a resume that stops short is flagged
	// exactly like a first read that does. A line-range read is excluded: its
	// window is the caller's own, and its end is not a byte offset. One the size
	// budget cut short is flagged below.
	truncated := !lineRangeRead &&
		int64(opts.StartOffset)+int64(len(content)) < totalSize

	res := &ReadFileResult{
		Path:    path,
		Content: content,
		Size:    int64(len(content)),
		Lines:   lines,
	}

	if truncated {
		res.Truncated = true
		res.TotalSize = totalSize
		// A byte offset into the file, so it resumes exactly where this read
		// stopped — including when this read was itself a resume.
		res.NextOffset = int64(opts.StartOffset) + int64(len(content))
	}

	// The caller asked for these lines and did not get them all. Lines counts
	// only the complete ones, so a line cut part way is not in it.
	if lineWindowCut {
		res.Truncated = true
		res.TotalSize = totalSize
		res.Note = fmt.Sprintf("the size budget cut the line window: %s of %d came back in full", countOf(lines, "line"), windowLines)
		// The file ended before the request did, so windowLines alone would read
		// as the number asked for (epic 60 T1).
		if opts.LineCount > windowLines {
			res.Note += fmt.Sprintf(" (--line-count asked for %d, the window held %d)", opts.LineCount, windowLines)
		}
		if content != "" && !strings.HasSuffix(content, "\n") {
			res.Note += "; the last line returned was cut part way"
		}
	}

	// A start past the end is still a successful read — the remainder really is
	// empty — but size 0 alone is what an empty file prints. Say so, and give
	// the extent in the unit the caller asked in. An offset equal to the size
	// is the same case: no bytes remain.
	switch {
	case byteWindowRead && opts.StartOffset > 0 && int64(opts.StartOffset) >= totalSize:
		res.TotalSize = totalSize
		res.Note = fmt.Sprintf("offset %d is past the end: the file is %s", opts.StartOffset, countOf(int(totalSize), "byte"))
	case lineRangeRead && opts.LineStart > scanned:
		// scanned is the full line count here: the scan only stops early once
		// it has returned a line, and it returned none. The count is in the
		// note as well because total_lines is omitted when it is 0.
		res.TotalLines = scanned
		res.Note = fmt.Sprintf("line %d is past the end: the file has %s", opts.LineStart, countOf(scanned, "line"))
	}

	// Counted on the content actually returned, after every cut above, so a
	// window that leaves the bad bytes out is not marked (epic 38 T1). A
	// past-the-end read returns nothing, so the only note already here is that
	// of a cut line window, and both are kept.
	if n, first := invalidUTF8(content); n > 0 {
		res.Lossy = true
		res.Replaced = n
		var where string
		var cuts []string
		if lineRangeRead {
			// The line scanner tracks no byte offsets; its locator is the line.
			where = fmt.Sprintf("on line %d", max(opts.LineStart, 1)+strings.Count(content[:first], "\n"))
		} else {
			start := int64(opts.StartOffset)
			where = fmt.Sprintf("at byte offset %d", start+int64(first))
			cuts = windowCuts(path, start, content)
		}
		note := lossyNote(n, where, cuts)
		if res.Note != "" {
			note = res.Note + "; " + note
		}
		res.Note = note
	}

	return res, nil
}

// invalidUTF8 counts the bytes of s that the JSON and TOON encoders replace
// with U+FFFD, and returns the index of the first, or -1. It decodes as
// encoding/json does, so a lone byte of a truncated sequence counts once each
// and a literal U+FFFD in the file, which is valid UTF-8, counts not at all.
func invalidUTF8(s string) (count, first int) {
	first = -1
	if utf8.ValidString(s) {
		return 0, first
	}
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			if first < 0 {
				first = i
			}
			count++
		}
		i += size
	}
	return count, first
}

// windowCuts says where a byte window of path, starting at start and holding
// content, cut through a character that is valid in the file: at its start,
// its end, both, or neither. Those bytes are invalid only because of where the
// window stopped, and the note says so; the window itself is not moved, so
// next_offset still resumes on the next byte.
//
// A file that cannot be reopened here yields no cuts. The bytes are still
// counted and reported lossy; only the reason is lost.
func windowCuts(path string, start int64, content string) []string {
	file, err := openRegularPath(path)
	if err != nil {
		return nil
	}
	defer file.Close()

	// The file's bytes either side of the window, so a character that spans
	// an edge is decoded whole. A window can lie wholly inside one character,
	// so the character found at the start may cross the end as well.
	end := start + int64(len(content))
	pre := make([]byte, min(start, utf8.UTFMax-1))
	if n, _ := file.ReadAt(pre, start-int64(len(pre))); n < len(pre) {
		pre = pre[len(pre)-n:]
	}
	post := make([]byte, utf8.UTFMax-1)
	n, _ := file.ReadAt(post, end)
	post = post[:n]

	var startCut, endCut bool
	// The window starts on a continuation byte: look back for the lead byte of
	// a character that covers it.
	if len(pre) > 0 && content != "" && !utf8.RuneStart(content[0]) {
		for j := 1; j <= len(pre); j++ {
			if utf8.RuneStart(pre[len(pre)-j]) {
				size := validRuneLen(string(pre[len(pre)-j:]) + content + string(post))
				startCut = size > j
				endCut = size > j+len(content)
				break
			}
		}
	}
	// The window ends on an incomplete character: walk back over continuation
	// bytes to its lead and look ahead for the bytes that complete it. Nothing
	// ahead means the file itself ends there. A lead found only before the
	// window was the start check's to judge.
	if !endCut {
		for j := 1; j <= min(len(content), utf8.UTFMax-1); j++ {
			tail := content[len(content)-j:]
			if !utf8.RuneStart(tail[0]) {
				continue
			}
			if !utf8.FullRuneInString(tail) {
				endCut = validRuneLen(tail+string(post)) > j
			}
			break
		}
	}

	var cuts []string
	if startCut {
		cuts = append(cuts, fmt.Sprintf("its start, byte offset %d", start))
	}
	if endCut {
		cuts = append(cuts, fmt.Sprintf("its end, byte offset %d", end))
	}
	return cuts
}

// validRuneLen is the length of the valid character at the start of s, or 0.
func validRuneLen(s string) int {
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && size <= 1 {
		return 0
	}
	return size
}

// lossyNote says that the returned content held invalid UTF-8, how many bytes
// the structured output replaced, where the first is, and any place the window
// cut inside a character. Text output prints the raw bytes, so it names that
// as the way to see them.
func lossyNote(replaced int, where string, cuts []string) string {
	note := fmt.Sprintf("invalid UTF-8: %s replaced with U+FFFD, the first %s", countOf(replaced, "byte"), where)
	for _, c := range cuts {
		note += "; the window cut inside a character at " + c
	}
	return note + "; --format text returns the raw bytes"
}

// firstLossyLine is the lowest file line number among extract-lines' output
// lines holding invalid UTF-8, read from the "N: " prefix each one carries.
func firstLossyLine(content string) int {
	first := 0
	for _, line := range strings.Split(content, "\n") {
		if utf8.ValidString(line) {
			continue
		}
		num, _, ok := strings.Cut(line, ": ")
		if n, err := strconv.Atoi(num); ok && err == nil && (first == 0 || n < first) {
			first = n
		}
	}
	return first
}

// countOf renders n with its noun, so a one-line file is not "1 lines".
func countOf(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// fitToBudget returns the largest prefix of s whose estimated JSON size is
// within maxSize, and whether anything was dropped.
//
// The budget is measured in EstimateJSONStringSize units but spent on output
// that may be TOON, which escapes less than JSON. The estimate is therefore
// conservative — it can return slightly less than would have fit, never more.
// That is the safe direction: overshooting the limit is what breaks a consumer.
//
// The cut prefers a line boundary, so NextOffset lands at the start of a line
// and the advertised --start-offset resume reads cleanly — but only while the
// boundary costs a small fraction of the budget. Falling back to a rune
// boundary keeps a minified or single-line file from being cut mid-character,
// and keeps a newline near the start of the prefix from shrinking the preview
// to almost nothing.
func fitToBudget(s string, maxSize int64) (string, bool) {
	if maxSize <= 0 || int64(EstimateJSONStringSize(s)) <= maxSize {
		return s, false
	}

	// Shrink by the ratio of budget to estimated cost. Escaping never costs less
	// than one byte per byte, so this converges in a pass or two rather than
	// walking backwards a byte at a time.
	kept := s
	for len(kept) > 0 && int64(EstimateJSONStringSize(kept)) > maxSize {
		est := int64(EstimateJSONStringSize(kept))
		n := int(int64(len(kept)) * maxSize / est)
		if n >= len(kept) {
			n = len(kept) - 1
		}
		if n < 0 {
			n = 0
		}
		kept = kept[:n]
	}

	if i := strings.LastIndexByte(kept, '\n'); i >= 0 {
		lineCut := kept[:i+1]
		// A boundary is only preferable while it is a small loss. The LAST
		// newline in the prefix can sit near its start — a file of "a\n" plus
		// 200,000 characters cut to a 70,000 budget returned 2 bytes: correct,
		// resumable, and 35,000x short. When the line cut would discard more
		// than about half the budget, the rune cut is the better preview; the
		// boundary preference is not worth a near-empty answer.
		if int64(EstimateJSONStringSize(lineCut))*2 >= maxSize {
			return lineCut, true
		}
		// Fall through to the rune cut on the full shrunken prefix.
	}

	// No line boundary worth taking: back off to a whole rune, but by at most
	// UTFMax-1 bytes. A rune is never longer than that, so needing more means
	// the content simply is not UTF-8.
	//
	// Unbounded, this consumed the ENTIRE prefix of a binary file: every byte of
	// invalid UTF-8 decodes as RuneError with size 1, so the loop stripped until
	// nothing was left. ReadFile then answered with empty content, truncated
	// true, and a next_offset equal to the offset it was given — a resume that
	// cannot advance, which an agent following the help block repeats forever
	// while every iteration exits 0.
	byteCut := kept
	for i := 0; i < utf8.UTFMax-1 && len(kept) > 0; i++ {
		r, size := utf8.DecodeLastRuneInString(kept)
		if r != utf8.RuneError || size > 1 {
			return kept, true
		}
		kept = kept[:len(kept)-1]
	}

	if kept == "" {
		// Not UTF-8 at all. The byte cut is the honest answer: a prefix that
		// advances beats a correct-looking nothing.
		return byteCut, true
	}
	return kept, true
}

// openRegularPath is openRegularFile with the path in its refusal. A FIFO or
// device opened with a blocking open waits for a writer forever, so every read
// open in these commands goes through it.
//
// A socket fails inside the open itself (ENXIO) rather than at the stat, so a
// failed open is checked against the path: one that exists but is not a
// regular file gets the same refusal, and any other failure keeps its error.
func openRegularPath(path string) (*os.File, error) {
	file, err := openRegularFile(path)
	if err != nil && !errors.Is(err, errNotRegularFile) {
		if info, serr := os.Stat(path); serr == nil && !info.Mode().IsRegular() && !info.IsDir() {
			err = errNotRegularFile
		}
	}
	if errors.Is(err, errNotRegularFile) {
		return nil, fmt.Errorf("%w: %s", errNotRegularFile, path)
	}
	return file, err
}

// binarySniffSize is how much of a file the binary content check looks at.
const binarySniffSize = 512

// readSniff returns up to the first binarySniffSize bytes of path. A file it
// cannot open or read is an error, never a verdict (epic 14 T2).
func readSniff(path string) ([]byte, error) {
	file, err := openRegularFile(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return readHead(file)
}

// readHead returns up to binarySniffSize bytes from r.
func readHead(r io.Reader) ([]byte, error) {
	buf := make([]byte, binarySniffSize)
	n, err := io.ReadFull(r, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, err
	}
	return buf[:n], nil
}

// isBinaryRegular is isBinaryContent for the reads: opened through
// openRegularPath, so a FIFO or socket is refused with its path named, as the
// read itself would refuse it.
func isBinaryRegular(path string) (bool, error) {
	file, err := openRegularPath(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	head, err := readHead(file)
	if err != nil {
		return false, err
	}
	return hasBinaryContent(head), nil
}

// binaryNote is what read-file and extract-lines say in place of a binary
// file's content: that it is binary, and how to look at it instead.
func binaryNote(path string) string {
	return "binary file: content not returned. Inspect it with a hex dump: xxd " + shellQuote(path) + " | head"
}

// shellQuote single-quotes a path the shell would otherwise split or expand,
// such as one with a space in it, and leaves any other path as it is. It is
// commands.shellQuote, copied because core cannot import commands (epic 42 T2).
func shellQuote(s string) string {
	unsafe := strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-+:,@%=", r))
	})
	if s != "" && unsafe < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// isBinaryContent reports whether path holds binary content: a NUL in its first
// 512 bytes. An empty file is text. Invalid UTF-8 with no NUL is text here too
// (epic 35, debt row ddbc5700b8b9b72a). The reads use this check alone; the
// searches add their extension list and empty-file rule in isBinaryFile, so the
// two agree on content (epic 35 T1).
func isBinaryContent(path string) (bool, error) {
	head, err := readSniff(path)
	if err != nil {
		return false, err
	}
	return hasBinaryContent(head), nil
}

// hasBinaryContent is the content check itself, shared by isBinaryContent and
// isBinaryFile: a NUL anywhere in head.
func hasBinaryContent(head []byte) bool {
	return bytes.IndexByte(head, 0) >= 0
}

func readEntireFile(path string) (string, int, error) {
	file, err := openRegularPath(path)
	if err != nil {
		return "", 0, fmt.Errorf("failed to read file: %w", err)
	}
	defer file.Close()
	content, err := io.ReadAll(file)
	if err != nil {
		return "", 0, fmt.Errorf("failed to read file: %w", err)
	}
	lines := strings.Count(string(content), "\n")
	return string(content), lines, nil
}

// readFileByLines returns the requested lines, how many were returned, and how
// many lines the scan read before it stopped. When no line was returned the scan
// ran to the end, so the last count is the file's line count.
func readFileByLines(path string, startLine, lineCount int) (string, int, int, error) {
	file, err := openRegularPath(path)
	if err != nil {
		return "", 0, 0, fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	var result strings.Builder
	scanner := bufio.NewScanner(file)
	currentLine := 0
	linesRead := 0

	// Handle 1-indexed line numbers
	if startLine < 1 {
		startLine = 1
	}

	for scanner.Scan() {
		currentLine++
		if currentLine >= startLine {
			if lineCount > 0 && linesRead >= lineCount {
				break
			}
			result.WriteString(scanner.Text())
			result.WriteString("\n")
			linesRead++
		}
	}

	if err := scanner.Err(); err != nil {
		return "", 0, 0, fmt.Errorf("error reading file: %w", err)
	}

	return result.String(), linesRead, currentLine, nil
}

// readFileByBytes returns up to maxSize bytes starting at startOffset, or
// everything from startOffset when maxSize is not positive.
//
// It seeks and streams. The previous version did two things that made the
// advertised resume command dangerous: with no maxSize it called os.ReadFile on
// the WHOLE file and then sliced, so `--start-offset N` on a 300MB file peaked
// at 609MB of RSS — on a 1GB file, over 2GB. And with a maxSize it took a single
// file.Read, which is permitted to return fewer bytes than asked for, so a short
// read silently truncated more than the budget required.
func readFileByBytes(path string, startOffset, maxSize int) (string, error) {
	file, err := openRegularPath(path)
	if err != nil {
		return "", fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	if startOffset > 0 {
		if _, err := file.Seek(int64(startOffset), io.SeekStart); err != nil {
			return "", fmt.Errorf("failed to seek: %w", err)
		}
	}

	var r io.Reader = file
	if maxSize > 0 {
		r = io.LimitReader(file, int64(maxSize))
	}

	buffer, err := io.ReadAll(r)
	if err != nil {
		return "", fmt.Errorf("failed to read: %w", err)
	}
	return string(buffer), nil
}

// ReadMultipleFilesOptions contains input parameters for ReadMultipleFiles
type ReadMultipleFilesOptions struct {
	Paths                 []string
	AllowedDirs           []string
	SizeCheckMaxTotalSize int64 // Maximum allowed total JSON output size (0 = use default, -1 = no limit, >0 = custom)
}

// ReadMultipleFilesResult represents results from reading multiple files.
//
// Truncated means at least one file was cut or not read at all. TotalSize is
// the combined on-disk size of the requested files that EXIST — not of
// everything requested: a path that cannot be stat'd (missing, or not
// permitted) adds nothing to it and is counted in Failed instead. A file that
// stats but then fails to read still adds its on-disk size, and is also counted
// in Failed, so compare against Failed before treating it as
// the size of the whole request (debt c30b86bc). Both are omitempty, so their
// absence means every requested file came back whole.
// Skipped counts files that were named but never opened because the budget was
// already spent. They are neither a success nor a failure, and without a counter
// of their own success+failed summed to less than the number of files — so a
// caller checking failed == 0 concluded everything had been read.
// Lossy counts entries whose returned content the encoders rewrite, each marked
// as read-file marks it. Such an entry is still a success: it was read, and
// only its encoding changed (epic 38 T2). Absent when there are none.
type ReadMultipleFilesResult struct {
	Files     []ReadFileResult `json:"files"`
	Success   int              `json:"success"`
	Failed    int              `json:"failed"`
	Skipped   int              `json:"skipped,omitempty"`
	Lossy     int              `json:"lossy,omitempty"`
	Truncated bool             `json:"truncated,omitempty"`
	TotalSize int64            `json:"total_size,omitempty"`
}

// ReadMultipleFiles reads multiple files concurrently
func ReadMultipleFiles(opts ReadMultipleFilesOptions) (*ReadMultipleFilesResult, error) {
	if len(opts.Paths) == 0 {
		return nil, usageErrorf("paths is required")
	}

	// Determine max total size (0 = use default, -1 = no limit, >0 = custom)
	maxTotalSize := opts.SizeCheckMaxTotalSize
	if maxTotalSize == 0 {
		maxTotalSize = DefaultMaxSize
	}
	// maxTotalSize is now: DefaultMaxSize, -1 (no limit), or custom value

	// Resolve once, so the budget pass and the read pass agree on paths.
	paths := make([]string, len(opts.Paths))
	for i, p := range opts.Paths {
		if resolved, rerr := ResolveSymlink(p); rerr == nil && resolved != "" {
			paths[i] = resolved
			continue
		}
		paths[i] = p
	}

	// GREEDY budget allocation, replacing a refusal.
	//
	// Walking in order and giving each file everything it needs keeps the files
	// the caller asked for FIRST whole, which is far more useful than N evenly
	// shrunken fragments. A file past the budget is never opened at all, so this
	// is also faster than the old read-everything-then-refuse.
	//
	// budget: -1 means no limit, 0 means do not read, >0 is a character budget.
	// It is never passed as 0 to ReadFile, where 0 would mean "use the default".
	budgets := make([]int64, len(paths))
	sizes := make([]int64, len(paths))
	remaining := maxTotalSize
	var totalOnDisk int64

	for i, p := range paths {
		info, serr := os.Stat(p)
		if serr != nil || !info.Mode().IsRegular() {
			// Not a readable file. Let the read pass report why, rather than
			// guessing at a diagnosis from here. A FIFO or socket comes here
			// too, so a spent budget cannot mark it skipped unopened.
			budgets[i] = -1
			continue
		}
		sizes[i] = info.Size()
		totalOnDisk += info.Size()

		if maxTotalSize < 0 {
			budgets[i] = -1
			continue
		}
		// A binary file returns no content, so it costs nothing (epic 35 T3).
		// Charged its size, it starved the files after it of budget it never
		// used; past the budget, it was skipped and called truncated, though
		// re-reading it returns nothing more. Its budget is still bounded, never
		// 0 (skip) or -1 (unlimited), so a file rewritten as text between this
		// check and the read cannot be read whole. A failed check is left to the
		// read pass, which reports why.
		if binary, berr := isBinaryRegular(p); berr == nil && binary {
			budgets[i] = max(remaining, 1)
			continue
		}
		if remaining <= 0 {
			budgets[i] = 0
			continue
		}

		budgets[i] = remaining
		if info.Size() < remaining {
			remaining -= info.Size()
		} else {
			remaining = 0
		}
	}

	results := make([]ReadFileResult, len(paths))
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	failed := 0
	skipped := 0

	for i, p := range paths {
		if budgets[i] == 0 {
			skipped++
			// Named and sized, but deliberately not read. Neither a success nor
			// a failure: it was never attempted, and truncated says so. The size
			// comes from the budget pass rather than a second stat of a file
			// this branch has already decided not to open.
			results[i] = ReadFileResult{Path: p, Truncated: true, TotalSize: sizes[i]}
			continue
		}

		wg.Add(1)
		go func(idx int, filePath string, budget int64) {
			defer wg.Done()

			// ReadFile already validates, truncates and reports total_size and
			// next_offset per file, so every guarantee AC8 makes for one file
			// holds for each file here without a second implementation.
			r, rerr := ReadFile(ReadFileOptions{
				Path:             filePath,
				AllowedDirs:      opts.AllowedDirs,
				SizeCheckMaxSize: budget,
			})

			mu.Lock()
			defer mu.Unlock()

			if rerr != nil {
				results[idx] = ReadFileResult{Path: filePath, Error: rerr.Error()}
				failed++
				return
			}
			results[idx] = *r
			success++
		}(i, p, budgets[i])
	}

	wg.Wait()

	// Enforce the budget in ENCODED characters, which is the unit it is
	// expressed in.
	//
	// The upfront allocation charges raw bytes, because a stat is all it has to
	// go on. Escape-heavy content costs several times its size once encoded — a
	// control byte is one raw byte and six encoded characters — so eight small
	// files overran the cap more than threefold while the last two got nothing.
	// This pass spends the real cost in request order, so the files asked for
	// first still win.
	if maxTotalSize > 0 {
		var spent int64
		for i := range results {
			if results[i].Error != "" {
				continue
			}

			cost := int64(EstimateJSONStringSize(results[i].Content))
			if spent+cost <= maxTotalSize {
				spent += cost
				continue
			}

			originalSize := results[i].Size
			left := maxTotalSize - spent
			kept := ""
			if left > 0 {
				kept, _ = fitToBudget(results[i].Content, left)
			}

			if len(kept) < len(results[i].Content) {
				if results[i].TotalSize == 0 {
					results[i].TotalSize = originalSize
				}
				results[i].Content = kept
				results[i].Size = int64(len(kept))
				results[i].Lines = strings.Count(kept, "\n")
				results[i].NextOffset = int64(len(kept))
				results[i].Truncated = true

				// ReadFile marked the content before this cut, so the marking
				// can name bytes no longer returned (epic 38 T2). Recount on
				// what was kept. The read started at 0 and the lossy note is
				// the only one such a read carries, so it is safe to clear.
				results[i].Lossy, results[i].Replaced, results[i].Note = false, 0, ""
				if n, first := invalidUTF8(kept); n > 0 {
					results[i].Lossy = true
					results[i].Replaced = n
					results[i].Note = lossyNote(n, fmt.Sprintf("at byte offset %d", first), windowCuts(results[i].Path, 0, kept))
				}
			}
			spent = maxTotalSize
		}
	}

	// Computed after the goroutines join, so it needs no lock of its own.
	// Counted after the budget pass, so an entry whose bad bytes were cut away
	// is not counted.
	truncated := false
	lossy := 0
	for _, r := range results {
		if r.Truncated {
			truncated = true
		}
		if r.Lossy {
			lossy++
		}
	}

	out := &ReadMultipleFilesResult{
		Files:   results,
		Success: success,
		Failed:  failed,
		Skipped: skipped,
		Lossy:   lossy,
	}
	if truncated {
		out.Truncated = true
		out.TotalSize = totalOnDisk
	}
	return out, nil
}

// ExtractLinesOptions contains input parameters for ExtractLines
type ExtractLinesOptions struct {
	Path         string
	LineNumbers  []int
	StartLine    int
	EndLine      int
	StartSet     bool // --start was given, which a StartLine of 0 does not show
	EndSet       bool // --end was given, which an EndLine of 0 does not show
	Pattern      string
	ContextLines int
	AllowedDirs  []string
}

// ExtractLinesResult represents the result of extracting lines.
//
// Note is omitempty, and present only when the result needs saying in words —
// the same field ReadFileResult carries for a read past the end.
//
// TotalLines is the file's line count, set only when the request ran past the
// last line or a pattern matched no line: with Note when nothing came back,
// alone when a range was clipped. Both are absent whenever every requested line
// exists, and for a pattern that matched. The note for a pattern says no line
// matched, not that a line is past the end (epic 53 T1).
//
// Binary, Size and Note mark a binary file, whose lines are not returned, as
// ReadFileResult does (epic 35 T2). Size is set only then.
//
// Lossy, Replaced and Note mark invalid UTF-8 in the returned lines, as
// ReadFileResult does, with the file line number of the first (epic 38 T1).
type ExtractLinesResult struct {
	Path       string `json:"path"`
	Content    string `json:"content"`
	Lines      int    `json:"lines"`
	Size       int64  `json:"size,omitempty"`
	Binary     bool   `json:"binary,omitempty"`
	Lossy      bool   `json:"lossy,omitempty"`
	Replaced   int    `json:"replaced,omitempty"`
	TotalLines int    `json:"total_lines,omitempty"`
	Note       string `json:"note,omitempty"`
}

// ExtractLines extracts specific lines from a file
func ExtractLines(opts ExtractLinesOptions) (*ExtractLinesResult, error) {
	if opts.Path == "" {
		return nil, usageErrorf("path is required")
	}
	// A negative line number or context was read as unset: --lines -1,2
	// returned line 2 alone, --start -1 --end 2 exited 0 with nothing, and
	// --context -1 a bare match marker (epic 34 T1). Refused before the
	// pairing checks below, so --end -2 is named as negative rather than as
	// missing.
	for _, n := range opts.LineNumbers {
		if err := refuseNegative("--lines", int64(n)); err != nil {
			return nil, err
		}
	}
	if err := refuseNegative("--start", int64(opts.StartLine)); err != nil {
		return nil, err
	}
	if err := refuseNegative("--end", int64(opts.EndLine)); err != nil {
		return nil, err
	}
	if err := refuseNegative("--context", int64(opts.ContextLines)); err != nil {
		return nil, err
	}
	// --lines, --start/--end and --pattern each select lines on their own. Given
	// two, one won and the other was dropped without a word, so a caller
	// believed a filter ran that did not (epic 55 T1). Refused before the
	// pairing checks below, so a lone --start is not told to add an --end that
	// --pattern would then refuse. An explicit --start 0 or --end 0 is given
	// too: it read as unset, and the other selector ran (epic 60 T2).
	startGiven := opts.StartSet || opts.StartLine > 0
	endGiven := opts.EndSet || opts.EndLine > 0
	var rangeFlags []string
	if startGiven {
		rangeFlags = append(rangeFlags, "--start")
	}
	if endGiven {
		rangeFlags = append(rangeFlags, "--end")
	}
	if opts.Pattern != "" && len(opts.LineNumbers) > 0 {
		return nil, usageErrorf("--pattern cannot be combined with --lines")
	}
	if opts.Pattern != "" && len(rangeFlags) > 0 {
		return nil, usageErrorf("--pattern cannot be combined with %s", strings.Join(rangeFlags, " and "))
	}
	if len(opts.LineNumbers) > 0 && len(rangeFlags) > 0 {
		return nil, usageErrorf("--lines cannot be combined with %s", strings.Join(rangeFlags, " and "))
	}
	// These used to fall through to an empty result that printed exactly like a
	// range past the end. None is a question about the file, so none is
	// worth reading it for. --start equal to --end is one line: both ends are
	// inclusive.
	if startGiven && opts.EndLine <= 0 {
		return nil, usageErrorf("--end is required with --start")
	}
	if endGiven && opts.StartLine <= 0 {
		return nil, usageErrorf("--start is required with --end")
	}
	if opts.StartLine > 0 && opts.StartLine > opts.EndLine {
		return nil, usageErrorf("--start %d is greater than --end %d", opts.StartLine, opts.EndLine)
	}
	if opts.ContextLines > 0 && opts.Pattern == "" {
		return nil, usageErrorf("--context applies only with --pattern")
	}

	// Validate path
	path := opts.Path
	resolved, _ := ResolveSymlink(path)
	if resolved != "" {
		path = resolved
	}
	if err := ValidatePath(path, opts.AllowedDirs); err != nil {
		return nil, err
	}

	file, err := openRegularPath(path)
	if errors.Is(err, errNotRegularFile) {
		// A directory opened before the guard and failed at the first read.
		// Keep that diagnostic rather than calling it not a regular file.
		if info, serr := os.Stat(path); serr == nil && info.IsDir() {
			return nil, fmt.Errorf("error reading file: read %s: is a directory", path)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	// The verdict is of the first 512 bytes whatever lines were asked for, so
	// a range into a binary file is reported binary too (epic 35 T2).
	head, err := readHead(file)
	if err != nil {
		return nil, fmt.Errorf("error reading file: %w", err)
	}
	if hasBinaryContent(head) {
		info, err := file.Stat()
		if err != nil {
			return nil, fmt.Errorf("failed to stat file: %w", err)
		}
		return &ExtractLinesResult{
			Path:   path,
			Size:   info.Size(),
			Binary: true,
			Note:   binaryNote(path),
		}, nil
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("failed to seek: %w", err)
	}

	var result strings.Builder
	scanner := bufio.NewScanner(file)
	currentLine := 0
	var allLines []string

	// Read all lines first for pattern matching, which may need context
	if opts.Pattern != "" {
		for scanner.Scan() {
			allLines = append(allLines, scanner.Text())
		}
	}

	linesExtracted := 0

	// Extract by line numbers
	if len(opts.LineNumbers) > 0 {
		lineSet := make(map[int]bool)
		for _, ln := range opts.LineNumbers {
			lineSet[ln] = true
		}

		for scanner.Scan() {
			currentLine++
			if lineSet[currentLine] {
				result.WriteString(fmt.Sprintf("%d: %s\n", currentLine, scanner.Text()))
				linesExtracted++
			}
		}
	} else if opts.StartLine > 0 && opts.EndLine > 0 {
		// Extract by range
		for scanner.Scan() {
			currentLine++
			if currentLine >= opts.StartLine && currentLine <= opts.EndLine {
				result.WriteString(fmt.Sprintf("%d: %s\n", currentLine, scanner.Text()))
				linesExtracted++
			}
			if currentLine > opts.EndLine {
				break
			}
		}
	} else if opts.Pattern != "" {
		// Extract by pattern
		for i, line := range allLines {
			if strings.Contains(line, opts.Pattern) {
				lineNum := i + 1
				start := max(0, i-opts.ContextLines)
				end := min(len(allLines), i+opts.ContextLines+1)
				for j := start; j < end; j++ {
					result.WriteString(fmt.Sprintf("%d: %s\n", j+1, allLines[j]))
					linesExtracted++
				}
				if end < len(allLines) {
					result.WriteString(fmt.Sprintf("-- match at line %d --\n", lineNum))
				}
			}
		}
	}

	// A scan stops at a line longer than its token limit and says so only here.
	// Unchecked, that looked like EOF: the count below became a false file
	// length and the lines after the long one vanished, all with exit 0. All
	// three selectors read through this one scanner.
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("error reading file: %w", err)
	}

	res := &ExtractLinesResult{
		Path:    path,
		Content: result.String(),
		Lines:   linesExtracted,
	}

	// The file's line count. The streaming scans reach the end whenever the
	// request runs past it — the --lines scan always does, and the range scan
	// stops early only after passing --end — so currentLine is the full count
	// exactly when it is needed here.
	total := currentLine
	if allLines != nil {
		total = len(allLines)
	}

	switch {
	case len(opts.LineNumbers) > 0:
		// Only when nothing came back: a partly-present --lines returns real
		// lines, each numbered, so the missing ones are already visible.
		if linesExtracted == 0 && slices.Max(opts.LineNumbers) > total {
			res.TotalLines = total
			res.Note = fmt.Sprintf("%s past the end: the file has %s", requestedLines(opts.LineNumbers), countOf(total, "line"))
		}
	case opts.StartLine > 0 && opts.EndLine > total:
		res.TotalLines = total
		if linesExtracted == 0 {
			// Not in total_lines alone: it is omitted when the file has 0 lines.
			res.Note = fmt.Sprintf("%s past the end: the file has %s", requestedRange(opts.StartLine, opts.EndLine), countOf(total, "line"))
		}
	case opts.Pattern != "" && linesExtracted == 0:
		res.TotalLines = total
		res.Note = fmt.Sprintf("no line matches \"%s\": the file has %s", opts.Pattern, countOf(total, "line"))
	}

	// Each note above comes with no lines returned, so it and this one never
	// meet (epic 38 T1).
	if n, _ := invalidUTF8(res.Content); n > 0 {
		res.Lossy = true
		res.Replaced = n
		res.Note = lossyNote(n, fmt.Sprintf("on line %d", firstLossyLine(res.Content)), nil)
	}

	return res, nil
}

// requestedRange names a --start/--end range with its verb, so a one-line
// range reads "line 4 is" rather than "lines 4-4 are".
func requestedRange(start, end int) string {
	if start == end {
		return fmt.Sprintf("line %d is", start)
	}
	return fmt.Sprintf("lines %d-%d are", start, end)
}

// requestedLines names a --lines list, in the order given, with its verb.
func requestedLines(lines []int) string {
	if len(lines) == 1 {
		return fmt.Sprintf("line %d is", lines[0])
	}
	parts := make([]string, len(lines))
	for i, ln := range lines {
		parts[i] = strconv.Itoa(ln)
	}
	return "lines " + strings.Join(parts, ", ") + " are"
}
