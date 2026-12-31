package commands

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Epic 10 T6 swept the docs to the truth after T1-T5 closed four gaps. Three
// claims had no guard and could rot back the same way the command count and
// the stderr sentence did:
//
//  1. The one remaining principle 7 gap (no session-end capture) must carry
//     its reason — this CLI keeps no session history — wherever it is stated.
//     A gap without a reason reads as an oversight, which is exactly what the
//     owner asked about on 2026-11-13.
//  2. The reference doc and the agent-facing docs must state the T5 gate:
//     move-file and copy-file need --confirm to replace an existing
//     destination. Saying only "deletes need --confirm" sends an agent into a
//     silent overwrite it was told was safe.
//  3. The docs that describe search must say the totals stay exact past
//     --max-results and a capped result carries truncated: true. The old
//     behaviour reported the cap as the total; a doc that stays silent about
//     the marker lets an agent read a capped list as complete.

// sessionEndReasonProblems returns one message per gap item that names the
// session-end gap without its reason, and a message if no item names it at
// all (the gap is still open; dropping it from the list is a deliberate edit
// that must update this test, not a silent pass).
func sessionEndReasonProblems(gaps []string) []string {
	var out []string
	found := false
	for _, g := range gaps {
		if !strings.Contains(g, "session-end capture") {
			continue
		}
		found = true
		if !strings.Contains(g, "keeps no session history") {
			out = append(out, "the session-end gap is stated without its reason (this CLI keeps no session history): "+g)
		}
	}
	if !found {
		out = append(out, "no gap item names the session-end capture gap; it is still open, so the list must state it with its reason")
	}
	return out
}

// Defends T6's "Done when": every known-gaps line maps to a test or a stated
// reason. The session-end gap is the one that stays, so its reason must be
// present in the README bullet, the catalog exception item and the audit.
func TestSessionEndGapStatesItsReason(t *testing.T) {
	readme, err := os.ReadFile("../../../README.md")
	if err != nil {
		t.Fatalf("reading README.md: %v", err)
	}
	entry, err := os.ReadFile("../../../docs/axi-catalog-entry.yaml")
	if err != nil {
		t.Fatalf("reading docs/axi-catalog-entry.yaml: %v", err)
	}
	for _, msg := range sessionEndReasonProblems(readmeGapBullets(string(readme))) {
		t.Error("README.md: " + msg)
	}
	for _, msg := range sessionEndReasonProblems(catalogExceptionItems(string(entry))) {
		t.Error("docs/axi-catalog-entry.yaml: " + msg)
	}
	audit, err := os.ReadFile("../../../docs/axi-audit.md")
	if err != nil {
		t.Fatalf("reading docs/axi-audit.md: %v", err)
	}
	if !strings.Contains(string(audit), "session-end capture") || !strings.Contains(string(audit), "keeps no session history") {
		t.Error("docs/axi-audit.md must name the remaining session-end capture gap and its reason (this CLI keeps no session history)")
	}
}

// Defends the CHANGELOG's "New tests pin each of those claims": the setup
// help's session-end sentence is the one non-doc line T6 changed, and without
// this guard it could rot back to the bare "Session-end capture is not set up"
// with the whole suite still green (Reviewer finding on PR #72, Medium).
// Reads the help text off the command itself, so it pins what --help prints.
func TestSetupHelpStatesSessionEndReason(t *testing.T) {
	// The Long text is hard-wrapped in the source; --help renders it as
	// prose, so match on the whitespace-normalised text.
	long := strings.Join(strings.Fields(setupCmd().Long), " ")
	if !strings.Contains(long, "Session-end capture is not set up") || !strings.Contains(long, "keeps no session history") {
		t.Error("setup --help must state the session-end gap with its reason (this CLI keeps no session history)")
	}
}

// Proves the reason guard can fail: the gap without its reason, and a list
// that dropped the gap entirely, must both be flagged; the reasoned gap passes.
func TestSessionEndReasonGuardFlagsMissingReason(t *testing.T) {
	reasoned := "Principle 7: setup registers three agents; there is no session-end capture, because this CLI keeps no session history"
	if p := sessionEndReasonProblems([]string{reasoned}); len(p) != 0 {
		t.Errorf("the reasoned gap was flagged: %v", p)
	}
	bare := "Principle 7: setup registers three agents; there is no session-end capture"
	if p := sessionEndReasonProblems([]string{bare}); len(p) != 1 {
		t.Errorf("the unreasoned gap gave %d problems, want 1: %v", len(p), p)
	}
	if p := sessionEndReasonProblems([]string{"write-file replaces an existing destination without --confirm"}); len(p) != 1 {
		t.Errorf("a list that dropped the gap gave %d problems, want 1: %v", len(p), p)
	}
}

// overwriteGateProblems returns one message per missing part of the T5 gate
// statement: both command names, the existing-destination condition and
// --confirm. All three together are the claim; any one alone is not.
func overwriteGateProblems(body string) []string {
	var out []string
	for _, want := range []string{"`move-file` and `copy-file`", "when the destination already exists", "--confirm"} {
		if !strings.Contains(body, want) {
			out = append(out, "missing "+want+" from the move/copy overwrite gate statement")
		}
	}
	return out
}

// Defends T5's behaviour in the docs an agent actually reads: the reference
// doc, the routing guide and the on-demand skill all said only "deletes need
// --confirm" while the code already refused an unconfirmed overwrite. The
// routing guide states the gate in several places, so
// TestAgentsDocStatesTheGateInEachLocation checks each of those alone.
func TestDocsStateTheMoveCopyOverwriteGate(t *testing.T) {
	for _, doc := range []string{
		"../../../docs/llm-filesystem-commands.md",
		"../../../integrations/claude-code/skill/SKILL.md",
	} {
		body, err := os.ReadFile(doc)
		if err != nil {
			t.Fatalf("reading %s: %v", doc, err)
		}
		for _, msg := range overwriteGateProblems(string(body)) {
			t.Errorf("%s: %s", doc, msg)
		}
	}
}

// extractGate matches a statement that extract-archive is gated when it would
// replace a file. The clause must stay in one sentence: extract-archive named
// in one and the sync-directories gate in the next is not the claim.
var extractGate = regexp.MustCompile(`extract-archive[^.;]*would replace a file`)

// gateNegation matches wording that turns a --confirm gate into its opposite.
// Test it only on a gate claim, never on a whole doc: the docs correctly say
// "refuse to run without --confirm" elsewhere.
var gateNegation = regexp.MustCompile(`(?i)(?:\bnot|n['’]t|\bnever|\bno longer) (?:\w+ )?(?:need|require)|\b(?:needs?|requires?) no\b|\bwithout --confirm`)

// plainProse returns text without its line wrapping, backticks and bold marks.
func plainProse(text string) string {
	return strings.NewReplacer("`", "", "**", "").Replace(strings.Join(strings.Fields(text), " "))
}

// statesExtractGate reports whether body says so, whatever its line wrapping
// and backticks. One negated claim fails it, even beside a correct one.
func statesExtractGate(body string) bool {
	claims := extractGate.FindAllString(plainProse(body), -1)
	for _, claim := range claims {
		if gateNegation.MatchString(claim) {
			return false
		}
	}
	return len(claims) > 0
}

// Defends epic 50's gate in every list of gated commands. extract-archive once
// replaced files and only counted them, so the lists left it out; a list that
// still does tells a caller that extracting over their files needs no
// --confirm. The README states the gate twice, so each place is checked alone:
// one of them being right must not hide the other.
func TestDocsStateTheExtractOverwriteGate(t *testing.T) {
	read := func(path string) string {
		t.Helper()
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		return string(body)
	}
	readme := read("../../../README.md")
	limits := ""
	for _, line := range strings.Split(readme, "\n") {
		if strings.HasPrefix(line, "Deletes and overwrites are gated.") {
			limits = line
		}
	}
	for where, body := range map[string]string{
		"README.md, the \"Deletes and overwrites are gated\" paragraph": limits,
		"README.md, the known gaps":                                     strings.Join(readmeGapBullets(readme), "\n"),
		"docs/axi-catalog-entry.yaml, the exception":                    strings.Join(catalogExceptionItems(read("../../../docs/axi-catalog-entry.yaml")), "\n"),
		"docs/llm-filesystem-commands.md":                               read("../../../docs/llm-filesystem-commands.md"),
		"integrations/cli/AGENTS.md, the --confirm paragraph":           agentsGateParagraph(read("../../../integrations/cli/AGENTS.md")),
		"integrations/claude-code/skill/SKILL.md":                       read("../../../integrations/claude-code/skill/SKILL.md"),
	} {
		if !statesExtractGate(body) {
			t.Errorf("%s does not say extract-archive needs --confirm when it would replace a file", where)
		}
	}
}

// Proves the extract gate guard can fail: the pre-epic-50 list, which gated
// sync-directories but not extract-archive, must not pass.
func TestExtractGateGuardFlagsMissingStatement(t *testing.T) {
	stale := "`extract-archive` checks the archive first. `sync-directories` needs `--confirm` when it would replace a file."
	if statesExtractGate(stale) {
		t.Error("a list that gates only sync-directories passed the extract gate guard")
	}
	for _, negated := range []string{
		"`extract-archive` does not need `--confirm` when it would replace a file.",
		"`extract-archive` doesn't require `--confirm` when it would replace a file.",
		"`extract-archive` needs no `--confirm` when it would replace a file.",
		"`extract-archive` runs without `--confirm` when it would replace a file.",
		"`extract-archive` needs `--confirm` when it would replace a file. `extract-archive` does not need `--confirm` when it would replace a file.",
	} {
		if statesExtractGate(negated) {
			t.Errorf("a negated extract gate passed the guard: %s", negated)
		}
	}
	// A negation outside the matched claim is about something else.
	elsewhere := "Deletes refuse to run without `--confirm`. `extract-archive` needs `--confirm` when it would replace a file."
	if !statesExtractGate(elsewhere) {
		t.Error("a correct 'without --confirm' in another sentence flagged the extract gate statement")
	}
	full := "`extract-archive` needs `--confirm` when it\nwould replace a file."
	if !statesExtractGate(full) {
		t.Error("the full extract gate statement was flagged")
	}
}

// extractLateFileProblems returns one message per missing part of the epic 56
// claim and one per stale mitigation claim: the exit-2 refusal covers the
// replacements the entry-list scan finds before extraction starts, and a file
// that appears at a target after the scan fails its entry instead of being
// replaced. T1 (#245) made the unconfirmed install exclusive — a complete
// beside-the-target temp file is hard-linked into place and a late target
// wins — so the docs may no longer call the extract-archive write-time recheck
// "a mitigation, not an atomic guarantee". The sync-directories paragraph
// keeps its own still-true mitigation wording, so the stale-phrase check is
// scoped to paragraphs that also talk about extraction.
func extractLateFileProblems(body string) []string {
	var out []string
	flat := strings.Join(strings.Fields(body), " ")
	for _, want := range []string{
		"before extraction starts",
		"a file that appears at a target after the scan",
		"fails that entry with exit `1` instead of being replaced",
	} {
		if !strings.Contains(flat, want) {
			out = append(out, "missing "+want+" from the extract late-file statement")
		}
	}
	for _, para := range strings.Split(body, "\n\n") {
		np := strings.Join(strings.Fields(para), " ")
		if strings.Contains(np, "extract") && strings.Contains(np, "mitigation, not an atomic guarantee") {
			out = append(out, `still calls the extract-archive write-time recheck "a mitigation, not an atomic guarantee"`)
		}
	}
	return out
}

// Defends epic 56 T2: T1 stopped extract-archive replacing a target that
// appeared after the scan, but all three docs still told agents the write-time
// recheck is "a mitigation, not an atomic guarantee" — true of the os.Create
// it replaced, not of the exclusive install. An agent trusting the old
// sentence treats a silent replacement as still possible where the binary now
// fails the entry, and the docs miss the one guarantee T1 added.
func TestDocsStateTheExtractLateFileRule(t *testing.T) {
	for _, doc := range []string{
		"../../../README.md",
		"../../../docs/llm-filesystem-commands.md",
		"../../../integrations/cli/AGENTS.md",
	} {
		body, err := os.ReadFile(doc)
		if err != nil {
			t.Fatalf("reading %s: %v", doc, err)
		}
		for _, msg := range extractLateFileProblems(string(body)) {
			t.Errorf("%s: %s", doc, msg)
		}
	}
}

// Proves the extract late-file guard can fail: the pre-T1 mitigation sentence
// is flagged when it sits beside extract-archive, the identical phrase in a
// sync-directories paragraph is not, and a doc silent on the claim is flagged
// on all three parts and on none of them as a mitigation.
func TestExtractLateFileGuardFlagsStaleClaim(t *testing.T) {
	good := "`extract-archive` checks the archive first. The exit `2` refusal covers every replacement found before extraction starts. A run without `--confirm` installs each entry exclusively: a file that appears at a target after the scan fails that entry with exit `1` instead of being replaced."
	if p := extractLateFileProblems(good); len(p) != 0 {
		t.Errorf("the corrected claim was flagged: %v", p)
	}
	stale := "`extract-archive` requires `--confirm` to replace a file. A run without `--confirm` checks each path again just before writing it; it is a mitigation, not an atomic guarantee. The exit `2` refusal covers replacements found before extraction starts, and a file that appears at a target after the scan fails that entry with exit `1` instead of being replaced."
	if p := extractLateFileProblems(stale); len(p) != 1 || !strings.Contains(p[0], "mitigation") {
		t.Errorf("the stale mitigation sentence gave %d problems, want the mitigation flag: %v", len(p), p)
	}
	sync := "A real run without `--confirm` also `Lstat`s the destination again immediately before each copy; it is a mitigation, not an atomic guarantee — a destination can still appear between the recheck and the final rename."
	p := extractLateFileProblems(sync)
	if len(p) != 3 {
		t.Errorf("a sync-only paragraph gave %d problems, want the 3 missing claims: %v", len(p), p)
	}
	for _, msg := range p {
		if strings.Contains(msg, "mitigation") {
			t.Errorf("the sync-directories mitigation wording was flagged: %s", msg)
		}
	}
}

// agentsGatedRows are the integrations/cli/AGENTS.md command-table rows that
// state a --confirm gate.
var agentsGatedRows = []string{"copy-file", "move-file", "delete-file", "extract-archive"}

// agentsRowGate is how a table row states its gate.
var agentsRowGate = regexp.MustCompile(`\b(?:needs|requires) --confirm`)

// agentsRowGateProblems returns one message per way the table row for command
// fails to state its gate. It reads that row only: the same words elsewhere in
// the file must not hide a row that lost them.
func agentsRowGateProblems(body, command string) []string {
	row := ""
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(l, "| `"+command+"` |") {
			row = plainProse(l)
			break
		}
	}
	if row == "" {
		return []string{"no table row for " + command}
	}
	var out []string
	if !agentsRowGate.MatchString(row) {
		out = append(out, "the "+command+" row does not say it needs or requires --confirm: "+row)
	}
	if gateNegation.MatchString(row) {
		out = append(out, "the "+command+" row negates its --confirm gate: "+row)
	}
	return out
}

// agentsGateAnchor opens the paragraph that lists every gated command.
const agentsGateAnchor = "**Destructive operations"

// agentsGateParagraph returns that paragraph of integrations/cli/AGENTS.md, or
// "" when there is none.
func agentsGateParagraph(body string) string {
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(l, agentsGateAnchor) {
			return l
		}
	}
	return ""
}

// agentsParagraphGateProblems returns one message per part of the gate
// missing from, or negated in, the "Destructive operations need --confirm"
// paragraph. Only the sentences that say need or require are gate claims; the
// rest of the paragraph uses "never" and "nothing" correctly.
func agentsParagraphGateProblems(body string) []string {
	paragraph := agentsGateParagraph(body)
	if paragraph == "" {
		return []string{"no paragraph starts with " + agentsGateAnchor}
	}
	var claims []string
	for _, sentence := range strings.Split(plainProse(paragraph), ". ") {
		if strings.Contains(sentence, "need") || strings.Contains(sentence, "require") {
			claims = append(claims, sentence)
		}
	}
	var out []string
	for _, want := range []string{
		"Destructive operations need --confirm",
		"delete-file requires it",
		"so do move-file and copy-file when the destination already exists",
		"compress-files when --output already exists",
		"sync-directories and extract-archive when either would replace a file",
		"any batch-file-operations entry that destroys something",
	} {
		if !strings.Contains(strings.Join(claims, ". "), want) {
			out = append(out, "the destructive-operations paragraph is missing: "+want)
		}
	}
	for _, claim := range claims {
		if gateNegation.MatchString(claim) {
			out = append(out, "the destructive-operations paragraph negates its --confirm gate: "+claim)
		}
	}
	return out
}

// Defends each place integrations/cli/AGENTS.md states the --confirm gate on
// its own. The guards once read the whole file, so a gate deleted from a table
// row stayed green because the paragraph still had it, and an agent that reads
// only the table was told a replacing copy is safe.
func TestAgentsDocStatesTheGateInEachLocation(t *testing.T) {
	body, err := os.ReadFile("../../../integrations/cli/AGENTS.md")
	if err != nil {
		t.Fatalf("reading integrations/cli/AGENTS.md: %v", err)
	}
	for _, command := range agentsGatedRows {
		for _, msg := range agentsRowGateProblems(string(body), command) {
			t.Error("integrations/cli/AGENTS.md: " + msg)
		}
	}
	for _, msg := range agentsParagraphGateProblems(string(body)) {
		t.Error("integrations/cli/AGENTS.md: " + msg)
	}
}

// Proves the per-location guards can fail: each edit deletes or negates the
// gate in one location of the real doc, and must turn that location's guard
// red while every other location stays green. A guard that reads past its own
// location fails one half or the other.
func TestAgentsGateGuardsFlagEachSabotagedLocation(t *testing.T) {
	raw, err := os.ReadFile("../../../integrations/cli/AGENTS.md")
	if err != nil {
		t.Fatalf("reading integrations/cli/AGENTS.md: %v", err)
	}
	doc := string(raw)
	const (
		paragraph  = "paragraph"
		copyRow    = "| `copy-file` | Copy a file or directory; replacing an existing destination needs `--confirm` |\n"
		moveRow    = "| `move-file` | Move or rename; replacing an existing destination needs `--confirm` |\n"
		deleteRow  = "| `delete-file` | Delete — requires `--confirm` |\n"
		extractRow = "| `extract-archive` | Extract a zip or tar.gz; replacing an existing file needs `--confirm` |\n"
		heading    = "**Destructive operations need `--confirm`.**"
	)
	type edit struct{ location, old, new string }
	edits := []edit{
		{paragraph, heading, "**Destructive operations do not need `--confirm`.**"},
		{paragraph, heading, "**Destructive operations need no `--confirm`.**"},
		{paragraph, heading, "**Destructive operations run without `--confirm`.**"},
		{paragraph, heading, "**Destructive operations.**"},
		{paragraph, heading, ""},
		{paragraph, "`delete-file` requires it", "`delete-file` does not require it"},
		{paragraph, "`delete-file` requires it", "`delete-file` doesn't require it"},
		{paragraph, "`delete-file` requires it, and so do", "So do"},
		{paragraph, "so do `move-file` and `copy-file` when", "so does `move-file` when"},
		{paragraph, "`compress-files` when `--output` already exists, ", ""},
		{paragraph, "`sync-directories` and `extract-archive` when either", "`sync-directories` when it"},
		{paragraph, ", and any `batch-file-operations` entry that destroys something", ""},
		{paragraph, "Without it nothing is touched", "`extract-archive` does not need it. Without it nothing is touched"},
	}
	for _, row := range []struct{ command, text, gate string }{
		{"copy-file", copyRow, "needs `--confirm`"},
		{"move-file", moveRow, "needs `--confirm`"},
		{"delete-file", deleteRow, "requires `--confirm`"},
		{"extract-archive", extractRow, "needs `--confirm`"},
	} {
		edits = append(edits, edit{row.command, row.text, ""})
		for _, gate := range []string{
			"",
			"see `--confirm`",
			"does not need `--confirm`",
			"does not require `--confirm`",
			"needs no `--confirm`",
			"never needs `--confirm`",
			"works without `--confirm`",
			row.gate + ", or run it without `--confirm`",
		} {
			edits = append(edits, edit{row.command, row.text, strings.Replace(row.text, row.gate, gate, 1)})
		}
	}
	for _, e := range edits {
		if n := strings.Count(doc, e.old); n != 1 {
			t.Fatalf("the doc carries %q %d times, want 1; update this test's edits", e.old, n)
		}
		sabotaged := strings.Replace(doc, e.old, e.new, 1)
		problems := map[string][]string{paragraph: agentsParagraphGateProblems(sabotaged)}
		for _, command := range agentsGatedRows {
			problems[command] = agentsRowGateProblems(sabotaged, command)
		}
		for location, p := range problems {
			if location == e.location && len(p) == 0 {
				t.Errorf("%s: replacing %q with %q left its guard green", location, e.old, e.new)
			}
			if location != e.location && len(p) != 0 {
				t.Errorf("%s: an edit to %s was flagged here: %v", location, e.location, p)
			}
		}
	}

	// Correct uses of the negation words must stay green, in the paragraph's
	// other sentences and elsewhere in the file.
	for _, ok := range []edit{
		{"", "Without it nothing is touched", "Without `--confirm` nothing is touched"},
		{"", "**Moving and deleting**", "Deletes refuse to run without `--confirm`; a new path does not need it.\n\n**Moving and deleting**"},
		{"", "Delete — requires `--confirm`", "Delete a path; needs `--confirm`"},
	} {
		if n := strings.Count(doc, ok.old); n != 1 {
			t.Fatalf("the doc carries %q %d times, want 1; update this test's edits", ok.old, n)
		}
		reworded := strings.Replace(doc, ok.old, ok.new, 1)
		p := agentsParagraphGateProblems(reworded)
		for _, command := range agentsGatedRows {
			p = append(p, agentsRowGateProblems(reworded, command)...)
		}
		if len(p) != 0 {
			t.Errorf("replacing %q with the correct %q was flagged: %v", ok.old, ok.new, p)
		}
	}
}

// partialMultiEditProblems returns one message per stale or missing part of
// the epic 47 claim: a partial edit-blocks or edit-multiple-blocks exits 1 and
// the edits that applied are already written. The stale wordings are the ones
// each doc carried while the partial run exited 0.
func partialMultiEditProblems(body string) []string {
	var out []string
	for _, stale := range []string{
		"are the exception",
		"exits `0` with the misses",
		"exit `0` when at least one edit applied",
		"still exits `0`, so check `unmatched`",
	} {
		if strings.Contains(body, stale) {
			out = append(out, "still says a partial multi-edit exits 0: "+stale)
		}
	}
	for _, want := range []string{"partial `edit-blocks` or `edit-multiple-blocks` exits `1`", "already written"} {
		if !strings.Contains(strings.Join(strings.Fields(body), " "), want) {
			out = append(out, "missing "+want+" from the partial multi-edit statement")
		}
	}
	return out
}

// Defends epic 47 T2: T1 made a multi-edit that left an edit undone exit 1
// with success: false, but four docs still told an agent a partial run exits
// 0. An agent trusting them reads exit 0 as "every edit applied" and the doc
// then contradicts the binary in the one direction that hides a failure.
func TestDocsStatePartialMultiEditExitsOne(t *testing.T) {
	for _, doc := range []string{
		"../../../README.md",
		"../../../docs/llm-filesystem-commands.md",
		"../../../integrations/cli/AGENTS.md",
		"../../../integrations/claude-code/skill/SKILL.md",
	} {
		body, err := os.ReadFile(doc)
		if err != nil {
			t.Fatalf("reading %s: %v", doc, err)
		}
		for _, msg := range partialMultiEditProblems(string(body)) {
			t.Errorf("%s: %s", doc, msg)
		}
	}
}

// Proves the partial multi-edit guard can fail: the old exception sentence and
// a doc silent on the exit code are both flagged; the corrected claim passes.
func TestPartialMultiEditGuardFlagsStaleClaim(t *testing.T) {
	good := "A partial `edit-blocks` or `edit-multiple-blocks` exits `1`; the edits that applied are already written."
	if p := partialMultiEditProblems(good); len(p) != 0 {
		t.Errorf("the corrected claim was flagged: %v", p)
	}
	if p := partialMultiEditProblems(good + " `edit-blocks` and `edit-multiple-blocks` are the exception"); len(p) != 1 {
		t.Errorf("the stale exception gave %d problems, want 1: %v", len(p), p)
	}
	if p := partialMultiEditProblems("Exit codes: 0 success."); len(p) != 2 {
		t.Errorf("a doc silent on the claim gave %d problems, want 2: %v", len(p), p)
	}
}

// exactTotalsProblems returns one message per missing part of the T4 claim:
// the cap flag, the truncation marker and the word that says the total is the
// real count, not the cap.
func exactTotalsProblems(body string) []string {
	var out []string
	for _, want := range []string{"`--max-results`", "`truncated: true`", "exact"} {
		if !strings.Contains(body, want) {
			out = append(out, "missing "+want+" from the exact-search-totals statement")
		}
	}
	return out
}

// Defends T4's behaviour in every doc that describes search totals. The
// README's Limits section already stated it; the reference doc and the
// routing guide did not, so an agent reading either could treat a capped
// list's total as the whole count.
func TestSearchDocsStateExactTotals(t *testing.T) {
	for _, doc := range []string{
		"../../../README.md",
		"../../../docs/llm-filesystem-commands.md",
		"../../../integrations/cli/AGENTS.md",
	} {
		body, err := os.ReadFile(doc)
		if err != nil {
			t.Fatalf("reading %s: %v", doc, err)
		}
		for _, msg := range exactTotalsProblems(string(body)) {
			t.Errorf("%s: %s", doc, msg)
		}
	}
}

// searchReportingProblems guards Epic 14 T4's agent-facing search guidance:
// unlimited results must be reachable, and unreadable inputs must not read as
// successfully searched. Each missing claim is reported separately.
func searchReportingProblems(body string) []string {
	var out []string
	for _, want := range []string{"`--max-results -1`", "`skipped`", "16 MiB"} {
		if !strings.Contains(body, want) {
			out = append(out, "missing "+want+" from the search reporting statement")
		}
	}
	return out
}

// Defends the Epic 14 search contract in both docs this task owns. Without it,
// the reference can omit the very output that distinguishes a partial search
// from a complete one.
func TestSearchDocsDescribeUnlimitedResultsAndSkippedInputs(t *testing.T) {
	for _, doc := range []string{
		"../../../docs/llm-filesystem-commands.md",
		"../../../integrations/cli/AGENTS.md",
	} {
		body, err := os.ReadFile(doc)
		if err != nil {
			t.Fatalf("reading %s: %v", doc, err)
		}
		for _, msg := range searchReportingProblems(string(body)) {
			t.Errorf("%s: %s", doc, msg)
		}
	}
}

// searchReplaceExitProblems guards Epic 21 T1's exit rule: only non-regular
// skips may leave a replace that wrote nothing at exit 0; a read or write
// failure must keep it at 1. Each missing part is reported separately.
func searchReplaceExitProblems(body string) []string {
	var out []string
	for _, want := range []string{"its only skips are non-regular files", "could not be read or written", "exits `0`", "exits `1`"} {
		if !strings.Contains(body, want) {
			out = append(out, "missing "+want+" from the search-and-replace exit rule")
		}
	}
	return out
}

// Defends Epic 21 T1's exit rule in both docs that describe it. Without the
// guard, the sentence could rot back to "anything skipped while nothing was
// written exits 1" and a lone FIFO in the tree would again read as a failed
// replace.
func TestSearchReplaceDocsStateTheNonRegularExitRule(t *testing.T) {
	for _, doc := range []string{
		"../../../docs/llm-filesystem-commands.md",
		"../../../integrations/cli/AGENTS.md",
	} {
		body, err := os.ReadFile(doc)
		if err != nil {
			t.Fatalf("reading %s: %v", doc, err)
		}
		for _, msg := range searchReplaceExitProblems(string(body)) {
			t.Errorf("%s: %s", doc, msg)
		}
	}
}

// Proves the exit-rule guard can fail: the pre-epic-21 sentence must be
// flagged, and the full rule must pass.
func TestSearchReplaceExitRuleGuardFlagsStaleClaim(t *testing.T) {
	stale := "Every matched file it leaves unchanged is listed under `skipped`; if all matched files are skipped, it exits `1`."
	if p := searchReplaceExitProblems(stale); len(p) != 3 {
		t.Errorf("the pre-epic-21 exit sentence produced %v, want the three missing findings", p)
	}
	full := "A run that modifies nothing exits `0` when its only skips are non-regular files and exits `1` when any file or directory could not be read or written."
	if p := searchReplaceExitProblems(full); len(p) != 0 {
		t.Errorf("the full exit rule was flagged: %v", p)
	}
}

// Proves both doc guards can fail: the pre-T5 / pre-T4 sentences must be
// flagged, and the full statements must pass.
func TestDocTruthGuardsFlagStaleClaims(t *testing.T) {
	staleGate := "`delete-file` requires `--confirm`. Without it nothing is touched."
	if p := overwriteGateProblems(staleGate); len(p) == 0 {
		t.Error("the deletes-only sentence was not flagged by the overwrite gate guard")
	}
	fullGate := "`delete-file` requires `--confirm`, and so do `move-file` and `copy-file` when the destination already exists."
	if p := overwriteGateProblems(fullGate); len(p) != 0 {
		t.Errorf("the full gate statement was flagged: %v", p)
	}
	staleTotals := "A search lists up to `--max-results` matches and reports the count it collected."
	if p := exactTotalsProblems(staleTotals); len(p) == 0 {
		t.Error("the cap-as-total sentence was not flagged by the exact totals guard")
	}
	fullTotals := "Search totals are exact past `--max-results`; a capped result adds `truncated: true`."
	if p := exactTotalsProblems(fullTotals); len(p) != 0 {
		t.Errorf("the full totals statement was flagged: %v", p)
	}
	staleReporting := "Search totals are exact past `--max-results`."
	if p := searchReportingProblems(staleReporting); len(p) != 3 {
		t.Errorf("the incomplete reporting statement produced %v, want all three findings", p)
	}
	fullReporting := "Use `--max-results -1` for no limit; `skipped` reports unreadable files and lines over 16 MiB."
	if p := searchReportingProblems(fullReporting); len(p) != 0 {
		t.Errorf("the full reporting statement was flagged: %v", p)
	}
}

// nonRegularStatementProblems guards Epic 31's behaviour where an agent reads
// it: one sentence carrying both halves of the rule — reads and copies refuse
// a FIFO, socket or device with "not a regular file" (a tree copy refuses
// before writing anything), and sync-directories and compress-files skip one,
// reporting it under `skipped` and exiting `0` when it is the only omission.
// list-directory lists one without opening it (epic 31 F1), so the sentence
// must say so and must not keep the older claim that it blocks. The claim is
// otherwise scoped to reading and copying commands: the docs must not claim
// more than the code does, and write-file still blocks on a FIFO. The anchor names the sentence, so the search sections' existing "not a
// regular file" mentions cannot satisfy it.
func nonRegularStatementProblems(body, anchor string) []string {
	line := ""
	for _, l := range strings.Split(body, "\n") {
		if strings.Contains(l, anchor) {
			line = l
			break
		}
	}
	if line == "" {
		return []string{"no line carries the non-regular-file statement (looking for: " + anchor + ")"}
	}
	var out []string
	for _, want := range []string{
		"`read-file`", "`read-multiple-files`", "`extract-lines`",
		"`copy-file`", "`move-file`", "`sync-directories`", "`compress-files`",
		"not a regular file", "`skipped`", "`0`",
		"`list-directory` lists one without opening it",
	} {
		if !strings.Contains(line, want) {
			out = append(out, "the statement is missing "+want)
		}
	}
	if strings.Contains(line, "`list-directory` and `write-file` still block") {
		out = append(out, "the statement still says list-directory blocks on a FIFO")
	}
	return out
}

// Defends Epic 31 T4: both docs carry the non-regular-file behaviour. Without
// this guard the sentence could rot away silently and an agent would again
// expect a read or a copy to hang on a FIFO instead of answering.
func TestDocsStateTheNonRegularFileBehaviour(t *testing.T) {
	for _, doc := range []struct{ path, anchor string }{
		{"../../../docs/llm-filesystem-commands.md", "No read or copy command hangs on a non-regular file"},
		{"../../../README.md", "No read or copy command hangs on a non-regular file"},
	} {
		body, err := os.ReadFile(doc.path)
		if err != nil {
			t.Fatalf("reading %s: %v", doc.path, err)
		}
		for _, msg := range nonRegularStatementProblems(string(body), doc.anchor) {
			t.Errorf("%s: %s", doc.path, msg)
		}
	}
}

// Proves the statement guard can fail: a body without the sentence (the
// search sections' mentions alone) must be flagged, a reads-only statement
// must be flagged for the missing copy and sync/compress parts, the pre-F1
// sentence must be flagged for still saying list-directory blocks, and the full
// sentence must pass.
func TestNonRegularStatementGuardFlagsMissingStatement(t *testing.T) {
	anchor := "No read or copy command hangs on a non-regular file"
	body := "`search-code` does not open FIFOs, sockets, devices or other non-regular files."
	if p := nonRegularStatementProblems(body, anchor); len(p) != 1 {
		t.Errorf("a body without the statement produced %v, want the missing-statement finding", p)
	}
	half := "No read or copy command hangs on a non-regular file: `read-file` refuses one with `not a regular file`."
	if p := nonRegularStatementProblems(half, anchor); len(p) != 9 {
		t.Errorf("the reads-only statement produced %v, want the nine missing findings", p)
	}
	stale := "No read or copy command hangs on a non-regular file: `read-file`, `read-multiple-files`, `extract-lines` and `copy-file` refuse a FIFO, socket or device with `not a regular file` — a tree copy, `copy-file` or `move-file`'s copy fallback, preflights the source and refuses before writing anything — and `sync-directories` and `compress-files` skip one, reporting it under `skipped` and exiting `0` when a non-regular file is the only omission. `list-directory` and `write-file` still block on a FIFO today; they are outside this rule."
	if p := nonRegularStatementProblems(stale, anchor); len(p) != 2 {
		t.Errorf("the pre-F1 statement produced %v, want the missing list-directory finding and the still-blocks finding", p)
	}
	full := "No read or copy command hangs on a non-regular file: `read-file`, `read-multiple-files`, `extract-lines` and `copy-file` refuse a FIFO, socket or device with `not a regular file` — a tree copy, `copy-file` or `move-file`'s copy fallback, preflights the source and refuses before writing anything — and `sync-directories` and `compress-files` skip one, reporting it under `skipped` and exiting `0` when a non-regular file is the only omission. `list-directory` lists one without opening it, so its `is_readable` and `is_writable` are `false`. `write-file` still blocks on a FIFO today; it is outside this rule."
	if p := nonRegularStatementProblems(full, anchor); len(p) != 0 {
		t.Errorf("the full statement was flagged: %v", p)
	}
}

// lossyAnchor opens the statement of how a read marks invalid UTF-8.
const lossyAnchor = "A read whose content holds invalid UTF-8"

// lossyStatementProblems returns one message per part of the lossy statement
// missing from the line that carries anchor, or one message if no line does.
func lossyStatementProblems(body string) []string {
	line := ""
	for _, l := range strings.Split(body, "\n") {
		if strings.Contains(l, lossyAnchor) {
			line = l
			break
		}
	}
	if line == "" {
		return []string{"no line carries the lossy statement (looking for: " + lossyAnchor + ")"}
	}
	var out []string
	for _, want := range []string{
		"`read-file`", "`extract-lines`", "`read-multiple-files`",
		"`lossy: true`", "`replaced`", "`note`", "U+FFFD", "`--format text`",
	} {
		if !strings.Contains(line, want) {
			out = append(out, "the statement is missing "+want)
		}
	}
	return out
}

// Defends Epic 38 T3: both docs say a read that rewrote invalid UTF-8 is
// marked lossy, how many bytes were replaced and where, and that text output
// returns the raw bytes. Without it the statement could rot away and an agent
// would again take a U+FFFD in the content for a character the file holds.
func TestDocsStateTheLossyMarking(t *testing.T) {
	for _, path := range []string{
		"../../../docs/llm-filesystem-commands.md",
		"../../../integrations/cli/AGENTS.md",
	} {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		for _, msg := range lossyStatementProblems(string(body)) {
			t.Errorf("%s: %s", path, msg)
		}
	}
}

// Proves the lossy guard can fail: a body without the statement is flagged,
// a statement naming only read-file and lossy is flagged for each missing
// part, and the full statement passes.
func TestLossyStatementGuardFlagsMissingStatement(t *testing.T) {
	if p := lossyStatementProblems("invalid UTF-8 with no NUL is text."); len(p) != 1 {
		t.Errorf("a body without the statement produced %v, want the missing-statement finding", p)
	}
	half := lossyAnchor + ": `read-file` reports `lossy: true`."
	if p := lossyStatementProblems(half); len(p) != 6 {
		t.Errorf("the half statement produced %v, want the six missing findings", p)
	}
	full := lossyAnchor + ": `read-file`, `extract-lines` and `read-multiple-files` report `lossy: true`, `replaced` and a `note`; U+FFFD; `--format text` returns the raw bytes."
	if p := lossyStatementProblems(full); len(p) != 0 {
		t.Errorf("the full statement was flagged: %v", p)
	}
}

// writeRefusalAnchor opens the statement of how the write commands refuse a
// non-regular destination (epic 39 T1).
const writeRefusalAnchor = "`large-write-file` refuse a destination"

// writeRefusalProblems returns one message per part of the write-refusal
// statement missing from the line that carries the anchor, one message if no
// line does, and one if the line still claims write-file blocks on a FIFO.
func writeRefusalProblems(body string) []string {
	line := ""
	for _, l := range strings.Split(body, "\n") {
		if strings.Contains(l, writeRefusalAnchor) {
			line = l
			break
		}
	}
	if line == "" {
		return []string{"no line carries the write-refusal statement (looking for: " + writeRefusalAnchor + ")"}
	}
	var out []string
	for _, want := range []string{
		"`write-file`", "`write-multiple-files`", "`large-write-file`",
		"not a regular file", "exit `1`",
	} {
		if !strings.Contains(line, want) {
			out = append(out, "the statement is missing "+want)
		}
	}
	if strings.Contains(line, "still blocks") {
		out = append(out, "the statement still says a write command blocks on a FIFO")
	}
	return out
}

// listDirectoryKindsAnchor opens the statement of how list-directory types a
// FIFO, socket or device (epic 39 T2).
const listDirectoryKindsAnchor = "`list-directory` types"

// listDirectoryKindsProblems returns one message per part of the
// list-directory kinds statement missing from the line that carries the
// anchor, or one message if no line does.
func listDirectoryKindsProblems(body string) []string {
	line := ""
	for _, l := range strings.Split(body, "\n") {
		if strings.Contains(l, listDirectoryKindsAnchor) {
			line = l
			break
		}
	}
	if line == "" {
		return []string{"no line carries the list-directory kinds statement (looking for: " + listDirectoryKindsAnchor + ")"}
	}
	var out []string
	for _, want := range []string{"`pipe`", "`socket`", "`device`", "`type`"} {
		if !strings.Contains(line, want) {
			out = append(out, "the statement is missing "+want)
		}
	}
	return out
}

// Defends epic 39 T3: all three agent-facing docs say the write commands
// refuse a destination that is not a regular file, and that list-directory
// types a FIFO, socket or device by its kind. Without this guard the
// statements could rot away and an agent would again expect a write to hang
// on a FIFO, or read a listed pipe as a file.
func TestDocsStateWriteRefusalAndListDirectoryKinds(t *testing.T) {
	for _, path := range []string{
		"../../../docs/llm-filesystem-commands.md",
		"../../../integrations/cli/AGENTS.md",
		"../../../README.md",
	} {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		for _, msg := range writeRefusalProblems(string(body)) {
			t.Errorf("%s: %s", path, msg)
		}
		for _, msg := range listDirectoryKindsProblems(string(body)) {
			t.Errorf("%s: %s", path, msg)
		}
	}
}

// copyDestRefusalAnchor opens the statement of how copy-file and move-file
// refuse a destination that is a FIFO, socket or device (epic 41 T1).
const copyDestRefusalAnchor = "`copy-file` and `move-file` also refuse a destination"

// copyDestRefusalProblems returns one message per part of the destination-
// refusal statement missing from the line that carries the anchor, or one
// message if no line does.
func copyDestRefusalProblems(body string) []string {
	line := ""
	for _, l := range strings.Split(body, "\n") {
		if strings.Contains(l, copyDestRefusalAnchor) {
			line = l
			break
		}
	}
	if line == "" {
		return []string{"no line carries the copy/move destination-refusal statement (looking for: " + copyDestRefusalAnchor + ")"}
	}
	var out []string
	for _, want := range []string{
		"`copy-file`", "`move-file`", "not a regular file", "exit `1`",
		"before anything is written", "`Lstat`", "symlink",
	} {
		if !strings.Contains(line, want) {
			out = append(out, "the statement is missing "+want)
		}
	}
	return out
}

// copyPartialAnchor opens the statement of what a failed copy-file removes
// (epic 41 T2).
const copyPartialAnchor = "A `copy-file` whose directory copy fails part-way"

// copyPartialCleanupProblems returns one message per part of the partial-copy
// statement missing from the line that carries the anchor, or one message if
// no line does.
func copyPartialCleanupProblems(body string) []string {
	line := ""
	for _, l := range strings.Split(body, "\n") {
		if strings.Contains(l, copyPartialAnchor) {
			line = l
			break
		}
	}
	if line == "" {
		return []string{"no line carries the failed-copy statement (looking for: " + copyPartialAnchor + ")"}
	}
	var out []string
	for _, want := range []string{
		"`copy-file`", "existed before", "source is intact", "overwrote", "left behind", "`Lstat`",
	} {
		if !strings.Contains(line, want) {
			out = append(out, "the statement is missing "+want)
		}
	}
	return out
}

// Defends epic 41 T3: both agent-facing docs say copy-file and move-file
// refuse a FIFO, socket or device destination before anything is written (a
// symlink destination is still replaced as a link), and that a failed copy
// removes what it created and claims no overwrite it cannot see. Without this
// guard the statements could rot away and an agent would again expect a copy
// onto a pipe to be replaced in place, or a failed copy to leave a partial
// tree at the destination with an error that does not say so.
func TestDocsStateCopyDestRefusalAndPartialCopyCleanup(t *testing.T) {
	for _, path := range []string{
		"../../../docs/llm-filesystem-commands.md",
		"../../../integrations/cli/AGENTS.md",
	} {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		for _, msg := range copyDestRefusalProblems(string(body)) {
			t.Errorf("%s: %s", path, msg)
		}
		for _, msg := range copyPartialCleanupProblems(string(body)) {
			t.Errorf("%s: %s", path, msg)
		}
	}
}

// Proves both guards can fail: a body without either statement is flagged, a
// statement missing half its parts is flagged for each missing part, and the
// full statements pass.
func TestCopyRefusalAndPartialGuardsFlagMissingStatement(t *testing.T) {
	if p := copyDestRefusalProblems("nothing here."); len(p) != 1 {
		t.Errorf("a body without the statement produced %v, want the missing-statement finding", p)
	}
	half := copyDestRefusalAnchor + " that is a pipe with `not a regular file`."
	if p := copyDestRefusalProblems(half); len(p) != 4 {
		t.Errorf("the half refusal statement produced %v, want the four missing findings", p)
	}
	full := "`copy-file` and `move-file` also refuse a destination that exists and is a FIFO, socket or device with `not a regular file: <path>`, exit `1`, before anything is written; `Lstat`, so a symlink destination is still replaced as a link."
	if p := copyDestRefusalProblems(full); len(p) != 0 {
		t.Errorf("the full refusal statement was flagged: %v", p)
	}

	if p := copyPartialCleanupProblems("nothing here."); len(p) != 1 {
		t.Errorf("a body without the statement produced %v, want the missing-statement finding", p)
	}
	halfPartial := copyPartialAnchor + " removes what it wrote."
	if p := copyPartialCleanupProblems(halfPartial); len(p) != 5 {
		t.Errorf("the half partial statement produced %v, want the five missing findings", p)
	}
	fullPartial := copyPartialAnchor + " removes exactly what the copy created, never anything that existed before, says the source is intact and names any existing file the copy overwrote as kept with the new content; only a file `Lstat` found is claimed as overwritten, and a failed cleanup names the paths left behind."
	if p := copyPartialCleanupProblems(fullPartial); len(p) != 0 {
		t.Errorf("the full partial statement was flagged: %v", p)
	}
}

// Proves both guards can fail: a body without either statement is flagged, a
// statement naming only some commands or kinds is flagged for each missing
// part, and the full statements pass.
func TestWriteRefusalAndKindsGuardsFlagMissingStatement(t *testing.T) {
	if p := writeRefusalProblems("nothing here."); len(p) != 1 {
		t.Errorf("a body without the statement produced %v, want the missing-statement finding", p)
	}
	half := writeRefusalAnchor + " that is not a regular file."
	if p := writeRefusalProblems(half); len(p) != 3 {
		t.Errorf("the half statement produced %v, want the three missing findings", p)
	}
	stale := writeRefusalAnchor + " that is not a regular file, exit `1`; `write-file` still blocks on a FIFO."
	if p := writeRefusalProblems(stale); len(p) != 2 {
		t.Errorf("the stale statement produced %v, want the exit-code and still-blocks findings", p)
	}
	full := "`write-file`, `write-multiple-files` and " + writeRefusalAnchor + " that exists and is not a regular file with `not a regular file: <path>`, exit `1`."
	if p := writeRefusalProblems(full); len(p) != 0 {
		t.Errorf("the full statement was flagged: %v", p)
	}

	if p := listDirectoryKindsProblems("nothing here."); len(p) != 1 {
		t.Errorf("a body without the statement produced %v, want the missing-statement finding", p)
	}
	halfKinds := listDirectoryKindsAnchor + " a FIFO as `pipe`."
	if p := listDirectoryKindsProblems(halfKinds); len(p) != 3 {
		t.Errorf("the half statement produced %v, want the three missing findings", p)
	}
	fullKinds := listDirectoryKindsAnchor + " a FIFO, socket or device as `pipe`, `socket` or `device` in the `type` field."
	if p := listDirectoryKindsProblems(fullKinds); len(p) != 0 {
		t.Errorf("the full statement was flagged: %v", p)
	}
}

// depthCutMarkerAnchor opens the get-directory-tree depth statement. The
// sentence it guards stays true — a directory at --depth is not read by
// design, so it is not a skip — but since epic 52 T2 the directory is
// marked, so the statement must carry the marker, the count, the hint and
// both edge rules with it. An agent reading the old sentence alone cannot
// tell a depth-cut directory from an empty one, which is the exact
// misreading epic 52 exists to prevent.
const depthCutMarkerAnchor = "a directory at `--depth` is not read by design so it is not a skip"

// depthCutMarkerProblems returns one message per part of the epic 52
// depth-cut statement missing from the line that carries the anchor, and one
// message if no line does. Epic 57 T2 pinned both help-line templates the
// command prints — plural and singular — because the guard only asked for
// "raise --depth" while epic 57 T1 made the hint agree with its count, and
// the docs kept quoting the always-plural line: an agent matching its
// output against the docs found a hint the docs never mentioned.
func depthCutMarkerProblems(body string) []string {
	line := ""
	for _, l := range strings.Split(body, "\n") {
		if strings.Contains(l, depthCutMarkerAnchor) {
			line = l
			break
		}
	}
	if line == "" {
		return []string{"no line carries the depth-cut marker statement (looking for: " + depthCutMarkerAnchor + ")"}
	}
	var out []string
	for _, want := range []string{
		"`truncated: true`", "`depth_limited`",
		"`N directories at --depth D were not expanded: raise --depth`",
		"`1 directory at --depth D was not expanded: raise --depth`",
		"is not marked", "not counted in `depth_limited`", "carries no marker",
	} {
		if !strings.Contains(line, want) {
			out = append(out, "the statement is missing "+want)
		}
	}
	return out
}

// Defends epic 52 T3: both agent-facing docs say a directory the depth limit
// cut is marked with `truncated: true`, counted in `depth_limited`, hinted
// with the exact raise-`--depth` lines the command prints — plural and
// singular, pinned by epic 57 T2 after the hint started agreeing with its
// count — that an empty or fully filtered boundary directory is not marked,
// that an unreadable one goes to `skipped` and is not counted in
// `depth_limited`, and that a tree no limit cut carries no marker. Without
// the guard the sentence could rot back to "not read by design", full stop,
// and a cut directory would again read as an empty one.
func TestDocsStateTheDepthCutMarker(t *testing.T) {
	for _, path := range []string{
		"../../../docs/llm-filesystem-commands.md",
		"../../../integrations/cli/AGENTS.md",
	} {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		for _, msg := range depthCutMarkerProblems(string(body)) {
			t.Errorf("%s: %s", path, msg)
		}
	}
}

// largeFilesCapAnchor opens the find-large-files cap statement, anchored on
// the walk-failure sentence both docs share with get-disk-usage: the cap
// claim belongs to the same paragraph, and an anchor of its own could rot
// away while the claim stayed.
const largeFilesCapAnchor = "`get-disk-usage` and `find-large-files` fail on a missing or unreadable path"

// largeFilesCapProblems returns one message per part of the epic 52
// find-large-files cap statement missing from the line that carries the
// anchor, and one message if no line does.
func largeFilesCapProblems(body string) []string {
	line := ""
	for _, l := range strings.Split(body, "\n") {
		if strings.Contains(l, largeFilesCapAnchor) {
			line = l
			break
		}
	}
	if line == "" {
		return []string{"no line carries the find-large-files cap statement (looking for: " + largeFilesCapAnchor + ")"}
	}
	var out []string
	for _, want := range []string{
		"`total` counts every match", "`shown`", "`truncated: true`",
		"naming `--limit`", "did not cut",
	} {
		if !strings.Contains(line, want) {
			out = append(out, "the statement is missing "+want)
		}
	}
	return out
}

// Defends epic 52 T3 on the other command: both agent-facing docs say
// find-large-files counts every match in `total` even when `--limit` cut the
// list, and that a cut run carries `shown`, `truncated: true` and a hint
// naming `--limit` while an uncapped run carries none. Without it a doc
// could keep reading the kept count as the total — the pre-epic-52 report
// that sized clean-ups against an incomplete list.
func TestDocsStateTheFindLargeFilesCap(t *testing.T) {
	for _, path := range []string{
		"../../../docs/llm-filesystem-commands.md",
		"../../../integrations/cli/AGENTS.md",
	} {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		for _, msg := range largeFilesCapProblems(string(body)) {
			t.Errorf("%s: %s", path, msg)
		}
	}
}

// Proves both epic 52 guards can fail: the pre-epic-52 sentences — the tree's
// unmarked "not a skip" and the walk paragraph silent on the cap — must be
// flagged, a half statement for each missing part, and the full statements
// must pass.
func TestDepthCutAndLargeFilesCapGuardsFlagStaleClaims(t *testing.T) {
	staleTree := "a symlink is a leaf, not a skip, and a directory at `--depth` is not read by design so it is not a skip. An unreadable root is an error."
	if p := depthCutMarkerProblems(staleTree); len(p) != 7 {
		t.Errorf("the pre-epic-52 depth sentence produced %v, want the seven missing findings", p)
	}
	fullTree := "a directory at `--depth` is not read by design so it is not a skip, but it is marked: a directory the depth limit cut carries `truncated: true`, counted in `depth_limited`, with the hints `N directories at --depth D were not expanded: raise --depth` or, for one cut directory, `1 directory at --depth D was not expanded: raise --depth`; an empty or fully filtered directory is not marked, an unreadable one is not counted in `depth_limited`, and a tree no limit cut carries no marker."
	if p := depthCutMarkerProblems(fullTree); len(p) != 0 {
		t.Errorf("the full depth statement was flagged: %v", p)
	}

	staleCap := "`get-disk-usage` and `find-large-files` fail on a missing or unreadable path. A walk that read everything has no `skipped` field."
	if p := largeFilesCapProblems(staleCap); len(p) != 5 {
		t.Errorf("the cap-silent walk paragraph produced %v, want the five missing findings", p)
	}
	fullCap := "`get-disk-usage` and `find-large-files` fail on a missing or unreadable path. `find-large-files` lists at most `--limit` files, but `total` counts every match: a cut run adds `shown`, `truncated: true` and a hint naming `--limit`; a run `--limit` did not cut carries none."
	if p := largeFilesCapProblems(fullCap); len(p) != 0 {
		t.Errorf("the full cap statement was flagged: %v", p)
	}
}

// lineWindowCutAnchor is the sentence each agent-facing doc opens its
// read-file size-budget statement with. Epic 54 T1 made a line window the
// budget cut short report itself, so the paragraph that used to describe only
// the byte read — truncated, total_size, next_offset, resume with
// --start-offset — now has to say the line-window case as well. An agent that
// reads the old sentence alone concludes a line read is never cut, and treats
// a two-character answer to a two-line request as the whole answer: the exact
// "part of the answer returned as the whole answer" this repo exists to
// prevent. The anchor is per file because the two docs open the statement
// differently.
var lineWindowCutAnchors = map[string]string{
	"../../../docs/llm-filesystem-commands.md": "A read larger than the size budget is **truncated, not refused**.",
	"../../../integrations/cli/AGENTS.md":      "**Large reads truncate. They do not fail.**",
}

// lineWindowCutProblems returns one message per part of the epic 54 line-window
// statement missing from the line that carries the anchor, and one message if
// no line does.
func lineWindowCutProblems(anchor, body string) []string {
	line := ""
	for _, l := range strings.Split(body, "\n") {
		if strings.Contains(l, anchor) {
			line = l
			break
		}
	}
	if line == "" {
		return []string{"no line carries the read-file truncation statement (looking for: " + anchor + ")"}
	}
	var out []string
	for _, want := range []string{
		"`truncated`", "`total_size`", "came back in full",
		"no `next_offset`", "first line not returned in full",
		"raises `--max-size`", "did not cut",
	} {
		if !strings.Contains(line, want) {
			out = append(out, "the statement is missing "+want)
		}
	}
	return out
}

// Defends epic 54 T2: both agent-facing docs say a line window the size budget
// cut comes back `truncated` with `total_size` and a note saying how many
// requested lines came back in full, that it carries no `next_offset`, that
// the next step re-reads from the first line not returned in full or raises
// `--max-size` when no complete line came back, and that a window the budget
// did not cut is unchanged. Without the guard the paragraph could rot back to
// the byte read only, and a cut line window would again read as a whole one.
func TestDocsStateTheLineWindowCut(t *testing.T) {
	for path, anchor := range lineWindowCutAnchors {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("reading %s: %v", path, err)
		}
		for _, msg := range lineWindowCutProblems(anchor, string(body)) {
			t.Errorf("%s: %s", path, msg)
		}
	}
}

// Proves the epic 54 guard can fail: the pre-epic-54 paragraph — the byte read
// alone — must be flagged for every missing part, a half statement for each
// one it drops, and the full statements must pass.
func TestLineWindowCutGuardFlagsStaleClaims(t *testing.T) {
	staleDoc := "A read larger than the size budget is **truncated, not refused**. The result carries `truncated`, `total_size` and `next_offset`, and exits `0`. Resume with `--start-offset <next_offset>`, or take the whole file with `--full`."
	if p := lineWindowCutProblems(lineWindowCutAnchors["../../../docs/llm-filesystem-commands.md"], staleDoc); len(p) != 5 {
		t.Errorf("the pre-epic-54 read paragraph produced %v, want the five missing findings", p)
	}
	staleAgent := "**Large reads truncate. They do not fail.** A file over the size budget comes back as a leading *prefix*, with `truncated`, `total_size` and `next_offset`, at exit 0. Resume with `--start-offset <next_offset>`."
	if p := lineWindowCutProblems(lineWindowCutAnchors["../../../integrations/cli/AGENTS.md"], staleAgent); len(p) != 5 {
		t.Errorf("the pre-epic-54 agent paragraph produced %v, want the five missing findings", p)
	}
	half := "A line window the budget cut comes back `truncated` with `total_size`, a note saying how many lines came back in full, and no `next_offset`."
	if p := lineWindowCutProblems("A line window", "A line window "+half); len(p) != 3 {
		t.Errorf("the half statement produced %v, want the three missing findings", p)
	}
	fullDoc := "A line window is flagged the same way when the size budget cuts it: `truncated`, `total_size` and a note saying how many of the requested lines came back in full, at exit `0`, with no `next_offset`; the next step re-reads from the first line not returned in full, or raises `--max-size` when no complete line came back. A window the budget did not cut carries neither."
	if p := lineWindowCutProblems("A line window", fullDoc); len(p) != 0 {
		t.Errorf("the full statement was flagged: %v", p)
	}
}

// selectorRefusalClaim is one selector-refusal statement a doc must carry:
// the distinctive anchor phrase that pins it to this file, and the parts the
// statement must contain inside the same paragraph. Scoping the parts to the
// anchor's paragraph is what makes the guard real. Tokens like `--pattern`
// or exit `2` appear all over these two docs, so the first version of this
// guard checked them anywhere in the file and stayed green when the entire
// statement was deleted — a guard reporting success over something it did
// not check, the exact failure this repo's rules exist to prevent.
type selectorRefusalClaim struct {
	anchor string
	parts  []string
}

var selectorRefusalClaims = map[string][]selectorRefusalClaim{
	"../../../docs/llm-filesystem-commands.md": {
		{anchor: "never both", parts: []string{"`read-file`", "byte window", "line window"}},
		{anchor: "one selector per call", parts: []string{"`extract-lines`", "pattern"}},
		{
			anchor: "refuses the combinations that cannot work as usage errors",
			parts: []string{
				"`--pattern`", "`--lines`", "`--start`", "`--end`", "`--context`",
				"exit `2`", "nothing read",
			},
		},
		{
			anchor: "the two cannot combine",
			parts: []string{
				"`--start-offset`", "`--line-start`",
				"usage error", "exit `2`", "before the file is opened",
			},
		},
		{
			anchor: "--operation delete` refuses `--content`",
			parts:  []string{"usage error", "exit `2`", "before the file is touched"},
		},
	},
	"../../../integrations/cli/AGENTS.md": {
		{anchor: "never both", parts: []string{"`read-file`", "byte window"}},
		{anchor: "one selector per call", parts: []string{"`extract-lines`", "pattern"}},
		{
			anchor: "Selector flags that cannot combine are refused",
			parts: []string{
				"`--pattern`", "`--lines`", "`--start`", "`--end`", "`--context`",
				"exit `2`", "before the file is opened",
				"read-file --start-offset", "`--line-start`", "`--line-count`",
			},
		},
		{
			anchor: "--operation delete` refuses `--content`",
			parts:  []string{"exit `2`", "before the file is touched"},
		},
	},
}

// selectorRefusalProblems guards epic 55 T3: both agent-facing docs must say
// which selector flags cannot combine and are refused with exit 2 before the
// file is opened. T1 and T2 made extract-lines, read-file and edit-file refuse
// the combinations; the docs said the opposite — that `--lines` and
// `--start`/`--end` "take precedence over `--pattern`" — which told an agent
// the dropped filter had run. The stale phrasings are the ones the docs
// carried before this change. Each claim is checked inside the paragraph that
// carries its anchor, so deleting or gutting the statement is flagged even
// though its tokens appear elsewhere in the file.
func selectorRefusalProblems(doc, body string) []string {
	var out []string
	for _, stale := range []string{
		"take precedence over `--pattern`",
		"makes two malformed invocations",
	} {
		if strings.Contains(body, stale) {
			out = append(out, "still says the dropped selector ran: "+stale)
		}
	}
	paragraphs := strings.Split(body, "\n\n")
	for _, claim := range selectorRefusalClaims[doc] {
		found := false
		for _, para := range paragraphs {
			if !strings.Contains(para, claim.anchor) {
				continue
			}
			found = true
			for _, part := range claim.parts {
				if !strings.Contains(para, part) {
					out = append(out, "the selector-refusal statement (\""+claim.anchor+"\") is missing "+part)
				}
			}
		}
		if !found {
			out = append(out, "no paragraph carries the selector-refusal statement (looking for: "+claim.anchor+")")
		}
	}
	return out
}

// Defends epic 55 T3: extract-lines, read-file and edit-file now refuse
// selector flags that cannot combine (exit 2, nothing read). Without this
// guard a doc could rot back to the precedence wording, and an agent passing
// two selectors would believe the loser ran — the exact silent drop epic 55
// removed.
func TestDocsStateTheSelectorRefusals(t *testing.T) {
	for doc := range selectorRefusalClaims {
		body, err := os.ReadFile(doc)
		if err != nil {
			t.Fatalf("reading %s: %v", doc, err)
		}
		for _, msg := range selectorRefusalProblems(doc, string(body)) {
			t.Errorf("%s: %s", doc, msg)
		}
	}
}

// Proves the epic 55 guard can fail: the pre-epic-55 wording — the precedence
// claim — must be flagged, and the deletion path that the first version of
// the guard missed: a statement paragraph removed entirely (not replaced by
// the stale wording) must be flagged, for every claim in both docs. The real
// docs must pass first, so the deletions are proven against known-good input.
func TestSelectorRefusalGuardFlagsStaleClaims(t *testing.T) {
	stale := "It is for a pattern that was actually searched: `--lines` and `--start`/`--end` take precedence over `--pattern` and add no note."
	for doc := range selectorRefusalClaims {
		if p := selectorRefusalProblems(doc, stale); len(p) == 0 {
			t.Errorf("%s: the pre-epic-55 sentence was not flagged", doc)
		}
	}
	if p := selectorRefusalProblems("../../../docs/llm-filesystem-commands.md", "`extract-lines` makes two malformed invocations usage errors."); len(p) == 0 {
		t.Error("the two-malformed-invocations sentence was not flagged")
	}
	for doc, claims := range selectorRefusalClaims {
		body, err := os.ReadFile(doc)
		if err != nil {
			t.Fatalf("reading %s: %v", doc, err)
		}
		if p := selectorRefusalProblems(doc, string(body)); len(p) != 0 {
			t.Fatalf("%s: the real doc was flagged: %v", doc, p)
		}
		for _, claim := range claims {
			var kept []string
			removed := false
			for _, para := range strings.Split(string(body), "\n\n") {
				if strings.Contains(para, claim.anchor) {
					removed = true
					continue
				}
				kept = append(kept, para)
			}
			if !removed {
				t.Fatalf("%s: no paragraph carries the anchor %q", doc, claim.anchor)
			}
			if p := selectorRefusalProblems(doc, strings.Join(kept, "\n\n")); len(p) == 0 {
				t.Errorf("%s: deleting the statement %q left the guard green", doc, claim.anchor)
			}
		}
	}
}
