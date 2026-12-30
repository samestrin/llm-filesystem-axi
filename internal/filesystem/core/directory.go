package core

import (
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dustin/go-humanize"
)

// DirectoryEntry represents a file or directory entry
type DirectoryEntry struct {
	Name         string `json:"name"`
	Path         string `json:"path"`
	Type         string `json:"type"` // "file", "directory", "symlink", "pipe", "socket" or "device"
	IsDir        bool   `json:"is_dir"`
	Size         int64  `json:"size"`
	SizeReadable string `json:"size_readable"`
	Mode         string `json:"mode"`
	Permissions  uint32 `json:"permissions"`
	Modified     string `json:"modified"`
	Created      string `json:"created,omitempty"`
	Accessed     string `json:"accessed,omitempty"`
	Extension    string `json:"extension,omitempty"`
	MimeType     string `json:"mime_type,omitempty"`
	IsReadable   bool   `json:"is_readable"`
	IsWritable   bool   `json:"is_writable"`
}

// ListDirectoryOptions contains input parameters for ListDirectory
type ListDirectoryOptions struct {
	Path        string
	ShowHidden  bool
	Pattern     string
	SortBy      string
	Reverse     bool
	Page        int
	PageSize    int
	AllowedDirs []string
}

// ListDirectoryResult represents the result of a directory listing
type ListDirectoryResult struct {
	Path       string           `json:"path"`
	Items      []DirectoryEntry `json:"items"`
	Total      int              `json:"total"`
	Page       int              `json:"page,omitempty"`
	PageSize   int              `json:"page_size,omitempty"`
	TotalPages int              `json:"total_pages,omitempty"`
	Skipped    *SkipReport      `json:"skipped,omitempty"`
}

// listReadDir is os.ReadDir for ListDirectory. It is a variable so a test can
// hand back an entry whose Info fails, which a real filesystem cannot stage.
var listReadDir = os.ReadDir

// ListDirectory lists directory contents
func ListDirectory(opts ListDirectoryOptions) (*ListDirectoryResult, error) {
	if opts.Path == "" {
		return nil, usageErrorf("path is required")
	}
	// Pagination applies only when both --page and --page-size are above 0.
	// A negative value, or one of the pair without the other, listed every
	// entry while echoing the value as honoured (epic 34 T2). Both unset or
	// both 0 is the unpaginated listing and stays.
	if err := refuseNegative("--page", int64(opts.Page)); err != nil {
		return nil, err
	}
	if err := refuseNegative("--page-size", int64(opts.PageSize)); err != nil {
		return nil, err
	}
	if opts.Page > 0 && opts.PageSize == 0 {
		return nil, usageErrorf("--page %d needs --page-size; give both above 0 to paginate, or neither", opts.Page)
	}
	if opts.PageSize > 0 && opts.Page == 0 {
		return nil, usageErrorf("--page-size %d needs --page; give both above 0 to paginate, or neither", opts.PageSize)
	}

	// Normalize and validate path
	normalizedPath, err := NormalizePath(opts.Path)
	if err != nil {
		return nil, fmt.Errorf("invalid path: %w", err)
	}

	if err := ValidatePath(normalizedPath, opts.AllowedDirs); err != nil {
		return nil, err
	}

	// Check if directory exists
	info, err := os.Stat(normalizedPath)
	if err != nil {
		return nil, fmt.Errorf("failed to stat directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("path is not a directory")
	}

	// Read directory entries
	dirEntries, err := listReadDir(normalizedPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read directory: %w", err)
	}

	// Empty, not nil: an empty directory lists as items[0]: / [], not null.
	entries := []DirectoryEntry{}
	var skipped SkipReport
	for _, de := range dirEntries {
		name := de.Name()

		// Skip hidden files unless requested
		if !opts.ShowHidden && strings.HasPrefix(name, ".") {
			continue
		}

		// Apply pattern filter
		if opts.Pattern != "" {
			matched, _ := filepath.Match(opts.Pattern, name)
			if !matched {
				continue
			}
		}

		// Join before Info, so an entry it cannot describe is reported by
		// its full path rather than dropped with no trace (epic 28 T1).
		entryPath := filepath.Join(normalizedPath, name)
		info, err := de.Info()
		if err != nil {
			skipped.add(entryPath, err)
			continue
		}

		// Info is an lstat, so a link, live or dangling, is neither a
		// directory nor a file: it was listed as a file (epic 28 T1).
		// A FIFO, socket or device was listed as a file too, though a write
		// to a FIFO blocks (epic 39 T2).
		entryType := "file"
		switch mode := info.Mode(); {
		case mode&os.ModeSymlink != 0:
			entryType = "symlink"
		case info.IsDir():
			entryType = "directory"
		case mode&os.ModeNamedPipe != 0:
			entryType = "pipe"
		case mode&os.ModeSocket != 0:
			entryType = "socket"
		case mode&os.ModeDevice != 0:
			entryType = "device"
		}

		// Get extension and MIME type for files
		var ext, mimeType string
		if !info.IsDir() {
			ext = filepath.Ext(name)
			if ext != "" {
				mimeType = mime.TypeByExtension(ext)
			}
		}

		// Check access permissions
		isReadable, isWritable := checkAccess(entryPath)

		// Get all timestamps
		created, accessed, modified := GetFileTimestamps(info)

		entry := DirectoryEntry{
			Name:         name,
			Path:         entryPath,
			Type:         entryType,
			IsDir:        info.IsDir(),
			Size:         info.Size(),
			SizeReadable: humanize.Bytes(uint64(info.Size())),
			Mode:         info.Mode().String(),
			Permissions:  uint32(info.Mode().Perm()),
			Modified:     modified.Format("2006-01-02T15:04:05Z07:00"),
			Created:      created.Format("2006-01-02T15:04:05Z07:00"),
			Accessed:     accessed.Format("2006-01-02T15:04:05Z07:00"),
			Extension:    ext,
			MimeType:     mimeType,
			IsReadable:   isReadable,
			IsWritable:   isWritable,
		}
		entries = append(entries, entry)
	}

	// Sort entries
	sortEntries(entries, opts.SortBy, opts.Reverse)

	total := len(entries)

	// Apply pagination
	var totalPages int
	if opts.Page > 0 && opts.PageSize > 0 {
		totalPages = (total + opts.PageSize - 1) / opts.PageSize
		start := (opts.Page - 1) * opts.PageSize
		end := start + opts.PageSize
		if start >= total {
			entries = []DirectoryEntry{}
		} else {
			if end > total {
				end = total
			}
			entries = entries[start:end]
		}
	}

	return &ListDirectoryResult{
		Path:       normalizedPath,
		Items:      entries,
		Total:      total,
		Page:       opts.Page,
		PageSize:   opts.PageSize,
		TotalPages: totalPages,
		Skipped:    skipped.report(),
	}, nil
}

func sortEntries(entries []DirectoryEntry, sortBy string, reverse bool) {
	switch sortBy {
	case "size":
		sort.Slice(entries, func(i, j int) bool {
			if reverse {
				return entries[i].Size > entries[j].Size
			}
			return entries[i].Size < entries[j].Size
		})
	case "modified", "time":
		sort.Slice(entries, func(i, j int) bool {
			if reverse {
				return entries[i].Modified > entries[j].Modified
			}
			return entries[i].Modified < entries[j].Modified
		})
	default: // name
		sort.Slice(entries, func(i, j int) bool {
			if reverse {
				return entries[i].Name > entries[j].Name
			}
			return entries[i].Name < entries[j].Name
		})
	}
}

// TreeNode represents a node in the directory tree
type TreeNode struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
	// Type is "symlink" for a link, which the tree shows as a leaf and does
	// not follow. It is empty for a file or directory.
	Type      string      `json:"type,omitempty"`
	Size      int64       `json:"size,omitempty"`
	Truncated bool        `json:"truncated,omitempty"`
	Children  []*TreeNode `json:"children,omitempty"`
}

// GetDirectoryTreeOptions contains input parameters for GetDirectoryTree
type GetDirectoryTreeOptions struct {
	Path         string
	MaxDepth     int
	ShowHidden   bool
	IncludeFiles bool
	Pattern      string
	AllowedDirs  []string
}

// DefaultTreeDepth is the depth GetDirectoryTree walks when none is given.
const DefaultTreeDepth = 5

// GetDirectoryTreeResult represents the result of a directory tree operation
type GetDirectoryTreeResult struct {
	BasePath     string    `json:"base_path"`
	Tree         *TreeNode `json:"tree"`
	TotalDirs    int       `json:"total_dirs"`
	TotalFiles   int       `json:"total_files"`
	TotalSize    int64     `json:"total_size"`
	DepthLimited int       `json:"depth_limited,omitempty"`
	// EffectiveDepth is the depth the walk used, for the command's hint. It is
	// not printed.
	EffectiveDepth int `json:"-"`
	// Skipped lists what the walk could not read below the root. It is nil
	// when nothing was skipped, so a clean tree carries no marker. An unreadable
	// directory at the depth limit is skipped and is not counted as depth-limited.
	Skipped *SkipReport `json:"skipped,omitempty"`
}

// GetDirectoryTree gets the directory tree structure
func GetDirectoryTree(opts GetDirectoryTreeOptions) (*GetDirectoryTreeResult, error) {
	if opts.Path == "" {
		return nil, usageErrorf("path is required")
	}
	// A negative depth returned the root alone, as if the tree were empty
	// (epic 34 T2). 0 keeps its meaning, the default depth.
	if err := refuseNegative("--depth", int64(opts.MaxDepth)); err != nil {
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

	maxDepth := opts.MaxDepth
	if maxDepth == 0 {
		maxDepth = DefaultTreeDepth
	}

	var totalDirs, totalFiles, depthLimited int
	var totalSize int64
	var skipped SkipReport

	root, err := buildTree(normalizedPath, 0, maxDepth, opts.ShowHidden, opts.IncludeFiles, opts.Pattern, &totalDirs, &totalFiles, &totalSize, &depthLimited, &skipped)
	if err != nil {
		return nil, err
	}

	// Strip base path prefix from all nodes to reduce output size
	basePath := normalizedPath + "/"
	stripBasePath(root, basePath)
	root.Path = "."

	return &GetDirectoryTreeResult{
		BasePath:       normalizedPath,
		Tree:           root,
		TotalDirs:      totalDirs,
		TotalFiles:     totalFiles,
		TotalSize:      totalSize,
		DepthLimited:   depthLimited,
		EffectiveDepth: maxDepth,
		Skipped:        skipped.report(),
	}, nil
}

// stripBasePath removes the base path prefix from all nodes in the tree
func stripBasePath(node *TreeNode, basePath string) {
	node.Path = strings.TrimPrefix(node.Path, basePath)
	for _, child := range node.Children {
		stripBasePath(child, basePath)
	}
}

// treeReadDir is os.ReadDir for buildTree and its depth probes. It is a variable
// so a test can hand back an entry whose Info fails, a race a real filesystem
// cannot stage.
var treeReadDir = os.ReadDir

// treeEntryVisible applies the walk's filters to one entry. The boolean says
// whether the walk would show it; an Info error is returned so both the walk and
// a depth probe can report the entry instead of silently dropping it.
func treeEntryVisible(path string, entry os.DirEntry, showHidden, includeFiles bool, pattern string) (bool, error) {
	name := entry.Name()
	if !showHidden && strings.HasPrefix(name, ".") {
		return false, nil
	}

	// A link is shown as a leaf and never followed, so a link back to an
	// ancestor cannot loop and nothing behind a link is counted (epic 28 T3).
	// A directory or dangling link always shows; a file link is a file to the
	// filters below.
	if entry.Type()&os.ModeSymlink != 0 {
		childPath := filepath.Join(path, name)
		if target, err := os.Stat(childPath); err == nil && !target.IsDir() {
			if !includeFiles {
				return false, nil
			}
			if pattern != "" {
				if matched, _ := filepath.Match(pattern, name); !matched {
					return false, nil
				}
			}
		}
		return true, nil
	}

	entryInfo, err := entry.Info()
	if err != nil {
		return false, err
	}
	if !entryInfo.IsDir() {
		if !includeFiles {
			return false, nil
		}
		if pattern != "" {
			if matched, _ := filepath.Match(pattern, name); !matched {
				return false, nil
			}
		}
	}
	return true, nil
}

func buildTree(path string, depth, maxDepth int, showHidden, includeFiles bool, pattern string, totalDirs, totalFiles *int, totalSize *int64, depthLimited *int, skipped *SkipReport) (*TreeNode, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("failed to stat: %w", err)
	}

	node := &TreeNode{
		Name:  filepath.Base(path),
		Path:  path,
		IsDir: info.IsDir(),
		Size:  info.Size(),
	}

	if !info.IsDir() {
		*totalFiles++
		*totalSize += info.Size()
		return node, nil
	}

	*totalDirs++

	if depth >= maxDepth {
		entries, err := treeReadDir(path)
		if err != nil {
			if depth == 0 {
				return nil, fmt.Errorf("path is not readable: %w", err)
			}
			skipped.add(path, err)
			return node, nil
		}
		for _, entry := range entries {
			visible, err := treeEntryVisible(path, entry, showHidden, includeFiles, pattern)
			if err != nil {
				skipped.add(filepath.Join(path, entry.Name()), err)
				continue
			}
			if visible {
				node.Truncated = true
				*depthLimited++
				break
			}
		}
		return node, nil
	}

	entries, err := treeReadDir(path)
	if err != nil {
		if depth == 0 {
			return nil, fmt.Errorf("path is not readable: %w", err)
		}
		// The directory stays in the tree, but it is not empty as far as
		// anyone knows, so say it was not read (epic 23 T4).
		skipped.add(path, err)
		return node, nil
	}

	for _, entry := range entries {
		visible, err := treeEntryVisible(path, entry, showHidden, includeFiles, pattern)
		if err != nil {
			skipped.add(filepath.Join(path, entry.Name()), err)
			continue
		}
		if !visible {
			continue
		}

		name := entry.Name()
		childPath := filepath.Join(path, name)
		if entry.Type()&os.ModeSymlink != 0 {
			node.Children = append(node.Children, &TreeNode{Name: name, Path: childPath, Type: "symlink"})
			continue
		}

		child, err := buildTree(childPath, depth+1, maxDepth, showHidden, includeFiles, pattern, totalDirs, totalFiles, totalSize, depthLimited, skipped)
		if err != nil {
			// The entry vanished or changed between ReadDir and stat.
			skipped.add(childPath, err)
			continue
		}

		node.Children = append(node.Children, child)
	}

	return node, nil
}

// checkAccess checks if a file/directory is readable and writable. A
// non-regular entry is never opened: os.Open on a FIFO blocks until a writer
// connects, which hung list-directory (epic 31 F1). Its access is then
// unchecked, so it reports neither readable nor writable.
func checkAccess(path string) (readable bool, writable bool) {
	info, err := os.Stat(path)
	if err != nil {
		return false, false
	}

	if info.IsDir() {
		// Non-blocking, and checked again, in case the path was swapped for
		// a FIFO after the stat above.
		if dir, err := openNonBlocking(path); err == nil {
			if fi, err := dir.Stat(); err == nil && fi.IsDir() {
				readable = true
			}
			dir.Close()
		}
		// For directories, check write permission via mode
		return readable, info.Mode().Perm()&0200 != 0
	}

	// Stat followed any link, so info describes what an open would reach.
	if !info.Mode().IsRegular() {
		return false, false
	}

	// openRegularFile cannot block and refuses an entry swapped for a FIFO
	// after the stat above.
	if file, err := openRegularFile(path); err == nil {
		file.Close()
		readable = true
	}

	// For files, try opening with write flag, without blocking either
	if file, err := openWriteNonBlocking(path); err == nil {
		if fi, err := file.Stat(); err == nil && fi.Mode().IsRegular() {
			writable = true
		}
		file.Close()
	}

	return readable, writable
}
