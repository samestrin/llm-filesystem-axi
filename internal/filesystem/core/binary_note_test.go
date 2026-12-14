package core

import "testing"

// Epic 42 T2: quoting the binary note's path is for paths the shell would
// split or expand. A path of only safe characters must keep the note it had,
// byte for byte, so callers matching today's text see no change.
func TestBinaryNotePlainPathUnchanged(t *testing.T) {
	path := "/data/build-1.2/img_v2+x:y,z@a%b=c.bin"
	want := "binary file: content not returned. Inspect it with a hex dump: xxd " + path + " | head"
	if got := binaryNote(path); got != want {
		t.Errorf("binaryNote(%q) = %q, want %q", path, got, want)
	}
}
