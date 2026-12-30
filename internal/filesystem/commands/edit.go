package commands

import (
	"errors"
	"fmt"
	"strings"

	goaxi "github.com/samestrin/go-axi"
	"github.com/samestrin/llm-filesystem-axi/internal/filesystem/core"
	"github.com/spf13/cobra"
)

func addEditCommands(rootCmd *cobra.Command) {
	rootCmd.AddCommand(editBlockCmd())
	rootCmd.AddCommand(editBlocksCmd())
	rootCmd.AddCommand(editMultipleBlocksCmd())
	rootCmd.AddCommand(safeEditCmd())
	rootCmd.AddCommand(editFileCmd())
	rootCmd.AddCommand(searchAndReplaceCmd())
}

// outputEditError reports an edit failure. An ambiguous match carries its own
// recovery: the generic --help pointer would leave the caller guessing that the
// two ways out are --replace-all and a longer old string. An unmatched edit
// does too: the old text is not in the file as given, and the fix is to copy it
// from the file's current text. Still exit 1, as any tool failure: the edit
// was attempted against the file and could not apply.
func outputEditError(err error, oldFlag, path string) {
	if errors.Is(err, core.ErrNoMatch) {
		emitDiagnostic(activeFmt, activeCompact, err, goaxi.ExitError, []string{
			"See the file's current text, then copy " + oldFlag + " from it exactly: llm-filesystem read-file --path " + path,
		})
		return
	}
	var amb *core.AmbiguousMatchError
	if !errors.As(err, &amb) {
		OutputError(err)
		return
	}
	emitDiagnostic(activeFmt, activeCompact, err, goaxi.ExitError, []string{
		"Replace every occurrence: re-run the same command with --replace-all",
		"Or make " + oldFlag + " longer, with surrounding lines, so it matches exactly once",
	})
}

const (
	editPairsExample  = `[{"old_string":"x","new_string":"y"}]`
	multiEditsExample = `[{"old_text":"x","new_text":"y","mode":"replace"},{"mode":"insert_after","line_number":3,"new_text":"z"}]`
)

// decodeEditPairs decodes edit-blocks' --edits and requires both keys in every
// edit. An edit with nothing to find is a malformed invocation (exit 2), not an
// edit that was attempted and failed. A missing new_string is refused rather
// than read as "": it DELETED the matched text and exited 0 (axi.md review
// round 2). An empty replacement is still allowed when given by name, as an
// empty content is in write-multiple-files; the pointer tells the two apart.
func decodeEditPairs(raw string) ([]core.EditPair, error) {
	wire, err := decodeEntries[struct {
		OldString string  `json:"old_string"`
		NewString *string `json:"new_string"`
	}](raw, "edit")
	if err != nil {
		return nil, err
	}
	edits := make([]core.EditPair, len(wire))
	for i, e := range wire {
		if e.OldString == "" {
			return nil, fmt.Errorf("edit %d: old_string is required", i+1)
		}
		if e.NewString == nil {
			return nil, fmt.Errorf("edit %d: new_string is required (use \"\" to delete the old text)", i+1)
		}
		edits[i] = core.EditPair{OldString: e.OldString, NewString: *e.NewString}
	}
	return edits, nil
}

// decodeMultiEdits decodes edit-multiple-blocks' --edits and requires what each
// mode needs. A line mode without line_number used to come back as status
// invalid_line with exit 0 and the file unchanged; a replace or insert without
// new_text replaced with or inserted "" and exited 0; an unknown mode was
// attempted and failed with exit 1. All three are malformed invocations.
func decodeMultiEdits(raw string) ([]core.MultiEditOperation, error) {
	wire, err := decodeEntries[struct {
		OldText    string  `json:"old_text"`
		NewText    *string `json:"new_text"`
		LineNumber int     `json:"line_number"`
		Mode       string  `json:"mode"`
	}](raw, "edit")
	if err != nil {
		return nil, err
	}
	edits := make([]core.MultiEditOperation, len(wire))
	for i, e := range wire {
		mode := e.Mode
		if mode == "" {
			mode = "replace"
		}
		switch mode {
		case "replace":
			if e.OldText == "" {
				return nil, fmt.Errorf("edit %d: old_text is required for replace mode", i+1)
			}
		case "insert_before", "insert_after", "delete_line":
			if e.LineNumber < 1 {
				return nil, fmt.Errorf("edit %d: line_number (1-based) is required for %s mode", i+1, mode)
			}
		default:
			return nil, fmt.Errorf("edit %d: unknown mode %q (use replace, insert_before, insert_after or delete_line)", i+1, e.Mode)
		}
		if mode != "delete_line" && e.NewText == nil {
			return nil, fmt.Errorf("edit %d: new_text is required for %s mode (use \"\" to replace or insert nothing)", i+1, mode)
		}
		edits[i] = core.MultiEditOperation{OldText: e.OldText, LineNumber: e.LineNumber, Mode: e.Mode}
		if e.NewText != nil {
			edits[i].NewText = *e.NewText
		}
	}
	return edits, nil
}

const replaceAllUsage = "Replace every occurrence of the old text (default: refuse unless it matches exactly once)"

// appendEditLockWarning carries an unlocked edit into the text format, whose
// output has no structured message field. Omitting it makes an unserialised
// write look like an ordinary locked one.
func appendEditLockWarning(msg, message string) string {
	if i := strings.Index(message, "; edit lock not taken"); i >= 0 {
		return msg + "\n" + strings.TrimPrefix(message[i:], "; ")
	}
	return msg
}

// appendEditUnmatched says in text that a multi-edit left edits undone. Text
// has no success or unmatched field, so without it a partial edit printed only
// its change count and read as a success while the command exited 1.
func appendEditUnmatched(msg string, unmatched, total int, verb string) string {
	if unmatched > 0 {
		msg += fmt.Sprintf("\nNot applied: %d of %d edits %s", unmatched, total, verb)
	}
	return msg
}

// appendEditSymlink names the file an edit through a link changed, in the
// line the write commands use, so text shows what TOON and JSON do.
func appendEditSymlink(msg string, symlink bool, target string) string {
	if symlink {
		msg += "\nSymlink: " + target
	}
	return msg
}

// newUsage is the --new help for edit-block and safe-edit. --new is required:
// left out, it read as "" and the edit DELETED the match with exit 0, as a
// missing new_string did in edit-blocks (EST-8264). --new "" still deletes,
// because it is asked for by name.
const newUsage = `Replacement text (required; --new "" deletes the match)`

func editBlockCmd() *cobra.Command {
	var path, oldString, newString string
	var replaceAll bool

	cmd := &cobra.Command{
		Use:   "edit-block",
		Short: "Replace a block of text in a file",
		Long:  "Replaces --old with --new. --old must match exactly once; an ambiguous match is refused unless --replace-all is set.",
		Run: func(cmd *cobra.Command, args []string) {
			result, err := core.EditBlock(core.EditBlockOptions{
				Path:        path,
				OldString:   oldString,
				NewString:   newString,
				ReplaceAll:  replaceAll,
				AllowedDirs: GetAllowedDirs(),
			})
			if err != nil {
				outputEditError(err, "--old", path)
				return
			}
			OutputResult(result, func() string {
				msg := fmt.Sprintf("Edited %s: %d change(s)", result.Path, result.Changes)
				msg = appendEditSymlink(msg, result.Symlink, result.TargetWritten)
				return appendEditLockWarning(msg, result.Message)
			})
		},
	}

	cmd.Flags().StringVar(&path, "path", "", "File path (required)")
	cmd.Flags().StringVar(&oldString, "old", "", "Text to find and replace (required)")
	cmd.Flags().StringVar(&newString, "new", "", newUsage)
	cmd.Flags().BoolVar(&replaceAll, "replace-all", false, replaceAllUsage)
	cmd.MarkFlagRequired("path")
	cmd.MarkFlagRequired("old")
	cmd.MarkFlagRequired("new")

	return cmd
}

func editBlocksCmd() *cobra.Command {
	var path, editsJSON string
	var replaceAll bool

	cmd := &cobra.Command{
		Use:   "edit-blocks",
		Short: "Apply multiple edits to a file",
		Long:  "Applies multiple block edits to a single file. Each old_string must match exactly once in the content the earlier edits leave; an ambiguous edit refuses the whole batch unless --replace-all is set.",
		Run: func(cmd *cobra.Command, args []string) {
			edits, err := decodeEditPairs(editsJSON)
			if err != nil {
				refusePayload("invalid edits JSON", err, editPairsExample)
				return
			}

			result, err := core.EditBlocks(core.EditBlocksOptions{
				Path:        path,
				Edits:       edits,
				ReplaceAll:  replaceAll,
				AllowedDirs: GetAllowedDirs(),
			})
			if err != nil {
				outputEditError(err, "old_string", path)
				return
			}
			OutputResult(result, func() string {
				msg := fmt.Sprintf("Edited %s: %d change(s)", result.Path, result.Changes)
				msg = appendEditUnmatched(msg, result.Unmatched, result.Changes+result.Unmatched, "did not match")
				msg = appendEditSymlink(msg, result.Symlink, result.TargetWritten)
				return appendEditLockWarning(msg, result.Message)
			})
			// The edits that matched are written and reported above; one left
			// undone still fails the command (epic 47 T1).
			if !result.Success {
				exitFunc(int(goaxi.ExitError))
			}
		},
	}

	cmd.Flags().StringVar(&path, "path", "", "File path (required)")
	cmd.Flags().StringVar(&editsJSON, "edits", "", "JSON array of edits: "+editPairsExample)
	cmd.Flags().BoolVar(&replaceAll, "replace-all", false, replaceAllUsage)
	cmd.MarkFlagRequired("path")
	cmd.MarkFlagRequired("edits")

	return cmd
}

func editMultipleBlocksCmd() *cobra.Command {
	var path, editsJSON string
	var backup, replaceAll bool

	cmd := &cobra.Command{
		Use:   "edit-multiple-blocks",
		Short: "Edit multiple parts of a file with different modes",
		Long:  "Applies multiple edits with modes: replace, insert_before, insert_after, delete_line. A replace edit's old_text must match exactly once; an ambiguous edit refuses the whole batch unless --replace-all is set.",
		Run: func(cmd *cobra.Command, args []string) {
			edits, err := decodeMultiEdits(editsJSON)
			if err != nil {
				refusePayload("invalid edits JSON", err, multiEditsExample)
				return
			}

			result, err := core.EditMultipleBlocks(core.EditMultipleBlocksOptions{
				Path:        path,
				Edits:       edits,
				Backup:      backup,
				ReplaceAll:  replaceAll,
				AllowedDirs: GetAllowedDirs(),
			})
			if err != nil {
				outputEditError(err, "old_text", path)
				return
			}
			OutputResult(result, func() string {
				msg := fmt.Sprintf("Edited %s: %d change(s)", result.Path, result.TotalChanges)
				msg = appendEditUnmatched(msg, result.Unmatched, result.TotalEdits, "did not apply")
				if result.BackupCreated != nil {
					msg += fmt.Sprintf("\nBackup: %s", *result.BackupCreated)
				}
				msg = appendEditSymlink(msg, result.Symlink, result.TargetWritten)
				// TEXT prints neither in_place nor message, so without this a
				// reader could not tell the write was not atomic, or why.
				if result.InPlace {
					msg += "\n" + result.Message
				} else {
					msg = appendEditLockWarning(msg, result.Message)
				}
				return msg
			})
			if !result.Success {
				exitFunc(int(goaxi.ExitError))
			}
		},
	}

	cmd.Flags().StringVar(&path, "path", "", "File path (required)")
	cmd.Flags().StringVar(&editsJSON, "edits", "", "JSON array of edits: "+multiEditsExample)
	cmd.Flags().BoolVar(&backup, "backup", true, "Create backup before editing")
	cmd.Flags().BoolVar(&replaceAll, "replace-all", false, replaceAllUsage)
	cmd.MarkFlagRequired("path")
	cmd.MarkFlagRequired("edits")

	return cmd
}

func safeEditCmd() *cobra.Command {
	var path, oldString, newString string
	var backup, dryRun, replaceAll bool

	cmd := &cobra.Command{
		Use:   "safe-edit",
		Short: "Safe edit with backup and dry-run support",
		Long:  "Performs a safe edit with optional backup creation and dry-run mode. --old must match exactly once; an ambiguous match is refused unless --replace-all is set.",
		Run: func(cmd *cobra.Command, args []string) {
			result, err := core.SafeEdit(core.SafeEditOptions{
				Path:        path,
				OldString:   oldString,
				NewString:   newString,
				Backup:      backup,
				DryRun:      dryRun,
				ReplaceAll:  replaceAll,
				AllowedDirs: GetAllowedDirs(),
			})
			if err != nil {
				outputEditError(err, "--old", path)
				return
			}
			OutputResult(result, func() string {
				msg := fmt.Sprintf("Edited %s: %d change(s)", result.Path, result.Changes)
				if result.Backup != "" {
					msg += fmt.Sprintf("\nBackup: %s", result.Backup)
				}
				msg = appendEditSymlink(msg, result.Symlink, result.TargetWritten)
				// TEXT prints neither in_place nor message, so without this a
				// reader could not tell the write was not atomic, or why.
				if result.InPlace {
					msg += "\n" + result.Message
				} else {
					msg = appendEditLockWarning(msg, result.Message)
				}
				if dryRun {
					msg = "[DRY RUN] " + msg
				}
				return msg
			})
		},
	}

	cmd.Flags().StringVar(&path, "path", "", "File path (required)")
	cmd.Flags().StringVar(&oldString, "old", "", "Text to find and replace (required)")
	cmd.Flags().StringVar(&newString, "new", "", newUsage)
	cmd.Flags().BoolVar(&backup, "backup", true, "Create backup before editing")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview changes without applying")
	cmd.Flags().BoolVar(&replaceAll, "replace-all", false, replaceAllUsage)
	cmd.MarkFlagRequired("path")
	cmd.MarkFlagRequired("old")
	cmd.MarkFlagRequired("new")

	return cmd
}

func editFileCmd() *cobra.Command {
	var path, operation, content string
	var line int

	cmd := &cobra.Command{
		Use:   "edit-file",
		Short: "Line-based file editing",
		Long:  "Performs line-based operations: insert, replace, or delete",
		Run: func(cmd *cobra.Command, args []string) {
			// As --new for edit-block: a missing --content read as "" and
			// blanked the line or inserted an empty one, exit 0 (EST-8264).
			if (operation == "insert" || operation == "replace") && !cmd.Flags().Changed("content") {
				emitDiagnostic(activeFmt, activeCompact,
					fmt.Errorf("edit-file --operation %s requires --content", operation),
					goaxi.ExitUsage,
					[]string{`Pass the text: --content "..." (--content "" for an empty line)`})
				return
			}
			result, err := core.EditFile(core.EditFileOptions{
				Path:        path,
				Operation:   operation,
				Line:        line,
				Content:     content,
				ContentSet:  cmd.Flags().Changed("content"),
				AllowedDirs: GetAllowedDirs(),
			})
			if err != nil {
				OutputError(err)
				return
			}
			OutputResult(result, func() string {
				return appendEditSymlink(fmt.Sprintf("%s at line %d: %s", operation, line, result.Message), result.Symlink, result.TargetWritten)
			})
		},
	}

	cmd.Flags().StringVar(&path, "path", "", "File path (required)")
	cmd.Flags().StringVar(&operation, "operation", "", "Operation: insert, replace, delete (required)")
	cmd.Flags().IntVar(&line, "line", 0, "Line number to operate on (required)")
	cmd.Flags().StringVar(&content, "content", "", "Content for insert/replace operations (required for both)")
	cmd.MarkFlagRequired("path")
	cmd.MarkFlagRequired("operation")
	cmd.MarkFlagRequired("line")

	return cmd
}

func searchAndReplaceCmd() *cobra.Command {
	var path, pattern, replacement string
	var regex, dryRun bool
	var fileTypes []string

	cmd := &cobra.Command{
		Use:   "search-and-replace",
		Short: "Search and replace across files",
		Long:  "Performs search and replace across multiple files with regex support",
		Run: func(cmd *cobra.Command, args []string) {
			result, err := core.SearchAndReplace(core.SearchReplaceOptions{
				Path:        path,
				Pattern:     pattern,
				Replacement: replacement,
				Regex:       regex,
				DryRun:      dryRun,
				FileTypes:   fileTypes,
				AllowedDirs: GetAllowedDirs(),
			})
			if err != nil {
				OutputError(err)
				return
			}
			OutputResultAXI(result, nil, func() []string {
				return notWrittenSteps(result.Skipped)
			}, func() string { return searchReplaceText(result) })

			// Nothing written and a regular file or directory could not be read
			// or written (including a matched hard-link refusal) is still an
			// error (epic 16 T1, f048dffc). Only "not a regular file" is a
			// by-design skip: a socket, FIFO or device was never replaceable.
			if result.FilesModified == 0 {
				for _, skipped := range result.Skipped {
					if skipped.Reason == "not a regular file" {
						continue
					}
					exitFunc(int(goaxi.ExitError))
					return
				}
			}
		},
	}

	cmd.Flags().StringVar(&path, "path", "", "Directory to search in (required)")
	cmd.Flags().StringVar(&pattern, "pattern", "", "Search pattern (required)")
	cmd.Flags().StringVar(&replacement, "replacement", "", "Replacement text (required)")
	cmd.Flags().BoolVar(&regex, "regex", false, "Use regex pattern matching")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview changes without applying")
	cmd.Flags().StringSliceVar(&fileTypes, "file-types", nil, "File extensions to include")
	cmd.MarkFlagRequired("path")
	cmd.MarkFlagRequired("pattern")
	cmd.MarkFlagRequired("replacement")

	return cmd
}

// searchReplaceText is search-and-replace's text output. Every file written
// under one unlocked directory carries the same lock note, so a warning line
// already printed is skipped: it used to repeat once per file (epic 25 T2).
func searchReplaceText(result *core.SearchReplaceResult) string {
	msg := fmt.Sprintf("Modified %d files, %d total changes",
		result.FilesModified, result.TotalChanges)
	if result.DryRun {
		msg = "[DRY RUN] " + msg
	}
	printed := map[string]bool{}
	for _, file := range result.Results {
		warning := appendEditLockWarning("", file.Message)
		if warning == "" || printed[warning] {
			continue
		}
		printed[warning] = true
		msg += warning
	}
	// The paths and reasons reach text through the help line, as search's
	// skipped does.
	if n := len(result.Skipped); n > 0 {
		msg += fmt.Sprintf(" (%d skipped)", n)
	}
	// TOON and JSON name the target on each entry; text has no per-file line,
	// so a file changed through a link gets one (epic 37 T3).
	for _, file := range result.Results {
		if file.Symlink {
			msg += "\nSymlink: " + file.Path + " -> " + file.TargetWritten
		}
	}
	return msg
}

// notWrittenSteps is the help line for the matched files search-and-replace
// left unchanged, in the form the archive commands use for failures, capped
// at maxFailedListed reasons. It is empty when nothing was skipped.
func notWrittenSteps(skipped []core.SkippedFile) []string {
	if len(skipped) == 0 {
		return nil
	}
	shown := skipped
	if len(shown) > maxFailedListed {
		shown = shown[:maxFailedListed]
	}
	details := make([]string, len(shown))
	for i, s := range shown {
		details[i] = s.Path + ": " + s.Reason
	}
	step := fmt.Sprintf("Not written (%d): %s", len(skipped), strings.Join(details, "; "))
	if more := len(skipped) - len(shown); more > 0 {
		step += fmt.Sprintf("; and %d more", more)
	}
	return []string{step}
}
