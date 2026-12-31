package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestSizeExceededError and TestTotalSizeExceededError were removed together
// with the types they exercised.
//
// Reads truncate instead of refusing (AC8), so size stopped being an error class
// and SizeExceededError / TotalSizeExceededError lost their last caller. These
// tests were deleted WITH the production code, not to make a failing suite pass:
// a green test over code that no longer exists is not coverage, it is a claim of
// coverage. This repo already named that failure mode in commands/root.go —
// "every output test exercised a function production never called".
//
// Every behavioural assertion those size limits had is still here, rewritten
// below against the truncated success value and strengthened to pin the budget
// arithmetic the originals never checked.

func TestReadFileSizeLimit(t *testing.T) {
	tmpDir := t.TempDir()

	// Create a file that exceeds the default size limit
	largeContent := strings.Repeat("a", 100000) // 100KB
	largeFile := filepath.Join(tmpDir, "large.txt")
	if err := os.WriteFile(largeFile, []byte(largeContent), 0644); err != nil {
		t.Fatal(err)
	}

	// Create a small file
	smallContent := "small content"
	smallFile := filepath.Join(tmpDir, "small.txt")
	if err := os.WriteFile(smallFile, []byte(smallContent), 0644); err != nil {
		t.Fatal(err)
	}

	// Rewritten from "returns error". The old version only proved a refusal
	// happened; it never pinned the arithmetic. These assertions are strictly
	// stronger: the budget is respected, the hint is accurate, the resume point
	// is usable, and the content is genuinely the head of the file.
	t.Run("file over the default limit is truncated, not refused", func(t *testing.T) {
		result, err := ReadFile(ReadFileOptions{
			Path:             largeFile,
			AllowedDirs:      []string{tmpDir},
			SizeCheckMaxSize: 0, // Use default (70000)
		})

		if err != nil {
			t.Fatalf("a large file must read as a truncated success, got %v", err)
		}
		if !result.Truncated {
			t.Error("truncated flag not set on an over-budget read")
		}
		if result.TotalSize != 100000 {
			t.Errorf("total_size = %d, want the real file size 100000", result.TotalSize)
		}
		if int64(len(result.Content)) >= 100000 {
			t.Errorf("content = %d bytes, want less than the whole file", len(result.Content))
		}
		if est := int64(EstimateJSONStringSize(result.Content)); est > DefaultMaxSize {
			t.Errorf("truncated content still costs %d chars, over the %d budget", est, DefaultMaxSize)
		}
		if result.NextOffset != int64(len(result.Content)) {
			t.Errorf("next_offset = %d, want the bytes returned (%d)", result.NextOffset, len(result.Content))
		}
		if !strings.HasPrefix(largeContent, result.Content) {
			t.Error("content is not a prefix of the file, so next_offset would not resume correctly")
		}
	})

	t.Run("file within size limit succeeds", func(t *testing.T) {
		result, err := ReadFile(ReadFileOptions{
			Path:             smallFile,
			AllowedDirs:      []string{tmpDir},
			SizeCheckMaxSize: 0, // Use default
		})

		if err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}

		if result.Content != smallContent {
			t.Errorf("Expected content=%q, got %q", smallContent, result.Content)
		}
	})

	t.Run("custom size limit truncates to that budget", func(t *testing.T) {
		result, err := ReadFile(ReadFileOptions{
			Path:             smallFile,
			AllowedDirs:      []string{tmpDir},
			SizeCheckMaxSize: 5,
		})

		if err != nil {
			t.Fatalf("a custom budget must truncate, not refuse: %v", err)
		}
		if !result.Truncated {
			t.Error("truncated flag not set under a custom budget")
		}
		if est := int64(EstimateJSONStringSize(result.Content)); est > 5 {
			t.Errorf("content costs %d chars, over the budget of 5", est)
		}
		if result.TotalSize != int64(len(smallContent)) {
			t.Errorf("total_size = %d, want %d", result.TotalSize, len(smallContent))
		}
		if !strings.HasPrefix(smallContent, result.Content) {
			t.Error("content is not a prefix of the file")
		}
	})

	t.Run("negative one size limit disables checking", func(t *testing.T) {
		result, err := ReadFile(ReadFileOptions{
			Path:             largeFile,
			AllowedDirs:      []string{tmpDir},
			SizeCheckMaxSize: -1, // No limit (-1 = disabled)
		})

		if err != nil {
			t.Fatalf("Unexpected error with size limit disabled: %v", err)
		}

		if len(result.Content) != 100000 {
			t.Errorf("Expected content length=100000, got %d", len(result.Content))
		}
	})

	t.Run("large explicit limit allows large file", func(t *testing.T) {
		result, err := ReadFile(ReadFileOptions{
			Path:             largeFile,
			AllowedDirs:      []string{tmpDir},
			SizeCheckMaxSize: 200000, // Larger than file
		})

		if err != nil {
			t.Fatalf("Unexpected error with large limit: %v", err)
		}

		if len(result.Content) != 100000 {
			t.Errorf("Expected content length=100000, got %d", len(result.Content))
		}
	})
}

func TestReadMultipleFilesSizeLimit(t *testing.T) {
	tmpDir := t.TempDir()

	// Create files with known sizes
	file1Content := strings.Repeat("a", 40000) // 40KB
	file1 := filepath.Join(tmpDir, "file1.txt")
	if err := os.WriteFile(file1, []byte(file1Content), 0644); err != nil {
		t.Fatal(err)
	}

	file2Content := strings.Repeat("b", 50000) // 50KB
	file2 := filepath.Join(tmpDir, "file2.txt")
	if err := os.WriteFile(file2, []byte(file2Content), 0644); err != nil {
		t.Fatal(err)
	}

	smallFile := filepath.Join(tmpDir, "small.txt")
	if err := os.WriteFile(smallFile, []byte("small"), 0644); err != nil {
		t.Fatal(err)
	}

	// Rewritten from "returns error". Beyond replacing the refusal, this pins the
	// GREEDY allocation the old test could not see: the file asked for first
	// comes back whole, and the one that straddles the budget is the one cut.
	// Even division would fail this.
	t.Run("combined size over the limit truncates instead of refusing", func(t *testing.T) {
		result, err := ReadMultipleFiles(ReadMultipleFilesOptions{
			Paths:                 []string{file1, file2},
			AllowedDirs:           []string{tmpDir},
			SizeCheckMaxTotalSize: 0, // Use default (70000)
		})

		if err != nil {
			t.Fatalf("an over-budget set must read as a truncated success, got %v", err)
		}
		if !result.Truncated {
			t.Error("truncated flag not set on an over-budget set")
		}
		if result.TotalSize != 90000 {
			t.Errorf("total_size = %d, want the combined size 90000", result.TotalSize)
		}
		if len(result.Files) != 2 {
			t.Fatalf("files = %d, want 2", len(result.Files))
		}
		if len(result.Files[0].Content) != 40000 {
			t.Errorf("the first file requested came back cut (%d bytes); greedy must keep it whole",
				len(result.Files[0].Content))
		}
		if !result.Files[1].Truncated {
			t.Error("the file straddling the budget was not marked truncated")
		}
		if result.Files[1].TotalSize != 50000 {
			t.Errorf("second file total_size = %d, want 50000", result.Files[1].TotalSize)
		}

		var cost int64
		for _, f := range result.Files {
			cost += int64(EstimateJSONStringSize(f.Content))
		}
		if cost > DefaultMaxSize {
			t.Errorf("combined content costs %d chars, over the %d budget", cost, DefaultMaxSize)
		}
	})

	t.Run("combined size within limit succeeds", func(t *testing.T) {
		result, err := ReadMultipleFiles(ReadMultipleFilesOptions{
			Paths:                 []string{smallFile},
			AllowedDirs:           []string{tmpDir},
			SizeCheckMaxTotalSize: 0, // Use default
		})

		if err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}

		if result.Success != 1 {
			t.Errorf("Expected success=1, got %d", result.Success)
		}
	})

	t.Run("custom total size limit truncates to that budget", func(t *testing.T) {
		result, err := ReadMultipleFiles(ReadMultipleFilesOptions{
			Paths:                 []string{file1},
			AllowedDirs:           []string{tmpDir},
			SizeCheckMaxTotalSize: 30000, // smaller than the 40KB file
		})

		if err != nil {
			t.Fatalf("a custom budget must truncate, not refuse: %v", err)
		}
		if !result.Truncated {
			t.Error("truncated flag not set under a custom total budget")
		}
		if len(result.Files) != 1 {
			t.Fatalf("files = %d, want 1", len(result.Files))
		}
		if est := int64(EstimateJSONStringSize(result.Files[0].Content)); est > 30000 {
			t.Errorf("content costs %d chars, over the budget of 30000", est)
		}
		if result.Files[0].TotalSize != 40000 {
			t.Errorf("total_size = %d, want the real file size 40000", result.Files[0].TotalSize)
		}
	})

	t.Run("negative one total size limit disables checking", func(t *testing.T) {
		result, err := ReadMultipleFiles(ReadMultipleFilesOptions{
			Paths:                 []string{file1, file2},
			AllowedDirs:           []string{tmpDir},
			SizeCheckMaxTotalSize: -1, // No limit
		})

		if err != nil {
			t.Fatalf("Unexpected error with size limit disabled: %v", err)
		}

		if result.Success != 2 {
			t.Errorf("Expected success=2, got %d", result.Success)
		}
	})

	t.Run("handles missing files in size check gracefully", func(t *testing.T) {
		_, err := ReadMultipleFiles(ReadMultipleFilesOptions{
			Paths:                 []string{smallFile, filepath.Join(tmpDir, "nonexistent.txt")},
			AllowedDirs:           []string{tmpDir},
			SizeCheckMaxTotalSize: 0, // Use default
		})

		// Should not error at size check stage - missing files are handled during read
		if err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}
	})

	t.Run("handles directories in file list gracefully", func(t *testing.T) {
		subDir := filepath.Join(tmpDir, "subdir")
		os.Mkdir(subDir, 0755)

		_, err := ReadMultipleFiles(ReadMultipleFilesOptions{
			Paths:                 []string{smallFile, subDir},
			AllowedDirs:           []string{tmpDir},
			SizeCheckMaxTotalSize: 0, // Use default
		})

		// Should not error at size check stage - directories are handled during read
		if err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}
	})
}

// The resume command the help block advertises had NO test at all, and it was
// broken in the way that matters least visibly and most expensively: with no
// explicit --max-size it reached readFileByBytes with no byte limit, which read
// the entire file with os.ReadFile and then sliced. A 300MB file peaked at
// 609MB of resident memory; a 1GB file at over 2GB. The agent was told to run
// that command by the tool itself.
//
// Reading the whole file in chunks must reconstruct it exactly, or next_offset
// silently skips or repeats bytes.
func TestResumeByOffsetReconstructsTheFile(t *testing.T) {
	tmpDir := t.TempDir()
	// Line-structured and comfortably over the default budget, so more than one
	// resume is required.
	body := strings.Repeat("the quick brown fox jumps\n", 8000) // ~208KB
	path := filepath.Join(tmpDir, "resume.txt")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	var rebuilt strings.Builder
	offset := 0
	for i := 0; ; i++ {
		if i > 20 {
			t.Fatal("resume did not terminate; next_offset is not advancing")
		}

		res, err := ReadFile(ReadFileOptions{
			Path:        path,
			StartOffset: offset,
			AllowedDirs: []string{tmpDir},
		})
		if err != nil {
			t.Fatalf("read at offset %d: %v", offset, err)
		}
		if len(res.Content) == 0 {
			t.Fatalf("read at offset %d returned nothing while %d bytes remained",
				offset, len(body)-offset)
		}

		rebuilt.WriteString(res.Content)

		if !res.Truncated {
			break
		}
		if res.TotalSize != int64(len(body)) {
			t.Errorf("total_size = %d, want %d", res.TotalSize, len(body))
		}
		if res.NextOffset != int64(offset+len(res.Content)) {
			t.Fatalf("next_offset = %d, want %d", res.NextOffset, offset+len(res.Content))
		}
		offset = int(res.NextOffset)
	}

	if rebuilt.String() != body {
		t.Errorf("resumed read reconstructed %d bytes, want %d; next_offset skipped or repeated content",
			rebuilt.Len(), len(body))
	}
}

// A resume that reaches the end of the file must NOT claim to be truncated, or
// an agent loops forever re-reading the tail.
func TestResumeAtTheTailIsNotTruncated(t *testing.T) {
	tmpDir := t.TempDir()
	body := "short enough to fit\n"
	path := filepath.Join(tmpDir, "tail.txt")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := ReadFile(ReadFileOptions{
		Path:        path,
		StartOffset: 10,
		AllowedDirs: []string{tmpDir},
	})
	if err != nil {
		t.Fatal(err)
	}

	if res.Truncated {
		t.Error("a read that reached EOF reported itself truncated")
	}
	if res.Content != body[10:] {
		t.Errorf("content = %q, want %q", res.Content, body[10:])
	}
}

// The counters must account for every file the caller asked for.
//
// A file whose greedy budget was 0 landed in Files but was incremented into
// neither success nor failed, so success+failed summed to less than the number
// of files. Its record was indistinguishable from an empty file except by
// truncated, which reads as "this was cut" rather than "this was never opened",
// and it carried no next_offset. A caller checking failed == 0 concluded
// everything had been read.
func TestReadMultipleFilesTotalSizeCountsFilesOnDisk(t *testing.T) {
	// Debt c30b86bc17eb01a9 claimed total_size undercounts when a path is
	// missing. Verified against the code, the claim is wrong: a path that
	// fails to stat also fails the read (they check the same existence and
	// permissions), and a file that is not on disk holds 0 bytes, so excluding
	// it from "combined size on disk" is arithmetic, not an undercount. This
	// test pins that verified behaviour so it cannot drift silently: total_size
	// must count every file that IS on disk — including skipped ones — and a
	// missing path must surface as an error, not as phantom size.
	tmpDir := t.TempDir()

	big := filepath.Join(tmpDir, "big.txt")
	if err := os.WriteFile(big, []byte(strings.Repeat("x", 90000)), 0o600); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(tmpDir, "extra.txt")
	if err := os.WriteFile(extra, []byte(strings.Repeat("y", 10000)), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(tmpDir, "not-here.txt")

	res, err := ReadMultipleFiles(ReadMultipleFilesOptions{
		Paths:       []string{big, missing, extra},
		AllowedDirs: []string{tmpDir},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !res.Truncated {
		t.Fatal("an over-budget set must be reported as truncated")
	}
	// 90000 + 10000 on disk; the missing path contributes nothing because it
	// holds nothing. A number larger than this would be counting a file that
	// does not exist; smaller would be dropping one that does.
	if res.TotalSize != 100000 {
		t.Errorf("total_size = %d, want the combined size on disk 100000 (90000 + 10000; a missing path holds 0 bytes)", res.TotalSize)
	}
	var missingErr bool
	for _, f := range res.Files {
		if f.Path == missing {
			missingErr = f.Error != ""
		}
	}
	if !missingErr {
		t.Error("the missing path must be reported as an error, not silently absorbed into the total")
	}
}

func TestReadMultipleFilesCountersAccountForEveryFile(t *testing.T) {
	tmpDir := t.TempDir()

	big := filepath.Join(tmpDir, "big.txt")
	if err := os.WriteFile(big, []byte(strings.Repeat("x", 90000)), 0o600); err != nil {
		t.Fatal(err)
	}
	small := filepath.Join(tmpDir, "small.txt")
	if err := os.WriteFile(small, []byte("tiny"), 0o600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(tmpDir, "not-here.txt")

	res, err := ReadMultipleFiles(ReadMultipleFilesOptions{
		Paths:       []string{big, missing, small},
		AllowedDirs: []string{tmpDir},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := res.Success + res.Failed + res.Skipped; got != len(res.Files) {
		t.Errorf("success(%d) + failed(%d) + skipped(%d) = %d, want %d files accounted for",
			res.Success, res.Failed, res.Skipped, got, len(res.Files))
	}
	if res.Skipped == 0 {
		t.Error("the file past the budget was never opened, but nothing reports it as skipped")
	}
}

// The budget is spent in raw bytes but measured in encoded characters, so
// escape-heavy content overruns the cap several times over.
//
// remaining was decremented by info.Size() while each file's cap is an
// estimated-JSON character budget. A control byte costs 1 raw and 6 encoded, so
// eight small files blew through the limit by more than 3x while later files got
// nothing — the "N evenly shrunken fragments" outcome the greedy design exists
// to avoid.
func TestMultiFileBudgetIsChargedInEncodedCharacters(t *testing.T) {
	tmpDir := t.TempDir()

	var paths []string
	for i := 0; i < 8; i++ {
		p := filepath.Join(tmpDir, "f"+string(rune('a'+i))+".txt")
		if err := os.WriteFile(p, []byte(strings.Repeat("\x01", 12000)), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}

	res, err := ReadMultipleFiles(ReadMultipleFilesOptions{
		Paths:       paths,
		AllowedDirs: []string{tmpDir},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var cost int64
	for _, f := range res.Files {
		cost += int64(EstimateJSONStringSize(f.Content))
	}
	if cost > DefaultMaxSize {
		t.Errorf("combined content costs %d encoded chars, over the %d budget", cost, DefaultMaxSize)
	}
}

// fitToBudget is the subtlest part of the truncation path and the part no
// caller sees directly, so it is tested here rather than only through a read.
//
// The read-level tests above reach only its early return: their fixture is a run
// of 'a' whose JSON cost equals its byte length, so nothing is ever escaped and
// the shrink loop never runs. Every case below exists because a read fixture
// cannot reach it.
func TestFitToBudget(t *testing.T) {
	t.Run("content within budget is returned untouched", func(t *testing.T) {
		s := "short enough\n"
		got, cut := fitToBudget(s, 1000)

		if cut {
			t.Error("reported a cut for content that fits")
		}
		if got != s {
			t.Errorf("got %q, want the input unchanged", got)
		}
	})

	t.Run("a budget of -1 never cuts", func(t *testing.T) {
		s := strings.Repeat("x", 5000)
		got, cut := fitToBudget(s, -1)

		if cut || got != s {
			t.Error("-1 means no limit, so nothing may be dropped")
		}
	})

	t.Run("cuts on a line boundary when one exists", func(t *testing.T) {
		s := strings.Repeat("0123456789\n", 100)
		got, cut := fitToBudget(s, 500)

		if !cut {
			t.Fatal("1200 chars of cost must be cut to a 500 budget")
		}
		if !strings.HasSuffix(got, "\n") {
			t.Errorf("cut did not land on a line boundary, so next_offset would resume mid-line: %q", got)
		}
		if !strings.HasPrefix(s, got) {
			t.Error("result is not a prefix of the input")
		}
		if est := int64(EstimateJSONStringSize(got)); est > 500 {
			t.Errorf("kept content costs %d, over the budget of 500", est)
		}
	})

	t.Run("measures encoded cost, not raw bytes", func(t *testing.T) {
		// A quote is one byte raw and two characters encoded, so a byte-based
		// cut would keep twice as much as fits.
		s := strings.Repeat(`"`, 1000)
		got, cut := fitToBudget(s, 1000)

		if !cut {
			t.Fatal("2000 chars of cost must be cut to a 1000 budget")
		}
		if est := int64(EstimateJSONStringSize(got)); est > 1000 {
			t.Errorf("kept content costs %d, over the budget of 1000", est)
		}
		if len(got) >= 1000 {
			t.Errorf("kept %d bytes, which means the cut was by byte count rather than encoded cost", len(got))
		}
	})

	t.Run("never splits a multibyte rune", func(t *testing.T) {
		s := strings.Repeat("é", 500) // two bytes each, no line boundary
		got, cut := fitToBudget(s, 401)

		if !cut {
			t.Fatal("1000 chars of cost must be cut to a 401 budget")
		}
		if !utf8.ValidString(got) {
			t.Error("the cut produced invalid UTF-8")
		}
		if !strings.HasPrefix(s, got) {
			t.Error("result is not a prefix of the input")
		}
	})

	// The rune-boundary fallback strips while DecodeLastRuneInString reports
	// RuneError with size 1 — which EVERY byte of an invalid-UTF-8 prefix does.
	// So a binary file was stripped to nothing, and ReadFile then answered with
	// empty content, truncated: true, and a next_offset equal to the offset it
	// was given. An agent following that resume never terminates, and every
	// iteration exits 0.
	t.Run("invalid UTF-8 is never stripped to nothing", func(t *testing.T) {
		s := strings.Repeat("\xff", 100000)

		got, cut := fitToBudget(s, 70000)

		if !cut {
			t.Fatal("a 100000-byte string must be cut to a 70000 budget")
		}
		if got == "" {
			t.Fatal("stripped the entire prefix; a resume from here cannot advance")
		}
		if est := int64(EstimateJSONStringSize(got)); est > 70000 {
			t.Errorf("kept content costs %d, over the budget of 70000", est)
		}
		if !strings.HasPrefix(s, got) {
			t.Error("result is not a prefix of the input")
		}
	})

	// A tail of invalid bytes must cost at most a rune's worth, not the budget.
	t.Run("a partly invalid tail loses at most a few bytes", func(t *testing.T) {
		s := strings.Repeat("a", 69990) + strings.Repeat("\xff", 100)

		got, cut := fitToBudget(s, 70000)

		if !cut {
			t.Skip("fixture fits the budget; nothing to assert")
		}
		if len(got) < 60000 {
			t.Errorf("kept only %d bytes of a 70000 budget; the invalid tail ate the whole prefix", len(got))
		}
	})

	// A file of "a\n" followed by a single 200,000-character line took the
	// LAST newline in the kept prefix, returning 2 bytes against a 70,000
	// budget — correct and resumable, but 35,000x short. A preview that
	// discards more than about half the budget must fall back to the rune cut.
	t.Run("a line boundary that discards most of the budget falls back to the rune cut", func(t *testing.T) {
		s := "a\n" + strings.Repeat("x", 200000)

		got, cut := fitToBudget(s, 70000)

		if !cut {
			t.Fatal("200002 chars of cost must be cut to a 70000 budget")
		}
		if len(got) < 35000 {
			t.Errorf("kept only %d bytes against a 70000 budget; the line-boundary preference returned a 35000x-short preview", len(got))
		}
		if est := int64(EstimateJSONStringSize(got)); est > 70000 {
			t.Errorf("kept content costs %d, over the budget of 70000", est)
		}
		if !strings.HasPrefix(s, got) {
			t.Error("result is not a prefix of the input, so next_offset would resume wrong")
		}
	})

	t.Run("a single line longer than the budget still yields a usable prefix", func(t *testing.T) {
		s := strings.Repeat("x", 5000) // no newline anywhere
		got, cut := fitToBudget(s, 100)

		if !cut {
			t.Fatal("expected a cut")
		}
		if got == "" {
			t.Error("returned nothing, though a prefix was available")
		}
		if est := int64(EstimateJSONStringSize(got)); est > 100 {
			t.Errorf("kept content costs %d, over the budget of 100", est)
		}
	})
}

func TestDefaultMaxSize(t *testing.T) {
	if DefaultMaxSize != 70000 {
		t.Errorf("Expected DefaultMaxSize=70000, got %d", DefaultMaxSize)
	}
}

func TestReadFileValidation(t *testing.T) {
	t.Run("empty path returns error", func(t *testing.T) {
		_, err := ReadFile(ReadFileOptions{
			Path: "",
		})
		if err == nil {
			t.Error("Expected error for empty path")
		}
	})
}

func TestReadMultipleFilesValidation(t *testing.T) {
	t.Run("empty paths returns error", func(t *testing.T) {
		_, err := ReadMultipleFiles(ReadMultipleFilesOptions{
			Paths: []string{},
		})
		if err == nil {
			t.Error("Expected error for empty paths")
		}
	})

	t.Run("nil paths returns error", func(t *testing.T) {
		_, err := ReadMultipleFiles(ReadMultipleFilesOptions{
			Paths: nil,
		})
		if err == nil {
			t.Error("Expected error for nil paths")
		}
	})
}

func TestReadFileByLines(t *testing.T) {
	tmpDir := t.TempDir()

	content := "line 1\nline 2\nline 3\nline 4\nline 5\n"
	testFile := filepath.Join(tmpDir, "lines.txt")
	if err := os.WriteFile(testFile, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	t.Run("read from specific line", func(t *testing.T) {
		result, err := ReadFile(ReadFileOptions{
			Path:             testFile,
			AllowedDirs:      []string{tmpDir},
			LineStart:        2,
			LineCount:        2,
			SizeCheckMaxSize: 0,
		})

		if err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}

		if !strings.Contains(result.Content, "line 2") {
			t.Error("Expected content to contain 'line 2'")
		}
		if !strings.Contains(result.Content, "line 3") {
			t.Error("Expected content to contain 'line 3'")
		}
		if strings.Contains(result.Content, "line 1") {
			t.Error("Content should not contain 'line 1'")
		}
	})
}

func TestExtractLinesBasic(t *testing.T) {
	tmpDir := t.TempDir()

	content := "line 1\nline 2\nline 3\nline 4\nline 5\n"
	testFile := filepath.Join(tmpDir, "extract.txt")
	if err := os.WriteFile(testFile, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	t.Run("extract by line numbers", func(t *testing.T) {
		result, err := ExtractLines(ExtractLinesOptions{
			Path:        testFile,
			AllowedDirs: []string{tmpDir},
			LineNumbers: []int{1, 3, 5},
		})

		if err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}

		if !strings.Contains(result.Content, "line 1") {
			t.Error("Expected content to contain 'line 1'")
		}
		if !strings.Contains(result.Content, "line 3") {
			t.Error("Expected content to contain 'line 3'")
		}
		if !strings.Contains(result.Content, "line 5") {
			t.Error("Expected content to contain 'line 5'")
		}
	})

	t.Run("extract by range", func(t *testing.T) {
		result, err := ExtractLines(ExtractLinesOptions{
			Path:        testFile,
			AllowedDirs: []string{tmpDir},
			StartLine:   2,
			EndLine:     4,
		})

		if err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}

		if !strings.Contains(result.Content, "line 2") {
			t.Error("Expected content to contain 'line 2'")
		}
		if !strings.Contains(result.Content, "line 4") {
			t.Error("Expected content to contain 'line 4'")
		}
	})

	t.Run("extract by pattern", func(t *testing.T) {
		result, err := ExtractLines(ExtractLinesOptions{
			Path:        testFile,
			AllowedDirs: []string{tmpDir},
			Pattern:     "line 3",
		})

		if err != nil {
			t.Fatalf("Unexpected error: %v", err)
		}

		if !strings.Contains(result.Content, "line 3") {
			t.Error("Expected content to contain 'line 3'")
		}
	})

	t.Run("empty path returns error", func(t *testing.T) {
		_, err := ExtractLines(ExtractLinesOptions{
			Path: "",
		})
		if err == nil {
			t.Error("Expected error for empty path")
		}
	})
}

// Epic 60 T2: StartSet and EndSet say an explicit 0 was given, which StartLine
// and EndLine cannot, and a caller that sets neither gets what it always did.
// The path does not exist, so a UsageError also shows nothing was opened.
func TestExtractLinesCountsAnExplicitZeroAsGiven(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "absent")
	for name, tc := range map[string]struct {
		opts ExtractLinesOptions
		want string
	}{
		"pattern and start": {ExtractLinesOptions{Pattern: "x", StartSet: true}, "--pattern cannot be combined with --start"},
		"lines and end":     {ExtractLinesOptions{LineNumbers: []int{1}, EndSet: true}, "--lines cannot be combined with --end"},
		"start alone":       {ExtractLinesOptions{StartSet: true}, "--end is required with --start"},
		"end alone":         {ExtractLinesOptions{EndSet: true}, "--start is required with --end"},
	} {
		t.Run(name, func(t *testing.T) {
			tc.opts.Path = absent
			_, err := ExtractLines(tc.opts)
			var usage *UsageError
			if !errors.As(err, &usage) || err.Error() != tc.want {
				t.Errorf("err = %v, want a UsageError reading %q", err, tc.want)
			}
		})
	}

	path := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(path, []byte("x\ny\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ExtractLines(ExtractLinesOptions{Path: path, LineNumbers: []int{2}})
	if err != nil || got.Content != "2: y\n" {
		t.Errorf("neither flag set: got %+v, %v; want line 2 alone", got, err)
	}
}

// The other half of debt c30b86bc: with every path present, total_size is the
// size of the whole request and failed is 0. Together with the missing-path
// case above, failed is what tells a caller which of the two it is reading.
func TestReadMultipleFilesTotalSizeWhenEveryPathExists(t *testing.T) {
	tmpDir := t.TempDir()
	a := filepath.Join(tmpDir, "a.txt")
	b := filepath.Join(tmpDir, "b.txt")
	if err := os.WriteFile(a, []byte(strings.Repeat("x", 90000)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte(strings.Repeat("y", 10000)), 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := ReadMultipleFiles(ReadMultipleFilesOptions{Paths: []string{a, b}, AllowedDirs: []string{tmpDir}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.TotalSize != 100000 || res.Failed != 0 {
		t.Errorf("total_size = %d failed = %d, want 100000 and 0", res.TotalSize, res.Failed)
	}
}

// Epic 24 T1: total_lines is omitempty, so on an empty file it cannot carry the
// count — 0 vanishes. The note must still say the file has no lines, or a
// --line-start 1 on an empty file is indistinguishable from line 1 being blank.
// A one-line file is checked too, so the note never says "1 lines".
func TestReadFileLineStartPastTheEndNamesTheCount(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		body, want string
		start      int
	}{
		{"", "line 1 is past the end: the file has 0 lines", 1},
		{"only\n", "line 2 is past the end: the file has 1 line", 2},
	} {
		path := filepath.Join(dir, fmt.Sprintf("f%d.txt", tc.start))
		if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
			t.Fatal(err)
		}
		res, err := ReadFile(ReadFileOptions{Path: path, LineStart: tc.start})
		if err != nil {
			t.Fatal(err)
		}
		if res.Note != tc.want {
			t.Errorf("note = %q, want %q", res.Note, tc.want)
		}
		if res.Size != 0 || res.Content != "" {
			t.Errorf("size = %d content = %q, want an empty remainder", res.Size, res.Content)
		}
	}
}

// Epic 24 T2: --lines, a range and --pattern each count the file's lines their
// own way, so the past-the-end check must hold on every one. total_lines is
// omitempty and vanishes at 0, so on an empty file the note has to carry the
// count; a one-line file must not read "1 lines". Until epic 55 T1 three of
// these passed a --context that --lines and a range ignored; it is refused now.
func TestExtractLinesPastTheEndOnEveryPath(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	three := write("three.txt", "a\nb\nc\n")
	empty := write("empty.txt", "")
	one := write("one.txt", "only\n")

	cases := []struct {
		name      string
		opts      ExtractLinesOptions
		wantTotal int
		wantNote  string
	}{
		{"range", ExtractLinesOptions{Path: three, StartLine: 5, EndLine: 6}, 3, "lines 5-6 are past the end: the file has 3 lines"},
		{"clipped", ExtractLinesOptions{Path: three, StartLine: 2, EndLine: 6}, 3, ""},
		{"lines", ExtractLinesOptions{Path: three, LineNumbers: []int{9}}, 3, "line 9 is past the end: the file has 3 lines"},
		{"single-line range", ExtractLinesOptions{Path: three, StartLine: 4, EndLine: 4}, 3, "line 4 is past the end: the file has 3 lines"},
		{"empty file", ExtractLinesOptions{Path: empty, StartLine: 1, EndLine: 2}, 0, "lines 1-2 are past the end: the file has 0 lines"},
		{"one-line file", ExtractLinesOptions{Path: one, LineNumbers: []int{2, 5}}, 1, "lines 2, 5 are past the end: the file has 1 line"},
		// Epic 53 T1: a pattern that matched nothing says so.
		{"pattern no match", ExtractLinesOptions{Path: three, Pattern: "zzz"}, 3, `no line matches "zzz": the file has 3 lines`},
		{"pattern no match with context", ExtractLinesOptions{Path: three, Pattern: "zzz", ContextLines: 1}, 3, `no line matches "zzz": the file has 3 lines`},
		{"pattern no match, one-line file", ExtractLinesOptions{Path: one, Pattern: "zzz"}, 1, `no line matches "zzz": the file has 1 line`},
		{"pattern no match, empty file", ExtractLinesOptions{Path: empty, Pattern: "zzz"}, 0, `no line matches "zzz": the file has 0 lines`},
		{"pattern match", ExtractLinesOptions{Path: three, Pattern: "b"}, 0, ""},
		{"line 0", ExtractLinesOptions{Path: three, LineNumbers: []int{0}}, 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := ExtractLines(tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			if res.TotalLines != tc.wantTotal || res.Note != tc.wantNote {
				t.Errorf("total_lines = %d note = %q, want %d and %q", res.TotalLines, res.Note, tc.wantTotal, tc.wantNote)
			}
		})
	}
}

// Review of epic 24 T2: bufio.Scanner stops at a line longer than its 64 KiB
// token limit and reports it only through Err(). Unchecked, the scan looked like
// EOF, so the new annotation asserted a false count — `line 2 is past the end:
// the file has 0 lines` on a 3-line file — and a range silently lost every line
// after the long one, all with exit 0. A scan that did not finish must fail,
// as readFileByLines already does, on every path: the --lines and range scans,
// and the read-everything pass --pattern uses.
func TestExtractLinesFailsOnAnUnscannableLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "long.txt")
	body := "a\n" + strings.Repeat("x", 70*1024) + "\nc\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	for name, opts := range map[string]ExtractLinesOptions{
		"lines":                {Path: path, LineNumbers: []int{3}},
		"range":                {Path: path, StartLine: 1, EndLine: 5},
		"pattern":              {Path: path, Pattern: "c"},
		"pattern with context": {Path: path, Pattern: "c", ContextLines: 1},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := ExtractLines(opts)
			if err == nil {
				t.Fatalf("no error on a scan that stopped at a 70 KiB line: total_lines=%d note=%q content=%q",
					res.TotalLines, res.Note, res.Content)
			}
		})
	}
}
