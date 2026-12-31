# llm-filesystem-axi

`llm-filesystem` is a single Go binary that gives an AI agent, or you, commands to read, write, edit, search and manage local files, with [AXI](https://axi.md)-compliant output built for agents to parse.

<a href="https://github.com/samestrin/llm-filesystem-axi/actions/workflows/test.yml"><img src="https://github.com/samestrin/llm-filesystem-axi/actions/workflows/test.yml/badge.svg" alt="CI"></a> <a href="https://github.com/samestrin/llm-filesystem-axi/releases/latest"><img src="https://img.shields.io/github/v/release/samestrin/llm-filesystem-axi" alt="Latest release"></a> <a href="LICENSE"><img src="https://img.shields.io/github/license/samestrin/llm-filesystem-axi" alt="License"></a>

## Demo

<img src="docs/demo/llm-filesystem.gif" alt="A terminal session running llm-filesystem v1.1.3: the version check, a file read, a code search and a directory listing in TOON output">

The GIF is rendered from [`docs/demo/llm-filesystem.tape`](docs/demo/llm-filesystem.tape); [`docs/demo/README.md`](docs/demo/README.md) gives the command that renders it again.

## Why

- An agent that reads a large file needs to know what it missed. A read over the size budget returns the leading content plus `truncated`, `total_size` and `next_offset`, and exits `0`, so the agent can continue from the exact offset instead of getting a refusal.
- Listings in full JSON spend most of their tokens on repeated field names. Output defaults to TOON with a minimal field set, which removes most of the tokens from a large directory listing (measured in [`docs/background.md`](docs/background.md)).
- A typo and a broken tool need different responses. Usage errors exit `2` and tool failures exit `1`, and every non-zero exit prints a diagnostic, so an agent can tell whether a retry is worthwhile.
- Deleting by mistake is hard to undo. `delete-file`, a `move-file` or `copy-file` onto an existing destination, and any destructive `batch-file-operations` entry refuse to run without `--confirm`.
- Agents run in many environments. It ships as static binaries with no runtime: an agent that can run a command can use the CLI, and a host that only speaks MCP can run the thin `llm-filesystem-mcp` server beside it.

## Install

### Release binary with the installer

```bash
curl -fsSL https://raw.githubusercontent.com/samestrin/llm-filesystem-axi/main/install.sh | bash
```

The installer downloads the release binaries for your platform (Linux or macOS, amd64 or arm64) — the `llm-filesystem` CLI and the `llm-filesystem-mcp` server — and `SHA256SUMS.txt`, verifies each binary against it, runs each with `--version`, and installs them to `~/.local/bin`. On a failed download, a checksum mismatch, or a binary that does not run on your machine it installs nothing and exits non-zero. A release that predates the MCP server (v1.0.3 and earlier) has no server asset: the installer says the server was not installed, installs the verified CLI alone, and exits `0`. Set `INSTALL_DIR` to install elsewhere, or `LLM_FILESYSTEM_VERSION` to pin a release tag.

### Release binary by hand

Each release publishes `llm-filesystem-linux-amd64`, `llm-filesystem-linux-arm64`, `llm-filesystem-darwin-amd64`, `llm-filesystem-darwin-arm64`, `llm-filesystem-windows-amd64.exe` and `SHA256SUMS.txt`. Releases that ship the MCP server also publish the matching `llm-filesystem-mcp-<os>-<arch>` assets, listed in the same `SHA256SUMS.txt`; v1.0.3 and earlier have none. Download your platform's binary and the checksum file, check the one line for your asset, then install it:

```bash
curl -fsSLO https://github.com/samestrin/llm-filesystem-axi/releases/download/v1.1.3/llm-filesystem-linux-amd64
curl -fsSLO https://github.com/samestrin/llm-filesystem-axi/releases/download/v1.1.3/SHA256SUMS.txt
grep ' llm-filesystem-linux-amd64$' SHA256SUMS.txt | sha256sum -c -    # macOS: shasum -a 256 -c -
mkdir -p ~/.local/bin && install -m 755 llm-filesystem-linux-amd64 ~/.local/bin/llm-filesystem
```

The server installs the same way: download its asset for your platform, check its line in `SHA256SUMS.txt`, and install it beside the CLI as `llm-filesystem-mcp`.

### go install

Requires Go 1.25 or later.

```bash
go install github.com/samestrin/llm-filesystem-axi/cmd/llm-filesystem@v1.1.3
```

This installs to `$(go env GOPATH)/bin`, and `--version` prints the tag you installed, without the `v` (`1.1.3` here). A `go install` adds no version stamp, so from `v1.0.3` on the binary falls back to the module version Go records. `v1.0.2` and earlier read only the stamp that the release builds and `make build` add, so a `go install` of one of them prints `1.0.0`; the code is still that release's code.

From `v1.1.0`, the first release that ships the server, `go install github.com/samestrin/llm-filesystem-axi/cmd/llm-filesystem-mcp@v1.1.3` installs it the same way and it reports the same version; v1.0.3 and earlier do not contain that package.

### From source

```bash
git clone https://github.com/samestrin/llm-filesystem-axi.git
cd llm-filesystem-axi
make build                 # outputs both binaries to ./build/
make install               # copies the CLI to /usr/local/bin (may require sudo)
```

### Agent paths

With Claude Code, Codex or OpenCode, run one command in your project:

```bash
llm-filesystem setup
```

It merges a SessionStart hook into `.claude/settings.json` (keeping every other key and hook), writes the Agent Skill to `.claude/skills/llm-filesystem/SKILL.md`, merges a SessionStart hook into `.codex/hooks.json` for Codex, and writes a plugin to `.opencode/plugins/llm-filesystem.js` that adds the home view to OpenCode's system context. Both hooks and the OpenCode plugin name the binary by its absolute path unless `PATH` finds this same binary, and a later run repairs the path if the binary has moved. Codex runs a project's hooks only once you trust the project and review the hook. It is idempotent, never prompts, and supports `--dry-run`. See [`integrations/claude-code/`](integrations/claude-code/).

To install only the skill with the skills CLI:

```bash
npx skills add samestrin/llm-filesystem-axi --skill llm-filesystem --agent claude-code -y
```

`--agent` and `-y` make it non-interactive; without them the skills CLI prompts, and fails when there is no terminal to prompt on. The skill alone does not install the binary.

For any other agent, append the routing guidance to your project's `AGENTS.md` or `CLAUDE.md`. It lists all 29 commands grouped by task, says when to reach for them instead of built-in single-file tools, and covers the two behaviours that surprise agents: large reads truncate rather than fail, and destructive operations need `--confirm`.

```bash
curl -fsSL https://raw.githubusercontent.com/samestrin/llm-filesystem-axi/main/integrations/cli/AGENTS.md >> ./AGENTS.md
```

That list is checked against the binary in both directions by tests, so a command cannot be added, renamed or removed without the documentation failing CI.

### Upgrade

Re-run the installer. It replaces the existing binaries and prints, for each, the version installed and the one it replaced:

```bash
curl -fsSL https://raw.githubusercontent.com/samestrin/llm-filesystem-axi/main/install.sh | bash
curl -fsSL https://raw.githubusercontent.com/samestrin/llm-filesystem-axi/main/install.sh | LLM_FILESYSTEM_VERSION=v1.1.3 bash   # pin a release
llm-filesystem --version
```

If the installer warns that some path shadows the new install, an older copy sits earlier on your `PATH` and still runs instead of the one just installed; a pre-1.0 `llm-filesystem` rejects `--confirm` and fails every delete. The warning covers both binaries: an older `llm-filesystem-mcp` earlier on `PATH` shadows the server the installer just installed or upgraded. Remove the older copy, or put `~/.local/bin` (or your `INSTALL_DIR`) earlier on your `PATH`.

With `go install`, run the same command again with `@latest` or a newer tag.

### Uninstall

Remove the binaries from where they were installed:

```bash
rm ~/.local/bin/llm-filesystem                 # installer default; or "$INSTALL_DIR/llm-filesystem"
rm ~/.local/bin/llm-filesystem-mcp             # installer default; or "$INSTALL_DIR/llm-filesystem-mcp"
rm "$(go env GOPATH)/bin/llm-filesystem"       # go install
rm "$(go env GOPATH)/bin/llm-filesystem-mcp"   # go install
sudo rm /usr/local/bin/llm-filesystem          # make install
```

`setup` has no undo command. To remove what it wrote in a project, delete `.claude/skills/llm-filesystem/` and remove the SessionStart hook whose command is `llm-filesystem` or a path ending in `llm-filesystem` from `.claude/settings.json` and from `.codex/hooks.json`, and delete `.opencode/plugins/llm-filesystem.js`.

## Quick start

```bash
curl -fsSL https://raw.githubusercontent.com/samestrin/llm-filesystem-axi/main/install.sh | bash
export PATH="$HOME/.local/bin:$PATH"          # if ~/.local/bin is not on PATH yet
llm-filesystem --version
cd ~/hello                                   # any project directory
llm-filesystem
llm-filesystem read-file --path go.mod
```

Output, trimmed to the lines that matter:

```text
Downloading llm-filesystem-linux-amd64 (latest) from https://github.com/samestrin/llm-filesystem-axi/releases/latest/download
Checksum verified.

1.1.3

about: "Fast filesystem operations for an AI agent: read, write, edit, search and manage files."
bin: ~/.local/bin/llm-filesystem
cwd: ~/hello
home: ~
items[3]{name,size_readable,type}:
  README.md,8 B,file
  go.mod,34 B,file
  src,4.1 kB,directory
total: 3
help[3]: "List another directory: llm-filesystem list-directory --path <path>","Search file contents: llm-filesystem search-code --path . --pattern <text>","Full command reference: llm-filesystem --help"

content: "module example.com/hello\n\ngo 1.24\n"
lines: 3
path: go.mod
size: 34
```

Run with no arguments, it answers with live data (the binary in use, the working directory, and what is in it) rather than a usage screen.

## Usage

The binary has 29 commands. `llm-filesystem --help` lists them and `llm-filesystem <command> --help` gives each one's flags.

| Command | What it does |
|---------|--------------|
| `read-file` | Read a file |
| `read-multiple-files` | Read multiple files simultaneously |
| `extract-lines` | Extract specific lines from a file |
| `write-file` | Write content to a file |
| `write-multiple-files` | Write multiple files in a single operation |
| `large-write-file` | Write large files with backup and verification |
| `edit-block` | Replace a block of text in a file |
| `edit-blocks` | Apply multiple edits to a file |
| `edit-file` | Line-based file editing |
| `edit-multiple-blocks` | Edit multiple parts of a file with different modes |
| `safe-edit` | Safe edit with backup and dry-run support |
| `search-and-replace` | Search and replace across files |
| `list-directory` | List directory contents |
| `get-directory-tree` | Get directory tree structure |
| `search-files` | Search for files by name |
| `search-code` | Search for patterns in file contents |
| `find-large-files` | Find large files |
| `get-file-info` | Get detailed file information |
| `get-disk-usage` | Get disk usage for a path |
| `create-directory` | Create a directory |
| `copy-file` | Copy a file or directory |
| `move-file` | Move or rename a file or directory |
| `delete-file` | Delete a file or directory |
| `batch-file-operations` | Perform batch file operations |
| `sync-directories` | Synchronize two directories |
| `compress-files` | Compress files into an archive |
| `extract-archive` | Extract an archive |
| `list-allowed-directories` | List allowed directories |
| `setup` | Register llm-filesystem with Claude Code, Codex and OpenCode in this project |

One example per main command:

```bash
llm-filesystem read-file --path go.mod --line-start 1 --line-count 2
llm-filesystem list-directory --path . --sort-by size
llm-filesystem get-directory-tree --path . --depth 2 --include-files
llm-filesystem search-code --path . --pattern "func main" --context 1
llm-filesystem search-files --path . --pattern "*.go"
llm-filesystem write-file --path notes.txt --content "first line"
llm-filesystem edit-block --path notes.txt --old "first" --new "second"
llm-filesystem delete-file --path notes.txt --confirm
llm-filesystem sync-directories --source src --dest backup --dry-run
llm-filesystem setup --dry-run
```

To restrict every command to specific directories, pass `--allowed-dirs`, for example `--allowed-dirs /Users/me/projects,/tmp`. A path outside them fails with exit `1`. Symlinks are resolved first, in the path and in each allowed directory, so a link inside an allowed directory that points outside it counts as outside, and so does a directory being copied, synced or archived that holds such a link, or a destination tree that does. A hard link has no target to resolve, so an existing file with more than one hard link, whose other names may be outside, is not written: `write-file` refuses it with exit `2`, and `write-multiple-files` reports that entry as failed and exits `1`, like any failed entry.

### MCP server

`llm-filesystem-mcp` is a thin MCP stdio server beside the CLI, for hosts that cannot run a command directly. Every tool is one CLI command: the tool runs the `llm-filesystem` binary and returns its TOON output, so the two cannot drift. Destructive tools act only when you pass `confirm: true`, the same gate as `--confirm` on the CLI. The CLI remains the primary surface; the server is the fallback.

The installer puts the server beside the CLI. The server finds the CLI through `LLM_FILESYSTEM_BINARY`, then `PATH`, then its own directory, and each call has a 120-second timeout (`LLM_FILESYSTEM_MCP_TIMEOUT`). A failing command comes back as an MCP error carrying the CLI's own error and exit code, never as a success.

**Claude Code** — add it from your project, or commit the `.mcp.json` below at the project root:

```bash
claude mcp add llm-filesystem -- llm-filesystem-mcp
```

```json
{
  "mcpServers": {
    "llm-filesystem": {
      "command": "llm-filesystem-mcp"
    }
  }
}
```

**Codex** — in `~/.codex/config.toml`:

```toml
[mcp_servers.llm-filesystem]
command = "llm-filesystem-mcp"
```

**OpenCode** — in `opencode.jsonc`:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "llm-filesystem": {
        "type": "local",
        "command": ["llm-filesystem-mcp"]
      }
    }
  }
}
```

If the host does not have `~/.local/bin` on its `PATH`, use the server binary's full path in `command`, and set `LLM_FILESYSTEM_BINARY` if the CLI lives somewhere the server cannot find it.

See [`docs/llm-filesystem-commands.md`](docs/llm-filesystem-commands.md) for the full command reference.

## Configuration

| Name | Default | Meaning |
|------|---------|---------|
| `LLM_FILESYSTEM_FULL` | unset | `1`, `true`, `yes` or `on` makes full output the default for every command, as if `--full` were passed. An explicit `--full=false` still wins. |
| `INSTALL_DIR` | `$HOME/.local/bin` | Installer only: the directory the binary is installed to. |
| `LLM_FILESYSTEM_VERSION` | `latest` | Installer only: the release tag to install, for example `v1.1.3`. |
| `LLM_FILESYSTEM_DOWNLOAD_TIMEOUT` | `300` | Installer only: seconds before a download is abandoned. |
| `LLM_FILESYSTEM_BASE_URL` | unset | Installer only: the URL the assets are fetched from, overriding the version. Used by the installer's tests. |
| `LLM_FILESYSTEM_BINARY` | unset | MCP server only: full path to the `llm-filesystem` binary to run, overriding `PATH` and the server's own directory. A path with no executable there is an error, not a fallback. |
| `LLM_FILESYSTEM_MCP_TIMEOUT` | `120s` | MCP server only: per-call timeout, a Go duration (`90s`, `2m`) or a whole number of seconds. On expiry the call is killed and the error says a write may be partial. |

## Output and exit codes

Output defaults to TOON (Token-Oriented Object Notation) with a minimal field set and a trailing `help[]` block of next steps. [`docs/background.md`](docs/background.md) has the token measurements and how the output relates to the older `--json` format.

| Flag | Effect |
|------|--------|
| (default) | `--format toon`: minimal fields, TOON format, with a trailing `help[]` block |
| `--format json` | Machine-parseable JSON |
| `--format text` | Human-readable text |
| `--full` | All fields instead of the minimal set, and all bytes instead of a truncated read |
| `--fields name,size` | Exactly these item fields. An unknown name exits `2` and lists the valid ones |
| `--json` | Deprecated: use `--format json` |
| `--min` | Deprecated: minimal output is the default |

```bash
llm-filesystem list-directory --path .                 # minimal TOON (default)
llm-filesystem list-directory --path . --full          # all fields
llm-filesystem list-directory --path . --format json   # JSON for scripts
```

| Code | Meaning |
|------|---------|
| `0` | Success |
| `1` | The tool failed: the operation was attempted and did not fully work. This includes a partial run: `compress-files`, `extract-archive`, `sync-directories`, `write-multiple-files`, `batch-file-operations` and `read-multiple-files` exit `1` when any input, entry or file failed or was skipped, with the failures named in the output and a `help` line to retry only those |
| `2` | Usage error: unknown subcommand, unknown flag, missing required flag, invalid `--format`, an empty required value, a malformed JSON payload (invalid JSON; an empty array; an unknown, missing or wrongly cased key in `--files`, `--edits` or `--operations`, checked for every entry before any runs; or an unknown edit `mode` or batch `operation`), a destructive operation without `--confirm`, a delete of the filesystem root, HOME or the working directory, or a copy, move or sync of a directory into itself |

A partial `edit-blocks` or `edit-multiple-blocks` exits `1` with `success: false`, but the edits that applied are already written to the file. The edits that found no target are counted in `unmatched` (and, for `edit-multiple-blocks`, listed per edit in `edit_results`), so retry only those. A run in which no edit applies also exits `1` and leaves the file untouched.

Errors are written to stdout in the active format, `--format text` included, and stderr stays empty. That holds whatever the flag order: in `read-file --bogus --format text` the unknown flag stops parsing before `--format`, and the error still renders as text.

## Performance

`llm-filesystem` compared with [`fast-filesystem-mcp`](https://www.npmjs.com/package/fast-filesystem-mcp). The stamp lines and the table are copied from [`benchmarks/results-performance.md`](benchmarks/results-performance.md), which [`benchmarks/benchmark.sh`](benchmarks/benchmark.sh) generates; [`benchmarks/README.md`](benchmarks/README.md) explains how to run it.

These figures were measured on the v1.1.3 release-candidate PR head.

- **Tools:** [llm-filesystem](https://github.com/samestrin/llm-filesystem-axi) `1.1.3`, a Go CLI; [fast-filesystem-mcp](https://www.npmjs.com/package/fast-filesystem-mcp) `3.5.2` from npm, an MCP server, on Node.js v24.23.0
- **Date:** 2026-12-03 (UTC)
- **Machine:** Intel(R) Xeon(R) W-2295 CPU @ 3.00GHz, 36 threads, 141.2 GiB RAM, Debian GNU/Linux 13 (trixie) (container), Linux 7.0.0-38-generic (x86_64)
- **Directory:** 160 files (`BENCH_DIR`, with a `package.json` at its root)
- **Method:** hyperfine, warmup 3, runs 10, wall-clock per process invocation (hyperfine 2.0.0); each command runs through `sh`, whose own start hyperfine measures and subtracts; each cell is the mean ± the standard deviation. llm-filesystem is a CLI, so each of its figures is one invocation of the binary. fast-filesystem-mcp is reached over MCP, so its handshake, read and tree figures are each one run of `mcp_client.py` (Python 3.13.5), which starts the server, sends `initialize` and one request, and waits for both answers: each includes a server start and the Python client's own start, measured by this run at 41.8 ms ± 2.0 ms. Cold start is `llm-filesystem --version`, and `fast-filesystem-mcp` with stdin closed, which prints its start line and exits at the end of input; each is piped to `head -1` and timed until the pipeline exits.

| Test | llm-filesystem `1.1.3` | fast-filesystem-mcp `3.5.2` |
|---|---:|---:|
| Cold start | 1.79 ms ± 0.13 ms | 170.7 ms ± 6.4 ms |
| MCP handshake (`initialize` + `tools/list`) | not applicable: the CLI needs no handshake (llm-filesystem-mcp is not measured here) | 216.7 ms ± 4.0 ms |
| File read (`package.json`) | 2.01 ms ± 0.28 ms | 226.2 ms ± 7.3 ms |
| Directory tree (depth 3, files included) | 3.50 ms ± 0.45 ms | 234.8 ms ± 4.9 ms |

- **Tree entries returned below the root:** llm-filesystem 65, fast-filesystem-mcp 64

The test directory is a copy of this repository's source plus a `package.json`, with no node_modules, so both trees cover the same files, as the entry counts above show (fast-filesystem-mcp's default excludes leave out one more name).

Raw results: [`results-coldstart.json`](benchmarks/results-coldstart.json), [`results-handshake.json`](benchmarks/results-handshake.json), [`results-read.json`](benchmarks/results-read.json), [`results-tree.json`](benchmarks/results-tree.json), and the stamp in [`results-meta.json`](benchmarks/results-meta.json).

## Limits

Big reads truncate rather than refuse. A file over the size budget (70,000 characters by default) returns its leading content plus `truncated`, `total_size` and `next_offset`, and exits `0`. `next_offset` is the exact `--start-offset` that resumes the read; `--full` or `--max-size -1` returns the whole file.

Deletes and overwrites are gated. `delete-file` requires `--confirm`. So do `move-file` and `copy-file` when the destination already exists, and any `batch-file-operations` entry that destroys something: a delete, or a move or copy onto a path that already exists. So do `compress-files` when `--output` already exists, `sync-directories` when it would replace a file already in the destination (`--dry-run` needs no confirmation), and `extract-archive` when it would replace a file already in `--dest`. Without confirmation nothing is touched and the command exits `2`. For `extract-archive` the refusal covers the replacements the entry-list scan finds before extraction starts; once it begins, each entry is written to a temp file beside its target, so a failed or capped entry leaves any file it would have replaced intact, and a file that appears at a target after the scan fails that entry with exit `1` instead of being replaced. `write-file` still replaces an existing destination without confirmation. `delete-file` refuses the filesystem root, HOME, the working directory and any directory holding one of them, with `--confirm` or without, and a copy, move or sync of a directory into itself is refused before anything is written; both exit `2`.

No read or copy command hangs on a non-regular file: `read-file`, `read-multiple-files`, `extract-lines` and `copy-file` refuse a FIFO, socket or device with `not a regular file` — a tree copy, `copy-file` or `move-file`'s copy fallback, preflights the source and refuses before writing anything — and `sync-directories` and `compress-files` skip one, reporting it under `skipped` and exiting `0` when a non-regular file is the only omission. `list-directory` lists one without opening it, so its `is_readable` and `is_writable` are `false`. `list-directory` types one as `pipe`, `socket` or `device` in the `type` field — a FIFO no longer reads as a file — and marks the text line with the kind. `write-file`, `write-multiple-files` and `large-write-file` refuse a destination that exists and is not a regular file — a FIFO, socket or device, or a symlink to one — with `not a regular file: <path>`, exit `1`, and leave it untouched; in `write-multiple-files` that entry fails and the rest are written. `sync-directories` preflights every destination path it would write and refuses the whole run over a nested FIFO, socket or device before anything is written, with or without `--dry-run`.

A missing path is a failure, not an empty result. A search against a path that does not exist reports an error rather than zero matches, so a typo cannot read as "the code you are looking for is not here".

Search totals are exact. `--max-results` (default 1000) limits what a search lists, not what it counts: past the cap, `total_matches` (or `total` for `search-files`) and `total_files` still count every match, and the result adds `shown`, `truncated: true` and a help line naming `--max-results`. A search the cap did not cut has neither.

Destructive syncs can be previewed. `sync-directories --dry-run` reports what it would write, in every output format, and writes nothing. The preview reports the same counts the real run does: `dirs_created` is directories it creates, not directories it walks, so a directory already present in the destination is not counted.

Edits match exactly once. `edit-block`, `safe-edit`, `edit-blocks` and `edit-multiple-blocks` refuse an old string that occurs more than once, exit `1` with the match count, and leave the file untouched; `--replace-all` replaces every occurrence and reports `replacements`. Every edit writes through a temp file renamed into place, so the file keeps its mode (and a backup takes the original's mode) and a failed write leaves the original intact. The owner is kept where the system permits it. A file with more than one hard link, or one in a directory you cannot write, cannot be replaced by a rename without splitting the link or failing; the new content is fsynced to a temp file first and then written over the original in place, and the result carries `in_place: true` with the reason in `message`. With `--allowed-dirs` set, `edit-block`, `edit-blocks`, `safe-edit`, `edit-file` and `edit-multiple-blocks` refuse a hard-linked file with exit `2` and write nothing, as `write-file` does, because the other names may be outside the allowed directories; `search-and-replace` skips it.

Archive extraction is capped against decompression bombs. `extract-archive` stops at 1 GiB written in total (`--max-bytes`) or 100,000 entries (`--max-entries`); the entry that crosses a cap fails, its partial temp file is removed and any file already at the target is left byte-identical, the result carries `truncated: true`, and the command exits `1`. Pass a larger value, or `-1` for no limit, for an archive you trust.

Known gaps against the [AXI](https://axi.md) principles, the same ones the catalog entry in [`docs/axi-catalog-entry.yaml`](docs/axi-catalog-entry.yaml) states:

- Principle 7: `setup` registers Claude Code (a SessionStart hook in the project's .claude/settings.json plus the skill), Codex (a SessionStart hook in the project's .codex/hooks.json) and OpenCode (a plugin in the project's .opencode/plugins/ that adds the home view to the system context); there is no session-end capture, because this CLI keeps no session history.
- Principle 6: write-file replaces an existing destination without --confirm; delete-file requires it, and so do move-file and copy-file when the destination already exists, compress-files when --output already exists, sync-directories and extract-archive when either would replace a file in the destination, and any batch-file-operations entry that destroys something: a delete, or a move or copy onto a path that already exists.

## Documentation

- [`docs/llm-filesystem-commands.md`](docs/llm-filesystem-commands.md): every command and its flags.
- [`docs/background.md`](docs/background.md): why Go, the token cost of the default output, how TOON output is produced, and compatibility with the pre-AXI output.
- [`docs/axi-audit.md`](docs/axi-audit.md): the audit against the AXI principles.
- [`docs/axi-catalog-entry.yaml`](docs/axi-catalog-entry.yaml): the draft AXI catalog entry and its known gaps.
- [`docs/demo/README.md`](docs/demo/README.md): how the demo GIF is rendered.
- [`benchmarks/README.md`](benchmarks/README.md): the performance and token benchmarks.
- [`integrations/claude-code/`](integrations/claude-code/) and [`integrations/cli/AGENTS.md`](integrations/cli/AGENTS.md): agent setup and routing guidance.

Support is best-effort. Report bugs or request features by opening an issue at [github.com/samestrin/llm-filesystem-axi/issues](https://github.com/samestrin/llm-filesystem-axi/issues). There is no SLA and no guaranteed response time.

## Development

Before proposing or adding a command, read [`VISION.md`](VISION.md): it defines this tool's scope and which work belongs to a sibling tool.

```bash
make build         # both binaries into ./build/; the end-to-end tests need them
make test          # go test ./...
make test-race     # race detector
make lint          # go vet + gofmt check
make hooks         # enable the pre-commit hook (gofmt + go vet)
```

## Changelog

See [`CHANGELOG.md`](CHANGELOG.md).

## Origin

llm-filesystem began as a port of [fast-filesystem-mcp](https://github.com/efforthye/fast-filesystem-mcp) by efforthye. I first ported it to Go to make the MCP server faster (see [Performance](#performance)). Then I moved from MCP to AXI: an agent calls the CLI directly and reads compact TOON output, which costs fewer tokens than MCP tool schemas and results. The MCP server stays as an optional fallback.

fast-filesystem-mcp is licensed under the Apache License 2.0; see [`NOTICE`](NOTICE).

## License

MIT, see [`LICENSE`](LICENSE).
