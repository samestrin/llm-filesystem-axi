package commands

import (
	"fmt"
	"strings"

	"github.com/samestrin/llm-filesystem-axi/internal/filesystem/core"
	"github.com/spf13/cobra"
)

func addDirectoryCommands(rootCmd *cobra.Command) {
	rootCmd.AddCommand(listDirectoryCmd())
	rootCmd.AddCommand(getDirectoryTreeCmd())
}

func listDirectoryCmd() *cobra.Command {
	var path, pattern, sortBy string
	var showHidden, reverse bool
	var page, pageSize int

	cmd := &cobra.Command{
		Use:   "list-directory",
		Short: "List directory contents",
		Long:  "Lists the contents of a directory with filtering, sorting, and pagination",
		Run: func(cmd *cobra.Command, args []string) {
			result, err := core.ListDirectory(core.ListDirectoryOptions{
				Path:        path,
				ShowHidden:  showHidden,
				Pattern:     pattern,
				SortBy:      sortBy,
				Reverse:     reverse,
				Page:        page,
				PageSize:    pageSize,
				AllowedDirs: GetAllowedDirs(),
			})
			if err != nil {
				OutputError(err)
				return
			}
			OutputResultAXI(result,
				map[string][]string{"items": {"name", "type", "size_readable"}},
				func() []string { return listDirectoryHelp(result, pattern) },
				func() string { return listDirectoryText(result) })
		},
	}

	cmd.Flags().StringVar(&path, "path", "", "Directory path (required)")
	cmd.Flags().BoolVar(&showHidden, "show-hidden", false, "Show hidden files")
	cmd.Flags().StringVar(&pattern, "pattern", "", "Filename filter pattern")
	cmd.Flags().StringVar(&sortBy, "sort-by", "name", "Sort by: name, size, modified")
	cmd.Flags().BoolVar(&reverse, "reverse", false, "Reverse sort order")
	cmd.Flags().IntVar(&page, "page", 0, "Page number for pagination")
	cmd.Flags().IntVar(&pageSize, "page-size", 0, "Items per page")
	cmd.MarkFlagRequired("path")

	return cmd
}

// listDirectoryHelp is list-directory's help lines. pattern is the --pattern
// flag, offered for removal only when it was passed.
func listDirectoryHelp(result *core.ListDirectoryResult, pattern string) []string {
	// Nothing was listed, so there is nothing to read. Point at
	// the reasons a directory looks empty when it is not, each
	// only when it applies: an unfiltered listing used to offer
	// "remove --pattern" to a caller who never passed one,
	// which is a help line they cannot act on (AC10). An entry
	// it could not stat comes first, since that, not a hidden
	// file, may be why the listing is short (epic 28 T1).
	steps := skippedHint(result.Skipped)
	if result.Total == 0 {
		steps = append(steps,
			"Include hidden entries: llm-filesystem list-directory --path "+result.Path+" --show-hidden")
		if pattern != "" {
			steps = append(steps, "Drop the filter: remove --pattern to list everything.")
		}
		return steps
	}
	// read-file refuses a directory, pipe, socket or device, so the hint
	// follows a listed regular file only (epic 42 T2).
	for _, e := range result.Items {
		if e.Type == "file" {
			steps = append(steps, "Read a listed file: llm-filesystem read-file --path <path>")
			break
		}
	}
	return append(steps, "Add --full for all fields (path, mode, timestamps, ...).")
}

// listDirectoryText is list-directory's text format.
func listDirectoryText(result *core.ListDirectoryResult) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Directory: %s (%d entries)%s\n\n", result.Path, result.Total, skippedNote(result.Skipped)))
	for _, e := range result.Items {
		typeIndicator := " "
		switch {
		case e.IsDir:
			typeIndicator = "/"
		case e.Type == "pipe", e.Type == "socket", e.Type == "device":
			// Text printed no kind, so a pipe read as a file (epic 39 T2).
			typeIndicator = " [" + e.Type + "]"
		}
		sb.WriteString(fmt.Sprintf("%s%s  %d  %s\n",
			e.Name, typeIndicator, e.Size, e.Modified))
	}
	if result.TotalPages > 0 {
		sb.WriteString(fmt.Sprintf("\nPage %d/%d", result.Page, result.TotalPages))
	}
	return sb.String()
}

func getDirectoryTreeCmd() *cobra.Command {
	var path, pattern string
	var maxDepth int
	var showHidden, includeFiles bool

	cmd := &cobra.Command{
		Use:   "get-directory-tree",
		Short: "Get directory tree structure",
		Long:  "Returns the directory tree structure with optional depth and filtering",
		Run: func(cmd *cobra.Command, args []string) {
			result, err := core.GetDirectoryTree(core.GetDirectoryTreeOptions{
				Path:         path,
				MaxDepth:     maxDepth,
				ShowHidden:   showHidden,
				IncludeFiles: includeFiles,
				Pattern:      pattern,
				AllowedDirs:  GetAllowedDirs(),
			})
			if err != nil {
				OutputError(err)
				return
			}
			OutputResultAXI(result,
				map[string][]string{"children": {"name", "is_dir", "type", "size", "truncated"}},
				func() []string {
					// This step describes the output rather than acting on a
					// result, so it stays valid for an empty tree. What the
					// walk could not read leads, as it does for the searches.
					steps := skippedHint(result.Skipped)
					if result.DepthLimited > 0 {
						noun, verb := "directories", "were"
						if result.DepthLimited == 1 {
							noun, verb = "directory", "was"
						}
						steps = append(steps, fmt.Sprintf("%d %s at --depth %d %s not expanded: raise --depth",
							result.DepthLimited, noun, result.EffectiveDepth, verb))
					}
					return append(steps, "Add --full for all fields (path, mode, timestamps, ...).")
				},
				func() string {
					var sb strings.Builder
					sb.WriteString(fmt.Sprintf("Tree: %s%s\n", result.BasePath, skippedNote(result.Skipped)))
					sb.WriteString(fmt.Sprintf("Dirs: %d, Files: %d, Size: %d bytes\n\n",
						result.TotalDirs, result.TotalFiles, result.TotalSize))
					printTree(&sb, result.Tree, "", true)
					return sb.String()
				})
		},
	}

	cmd.Flags().StringVar(&path, "path", "", "Root directory path (required)")
	cmd.Flags().IntVar(&maxDepth, "depth", core.DefaultTreeDepth, "Maximum depth to traverse")
	cmd.Flags().BoolVar(&showHidden, "show-hidden", false, "Show hidden files")
	cmd.Flags().BoolVar(&includeFiles, "include-files", false, "Include files in tree")
	cmd.Flags().StringVar(&pattern, "pattern", "", "File pattern filter")
	cmd.MarkFlagRequired("path")

	return cmd
}

func printTree(sb *strings.Builder, node *core.TreeNode, prefix string, isLast bool) {
	if node == nil {
		return
	}

	connector := "├── "
	if isLast {
		connector = "└── "
	}

	sb.WriteString(prefix + connector + node.Name)
	if node.IsDir {
		sb.WriteString("/")
	} else if node.Type == "symlink" {
		sb.WriteString(" (symlink)")
	}
	sb.WriteString("\n")

	childPrefix := prefix
	if isLast {
		childPrefix += "    "
	} else {
		childPrefix += "│   "
	}

	for i, child := range node.Children {
		printTree(sb, child, childPrefix, i == len(node.Children)-1)
	}
}
