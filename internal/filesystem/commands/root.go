package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"

	goaxi "github.com/samestrin/go-axi"
	"github.com/samestrin/llm-filesystem-axi/internal/filesystem/core"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// defaultVersion is what Version holds when no ldflags stamped it.
const defaultVersion = "1.0.0"

// Version is set at build time via ldflags
var Version = defaultVersion

// readBuildInfo is indirected so tests can stand in for the module version Go
// records in the binary.
var readBuildInfo = debug.ReadBuildInfo

// DisplayVersion is the bare version --version prints, shared by the CLI and
// the MCP server so both report one version. A release build's ldflags stamp
// wins. Without one — `go install ...@v1.0.3` runs no ldflags — it falls back
// to the module version Go recorded, so the binary does not claim the default
// for a release it is not. "(devel)" is not a version and leaves the default
// in place.
func DisplayVersion() string {
	v := Version
	if v == defaultVersion {
		if info, ok := readBuildInfo(); ok && info != nil {
			if mv := info.Main.Version; mv != "" && mv != "(devel)" {
				v = mv
			}
		}
	}
	return strings.TrimPrefix(v, "v")
}

var (
	// Global flags
	formatFlag  string
	jsonOutput  bool
	minOutput   bool
	fullFlag    bool
	fieldsFlag  []string
	allowedDirs []string

	// Resolved output mode, set in PersistentPreRunE from the flags above.
	activeFmt     = FormatTOON
	activeCompact bool
	activeFull    bool
	activeFields  []string
	activeListKey string
	activeCmdPath string
)

// listAnnotation marks a command whose output contains a list, and names the key
// that list lives under. It is what makes --fields answerable before the command
// runs, and it is deliberately separate from the render-time projection spec: a
// command can support --fields while still returning every field by default.
const listAnnotation = "axi.list"

// Output sinks and the exit hook, indirected so the paths that actually ship can
// be tested. OutputResultAXI and OutputError used to write straight to
// os.Stdout/os.Stderr and call os.Exit, which left the live render path with no
// test at all while every output test exercised a function production never
// called.
var (
	outWriter io.Writer = os.Stdout
	errWriter io.Writer = os.Stderr
	exitFunc            = os.Exit
)

// RootCmd returns the root command for llm-filesystem
func RootCmd() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:   "llm-filesystem",
		Short: "High-performance filesystem operations CLI",
		// The bare version, matching the release tag without its "v": the
		// ldflags stamp the tag itself (v1.0.2), and an agent comparing
		// versions wants one form, not "llm-filesystem version v1.0.2".
		Version: DisplayVersion(),
		// No command count here on purpose. It was wrong (27 against a real 28),
		// and the list of commands printed directly below this text is the
		// authoritative answer — a maintained number can only ever drift from it.
		Long: `llm-filesystem provides fast file operations for Claude Code and CLI usage.

Reads, writes, edits, searches and manages files.
Output defaults to token-efficient TOON; use --format json for machine parsing.`,
		SilenceErrors: true,
		SilenceUsage:  true,
		// AXI principle 6, content first: a bare invocation answers with live
		// data rather than a usage screen. Without a Run the root is not
		// Runnable, so cobra returns flag.ErrHelp and prints the help template —
		// the exact anti-pattern the principle names.
		//
		// This does not swallow an unknown subcommand. Cobra resolves the
		// command in Find, which fails before the Runnable check is reached, so
		// a typo still exits 2. --help and --version are handled earlier still.
		Run: runHome,
		// Resolve the output format once, before any subcommand runs. An
		// invalid --format fails loud here (non-zero exit) rather than
		// silently defaulting.
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			// compress-files still accepts --format zip|tar.gz|tgz as a deprecated
			// spelling of --archive-format; that value is not an output format.
			formatSet := cmd.Flags().Changed("format")
			if formatSet && cmd.Name() == "compress-files" && isArchiveType(formatFlag) {
				formatSet = false
			}
			f, compact, err := resolveFormat(formatFlag, formatSet, jsonOutput, minOutput)
			if err != nil {
				return err
			}
			activeFmt, activeCompact = f, compact

			fields, ferr := normalizeFields(fieldsFlag)
			if ferr != nil {
				return ferr
			}
			activeFields = fields

			// Resolved and CHECKED here, before Run.
			//
			// This check used to live in OutputResultAXI, which runs at render
			// time — after the command body had already done its work. So
			// `delete-file --confirm --fields path` deleted the file and THEN
			// reported a usage error, while the docs promise exit 2 means
			// nothing was touched and the agent's rational next move is to retry
			// the same command. Doing it here also means the answer no longer
			// depends on the output format: the text branch returned before the
			// old check and silently ignored --fields entirely.
			// Recorded so a tool failure can name the command that produced it.
			activeCmdPath = cmd.CommandPath()

			activeListKey = cmd.Annotations[listAnnotation]
			if len(activeFields) > 0 && activeListKey == "" {
				return fmt.Errorf("--fields is not supported by %s (it returns no list)", cmd.CommandPath())
			}

			// An explicit --fields beats the ambient LLM_FILESYSTEM_FULL
			// default; a contradictory explicit --full is rejected earlier by
			// the mutual-exclusion group. Forcing full off here is also what
			// keeps --fields away from the legacy JSON+full early return, which
			// skips projection entirely and would silently ignore it (AC12).
			activeFull = resolveFull(cmd.Flags().Changed("full"), fullFlag, os.Getenv(FullEnvVar)) &&
				len(activeFields) == 0
			return nil
		},
	}

	// Marks flag-parse failures so execute can list the command's own flags.
	// Subcommands inherit this, and the message is unchanged.
	rootCmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return flagError{err}
	})

	// Global flags
	rootCmd.PersistentFlags().StringVar(&formatFlag, "format", "toon",
		"Output format: toon (default, token-efficient), json, or text")
	rootCmd.PersistentFlags().BoolVar(&fullFlag, "full", false,
		"Emit all fields instead of the minimal default (env: "+FullEnvVar+")")
	rootCmd.PersistentFlags().BoolVar(&jsonOutput, "json", false, "Output as JSON (deprecated: use --format json)")
	rootCmd.PersistentFlags().BoolVar(&minOutput, "min", false, "Minimal/compact output (deprecated)")
	rootCmd.PersistentFlags().StringSliceVar(&fieldsFlag, "fields", nil,
		"Comma-separated item fields to emit instead of the minimal set (mutually exclusive with --full)")
	rootCmd.PersistentFlags().StringSliceVar(&allowedDirs, "allowed-dirs", nil,
		"Directories the tool is allowed to access (comma-separated)")

	// -v, -V and --version all print the version and exit 0. Declared here
	// rather than left to cobra, which registers its own version flag only
	// after resolving the command: until then it cannot tell --version takes
	// no value, so `--version --format json` failed as unknown command "json".
	// Cobra still does the printing, because the flag is named "version"; -V
	// shares its variable so either spelling sets it. Root-local, not
	// persistent, so `read-file -V` stays an unknown-flag error.
	//
	// pflag gives every flag a long name, and -V's was once "version-alias",
	// which the command line accepted as an undocumented third spelling (debt
	// 99969966). Its long name now contains "=": pflag splits --name=value at
	// the first "=", so no argument can ever name it, and -V is shorthand-only.
	var showVersion bool
	rootCmd.Flags().BoolVarP(&showVersion, "version", "v", false, "Print the version and exit")
	rootCmd.Flags().BoolVarP(&showVersion, versionShorthandOnly, "V", false, "Print the version and exit")
	_ = rootCmd.Flags().MarkHidden(versionShorthandOnly)
	rootCmd.SetVersionTemplate("{{.Version}}\n")

	// --axi is a no-op alias for the TOON default, accepted so a habit from the
	// sibling AXI tools does not exit 2. It is never read: it must not override
	// --format or --json. Hidden so --help does not advertise it.
	rootCmd.PersistentFlags().Bool("axi", false, "No-op alias for the default TOON output")
	_ = rootCmd.PersistentFlags().MarkHidden("axi")

	// Contradictory instructions, so cobra rejects them before the command runs.
	// Its error surfaces through execute, which means exit 2 and a structured
	// body come for free.
	rootCmd.MarkFlagsMutuallyExclusive("full", "fields")

	// Add all subcommands
	addReadCommands(rootCmd)
	addWriteCommands(rootCmd)
	addEditCommands(rootCmd)
	addDirectoryCommands(rootCmd)
	addSearchCommands(rootCmd)
	addFileOpsCommands(rootCmd)
	addAdvancedCommands(rootCmd)
	rootCmd.AddCommand(setupCmd())

	// Every command that returns a list, and the key its list lives under.
	// Kept as one table rather than a line in each of seven constructors, so
	// the set is readable in one place; TestEveryAnnotatedListCommandExists
	// catches a name that no longer resolves.
	//
	// The last three have no render-time projection spec on purpose: their full
	// output is their default, and annotating them adds --fields without
	// changing what they return when it is absent.
	for name, key := range map[string]string{
		"list-directory":       "items",
		"get-directory-tree":   "children",
		"search-files":         "matches",
		"search-code":          "matches",
		"read-multiple-files":  "files",
		"write-multiple-files": "files",
		"find-large-files":     "files",
	} {
		for _, c := range rootCmd.Commands() {
			if c.Name() != name {
				continue
			}
			if c.Annotations == nil {
				c.Annotations = map[string]string{}
			}
			c.Annotations[listAnnotation] = key
		}
	}
	applyExamples(rootCmd)

	// The landing view lists the working directory.
	rootCmd.Annotations = map[string]string{listAnnotation: "items"}

	return rootCmd
}

// GetAllowedDirs returns the expanded allowed directories
func GetAllowedDirs() []string {
	expanded := make([]string, 0, len(allowedDirs))
	for _, dir := range allowedDirs {
		if strings.HasPrefix(dir, "~") {
			home, err := os.UserHomeDir()
			if err == nil {
				dir = strings.Replace(dir, "~", home, 1)
			}
		}
		expanded = append(expanded, dir)
	}
	return expanded
}

// OutputResult renders the result in the active output format (toon/json/text)
// with no minimal projection or next-step hints. Non-list commands use this.
func OutputResult(result interface{}, textFn func() string) {
	OutputResultAXI(result, nil, nil, textFn)
}

// OutputResultAXI renders result applying the AXI experience: a minimal field
// projection (spec maps array field -> kept item keys) when not in --full mode,
// and next-step hints (AXI #9). The full + JSON combination is kept
// byte-identical to the pre-AXI --json output for legacy consumers.
// checkFields validates activeFields against the payload and returns the spec to
// project with. On a bad selection it emits the usage diagnostic itself and
// returns false, and the caller must return without rendering.
//
// Shared by the text branch and the structured branches deliberately. When this
// lived only in the structured path, `--format text --fields nosuchfield` was
// silently accepted while the same selection was a hard exit 2 in TOON and JSON
// — one invocation with three different verdicts depending on formatting.
func checkFields(payload interface{}, spec map[string][]string) (map[string][]string, bool) {
	// Which array the selection applies to. The call site's spec names it when
	// the command has a default minimal view; otherwise the command's
	// annotation does. PersistentPreRunE has already refused the case where
	// neither exists, so reaching here without a target is a wiring bug.
	target := spec
	if target == nil && activeListKey != "" {
		target = map[string][]string{activeListKey: nil}
	}
	if target == nil {
		emitDiagnostic(activeFmt, activeCompact,
			fmt.Errorf("--fields is not supported by this command (it returns no list)"),
			goaxi.ExitUsage, nil)
		return nil, false
	}

	// Validated against what the payload actually holds, which is exactly the
	// set --full would expose, ,omitempty included. An empty union means an
	// empty result, and rejecting there would fail a correct --fields purely
	// because the directory happened to have nothing in it.
	avail := availableFields(payload, target)
	if missing := unknownFields(activeFields, avail); len(avail) > 0 && len(missing) > 0 {
		emitDiagnostic(activeFmt, activeCompact,
			fmt.Errorf("unknown --fields: %s", strings.Join(missing, ", ")),
			goaxi.ExitUsage,
			[]string{"Available fields: " + strings.Join(sortedFieldNames(avail), ", ")})
		return nil, false
	}

	return overrideSpec(target, withAlwaysKept(activeFields)), true
}

// writeHelp is goaxi.WriteHelp behind a variable so the guidance-failure paths
// below can be exercised. Their sink is a bytes.Buffer, whose writes never fail,
// so both branches were unreachable from any test — and one of them, the one
// that re-renders a diagnostic without its guidance, is the difference between
// losing a hint and losing the error itself. A test swaps this; nothing else
// does.
var writeHelp = goaxi.WriteHelp

// stepsFn is a closure rather than a slice so a command can decide its guidance
// from what it actually found. A fixed slice is built before the result exists,
// which is how a zero-match search came to offer "Open a match" — a step naming
// a target that was not there. nil is a valid value and means no guidance, which
// is why the 23 call sites that never had any compile unchanged.
func OutputResultAXI(result interface{}, spec map[string][]string, stepsFn func() []string, textFn func() string) {
	// Resolved once, not per format branch: JSON and TOON must never disagree
	// about what the next step is, and a command whose guidance is expensive to
	// build must not pay for it twice.
	var steps []string
	if stepsFn != nil {
		steps = stepsFn()
	}

	// Human text: render the text body, then append hints as trailing lines.
	if activeFmt == FormatText {
		// --fields does not change what text renders, but an invalid selection
		// must still be refused here, or the same invocation is an error in two
		// formats and silently accepted in the third.
		if len(activeFields) > 0 {
			payload, gerr := toGeneric(result)
			if gerr != nil {
				OutputError(fmt.Errorf("cannot represent result: %w", gerr))
				return
			}
			if _, ok := checkFields(payload, spec); !ok {
				return
			}
		}

		fmt.Fprint(outWriter, textFn()+"\n"+textSteps(steps))
		return
	}

	// Full + JSON: legacy byte-identical path — no projection, no hints.
	if activeFmt == FormatJSON && activeFull {
		var b []byte
		if activeCompact {
			b, _ = json.Marshal(result)
		} else {
			b, _ = json.MarshalIndent(result, "", "  ")
		}
		fmt.Fprintln(outWriter, string(b))
		return
	}

	// Everything else renders through the generic representation so projection
	// and hint injection can apply consistently across TOON and JSON.
	payload, err := toGeneric(result)
	if err != nil {
		// This used to print raw json.Marshal(result) and return zero, so a
		// caller that asked for TOON silently received JSON with no marker.
		OutputError(fmt.Errorf("cannot represent result: %w", err))
		return
	}
	if len(activeFields) > 0 {
		projected, ok := checkFields(payload, spec)
		if !ok {
			return
		}
		spec = projected
	}

	if !activeFull && spec != nil {
		payload = projectGeneric(payload, spec)
	}

	// Contextual disclosure (AXI principle 9) takes a different shape per
	// format, because the formats have different rules about what one document
	// is. TOON gets a trailing help[] block: the inline array is the only form
	// in circulation that survives its own codec, so body and block decode as a
	// single value. JSON cannot take an appended TOON line without ceasing to
	// be one JSON document, so it keeps the payload field it has always had.
	if activeFmt == FormatJSON {
		payload = injectNextSteps(payload, steps)
	}

	out, rerr := renderGeneric(activeFmt, activeCompact, payload)
	if rerr != nil {
		// Same reasoning as above: refuse rather than emit a payload in a
		// format the caller did not ask for and cannot detect.
		OutputError(rerr)
		return
	}

	// The payload and the help block are ONE document, so they are assembled
	// first and written once. Writing them separately left a window where the
	// payload landed and the block did not; the caller then received an error
	// body appended to a half-written document, which is two conflicting
	// documents on one stream.
	var doc bytes.Buffer
	doc.WriteString(out)
	doc.WriteByte('\n')

	if activeFmt == FormatTOON {
		// WriteHelp writes nothing for an empty list, so a command with no
		// meaningful next step emits no stray block. It sanitizes each line,
		// which matters because step text interpolates caller-supplied paths.
		if err := writeHelp(&doc, steps); err != nil {
			OutputError(err)
			return
		}
	}

	if _, err := outWriter.Write(doc.Bytes()); err != nil {
		// The sink is gone, so a structured body cannot reach it either. Report
		// on stderr and fail; do not retry the payload through OutputError.
		fmt.Fprintln(errWriter, "Error: "+err.Error())
		exitFunc(int(goaxi.ExitError))
	}
}

// emitDiagnostic renders err in f and exits with code.
//
// Every format goes to stdout, the stream an agent actually reads — AXI
// reserves stderr for logs. Text used to go to stderr, which left stdout empty
// for a caller that asked for text and then got nothing to act on (epic 10 T3).
// Nothing is also written to stderr: a diagnostic written to both streams is one
// event that a caller merging them counts twice, and reports as two failures
// when only one happened.
//
// The exit code is a parameter rather than a constant because the same rendering
// serves two different situations. A malformed invocation and a failed operation
// need the same structured body and emphatically different codes.
// steps is recovery guidance and follows the same three-way split the success
// path uses: JSON carries it inside the document (renderError places it), TOON
// gets a trailing help[] block, text gets the human bullets. An error document
// therefore has the same shape as every other document this tool emits.
//
// Body and guidance are assembled and written once, for the reason the payload
// and its help block are: a consumer must never receive half of one document.
func emitDiagnostic(f Format, compact bool, err error, code goaxi.ExitCode, steps []string) {
	var doc bytes.Buffer
	doc.WriteString(renderError(f, compact, err, steps))
	doc.WriteByte('\n')

	switch f {
	case FormatTOON:
		// WriteHelp writes nothing for an empty list, so an error with no
		// actionable step emits no stray block.
		if herr := writeHelp(&doc, steps); herr != nil {
			// Guidance is an enhancement. Losing it must not also cost the
			// caller the diagnostic, which is the only part it can act on.
			doc.Reset()
			doc.WriteString(renderError(f, compact, err, nil))
			doc.WriteByte('\n')
		}
	case FormatText:
		doc.WriteString(textSteps(steps))
	}

	// Best effort: this is already the failure path, so a write error here has
	// nowhere left to report itself except the exit code.
	_, _ = outWriter.Write(doc.Bytes())
	exitFunc(int(code))
}

// OutputError renders a TOOL failure in the active output format and exits
// ExitError: the operation was attempted and it did not work.
//
// A *core.UsageError is the exception: core refused the request before
// attempting it, so it is a usage error and exits ExitUsage.
func OutputError(err error) {
	var usage *core.UsageError
	if errors.As(err, &usage) {
		steps := toolFailureSteps(err)
		if usage.Hint != "" {
			steps = []string{usage.Hint}
		}
		emitDiagnostic(activeFmt, activeCompact, err, goaxi.ExitUsage, steps)
		return
	}
	emitDiagnostic(activeFmt, activeCompact, err, goaxi.ExitError, toolFailureSteps(err))
}

// toolFailureSteps is the guidance carried by every tool failure.
//
// A path that does not exist gets the command that shows what does: listing
// its parent. That step is attached only when the error itself carries the
// missing path (an *fs.PathError wrapping fs.ErrNotExist), so it is never a
// guess. AXI 9 asks for the fixing command rather than --help.
//
// A path that could not be opened for lack of permission names the path and
// the command that shows its mode, on the same terms: only when the error is
// an *fs.PathError wrapping fs.ErrPermission. Pointing at --help there sent
// the caller to check flags that were fine.
//
// Everything else names the failing command's own --help rather than guessing
// at the cause. An invented per-error suggestion — "try --allowed-dirs" — is
// wrong for some of the errors it would be attached to, and AC10 forbids a
// help line the agent cannot act on. --help is always valid and always exists,
// which is what makes it safe to attach unconditionally.
//
// Errors that know their own recovery still pass better steps directly through
// emitDiagnostic, or carry them as a *core.HintedError; this is the floor, not
// the ceiling.
func toolFailureSteps(err error) []string {
	var hinted *core.HintedError
	if errors.As(err, &hinted) && hinted.Hint != "" {
		return []string{hinted.Hint}
	}
	var pe *fs.PathError
	if errors.Is(err, fs.ErrNotExist) && errors.As(err, &pe) {
		return []string{"See what exists there: llm-filesystem list-directory --path " + filepath.Dir(pe.Path)}
	}
	if errors.Is(err, fs.ErrPermission) && errors.As(err, &pe) {
		return []string{"Check the permissions on " + pe.Path + ": llm-filesystem get-file-info --path " + pe.Path}
	}

	path := activeCmdPath
	if path == "" {
		// No subcommand resolved, so the root is the honest answer.
		path = "llm-filesystem"
	}
	return []string{"Check the flags and what they mean: " + path + " --help"}
}

// Execute runs the CLI against the real process arguments.
func Execute() {
	execute(os.Args[1:])
}

// execute runs the root command with the given args and selects the exit status.
//
// Any error arriving here is a USAGE error, and that is structural rather than a
// guess: every subcommand uses cobra's Run rather than RunE and reports its own
// failures through OutputError, which exits before returning. So the only errors
// that can reach this point are cobra's own parse and resolution failures —
// unknown subcommand, unknown flag, missing required flag, invalid --format.
//
// The error used to be discarded. SilenceErrors is set on the root command so
// cobra does not print it either, which meant all four classes exited 1 with
// nothing on either stream — a bare non-zero status and nothing to act on. The
// parseFormat message was built and thrown away. AXI principle 6 asks a tool to
// fail loud on unknown input.
//
// ExitUsage is deliberately distinct from ExitError. A typo and a broken tool
// are different situations, and an agent cannot decide whether a retry is
// worthwhile if they share a code.
//
// The diagnostic was plain text on stderr regardless of --format, so an agent
// running --format json got nothing parseable from a typo and stdout — the
// stream it reads — stayed empty. It now renders through the same structured
// path a tool failure takes, which is why the two differ only in their code.
//
// The format comes from argv rather than from activeFmt, because for an unknown
// flag or subcommand cobra fails during parsing and PersistentPreRunE, which is
// what assigns activeFmt, never runs at all.
func execute(args []string) {
	// Cobra falls back to os.Args[1:] when SetArgs is given nil. Production
	// never reaches that — a bare invocation yields an empty but non-nil slice —
	// but a caller passing nil would silently parse THIS process's arguments,
	// which under `go test` are the test binary's own flags. Normalizing here
	// beats relying on every future caller knowing.
	if args == nil {
		args = []string{}
	}

	cmd := RootCmd()
	cmd.SetArgs(args)
	cmd.SetOut(outWriter)
	cmd.SetErr(errWriter)

	// ExecuteC returns the command cobra actually resolved: the root for an
	// unknown subcommand, and the subcommand itself for a bad flag or a missing
	// required one. Naming that beats scanning argv, which cannot tell a
	// subcommand from a flag's value.
	failed, err := cmd.ExecuteC()
	if err != nil {
		f, compact := formatFromArgs(cmd, args)
		emitDiagnostic(f, compact, err, goaxi.ExitUsage, usageSteps(failed, err))
	}
}

// versionShorthandOnly is -V's long name, unreachable from argv by design.
const versionShorthandOnly = "V=shorthand-only"

// flagError marks an error as cobra's flag-parse failure. The root's
// FlagErrorFunc wraps every one, and subcommands inherit that func, so this is
// how execute tells a bad flag from an unknown subcommand without matching on
// cobra's message text.
type flagError struct{ error }

func (e flagError) Unwrap() error { return e.error }

// usageSteps is the guidance for a usage error on the command cobra resolved.
//
// A flag error also names the command's own flags inline, so an agent that
// guessed a flag name learns the real ones without a second call. The list is
// exactly the "Flags:" block of that command's --help — LocalFlags, hidden ones
// left out, sorted by long name — and the --help pointer stays, because the
// list carries no types or meanings. Global flags are not the command's own and
// are left to --help.
func usageSteps(failed *cobra.Command, err error) []string {
	path := "llm-filesystem"
	if failed != nil {
		path = failed.CommandPath()
	}
	pointer := path + " --help"

	var fe flagError
	if failed == nil || !errors.As(err, &fe) {
		return []string{"Valid flags and subcommands: " + pointer}
	}

	var flags []string
	failed.LocalFlags().VisitAll(func(fl *pflag.Flag) {
		if fl.Hidden {
			return
		}
		s := "--" + fl.Name
		if fl.Shorthand != "" {
			s += " (-" + fl.Shorthand + ")"
		}
		flags = append(flags, s)
	})
	if len(flags) == 0 {
		return []string{"Valid flags and subcommands: " + pointer}
	}
	sort.Strings(flags)

	return []string{"Flags of " + path + ": " + strings.Join(flags, ", ") +
		"; types and subcommands: " + pointer}
}
