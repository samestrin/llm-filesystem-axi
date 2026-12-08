package demo

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// render.sh renders the demo GIF. The property this file defends: a render
// must not start when the font it needs is missing. VHS silently falls back
// to a serif font and still exits 0 when JetBrains Mono is absent, which is
// how a demo GIF once shipped with the wrong font. The script exists to fail
// first, and these tests keep it failing. Stubs stand in for vhs, ttyd,
// ffmpeg, fc-list and make, so no render or build runs in CI.

// stubLogEnv names the file every stub appends a line to, proving what the
// script called and in what order.
const stubLogEnv = "DEMO_RENDER_STUB_LOG"

// vhsStub records its arguments, working directory and PATH. A render that
// reaches vhs appends three lines to the stub log; a render that refuses
// before vhs appends none.
const vhsStub = `#!/bin/sh
{
  echo "vhs-args: $*"
  echo "vhs-cwd: $(pwd)"
  echo "vhs-path: $PATH"
} >> "$DEMO_RENDER_STUB_LOG"
exit 0
`

// makeStub stands in for the real build: the script must run the repo's
// normal build target before rendering, and the stub records that it did.
const makeStub = `#!/bin/sh
echo "make-args: $*" >> "$DEMO_RENDER_STUB_LOG"
exit 0
`

// fcListNoFont prints nothing, the shape of a machine with fontconfig but no
// JetBrains Mono installed.
const fcListNoFont = `#!/bin/sh
exit 0
`

// fcListWithFont prints a long list the way a real machine does: the
// JetBrains Mono line first, then hundreds of others. The length is the
// point: a one-line list hides a pipefail refusal — `grep -q` exits on its
// first match while fc-list is still writing, and under `set -o pipefail`
// the writer dies of SIGPIPE and the script refuses a machine that has the
// font. The happy path must exercise a list long enough to overflow any
// pipe buffer.
const fcListWithFont = `#!/bin/sh
echo '/usr/share/fonts/truetype/jetbrains/JetBrainsMono-Regular.ttf: "JetBrains Mono":style=Regular'
i=1
while [ "$i" -le 300 ]; do
  echo "/usr/share/fonts/x/font$i.ttf: \"Some Font $i\":style=Regular"
  i=$((i+1))
done
exit 0
`

// noopStub stands in for a tool the script only checks is present.
const noopStub = `#!/bin/sh
exit 0
`

// renderStubs writes a directory of stub commands with fc-list printing
// fontLines, minus every tool named in missing (that stub is left out of the
// directory, so command -v cannot find it). It returns a PATH value with the
// stub directory first, followed by a farm of symlinks to every real command
// except the missing ones — a machine that has the stub tools and lacks the
// rest — and the log the stubs write to.
func renderStubs(t *testing.T, fontLines string, missing ...string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(t.TempDir(), "calls.log")
	stubs := map[string]string{
		"fc-list": fontLines,
		"vhs":     vhsStub,
		"ttyd":    noopStub,
		"ffmpeg":  noopStub,
		"make":    makeStub,
	}
	for _, m := range missing {
		delete(stubs, m)
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir + string(os.PathListSeparator) + pathWithout(t, missing...), log
}

// pathWithout builds a directory of symlinks to every command on PATH except
// the named ones, so a test can hide a tool the machine really has. Only the
// first command of each name is linked, as PATH would find.
func pathWithout(t *testing.T, hide ...string) string {
	t.Helper()
	dir := t.TempDir()
	hidden := map[string]bool{}
	for _, h := range hide {
		hidden[h] = true
	}
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		entries, err := os.ReadDir(p)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if hidden[name] {
				continue
			}
			link := filepath.Join(dir, name)
			if _, err := os.Lstat(link); err == nil {
				continue
			}
			_ = os.Symlink(filepath.Join(p, name), link)
		}
	}
	return dir
}

// runRender runs docs/demo/render.sh from the repository root with the stub
// directory first on PATH, and returns the combined output and exit status.
//
// The script file is read here as well as executed, so Go's test cache
// depends on render.sh: executing by path alone let a render.sh-only edit
// report a cached PASS without running anything (the same reason
// install_test.go reads install.sh).
func runRender(t *testing.T, path, log string) (string, int) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("render.sh does not target Windows")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	if _, err := os.ReadFile("render.sh"); err != nil {
		t.Fatalf("reading render.sh: %v", err)
	}
	cmd := exec.Command("bash", "docs/demo/render.sh")
	cmd.Dir = "../.."
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "PATH=") || strings.HasPrefix(kv, stubLogEnv+"=") {
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = append(env,
		"PATH="+path,
		stubLogEnv+"="+log)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if err == nil {
		return out.String(), 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return out.String(), ee.ExitCode()
	}
	t.Fatalf("running render.sh: %v\noutput:\n%s", err, out.String())
	return "", -1
}

// stubCalls returns the log the stubs wrote; a missing log means nothing was
// called.
func stubCalls(t *testing.T, log string) string {
	t.Helper()
	body, err := os.ReadFile(log)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatal(err)
	}
	return string(body)
}

// assertRefusedBeforeVhs fails if the render reached vhs or make after a
// refusal: the whole point is stopping before a render is spent.
func assertRefusedBeforeVhs(t *testing.T, log, out string) {
	t.Helper()
	if calls := stubCalls(t, log); calls != "" {
		t.Errorf("a refused render still called a stub:\n%s\noutput:\n%s", calls, out)
	}
}

// The case this script exists for: fc-list lists no JetBrains Mono, and the
// render must stop with a message naming the font, before vhs or the build
// runs. VHS itself would render a serif fallback and exit 0.
func TestRenderScriptRefusesMissingFont(t *testing.T) {
	bin, log := renderStubs(t, fcListNoFont)

	out, code := runRender(t, bin, log)
	if code == 0 {
		t.Fatalf("render.sh exited 0 when fc-list listed no font\noutput:\n%s", out)
	}
	if !strings.Contains(out, "JetBrains Mono") {
		t.Errorf("refusal does not name the missing font\noutput:\n%s", out)
	}
	assertRefusedBeforeVhs(t, log, out)
}

// A missing vhs, ttyd or ffmpeg must stop the render with the tool named.
// Each is checked before any work starts, so nothing is called.
func TestRenderScriptRefusesMissingTool(t *testing.T) {
	for _, tool := range []string{"vhs", "ttyd", "ffmpeg"} {
		t.Run(tool, func(t *testing.T) {
			bin, log := renderStubs(t, fcListWithFont, tool)

			out, code := runRender(t, bin, log)
			if code == 0 {
				t.Fatalf("render.sh exited 0 without %s\noutput:\n%s", tool, out)
			}
			if !strings.Contains(out, tool) {
				t.Errorf("refusal does not name the missing tool %s\noutput:\n%s", tool, out)
			}
			assertRefusedBeforeVhs(t, log, out)
		})
	}
}

// With everything present the script builds the binary (the repo's normal
// build target), then runs vhs on the tape from the repository root with the
// build directory first on PATH, so the render uses the binary just built.
// The stubs prove each of those, without a real render or build.
func TestRenderScriptRendersViaVhs(t *testing.T) {
	bin, log := renderStubs(t, fcListWithFont)

	out, code := runRender(t, bin, log)
	if code != 0 {
		t.Fatalf("render.sh exited %d with every tool and font present\noutput:\n%s", code, out)
	}
	calls := stubCalls(t, log)
	if !strings.Contains(calls, "make-args: build\n") {
		t.Errorf("the script did not run the repo's build target before vhs\nstubs:\n%s\noutput:\n%s", calls, out)
	}
	if !strings.Contains(calls, "vhs-args: docs/demo/llm-filesystem.tape") {
		t.Errorf("vhs was not run on the tape\nstubs:\n%s\noutput:\n%s", calls, out)
	}
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(calls, "vhs-cwd: "+repoRoot+"\n") {
		t.Errorf("vhs did not run from the repository root %s\nstubs:\n%s\noutput:\n%s", repoRoot, calls, out)
	}
	wantPrefix := filepath.Join(repoRoot, "build") + string(os.PathListSeparator)
	if !strings.Contains(calls, "vhs-path: "+wantPrefix) {
		t.Errorf("vhs ran without the build directory first on PATH\nstubs:\n%s\noutput:\n%s", calls, out)
	}
}
