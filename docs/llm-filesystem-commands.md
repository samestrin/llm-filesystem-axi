# llm-filesystem Commands

An agent-ergonomic filesystem CLI with 29 commands for reading, writing, editing, and managing files.

The command count and the examples in the command tables are checked against the binary. `TestDocumentedCommandCountMatchesReality` enforces the count — this number once drifted to 26 against a real 28. `TestCommandsDocExamplesParse` checks that every flag in an example exists on its command and its value parses, and that every JSON payload passes the command's own decoder; it does not run the examples.

## Installation

```bash
curl -fsSL https://raw.githubusercontent.com/samestrin/llm-filesystem-axi/main/install.sh | bash
# downloads the release binaries (CLI and MCP server), verifies their SHA256 checksums, installs to ~/.local/bin (no sudo)
```

Or directly:

```bash
go install github.com/samestrin/llm-filesystem-axi/cmd/llm-filesystem@latest
```

## Global Flags

| Flag | Description |
|------|-------------|
| `--format` | Output format: `toon` (default, token-efficient), `json`, or `text` |
| `--full` | Emit all fields instead of the minimal set, and all bytes instead of a truncated read |
| `--fields` | Comma-separated item fields to emit instead of the minimal set. Mutually exclusive with `--full`; an unknown name exits `2` and lists the valid ones |
| `--allowed-dirs` | Restrict the tool to the given directories |
| `--json` | *Deprecated* — use `--format json` |
| `--min` | *Deprecated* — compact output |

Running `llm-filesystem` with no arguments prints the current directory and what is in it, not a usage screen. Use `--help` for the full reference.

A numeric flag that counts or sizes something — `--line-start`, `--line-count`, `--start-offset`, `--start`, `--end`, `--context`, `--lines`, `--min-size`, `--limit`, `--page`, `--page-size`, `--depth` — refuses a negative value with exit `2` naming the flag and the value, before anything is read or listed, instead of reading it as unset as it used to; zero and unset are unchanged, `list-directory` also refuses `--page` or `--page-size` given alone, and the flags with a documented sentinel (`--max-size`, `--max-total-size`, `--max-results`, `--max-bytes`, `--max-entries`) still take `-1` for no limit.

## Commands

No read or copy command hangs on a non-regular file: `read-file`, `read-multiple-files`, `extract-lines` and `copy-file` refuse a FIFO, socket or device with `not a regular file` — a tree copy, `copy-file` or `move-file`'s copy fallback, preflights the source and refuses before writing anything — and `sync-directories` and `compress-files` skip one, reporting it under `skipped` and exiting `0` when a non-regular file is the only omission. `list-directory` lists one without opening it, so its `is_readable` and `is_writable` are `false`. `write-file`, `write-multiple-files` and `large-write-file` refuse a destination that exists and is not a regular file — a FIFO, socket or device, or a symlink to one — with `not a regular file: <path>`, exit `1`, and leave it untouched; in `write-multiple-files` that entry fails and the rest are written. A missing destination, a regular file and a directory (which fails as it did) are unchanged. `copy-file` and `move-file` also refuse a destination that exists and is a FIFO, socket or device — `Lstat`, so a symlink destination is still replaced as a link and the FIFO it points at is untouched — with `not a regular file: <path>`, exit `1`, before anything is written: the pipe, socket or device is left as it was and the source is untouched; a missing destination, a regular file and a directory behave as before. The same refusal covers a pipe, socket or device nested in the destination tree: a directory `copy-file` preflights every destination path it would write, after the source-tree checks and before anything is written, and refuses the whole copy — exit `1`, `not a regular file: <path>` naming the first such path — leaving the entry and the source as they were; a backstop in the tree copy rechecks each destination before writing it, so a non-regular entry that appears mid-copy is refused too, and `move-file`'s cross-device directory fallback refuses the same way, keeping its source. `sync-directories` applies the same whole-run destination preflight with and without `--dry-run`, refusing with `not a regular file: <path>`, exit `1`, before anything is written and before the `--confirm` decision; the per-entry check remains as a race backstop. As with the top-level check the test is an `Lstat`, so a symlink at the destination is still replaced as a link.

### Reading Files

| Command | Description | Example |
|---------|-------------|---------|
| `read-file` | Read a file; a byte window or a line window, never both | `llm-filesystem read-file --path /tmp/test.txt` |
| `read-multiple-files` | Read multiple files | `llm-filesystem read-multiple-files --paths file1.txt,file2.txt` |
| `extract-lines` | Extract specific lines, a range, or lines matching a pattern — one selector per call | `llm-filesystem extract-lines --path file.txt --start 10 --end 20` |

A read larger than the size budget is **truncated, not refused**. The result carries `truncated`, `total_size` and `next_offset`, and exits `0`. Resume with `--start-offset <next_offset>`, or take the whole file with `--full`. `--max-size -1` also disables the budget. A line window is flagged the same way when the size budget cuts it short. `--line-start`/`--line-count` whose lines do not fit come back `truncated`, with `total_size` — the whole file's size, not bytes returned — and a `note` saying how many of the requested lines came back in full, and exit `0`; only the complete lines are counted, so a line returned part way is not among them and the note says it was cut part way. There is no `next_offset` to resume from, because that is a byte offset for a byte read alone. The next step in `help[]` (`next_steps` in JSON) is the continuation: it re-reads from the first line not returned in full, so a line cut part way is read again whole with nothing lost or repeated, and when no complete line came back — the first line alone is over the budget — it raises `--max-size`, or lifts it with `--max-size -1`, because repeating that line start would never progress. An explicit `--max-size` still outranks `--full`, so `--full` does not undo a cut; `--max-size -1` does. A line window the budget did not cut carries neither field and reads exactly as before.

`--full` returns everything, which for a large file means holding a multiple of it in memory while it is read, marshalled and encoded. Above roughly 10 MB the guidance stops suggesting `--full` and offers the windowed resume instead — reading in windows is bounded, whatever the file size.

A read that starts at or past the end of the file still succeeds — the remainder really is empty — but it no longer prints the empty result an empty file prints: the result carries a `note` saying the start is past the end and the file's real extent, `total_size` for a `--start-offset` and `total_lines` for a `--line-start`, and exits `0`. A read that starts inside the file carries neither `note` nor `total_lines`.

`read-file` picks its window by flag — `--start-offset` opens a byte window, `--line-start`/`--line-count` a line window — and the two cannot combine: `--start-offset` with either line flag is a usage error, exit `2`, before the file is opened, naming both. The line window used to win silently and drop the offset, so the caller read a different window than the one asked for.

`extract-lines` selects by exactly one of `--pattern`, `--lines` or a `--start`/`--end` range, and refuses the combinations that cannot work as usage errors, exit `2`, with nothing read: `--pattern` with `--lines` or a `--start`/`--end` range; `--lines` with `--start` or `--end`; a `--start` without `--end` (`--end is required with --start`); a `--end` without `--start` (`--start is required with --end`); `--start` greater than `--end` (the error names both values); and `--context` above 0 without `--pattern` (`--context applies only with --pattern`). Each error names the flags that collided; one selector alone is unchanged. Given two selectors, one used to win and the other was dropped without a word, so the caller believed a filter ran that did not. `--start` equal to `--end` is one line: both ends are inclusive. A request that runs past the last line still exits `0` with the lines that exist: a range or `--lines` request that returns no line adds `total_lines` and a `note` that the file has fewer, a range clipped at the end adds `total_lines` alone, and a request that found at least one requested line adds neither. A `--pattern` that was searched for and matched no line also exits `0`, but says so: it adds `total_lines` — omitted when the file is empty — and a `note` reading `no line matches "<pattern>": the file has N lines`, plus a next step running `search-code` over the file's directory with `--ignore-case`, because the pattern match here is case-sensitive while `search-code` widens. That note says no line matched, not that a line is past the end. It is for a pattern that was actually searched: a `--lines` or `--start`/`--end` request that also carried `--pattern` is now refused before the read instead of winning over it, and a binary file's lines are never searched. `--format text` prints the note whenever the content is empty and a note is set, so a `--lines 99` request and a past-the-end range print their note in text too.

`read-multiple-files` shares one budget across the files requested, allocating it in order, so the files asked for first come back whole. Anything past the budget is never opened and is counted in `skipped`; `success + failed + skipped` always accounts for every path given.

A file with a NUL in its first 512 bytes is **binary, and its bytes are not returned**: as a string they come back rewritten as U+FFFD, so a caller could not tell what the file held. `read-file`, `extract-lines` and `read-multiple-files` instead exit `0` with `binary: true`, empty `content`, the file's `size` — not bytes returned — and a `note` saying the file is binary and how to inspect it (a hex dump), in TOON, JSON and text alike; the text formats print the note. The verdict is of the file's first 512 bytes whatever window or line range is asked for, so a window into a binary file is reported binary too. An empty file is text, and invalid UTF-8 with no NUL is text. A binary entry in `read-multiple-files` counts as `success`, spends none of the shared size budget and is not marked `truncated`.

A read whose content holds invalid UTF-8 **says the output rewrote it**. TOON and JSON can only carry valid UTF-8, so each invalid byte comes back as one U+FFFD — indistinguishable from a U+FFFD the file really holds. `read-file`, `extract-lines` and `read-multiple-files` therefore mark such content with `lossy: true`, `replaced` — the number of bytes rewritten — and a `note` naming the first one, by byte offset for a whole read or a `--start-offset` window and by line for `--line-start` and `extract-lines`. A byte window that cuts through a valid multi-byte character makes its edge bytes invalid in the returned content; the note says the window cut inside a character at its start or end, and `next_offset` still resumes on the next byte. The marking is of the content actually returned, so a window or a budget cut that leaves the bad bytes out carries none, and valid UTF-8 output is unchanged. `--format text` prints the raw bytes, unchanged and unmarked, and the note points there. A lossy read still exits `0`; in `read-multiple-files` each such entry is marked, counts as `success`, and a top-level `lossy` counts them, recounted after the shared budget cut:

```bash
$ printf 'bad \xff byte\n' > latin.txt
$ llm-filesystem read-file --path latin.txt
content: "bad � byte\n"
lines: 1
lossy: true
note: "invalid UTF-8: 1 byte replaced with U+FFFD, the first at byte offset 4; --format text returns the raw bytes"
path: latin.txt
replaced: 1
size: 11
```

### Writing Files

| Command | Description | Example |
|---------|-------------|---------|
| `write-file` | Write content to file | `llm-filesystem write-file --path /tmp/out.txt --content "hello"` |
| `write-multiple-files` | Write several files at once | `llm-filesystem write-multiple-files --files '[{"path":"a.txt","content":"x"}]'` |
| `large-write-file` | Write large files with backup | `llm-filesystem large-write-file --path large.txt --content "..."` |
| `get-file-info` | Get file metadata | `llm-filesystem get-file-info --path /tmp/test.txt` |
| `create-directory` | Create a directory | `llm-filesystem create-directory --path /tmp/newdir` |

`get-file-info` names a symlink with `symlink: true` and its raw `target` — the link's stored path exactly as written, unresolved — alongside the fields of what the link points to. A dangling link is described by its own link info instead of reported as missing; a loop or an unreachable target stays an error.

`write-file`, `write-multiple-files` and `large-write-file` write through a final symlink into its target — the behaviour is unchanged — but now say so: the result carries `symlink: true` and `target_written`, the resolved path the bytes landed in, in TOON, JSON and text. For a dangling link, `target_written` names the file the write created. The five edit commands report the same pair through a link — see Editing Files below.

### Editing Files

| Command | Description | Example |
|---------|-------------|---------|
| `edit-block` | Replace text block | `llm-filesystem edit-block --path file.txt --old "foo" --new "bar"` |
| `edit-blocks` | Multiple replacements | `llm-filesystem edit-blocks --path file.txt --edits '[{"old_string":"a","new_string":"b"}]'` |
| `edit-multiple-blocks` | Edit several parts with modes | `llm-filesystem edit-multiple-blocks --path file.txt --edits '[{"old_text":"a","new_text":"b"},{"mode":"insert_after","line_number":3,"new_text":"c"}]'` |
| `safe-edit` | Edit with backup | `llm-filesystem safe-edit --path file.txt --old "x" --new "y" --backup` |
| `edit-file` | Line-based editing; `--content` belongs to `insert` and `replace`, not `delete` | `llm-filesystem edit-file --path file.txt --operation insert --line 5 --content "new line"` |
| `search-and-replace` | Regex replace across files | `llm-filesystem search-and-replace --path ./src --pattern "old" --replacement "new"` |

By default, a text replacement must match exactly once; an ambiguous match refuses the edit. Pass `--replace-all` to `edit-block`, `safe-edit`, `edit-blocks` or `edit-multiple-blocks` to replace every occurrence instead.

`edit-block` and `safe-edit` require `--new`, and `edit-file --operation insert` or `replace` requires `--content`; left out, each used to read as empty text and delete the match or blank the line. Pass `--new ""` or `--content ""` to mean empty. `edit-file --operation delete` refuses `--content` — even `--content ""` — with a usage error, exit `2`, before the file is touched; the content used to be dropped and the line deleted anyway. `search-and-replace` skips `.git` directories. It does not open FIFOs, sockets, devices or other non-regular files (including symlinks to them); each is listed under `skipped` with its path and `not a regular file`. Files and directories it cannot read are also listed there with their path and reason, while binary files remain silent policy skips. Every matched file it leaves unchanged is listed under `skipped` with its path and reason; if all matched files are skipped, it exits `1`. A run that modifies nothing exits `0` when its only skips are non-regular files — they were never replaceable — and `1` when any file or directory could not be read or written, so a replace that writes nothing never reports success over a tree it could not fully read.

`safe-edit --dry-run` and `search-and-replace --dry-run` write nothing, and their output carries `dry_run: true` in every format, not only in the human text. A real run omits the field.

When the path is a symlink, an edit still changes the target and keeps the link — the behaviour is unchanged — but now says which file it changed: the result carries `symlink: true` and `target_written`, the resolved path the edit landed in, in TOON, JSON and text, and a regular file's result is unchanged. `safe-edit --backup` and `edit-multiple-blocks --backup` write the backup beside the link — `<link>.bak.<timestamp>`, holding the target's bytes — and their message says the backup is beside the symlink, not beside its target. A dangling link stays an error. `search-and-replace` over a directory edits a link to a regular file through it the same way, and that file's result entry carries `symlink: true` and `target_written`, naming the resolved target; in text, a `Symlink:` line shows the link and its target.

An edit or a `large-write-file` of a file with more than one hard link, or in a directory you cannot write, is written in place rather than renamed into place, so the other names see the change. The result then carries `in_place: true` and says why in `message`. With `--allowed-dirs` set, `edit-block`, `edit-blocks`, `safe-edit`, `edit-file`, `edit-multiple-blocks` and `large-write-file` refuse a hard-linked file with exit `2` and write nothing, as `write-file` does, because the other names may be outside the allowed directories; `search-and-replace` skips it. On the same machine, appends and edits to one file are serialised by the same lock.

With `--allowed-dirs` set, an edit through a symlink whose target is outside the allowed directories is refused with exit `2` and writes nothing: `edit-block`, `edit-blocks`, `edit-multiple-blocks`, `safe-edit`, `edit-file` and `search-and-replace` given the link as `--path` each name the link and the target it resolves to. `search-and-replace` over a directory lists such a link under `skipped`, with the target in the reason, and leaves the target unread and unchanged. A link whose target is inside the allowed directories is edited through as before.

### Directory Operations

| Command | Description | Example |
|---------|-------------|---------|
| `list-directory` | List directory contents | `llm-filesystem list-directory --path /tmp` |
| `get-directory-tree` | Get directory tree | `llm-filesystem get-directory-tree --path /tmp --depth 3` |

`list-directory` names a symlink as `type: symlink` — a link to a file, a link to a directory, a dangling link or a loop is listed as itself, never followed — in the TOON and JSON output, which carry a `type` field; the text format has no type column and shows a link like any other entry — and an entry it cannot stat is reported under `skipped` with a count and `path: reason` entries while the listing still exits `0`. A listed symlink's `size` is the link's own length; `get-file-info` describes the target. `list-directory` types a FIFO, socket or device as `pipe`, `socket` or `device` in the same `type` field instead of `file`, and the text format marks those lines with the kind (`[pipe]`), so a pipe no longer reads as a file; the entry is still listed without opening it, and its `is_readable` and `is_writable` are `false`.

`get-directory-tree` shows a symlink — to a directory, to a file or dangling — as a `type: symlink` leaf marked `(symlink)` in text output, never followed and never counted in the totals, so a link back up the tree cannot loop; a link to a file shows only with `--include-files`. It lists what it could not read below the root under `skipped`, with a count and `path: reason` entries, and still exits `0`; a symlink is a leaf, not a skip, and a directory at `--depth` is not read by design so it is not a skip, but it is marked: each directory the depth limit cut carries `truncated: true` when it holds something the filters would show — the marker survives the default view — and the result counts the cut directories in `depth_limited` and adds the help line `N directories at --depth D were not expanded: raise --depth` — for a single cut directory the line reads `1 directory at --depth D was not expanded: raise --depth`. Visibility decides the marker: `--show-hidden`, `--include-files` and `--pattern` filter what counts as something to show, so an empty directory or one holding only filtered-out entries is not marked. An unreadable directory at the limit is reported under `skipped` and is not counted in `depth_limited`; `total_dirs` counts the directories the walk visited. An unreadable root is an error. A fully readable tree has no `skipped` field, and a tree no limit cut carries no marker.

### Search Operations

| Command | Description | Example |
|---------|-------------|---------|
| `search-files` | Search files by name | `llm-filesystem search-files --path ./src --pattern "*.go"` |
| `search-code` | Search file contents | `llm-filesystem search-code --path ./src --pattern "TODO"` |

A search with no matches says so explicitly and suggests how to widen it, rather than offering to open a result that does not exist.

A search path that does not exist, or that is a file rather than a directory, is a **failure** — not an empty result. "I searched and found nothing" and "that directory is not there" are different answers, and an agent has to be able to tell them apart.

Search totals are exact for the input the search could read. `--max-results` (default 1000, selected by `0`) caps what a search lists, not what it counts: past the cap, `total_matches` and `total_files` (or `total` for `search-files`) still count every match (`total_files` counts the files that matched), and the result adds `shown`, `truncated: true` and a help line naming `--max-results`. Use `--max-results -1` for no limit. A search the cap did not cut carries no truncation marker and no hint.

`search-code` does not open FIFOs, sockets, devices or other non-regular files (including symlinks to them); each appears under `skipped` with its path and `not a regular file`. Both searches report files or directories they could not read under `skipped`, which contains a count and `path: reason` entries; a clean search has no `skipped` field. `search-code` reads lines up to 16 MiB instead of stopping at the previous 64 KiB scanner limit. A longer line no longer drops the whole file: matches found before that line remain listed and counted, and the file appears under `skipped`. `get-disk-usage`, `find-large-files` and `get-directory-tree` exit `1` on a missing or unreadable root and report unreadable entries below it under `skipped`.

`search-code` stores at most 8 MiB of match and context text per search and at most 1 MiB per stored line. A cut line is a prefix ending in `…[truncated]`; a match that would cross the total budget keeps its location, uses that marker instead of content and omits context. Either case sets `content_truncated: true` (in `--format text`, a `content truncated` note in the header line), distinct from `truncated: true` for the `--max-results` count cap, and `total_matches` remains exact.

### File Operations

| Command | Description | Example |
|---------|-------------|---------|
| `copy-file` | Copy file/directory | `llm-filesystem copy-file --source a.txt --dest b.txt` |
| `move-file` | Move/rename file | `llm-filesystem move-file --source old.txt --dest new.txt` |
| `delete-file` | Delete file/directory | `llm-filesystem delete-file --path /tmp/old --recursive --confirm` |
| `batch-file-operations` | Batch operations | `llm-filesystem batch-file-operations --operations '[{"operation":"move","source":"a.txt","destination":"b.txt"}]' --confirm` |

`delete-file` **requires `--confirm`**. So do `move-file` and `copy-file` when the destination already exists — replacing a destination is destruction too, and the refusal is a structured usage error naming `--confirm`, exit `2`, with nothing touched. A move or copy to a path that does not exist yet needs no confirmation, and `write-file` keeps replacing without it. `batch-file-operations` requires confirmation for any operation that destroys something: a `delete`, or a `move`/`copy` whose destination already exists — `os.Rename` and `os.Create` both replace silently, so gating only `delete` would just move the hole one operation across. Without confirmation nothing is touched and the command exits `2`. An operation that only creates something new needs no confirmation. `delete-file`, alone or as a batch entry, refuses the filesystem root, HOME, the working directory and any directory holding one of them, and `copy-file`, `move-file` and a batch copy or move refuse a destination that is the source directory or inside it; both exit `2` with nothing touched. Deleting a path that is already gone is a no-op, not an error: it exits `0` with `deleted: false` and `existed: false` (a real delete says `deleted: true`, `existed: true`), alone or as a batch entry. A missing parent directory, or a path outside `--allowed-dirs`, is still an error.

When the path is a symlink, these commands say which file the change reached or left alone — in TOON, JSON and text. `copy-file` copies the target's content, not the link, and reports `source_symlink: true` and `followed: <resolved>`; a dangling source stays refused, but the error names the link and its dead target. `move-file` moves the link itself and reports `symlink: true` with `target` — the link's text, unchanged — and it adds `relative_target_may_break: true` only when the link text is relative, not rooted at a filesystem root, and the source and destination directories differ once their symlinks are resolved, so moving into an alias of the same real directory does not warn; when a directory cannot be resolved the lexical paths are compared. `delete-file` removes only the link and reports `symlink: true` and `target` (the raw link text), plus `target_untouched: true` when the target still exists or `dangling: true` when it never did; `batch-file-operations` delete entries carry the same fields, and its text output lists each deleted link under the batch result.

`move-file` refuses a destination that is the source file itself — the same path, a cleaned version of it, or another name for the file such as a hard link — with exit `2` and `source … and destination … are the same file; nothing was moved` before anything is written, because `rename(2)` onto the same file succeeds and the refusal replaced a reported success that had moved nothing; no `--confirm` makes the request mean anything, so the refusal carries no confirm hint, and a case-only rename of the source's own name still moves. `copy-file` runs the same check before any write, with a symlink source and its target counting as the same file, and says `nothing was copied`. A move that copies first — the cross-filesystem fallback, or any move `rename` refused — and then cannot remove its source is an error, not a success: exit `1` with `move incomplete: <dest> holds a complete copy, but the source could not be removed, so the source is still in place at <src> and both exist`, both copies stay on disk and the command deletes neither; a move that fails or is refused also removes the destination parent directories it created while they are still empty. When that copy fails part-way — some files already at the destination — the command removes exactly what the copy created, never anything that existed before, and the error (exit `1`, `failed to move directory: <reason>; the source is intact at <src>…`) says the source is intact and names any existing file the copy overwrote as kept with the new content and not restorable; if a cleanup removal fails, the error also names the partial destination path and the count of leftovers, so a failed move never leaves an unnamed partial tree. A `copy-file` whose directory copy fails part-way does the same: it removes exactly the files, directories and destination parent directories the copy created, never anything that existed before, and says the source is intact; it names any existing file the copy overwrote as kept with the new content and not restorable, and only a file `Lstat` found can be claimed as overwritten — one whose state could not be read is refused before anything is written, not guessed at. A single-file copy that fails removes the destination parent directories it made, and if a cleanup removal fails the error also names the partial destination path and the count of paths left behind.

### Advanced Operations

| Command | Description | Example |
|---------|-------------|---------|
| `get-disk-usage` | Get disk usage stats | `llm-filesystem get-disk-usage --path /tmp` |
| `find-large-files` | Find files at or above a size in bytes | `llm-filesystem find-large-files --path ./src --min-size 1048576` |
| `compress-files` | Create archive (type from `--output` extension, or `--archive-format` with `zip`, `tar.gz` or `tgz`) | `llm-filesystem compress-files --paths file1.txt --paths file2.txt --output archive.zip` |
| `extract-archive` | Extract archive | `llm-filesystem extract-archive --archive file.zip --dest /tmp/extracted` |
| `sync-directories` | Sync directories | `llm-filesystem sync-directories --source /src --dest /backup --dry-run` |
| `list-allowed-directories` | Show allowed dirs | `llm-filesystem list-allowed-directories` |

`get-disk-usage` and `find-large-files` fail on a missing or unreadable path. A directory below the path that they cannot read does not stop the walk: it is listed under `skipped`, with a count and `path: reason` entries, and the run exits `0`. Totals then cover only what was read, except that `get-disk-usage` still counts the unreadable directory itself in `total_dirs`; only its contents are missing. A walk that read everything has no `skipped` field. Both walks leave every symlink out of their lists and totals and count it under `symlinks`, omitted when zero as `skipped` is: a link's own size is the length of its target text, not the size of the file it points to, so counting it would add a file that is not there. The text header says the same — `(1 symlink left out of the totals)` — so a total that excludes links does not read as the whole tree. The count is about these two walks' arithmetic, not a claim about how any other command treats links. `find-large-files` lists at most `--limit` files (default 100), but `total` counts every match at or above `--min-size`, not just the kept ones: when `--limit` cut the list the result adds `shown`, `truncated: true` and a help line naming `--limit`, and the text header says `(showing N)`; a run `--limit` did not cut carries no marker and no hint.

`sync-directories --dry-run` reports what it would write and writes nothing. Before either mode plans or writes, and before the real run's `--confirm` decision, `sync-directories` walks the source and preflights every destination path it would write. An unreadable source subtree or a destination FIFO, socket or device refuses the whole run with exit `1` and an error naming the path, leaving the destination unchanged; the per-entry check remains as a race backstop. The preview carries `dry_run: true` and a `planned[]` sample in every format, not only in the human text, and it reports the same counts the real run produces. `dirs_created` counts the directories it creates, not the directories it walks past: a destination directory that already exists is not counted. A copy that fails is counted in `failed` with the reason in `failures[]`, `success` is `false`, and the run exits `1`. A real run that would replace a file already in the destination requires `--confirm` (exit `2` otherwise, nothing written), and a destination inside the source is refused with exit `2`. A real run without `--confirm` also `Lstat`s the destination again immediately before each copy, after the source is opened: an existing destination entry is recorded as a per-entry failure — `destination <path> already exists; replacing it requires --confirm` in `failures[]` — and one it cannot stat is recorded as a failure naming the path, leaving the destination untouched either way. This closes the window in which a source entry changes type between the replacement gate and the copy, so a file that appears at the destination after the gate cannot be replaced silently; it is a mitigation, not an atomic guarantee — a destination can still appear between the recheck and the final rename. A destination entry that is the same file as its source — a hard-linked pair — is listed under `skipped` with `same file as the destination (a hard link); nothing was copied`, left untouched and not counted as copied, and the run still exits `0` with `success: true` when that is the only omission.

`compress-files` checks every `--paths` entry before it touches `--output`: if any is missing, it exits `1` and writes nothing. Replacing an existing `--output` requires `--confirm` (exit `2` otherwise). `extract-archive` checks the archive before it creates `--dest`, and requires `--confirm` when it would replace a file already there: without it the run exits `2`, names how many files and the first five, and writes nothing. An archive that replaces nothing needs no flag. A run without `--confirm` also checks each path again just before writing it, so a file that appeared since, or a second entry with the same name, is a failed entry (exit `1`) and the file already there is kept; it is a mitigation, not an atomic guarantee. `compress-files` and `extract-archive` account for everything they were asked to handle. A skipped input or a refused entry is counted in `failed` with the reason in `failures[]`, `success` is `false`, and the run exits `1` — a partial run never reports success. Files that replaced existing ones are counted in `overwritten`. An archive entry whose target in `--dest` is already a symlink, or whose parent directory resolves through a symlink to somewhere outside `--dest`, is refused rather than written through it, and a symlink entry inside an archive is refused as an unsupported entry type. An `--output` that sits inside one of the `--paths` directories is skipped while walking, so an archive cannot contain a partial copy of itself. An `--output` whose extension is not `.zip`, `.tar.gz` or `.tgz`, or an `--archive-format` that contradicts the extension, is a usage error (exit `2`) and writes nothing. `extract-archive` caps what one archive can write, so a decompression bomb stops early: `--max-bytes` (default 1 GiB in total) and `--max-entries` (default 100,000), each `-1` for no limit. Hitting a cap stops the extraction there and is reported like any refused entry, in `failures[]` with exit `1`.

### Project Setup

| Command | Description | Example |
|---------|-------------|---------|
| `setup` | Register llm-filesystem with Claude Code, Codex and OpenCode in the working directory | `llm-filesystem setup --dry-run` |

`setup` merges a SessionStart hook that runs the home view into `.claude/settings.json`, keeping every other key and hook, writes the Agent Skill to `.claude/skills/llm-filesystem/SKILL.md`, merges a SessionStart hook into `.codex/hooks.json` for Codex, and writes `.opencode/plugins/llm-filesystem.js` for OpenCode. The Claude Code and Codex hooks run `llm-filesystem` by name when `PATH` finds this same binary and by its absolute path otherwise; a later run rewrites an existing llm-filesystem hook in either file to the binary's current path, so a moved binary is repaired, not registered twice. The OpenCode plugin (checked on 1.19.5) names the binary the same way, runs it once when OpenCode loads the plugin, and adds what it prints to the system context through the `experimental.chat.system.transform` hook; it adds no tool, and a failed run adds nothing. setup owns that file: a later run rewrites it when the binary has moved, and a file at that path that setup did not write is refused and left as it is. Codex (checked on 0.166.0, hooks on by default) runs a project's hooks only once the project is trusted and the hook reviewed. It writes only under the working directory and never touches `~/.claude`, `~/.codex` or `~/.config/opencode`: it refuses to run in the home directory, outside `--allowed-dirs`, or through a `.claude`, `.codex` or `.opencode` symlink that leads out of the project. A `settings.json` or `hooks.json` that is not a JSON object, or whose `hooks` or `hooks.SessionStart` has the wrong type, is refused and left as it is. Each path is reported as `written`, `unchanged` or `would-write` (with `--dry-run`, which writes nothing). A second run changes no bytes and reports every file `unchanged`. If a file cannot be written, those before it are still reported `written`, it is reported `failed`, the rest `skipped`, and the run exits `1`.

## Exit codes

| Code | Meaning |
|------|---------|
| `0` | Success |
| `1` | The tool failed — the operation was attempted and did not fully work (including a partial run: an archive or sync command that skipped some entries, or a `write-multiple-files`, `batch-file-operations` or `read-multiple-files` entry that failed, with a `help[]` line naming the failed entries to retry). A partial `edit-blocks` or `edit-multiple-blocks` exits `1` too, with `success: false` and the misses counted in `unmatched`; the edits that applied are already written to the file |
| `2` | Usage error — unknown subcommand, unknown flag, missing required flag, invalid `--format`, a malformed JSON payload (invalid JSON; an unknown, missing or wrongly cased key, checked for every entry before any runs; or an unknown edit `mode` or batch `operation`), or a refused confirmation |

Errors are structured documents on **stdout** in the active format, each carrying a `help[]` block naming a concrete next command. `--format text` keeps its `Error: <msg>` shape, also on stdout; nothing is written to stderr. The format is read before any other flag is parsed, so `read-file --bogus --format text` still answers in text.

## MCP

`llm-filesystem-mcp` is a thin MCP stdio server beside the CLI, for hosts that cannot run a command directly. The CLI remains the primary surface; the server is the fallback. Each tool call runs the `llm-filesystem` binary and returns what it printed — nothing is reimplemented, so a tool cannot drift from the command it runs.

- **Tools** are generated from the CLI's command tree: one per operational command, named with the prefix llm_filesystem_ and the command name with dashes turned to underscores (read-file becomes llm_filesystem_read_file). Flags become parameters the same way (--line-start becomes line_start). `completion`, `help`, `setup` and the bare root get no tool. The output switches (`--format`, `--json`, `--min`, `--help`) are never parameters: the server always asks for TOON.
- **Results** are the CLI's TOON output. A non-zero exit is an MCP error result (`isError: true`) carrying the CLI's own error and exit code — 1 failed, 2 usage (nothing was attempted) — never a success. Destructive commands act only when the caller passes `confirm: true`, the same gate as `--confirm` on the CLI.
- **Binary lookup:** `LLM_FILESYSTEM_BINARY` (full path to the CLI), then `PATH`, then the directory of the running server. A failed lookup names every path tried and the variable.
- **Timeout:** each call gets 120 seconds by default. `LLM_FILESYSTEM_MCP_TIMEOUT` sets it (a Go duration such as `90s` or `2m`, or a whole number of seconds). On expiry the child is killed and the error says a write may be partial.
- **Version:** `llm-filesystem-mcp --version` prints the same version as the CLI and exits before reading stdin.

The installer installs and upgrades the server beside the CLI; the README's Install and Usage sections show the client configuration for Claude Code, Codex and OpenCode. For Claude Code's hook and skill setup, see [`integrations/claude-code/`](../integrations/claude-code/).
