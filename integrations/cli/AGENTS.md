# llm-filesystem

Fast filesystem operations for an AI agent. One static Go binary, built to the [AXI](https://axi.md) principles — the command line itself is the interface.

## When to use it

Use your built-in single-file tools for reading, writing or editing **one** file. They are faster in-loop and integrate with your harness's own file tracking.

Reach for `llm-filesystem` when the work is multi-file or filesystem-specialized: several files at once, searching file *contents*, directory trees, cross-file find-and-replace, archives, or bulk copy/move/delete.

## Commands

Every command takes `--help`. Run `llm-filesystem` with no arguments to see the working directory and what is in it.

**Reading**

| Command | Use it for |
|---|---|
| `read-file` | Read one file, optionally a line range or byte window — never both |
| `read-multiple-files` | Read several files in one call |
| `extract-lines` | Pull specific lines, a range, or lines matching a pattern — one selector per call |

Selector flags that cannot combine are refused, exit `2`, before the file is opened, naming both: `extract-lines` takes exactly one of `--pattern`, `--lines` or `--start`/`--end` (and `--start` needs `--end`, `--end` needs `--start`, `--context` needs `--pattern`); `read-file --start-offset` cannot combine with `--line-start` or `--line-count`. Given two, one used to win and the other was dropped silently, so a caller believed a filter ran that did not.

A file with a NUL in its first 512 bytes is binary: `read-file`, `extract-lines` and `read-multiple-files` exit `0` with `binary: true`, empty `content`, the file's `size` and a `note` saying it is binary and how to inspect it, instead of returning its bytes rewritten as U+FFFD. Any window or line range gets the same verdict. A binary entry in `read-multiple-files` counts as a success and spends none of the size budget.

A read whose content holds invalid UTF-8 comes back with each bad byte rewritten as U+FFFD, so `read-file`, `extract-lines` and `read-multiple-files` mark it: `lossy: true`, `replaced` (how many bytes were rewritten) and a `note` naming the first one by byte offset or line, and saying when a byte window cut inside a character. Run it again with `--format text` for the raw bytes. A U+FFFD in content with no `lossy` is one the file really holds. `read-multiple-files` also counts lossy entries in a top-level `lossy`; each one is still a success.

**Writing**

| Command | Use it for |
|---|---|
| `write-file` | Write or create a file |
| `write-multiple-files` | Write several files in one call, creating parent directories |
| `large-write-file` | Write a large file with backup and verification |
| `create-directory` | Create a directory |
| `get-file-info` | Size, mode, timestamps and type for one path |

`write-file`, `write-multiple-files` and `large-write-file` refuse a destination that exists and is not a regular file — a FIFO, socket or device, or a symlink to one — with `not a regular file: <path>` and exit `1`, before opening it and leaving it as it was; in `write-multiple-files` that entry fails and the others are still written. A missing destination, a regular file and a directory behave as before.

**Editing**

| Command | Use it for |
|---|---|
| `edit-block` | Replace one block of text |
| `edit-blocks` | Apply several replacements to one file |
| `edit-multiple-blocks` | Edit several parts of a file with different modes |
| `edit-file` | Line-based insert, replace or delete; `--content` is refused with `delete` |
| `safe-edit` | Edit with a backup, and `--dry-run` to preview |
| `search-and-replace` | Regex replace across many files |

`edit-file --operation delete` refuses `--content`, even `--content ""`, exit `2`, before the file is touched — the content used to be dropped and the line deleted anyway.

`edit-block`, `safe-edit`, `edit-blocks` and `edit-multiple-blocks` require their old text to match exactly once by default. Use `--replace-all` to replace every occurrence; without it, an ambiguous match refuses the edit. For example: `llm-filesystem edit-block --path file.txt --old "foo" --new "bar" --replace-all`.

`search-and-replace` does not open FIFOs, sockets, devices or other non-regular files (including symlinks to them); each is listed under `skipped` with its path and `not a regular file`. Files and directories it cannot read are also listed there with their path and reason, while binary files remain silent policy skips. Every matched file it leaves unchanged is listed under `skipped`; if all matched files are skipped, it exits `1`. A run that modifies nothing exits `0` when its only skips are non-regular files — a socket or FIFO was never replaceable — and `1` when any file or directory could not be read or written, so a replace that writes nothing never reports success over a tree it could not fully read.

**Directories**

| Command | Use it for |
|---|---|
| `list-directory` | List a directory, with filtering, sorting and pagination |
| `get-directory-tree` | Tree overview to a given `--depth` |

`list-directory` types a FIFO, socket or device as `pipe`, `socket` or `device` in the `type` field instead of `file`, and the text format marks those lines with the kind (`[pipe]`), so a pipe no longer reads as a file; the entry is still listed without opening it, and its `is_readable` and `is_writable` are `false`.

`get-directory-tree` shows a symlink — to a directory, to a file or dangling — as a `type: symlink` leaf that is never followed and never counted in the totals; a link to a file shows only with `--include-files`. It lists what it could not read below the root under `skipped`, with a count and `path: reason` entries, and still exits `0`; a symlink is a leaf, not a skip, and a directory at `--depth` is not read by design so it is not a skip, but it is marked: a directory the depth limit cut carries `truncated: true` when it holds something the filters would show, the result counts those directories in `depth_limited` and adds the hint `N directories at --depth D were not expanded: raise --depth` — a single cut directory reads `1 directory at --depth D was not expanded: raise --depth`; an empty or fully filtered directory at the limit is not marked, and an unreadable one is reported under `skipped`, not counted in `depth_limited`. An unreadable root is an error. A fully readable tree has no `skipped` field; a tree no limit cut carries no marker.

**Search**

| Command | Use it for |
|---|---|
| `search-files` | Find files by name or glob |
| `search-code` | Search file contents by pattern, with optional context lines |

Search totals are exact: `--max-results` caps the list, not the count. Use `--max-results -1` for no limit; `0` selects the default of 1000. A capped search adds `shown`, `truncated: true` and a next-step hint naming `--max-results` (the `help[]` block in TOON, `next_steps` in JSON); an uncapped one carries none of those. `search-code` does not open FIFOs, sockets, devices or other non-regular files (including symlinks to them); each appears under `skipped` with its path and `not a regular file`. Both searches report unreadable files or directories under `skipped`, with a count and `path: reason` entries; a clean search has no `skipped` field. `search-code` reads lines up to 16 MiB. If a line is longer, matches before it remain listed and counted and the file appears under `skipped`, rather than the whole file disappearing.

`search-code` stores at most 8 MiB of match and context text per search and at most 1 MiB per stored line. Cut lines end in `…[truncated]`; a match that would cross the total budget keeps its location, uses that marker instead of content and omits context. Either case sets `content_truncated: true` (a `content truncated` note in the `--format text` header), separate from `truncated: true` for the result-count cap, without changing the exact `total_matches`.

**Moving and deleting**

| Command | Use it for |
|---|---|
| `copy-file` | Copy a file or directory; replacing an existing destination needs `--confirm` |
| `move-file` | Move or rename; replacing an existing destination needs `--confirm` |
| `delete-file` | Delete — requires `--confirm` |
| `batch-file-operations` | Several copy/move/delete in one call |

`move-file` and `copy-file` refuse a destination that is the source file itself — the same path, or another name for the file such as a hard link — with exit `2` and `source … and destination … are the same file; nothing was moved`/`copied` before anything is written, rather than reporting the successful no-op `rename(2)` would; no `--confirm` makes the request mean anything, and a case-only rename still moves. A move that copied but then could not remove its source is an error, not a success: exit `1` with `move incomplete: … both exist`, both copies stay on disk and neither is deleted, rather than reporting a move that was a copy. When that copy fails part-way, the command removes what it wrote and leaves the source intact, keeping and naming any existing file it overwrote as not restorable; if a cleanup removal fails, the error names the partial destination and how many paths are left behind. `copy-file` and `move-file` also refuse a destination that exists and is a FIFO, socket or device with `not a regular file: <path>` and exit `1` before anything is written — checked with `Lstat`, so a symlink destination is still replaced as a link; the pipe, socket or device is left as it was and the source untouched. A `copy-file` whose directory copy fails part-way removes exactly what the copy created, never anything that existed before, says the source is intact, names any existing file the copy overwrote as kept with the new content — only a file `Lstat` found can be claimed as overwritten — and names the partial destination and how many paths are left behind if a cleanup removal fails.

**Disk and archives**

| Command | Use it for |
|---|---|
| `get-disk-usage` | Total size, file and directory counts for a path |
| `find-large-files` | Files at or above a `--min-size` in bytes |
| `compress-files` | Create a zip or tar.gz; type comes from `--output`'s extension or `--archive-format` |
| `extract-archive` | Extract a zip or tar.gz; replacing an existing file needs `--confirm` |
| `sync-directories` | Copy a tree to a destination, with `--dry-run` to preview |
| `list-allowed-directories` | Show the sandbox, if one is set |

`get-disk-usage` and `find-large-files` fail on a missing or unreadable path. A directory below the path that they cannot read does not stop the walk: it is listed under `skipped`, with a count and `path: reason` entries, and the run exits `0`. Totals then cover only what was read, except that `get-disk-usage` still counts the unreadable directory itself in `total_dirs`; only its contents are missing. A walk that read everything has no `skipped` field. `find-large-files` lists at most `--limit` files (default 100), but `total` counts every match, not just the kept ones: when `--limit` cut the list the result adds `shown`, `truncated: true` and a hint naming `--limit` (the `help[]` block in TOON, `next_steps` in JSON); a run `--limit` did not cut carries none of those.

`sync-directories` refuses a destination entry that is the same file as its source — a hard-linked pair — listing it under `skipped` with `same file as the destination (a hard link); nothing was copied` and leaving it untouched; when that is the only omission the run still exits `0`.

`extract-archive` limits decompression bombs with `--max-bytes` (default 1 GiB total) and `--max-entries` (default 100,000); either accepts `-1` for no limit. For example: `llm-filesystem extract-archive --archive file.zip --dest extracted --max-bytes 1048576 --max-entries 1000`.

**Project setup**

| Command | Use it for |
|---|---|
| `setup` | Register this tool with Claude Code, Codex and OpenCode in the working directory: SessionStart hooks, an OpenCode plugin and the skill, with `--dry-run` to preview |

## Behaviours that will surprise you

**Large reads truncate. They do not fail.** A file over the size budget comes back as a leading *prefix*, with `truncated`, `total_size` and `next_offset`, at exit 0. Resume with `--start-offset <next_offset>`. Do not treat a truncated read as the whole file, and do not avoid the tool because a file is large — reading in windows is bounded whatever the size. The same holds for a line window the size budget cuts: `read-file --line-start`/`--line-count` whose lines do not fit comes back `truncated`, with `total_size` and a `note` saying how many of the requested lines came back in full, at exit 0. When the file ended before `--line-count` did, the note counts the lines the window held and names the number asked for beside it. There is no `next_offset` for it — that is a byte offset — so the next step is the continuation: it re-reads from the first line not returned in full, and raises `--max-size` when no complete line came back, because repeating that line start would never progress. A line window the budget did not cut carries neither field.

**The mutating commands say when the path was a symlink.** Writes go through a final symlink into its target and report `symlink: true` with `target_written` — the file the bytes actually landed in, including a dangling link's created target. `copy-file` copies the target's content, not the link, and says `source_symlink` and `followed`; a dangling source stays refused and the error names the dead target. `move-file` moves the link itself, keeping its text, and warns `relative_target_may_break` when a relative link changes its *resolved* directory — symlinks are resolved before comparing, so moving into an alias of the same directory does not warn — and never for a link target rooted at the filesystem root. `delete-file` removes only the link and says whether its target survived (`target_untouched`) or never existed (`dangling`); batch delete entries report the same. The five edit commands go through a link the same way — the link is kept and the target changes — and report `symlink: true` with `target_written`, the resolved file the edit landed in; `safe-edit --backup` and `edit-multiple-blocks --backup` say in their message that the backup sits beside the link, not beside its target, and a dangling link stays an error. `search-and-replace` marks each file it changed through a link with `symlink` and `target_written` too. With `--allowed-dirs` set, a link whose resolved target is outside them is refused naming the link and the target (exit `2`), and `search-and-replace` over a directory lists such a link under `skipped` instead of writing through it.

**Destructive operations need `--confirm`.** `delete-file` requires it, and so do `move-file` and `copy-file` when the destination already exists, `compress-files` when `--output` already exists, `sync-directories` and `extract-archive` when either would replace a file in the destination, and any `batch-file-operations` entry that destroys something: a delete, or a move or copy onto a path that already exists. Without it nothing is touched and the command exits `2`. For `extract-archive` the refusal covers the replacements found before extraction starts; a file that appears at a target after the scan fails that entry with exit `1` instead of being replaced. `delete-file` never removes the filesystem root, HOME or the working directory, and a directory is never copied into itself. Deleting a path that is already gone exits `0` with `deleted: false`; a missing parent directory is still an error.

## Reading the output

TOON by default with a minimal field set — measured at 59.8-93.3% fewer tokens than full JSON on directory listings (`benchmarks/results-tokens.md`), far less on file content. A trailing `help[]` block suggests the next command.

- `--format json` for machine parsing, `--format text` for a human.
- `--fields name,size` to pick exact fields. An unknown name exits `2` and lists the valid ones, so one wrong guess teaches you the schema.
- `--full` for every field — and on a large file, every byte, which costs a multiple of the file in memory.
- `--allowed-dirs a,b` to restrict it to given directories.

Exit codes: `0` success, `1` the tool tried and failed, `2` the invocation was malformed. **`2` means nothing was touched** — fix the command rather than retrying it. A numeric flag that counts or sizes something (`--line-start`, `--line-count`, `--start-offset`, `--start`, `--end`, `--context`, `--lines`, `--min-size`, `--limit`, `--page`, `--page-size`, `--depth`) refuses a negative value with exit `2` naming the flag and the value, rather than reading it as unset; `list-directory` also refuses `--page` or `--page-size` given alone. Every error is a structured document on stdout carrying a next step. A multi-entry command with any failed entry exits `1` after naming the failures. A partial `edit-blocks` or `edit-multiple-blocks` exits `1` with `success: false` and the misses counted in `unmatched`; the edits that applied are already written, so retry only the misses.
