//go:build !windows

package core

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
)

// Epic 41 T1: CopyFile and MoveFile renamed a regular file over a pipe or a
// socket at the destination and reported success. Each is now refused with
// the error write-file uses, before anything is written: the entry keeps its
// kind and the source stays where it was. The names are short because
// t.TempDir puts them in the path, and a socket path is limited to about 100
// bytes.
func TestCopyMoveDestKind(t *testing.T) {
	makers := map[string]func(t *testing.T, path string){
		"fifo": func(t *testing.T, path string) {
			if err := makeFIFO(path); err != nil {
				t.Skip("mkfifo unavailable:", err)
			}
		},
		"socket": func(t *testing.T, path string) {
			l, err := net.Listen("unix", path)
			if err != nil {
				t.Skip("unix socket unavailable:", err)
			}
			t.Cleanup(func() { l.Close() })
		},
	}
	ops := map[string]func(src, dst string) error{
		"copy": func(src, dst string) error {
			_, err := CopyFile(CopyFileOptions{Source: src, Destination: dst})
			return err
		},
		"move": func(src, dst string) error {
			_, err := MoveFile(MoveFileOptions{Source: src, Destination: dst})
			return err
		},
	}
	for kind, mk := range makers {
		for op, run := range ops {
			t.Run(op+"/"+kind, func(t *testing.T) {
				dir := t.TempDir()
				src := filepath.Join(dir, "src.txt")
				if err := os.WriteFile(src, []byte("payload"), 0o644); err != nil {
					t.Fatal(err)
				}
				dst := filepath.Join(dir, "d")
				mk(t, dst)
				before, err := os.Lstat(dst)
				if err != nil {
					t.Fatal(err)
				}

				err = run(src, dst)
				if !errors.Is(err, errNotRegularFile) {
					t.Fatalf("err = %v, want %v", err, errNotRegularFile)
				}
				if want := "not a regular file: " + dst; err.Error() != want {
					t.Errorf("err = %q, want %q", err.Error(), want)
				}
				after, err := os.Lstat(dst)
				if err != nil {
					t.Fatalf("the destination is gone: %v", err)
				}
				if after.Mode().Type() != before.Mode().Type() {
					t.Errorf("destination type = %v, want it unchanged at %v", after.Mode().Type(), before.Mode().Type())
				}
				if data, err := os.ReadFile(src); err != nil || string(data) != "payload" {
					t.Errorf("source = %q, %v; want it intact", data, err)
				}
			})
		}
	}
}
