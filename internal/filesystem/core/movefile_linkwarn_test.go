package core

import "testing"

// Epic 40 T2: the relative_target_may_break warning tested the link text with
// filepath.IsAbs, which on Windows calls a rooted target such as `\data\x`
// relative and so warned about a link whose meaning cannot change with its
// directory. The rootedness check is a pure function of the text and the
// platform's rules, so the Linux and macOS runners pin the Windows rules too;
// CI has no native Windows test job.
func TestTargetIsRootedFollowsThePlatformRules(t *testing.T) {
	for _, tc := range []struct {
		target  string
		windows bool
		want    bool
	}{
		{"/etc/hosts", false, true},
		{"real.txt", false, false},
		{"../real.txt", false, false},
		{`C:\data\x`, false, false}, // an ordinary relative name on Unix
		{`\data\x`, false, false},
		{"", false, false},

		{`C:\data\x`, true, true},
		{`c:/data/x`, true, true},
		{`\data\x`, true, true},
		{`/data/x`, true, true},
		{`\\server\share\x`, true, true},
		{`\\?\C:\data\x`, true, true},
		{`C:data\x`, true, false}, // drive-relative: not anchored to a root
		{`..\real.txt`, true, false},
		{"real.txt", true, false},
		{"", true, false},
	} {
		if got := targetIsRooted(tc.target, tc.windows); got != tc.want {
			t.Errorf("targetIsRooted(%q, windows=%v) = %v, want %v", tc.target, tc.windows, got, tc.want)
		}
	}
}
