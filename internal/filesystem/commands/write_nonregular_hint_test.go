//go:build !windows

package commands

import (
	"encoding/json"
	"strings"
	"testing"
)

const nonRegularWriteHint = "Write to a regular file: a pipe, socket or device cannot be written"

// Epic 42 T1: write-file and large-write-file refused a pipe, socket or device
// with "Check the flags and what they mean", though no flag was wrong. The help
// must name the destination instead, in both formats, while the message and
// exit 1 stay as the docs pin them (docs_truth_test.go).
func TestNonRegularWriteRefusalHintsAtTheDestination(t *testing.T) {
	for _, cmd := range []string{"write-file", "large-write-file"} {
		t.Run(cmd+"/toon", func(t *testing.T) {
			fifo := fifoIn(t, t.TempDir(), "pipe")
			got := runCLIWithDeadline(t, cmd, "--path", fifo, "--content", "x")
			if got.code != 1 {
				t.Errorf("exit = %d, want 1", got.code)
			}
			if !strings.Contains(got.stdout, "message: \"not a regular file: "+fifo+"\"") {
				t.Errorf("message changed:\n%s", got.stdout)
			}
			if !helpNames(got.stdout, nonRegularWriteHint) {
				t.Errorf("help does not name the destination:\n%s", tail(got.stdout, 2))
			}
			if helpNames(got.stdout, "--help") {
				t.Errorf("help still points at the flags:\n%s", tail(got.stdout, 2))
			}
		})
		t.Run(cmd+"/json", func(t *testing.T) {
			fifo := fifoIn(t, t.TempDir(), "pipe")
			got := runCLIWithDeadline(t, "--format", "json", cmd, "--path", fifo, "--content", "x")
			assertNotRegularRefusal(t, got, fifo)
			var doc struct {
				Message   string   `json:"message"`
				NextSteps []string `json:"next_steps"`
			}
			if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
				t.Fatalf("not one JSON document: %v: %q", err, got.stdout)
			}
			if doc.Message != "not a regular file: "+fifo {
				t.Errorf("message = %q, want %q", doc.Message, "not a regular file: "+fifo)
			}
			if len(doc.NextSteps) != 1 || doc.NextSteps[0] != nonRegularWriteHint {
				t.Errorf("next_steps = %q, want [%q]", doc.NextSteps, nonRegularWriteHint)
			}
		})
	}
}

// Epic 42 T1: errNotRegularFile is shared with read-file, extract-lines and the
// copy commands, so the write hint must not leak onto them. read-file on a FIFO
// keeps the generic hint.
func TestReadFileOnAFIFOKeepsTheGenericHint(t *testing.T) {
	fifo := fifoIn(t, t.TempDir(), "pipe")
	got := runCLIWithDeadline(t, "--format", "json", "read-file", "--path", fifo)
	assertNotRegularRefusal(t, got, fifo)
	var doc struct {
		NextSteps []string `json:"next_steps"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &doc); err != nil {
		t.Fatalf("not one JSON document: %v: %q", err, got.stdout)
	}
	want := "Check the flags and what they mean: llm-filesystem read-file --help"
	if len(doc.NextSteps) != 1 || doc.NextSteps[0] != want {
		t.Errorf("next_steps = %q, want [%q]", doc.NextSteps, want)
	}
}
