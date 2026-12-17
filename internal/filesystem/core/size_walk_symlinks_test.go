package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Epic 46 T2: the size walks do not follow a link, so a link to a large file
// was listed and counted at the size of its own target text, a file that is
// not there. find-large-files and get-disk-usage leave every link out of their
// lists and totals and say how many they left out in symlinks, which is
// omitted when zero as skipped is.
func sizeWalkTree(t *testing.T, withLinks bool) string {
	t.Helper()
	outside := t.TempDir()
	big := filepath.Join(outside, "big.bin")
	if err := os.WriteFile(big, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "small.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if withLinks {
		if err := os.Symlink(big, filepath.Join(root, "big-link")); err != nil {
			t.Skip("symlinks unavailable:", err)
		}
		if err := os.Symlink(outside, filepath.Join(root, "dir-link")); err != nil {
			t.Skip("symlinks unavailable:", err)
		}
	}
	return root
}

func jsonFields(t *testing.T, v any) map[string]json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestFindLargeFilesLeavesLinksOutAndCountsThem(t *testing.T) {
	root := sizeWalkTree(t, true)
	res, err := FindLargeFiles(FindLargeFilesOptions{Path: root, MinSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.Files {
		if strings.HasSuffix(f.Path, "-link") {
			t.Errorf("link %s listed in files", f.Path)
		}
	}
	if res.Total != 1 || len(res.Files) != 1 {
		t.Errorf("total = %d, files = %d, want only small.txt", res.Total, len(res.Files))
	}
	if res.Symlinks != 2 {
		t.Errorf("symlinks = %d, want 2", res.Symlinks)
	}
	if _, ok := jsonFields(t, res)["symlinks"]; !ok {
		t.Error("symlinks field missing from the output")
	}
}

func TestGetDiskUsageLeavesLinksOutAndCountsThem(t *testing.T) {
	root := sizeWalkTree(t, true)
	res, err := GetDiskUsage(DiskUsageOptions{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	if res.TotalFiles != 1 || res.TotalSize != 5 {
		t.Errorf("total_files = %d, total_size = %d, want 1 and 5 (small.txt alone)", res.TotalFiles, res.TotalSize)
	}
	if res.Symlinks != 2 {
		t.Errorf("symlinks = %d, want 2", res.Symlinks)
	}
	if _, ok := jsonFields(t, res)["symlinks"]; !ok {
		t.Error("symlinks field missing from the output")
	}
}

func TestSizeWalksWithoutLinksOmitSymlinks(t *testing.T) {
	root := sizeWalkTree(t, false)
	large, err := FindLargeFiles(FindLargeFilesOptions{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := jsonFields(t, large)["symlinks"]; ok {
		t.Error("find-large-files printed symlinks for a tree with no links")
	}
	usage, err := GetDiskUsage(DiskUsageOptions{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := jsonFields(t, usage)["symlinks"]; ok {
		t.Error("get-disk-usage printed symlinks for a tree with no links")
	}
}
