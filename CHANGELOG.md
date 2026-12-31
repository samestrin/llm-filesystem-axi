# Changelog

All notable changes to this project are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.0.0/), and this project adheres
to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **Edits through a symlink name the file they changed.** `edit-block`, `edit-blocks`, `edit-multiple-blocks`, `safe-edit` and `edit-file` report `symlink: true` and `target_written` — the resolved path the edit landed in — in TOON, JSON and text, and `search-and-replace` marks each such file in its results the same way. `safe-edit --backup` and `edit-multiple-blocks --backup` say that their backup sits beside the link, not beside its target. The edit itself is unchanged: the target changes, the link is kept, and a dangling link stays an error.
- **Writes, copies, moves and deletes say when the path was a symlink.** `write-file`, `copy-file`, `move-file` and `delete-file` (and `batch-file-operations`) report `symlink: true` plus what happened to the target — `target_written`, `source_symlink`/`followed`, `relative_target_may_break`, or `target_untouched`/`dangling` — without changing what they do to a link. See `docs/llm-filesystem-commands.md` for the full behaviour of each.
- **`docs/demo/render.sh` renders the demo GIF, and refuses to render without JetBrains Mono.** VHS falls back to a serif font with no error when the font is missing, which is how a demo GIF shipped with the wrong font. The script checks `vhs`, `ttyd`, `ffmpeg` and the font before building the binary the tape runs and rendering from the repository root; the release checklist and the demo README now say to run it instead of `vhs` directly.

### Changed

- **Selector flags that cannot combine are refused with exit `2` instead of silently dropped — a breaking change.** `extract-lines`, `read-file` and `edit-file` accepted flag combinations that cannot work together and obeyed one of them without a word: `extract-lines --pattern` with `--lines` or `--start`/`--end` took the lines or the range and never applied the pattern (and `--lines` with `--start`/`--end` took the lines and dropped the range), `read-file --start-offset` with `--line-start` or `--line-count` read the line window and dropped the offset, and `edit-file --operation delete --content` deleted the line and dropped the content. In each, a caller believed a filter ran that did not, and a wrong selection read as a right one. Each combination is now a usage error — exit `2`, naming both flags — refused before the file is opened, read or written. `extract-lines` also refuses `--end` without `--start` (`--start is required with --end`, the mirror of `--end is required with --start`) and `--context` above `0` without `--pattern` (`--context applies only with --pattern`), both of which used to be dropped and print like an empty or unfiltered result. Scripts that pass both flags of a refused pair today start failing with exit `2`; every single-selector call, `--max-size` with a line range, and every other flag combination behave exactly as before.
- **`extract-archive` requires `--confirm` to replace a file already in `--dest`.** Extraction used to `os.Create` over an existing regular file at an entry's target — and counted it in `overwritten` — silently, so a script that extracted over a populated destination destroyed files without ever being asked. A run that would replace an existing regular file now exits `2` before anything is written, naming how many files it would replace and the first five (`extract would replace N existing file(s) in the destination (…), which requires --confirm`), with the hint to re-run the same command with `--confirm`; the scan reads the archive's entry list only and applies the `--max-bytes` and `--max-entries` caps and the symlink-escape rules exactly as the real run does. The unconfirmed run installs each entry exclusively, so a file that appeared since the scan — or a second entry with the same name — fails that entry (counted in `failed`, exit `1`) and the file already there is kept; a filesystem without hard links falls back to an `Lstat` recheck immediately before the move, which remains a mitigation rather than an atomic guarantee. An archive that replaces nothing needs no `--confirm` and is unchanged, `--confirm` replaces as before and still counts the files in `overwritten`, and non-regular targets keep their existing refusals.
- **The size-walk note says what it left out, not what it did not follow.** The `find-large-files` and `get-disk-usage` text header said `(1 symlink left out: not followed)`, which read as a claim about every command's link handling — `search-code`, for instance, resolves a link to a file and searches it. The header now reads `(1 symlink left out of the totals)`, plural `(N symlinks left out of the totals)`, and `docs/llm-filesystem-commands.md` says the same beside the `symlinks` field, scoping the note to these two walks' arithmetic. The `symlinks` count, the walks' behaviour and the exit codes are unchanged.
- **A multi-edit that left an edit undone exits `1` with `success: false` instead of `0` with `success: true`.** `edit-blocks` and `edit-multiple-blocks` applied the edits that matched and exited `0` when others found no target, so a caller that checked only the exit code assumed every edit had landed; both now exit `1` whenever any edit was left undone — the edits that matched stay written and are still reported, the rest are counted in the `unmatched` field of the TOON and JSON output, and `edit-multiple-blocks` gains the `success` field, matching `edit-blocks`. `--format text`, which has neither field, adds a line such as `Not applied: 1 of 2 edits did not match` instead of printing only the change count. A run in which every edit applied keeps its exit code, though `edit-multiple-blocks` now also reports `success: true`.
- **A read that had to rewrite invalid UTF-8 says so.** TOON and JSON replace each invalid byte with U+FFFD, so `read-file`, `extract-lines` and `read-multiple-files` returned a Latin-1 or truncated file as content a caller could not tell from what the file held. Such content is now marked `lossy: true` with `replaced`, the number of bytes rewritten, and a `note` naming the first by byte offset or line and saying when a byte window cut inside a character; `read-multiple-files` adds a top-level `lossy` count, taken after the shared budget cut. The marking is of the content returned, a lossy read still exits `0`, and valid UTF-8 and `--format text`, which prints the raw bytes, are unchanged.
- **Reading a binary file says it is binary instead of returning its bytes.** `read-file`, `extract-lines` and `read-multiple-files` returned a file with a NUL in its first 512 bytes as `content`, its bytes rewritten as U+FFFD and unrecognisable as what they came from. They now exit `0` with `binary: true`, empty `content`, the file's `size` and a `note` saying how to inspect it instead, in every format; the verdict is of the file's first 512 bytes whatever window is asked for, and an empty file or invalid UTF-8 with no NUL is still text. A binary entry in `read-multiple-files` counts as `success`, spends none of the shared size budget and is not marked `truncated`.
- **A numeric flag that counts or sizes something refuses a negative value instead of reading it as unset.** `read-file --line-start -1` returned line 1, `--line-count -1` the whole file, `extract-lines --lines -1,2` dropped the `-1`, `search-code --context -2` returned matches with no context, `find-large-files --min-size -5` filtered on nothing, `list-directory --page -2` listed everything and `get-directory-tree --depth -1` showed the root alone — each reported as if the value had been honoured. All of them now exit `2` naming the flag and the value before anything is read or listed, and `list-directory` also refuses `--page` or `--page-size` given alone. Zero and unset are unchanged, and the flags with a documented sentinel (`--max-size`, `--max-total-size`, `--max-results`, `--max-bytes`, `--max-entries`) still take `-1` for no limit.
- **Building from source needs Go 1.25.** `go.mod`, CI and the release build move from Go 1.24 to 1.25, so the setup command can use the `os.Root` file operations 1.25 adds. The released binaries are static, so nobody installing one is affected.
- **The home view reports what its listing skipped, and a listed symlink's size is documented.** The home view now carries `list-directory`'s `skipped` field, so a short landing listing is not mistaken for a whole one, and the commands doc says a symlink's `size` in `list-directory` is the link's own length while `get-file-info` describes the target.
- **`list-directory`, `get-file-info` and `get-directory-tree` name a symlink as one.** `list-directory` lists a link as `type: symlink` in its TOON and JSON output and reports an entry it cannot stat under `skipped`; `get-directory-tree` shows a link as an unfollowed `symlink` leaf that is never counted in the totals; and `get-file-info` adds `symlink: true` and the link's raw `target`, describing a dangling link by its own info instead of failing.
- **`search-and-replace` locks only the files it writes.** It reads and
  matches without the edit lock, so a run over a tree no longer blocks other
  writers on the files it leaves unchanged; it takes the lock only for a file
  it writes, re-running the replacement on the content it reads under the lock
  so a concurrent update is not lost, and a dry run takes no lock.

### Fixed

- **A cut `read-file` line window says how many lines `--line-count` asked for when the file held fewer, instead of reading the window's count as the request.** The size-budget cut note counted the lines the window held — `read-file --line-count 9 --max-size 8` over a 3-line file printed `the size budget cut the line window: 1 line of 3 came back in full` — so "of 3" read as the request, and a caller could not tell whether the file ended before the request or the budget cut it. When `--line-count` exceeds the lines the window held, the note now appends ` (--line-count asked for N, the window held M)`, reading `... 1 line of 3 came back in full (--line-count asked for 9, the window held 3)`; with a `--line-start` that shortens the window, M is the lines the window held, not the file's total, and the parenthetical sits before `; the last line returned was cut part way` when the cut landed inside a line. A window whose request fits within the lines it holds — and every other cut note, with its `truncated`, `total_size` and continuation step — is byte-identical to before.
- **`extract-lines` counts an explicit `--start 0` or `--end 0` as given — a refusal that used to succeed.** The selector checks tested the values against zero, so an explicitly given `--start 0` or `--end 0` was indistinguishable from one left unset: `extract-lines --pattern x --start 0` dropped the range and ran the pattern with exit `0`, `--lines 1 --end 0` ran the lines, and `--start 0` alone read as no selector at all — each a success that silently ignored a flag the caller had passed. Each is now a usage error, exit `2`, naming the colliding flags and refused before the file is opened, so nothing is read: `--start 0` or `--end 0` with `--pattern` or `--lines` is refused the same as a non-zero range (`--pattern cannot be combined with --start`, `--lines cannot be combined with --end`, and the pair forms), and `--start 0` alone is `--end is required with --start` and `--end 0` alone is `--start is required with --end`, exactly as their non-zero counterparts. The command carries `cmd.Flags().Changed("start")` and `("end")` into `ExtractLinesOptions` as `StartSet` and `EndSet` — the way `edit-file` carries `ContentSet` — so a given zero counts as given; a run with neither flag is unchanged, and a zero on `--context` or the `read-file` line flags still reads as unset; `--lines 0` was always a line number like any other — it selects no line, and still collides with `--pattern`, `--start` or `--end`.
- **`compress-files` refuses an unreadable tree before writing, instead of leaving a partial archive.** The symlink and readability preflight (`checkTreeLinks`) returned at once when `--allowed-dirs` was empty — the CLI default — so a run over a tree holding a subdirectory it could not read (mode `000`, or any directory it lacks permission to enter) never inspected the tree: it wrote a partial archive and exited `1` once the archive walk reached the unreadable directory. The readability walk now runs with or without `--allowed-dirs` — only the link-containment check is skipped when no directories are allowed — so the unreadable directory refuses the run in preflight, exit `1`, naming the path and the reason, and `--output` is never created. `compress-files` ran no other tree preflight, so it was the command that wrote the partial archive.
- **`sync-directories` into its own source is a usage error (exit `2`) whatever is at the destination.** The into-itself check (`CheckNotIntoItself`) ran after the tree preflights, so a sync whose destination was the source directory — or inside it — answered with whatever a preflight met at the destination first: a FIFO where a file would be written reported `not a regular file` and exit `1`, never saying the destination was the caller's own source. The README and `docs/llm-filesystem-commands.md` promise a sync of a directory into itself is refused before anything is written, with exit `2`. The check now runs before every tree preflight — and still before the `--confirm` decision and any write — so a sync into its own source exits `2` with the into-itself refusal in dry runs, real runs and `--confirm` runs alike, leaving the source tree and the destination unchanged; a sync whose only problem is a non-regular destination entry still exits `1` as before.
- **`extract-archive` no longer destroys a file it then fails to write.** Extraction wrote each entry straight at its target, and `os.Create` truncated any existing file at that path before a byte of the entry was copied, so every failure path destroyed what it was meant to protect: an entry crossing `--max-bytes` was refused — exit `1` — only after the original had been truncated and then removed, so a 10-byte entry over an existing file with `--confirm --max-bytes 5` ended with the overwrite counted, the entry failed, and nothing left at the path; a copy error part way through left the truncated file where the original had been; and `overwritten` counted a replacement at truncate time, whether or not the entry ever landed. Each entry is now written to a hidden `.llmfs-extract-*` temp file beside the target and installed only after the copy and the byte-cap check both succeed, so a failed or capped entry removes only its own temp file and leaves the file it would have replaced byte-identical, and `overwritten` counts only a completed replacement. Without `--confirm` the install is exclusive — the completed entry is hard-linked into place only where the target path is still free, so a file that appeared since the scan, or a second entry with the same name, keeps its file and fails the entry with the `--confirm` reason — and a filesystem without hard links falls back to the immediate `Lstat` recheck before the move, which remains a mitigation rather than a guarantee. An unconfirmed run no longer claims `--confirm` would help for a directory or other non-regular target either: those entries fail with the write error naming the path, and the target is left as it was. Permissions are unchanged — a new file gets the mode `os.Create` gave it, a replaced file keeps its own — and the `--confirm` gate, the replacement scan, the symlink refusal, the `--max-bytes` refusal text and the exit codes are otherwise unchanged.
- **The `get-directory-tree` depth hint pluralises by the count it reports and states the depth the walk actually used, and the `extract-archive` refusal hint tells an MCP caller how to confirm.** The depth hint read `1 directories at --depth 2 were not expanded: raise --depth` for a single cut directory, and the depth it named came from a second copy of core's default in the command — a copy that can drift from the one the walk honours. The noun and verb now follow the count (`1 directory at --depth 2 was not expanded` against `3 directories at --depth 1 were not expanded`), the depth named is the one core walked (`--depth 0` still says the effective default `5`), and that default now lives only in core, so the flag's help and the hint cannot disagree with the walk. The `extract-archive` refusal for replacing files already in `--dest` — which applies over MCP just as in the CLI — read `Replace them: re-run the same command with --confirm`, a flag an MCP caller does not have; it now reads `Replace them: re-run the same command with --confirm (over MCP, pass confirm: true)`, matching the `compress-files`, `sync-directories` and batch-file-operations refusals. The refusal itself — its message, the counts, the exit codes and the walk's behaviour — is unchanged, and every other hint is byte-identical.
- **A `read-file` line window that `--max-size` cut says so, instead of returning part of the window as the whole.** Line-range reads were excluded from `truncated` — their window is the caller's own — but the size budget could still cut that window: `read-file --line-count 2 --max-size 3` over `alpha\nbeta\ngamma\n` printed `content: al`, `size: 2` and exit `0` with nothing saying the window was cut — no `truncated`, no `total_size`, no way to continue. A window the budget cut now carries `truncated: true`, `total_size` (the whole file's size) and a `note` reading `the size budget cut the line window: N of M came back in full`, adding `; the last line returned was cut part way` when the cut landed inside a line. `NextOffset` stays zero — it is a byte offset for byte reads — and the continuation is the command that goes next: with at least one line back in full, the help step reads from the first line not returned in full with the remaining `--line-count`, so a line cut part way is read again whole and nothing is lost or repeated; with none back, repeating the same start would never progress, so the step raises `--max-size` or lifts it with `--max-size -1` instead. The `--start-offset` Continue step and the `--full` hint stay byte reads only, and a lossy rewrite note is kept beside the cut note when both apply. A window that fits the budget, and every read that ends on its own, is byte-identical.
- **A tree preflight fails the operation with the walk error it meets, instead of treating a tree it could not read as checked.** The tree preflights each command runs first are not the same set: `copy-file` of a directory runs `checkTreeLinks` (symlinks), `checkTreeRegular` (regular entries), `checkTreeDest` (destination containment) and `checkTreeDestRegular` (destination regular entries); `move-file`'s cross-device fallback runs `checkTreeRegular` and `checkTreeDestRegular`; `compress-files` runs `checkTreeLinks` for every input; and `sync-directories` runs `checkTreeLinks`, `checkTreeDest` and `checkSyncTreeDestRegular`. Three of them — `checkTreeLinks`, `checkTreeRegular` and `checkTreeDest` — dropped the errors they met other than a missing root: an error resolving the source itself (a symlink loop, which `filepath.Walk` never sees because it only `Lstat`s the link) and an error reading any part of the tree both came back as "checked". So a command proceeded to follow and write a tree the check had not actually inspected, and only failed part way once the copy reached what it could not read — the unreadable part read as a clean tree, not an unchecked one. `checkTreeDestRegular` and `checkSyncTreeDestRegular` already refused an unreadable tree. Those three preflights now return the error they meet: an unresolvable root or an unreadable part of the tree refuses the operation before anything is written, with the error naming the path. A root that does not exist is still left to the operation itself, whose "source is not readable"-style diagnostic is more specific than a resolution error would be.
- **`sync-directories` preflights its destinations, dry or real, and refuses the whole run before anything is written.** A FIFO, socket or device nested in the destination tree used to fail only as a per-entry refusal — `not a regular file: <path>` in `failures[]` — while the other entries still copied, and an unreadable source subtree failed during planning instead: a partial sync that had already replaced or created entries, or a preview planning a copy the run could not make. Now, before either mode plans or writes — and before the real run's `--confirm` decision — `sync-directories` walks the source and preflights every destination path it would write, and an unreadable source subtree or a non-regular destination refuses the whole run with exit `1` and an error naming the path, leaving the destination unchanged. Non-regular source entries remain policy skips, the per-entry checks remain as a race backstop, and a tree it can read syncs exactly as before.
- **`find-large-files` says when `--limit` cut the list, and `total` is the true match count.** The walk kept every match before cutting, but `total` then counted the *kept* files, so `find-large-files --limit 1` over four files at or above `--min-size 0` printed one file with `total: 1`, exit `0` and no marker — a caller sizing a clean-up read the list as everything over the threshold. `total` now counts every match, and a run the limit cut adds `truncated: true` and `shown`, the kept count, with a next step reading `Showing N of M: raise --limit (e.g. --limit M) to list them all` and a `(showing N)` suffix on the text header. A run at or under the limit carries neither new field and the same `total` as before, and `--limit -1` is unchanged.
- **`get-directory-tree` marks the directories `--depth` left unexpanded instead of showing them as leaves.** A directory at the depth limit came back as a childless node, indistinguishable from an empty directory, so a five-deep tree read at `--depth 2` showed a stub whose last directory looked empty and whose `total_dirs` counted the stubs rather than the tree. Each directory cut by `--depth` that holds anything the walk's filters would show — the hidden, `--include-files`, `--pattern` and symlink rules exactly as the walk applies them — is now marked `truncated: true`, kept in the default `children` view, and counted in a new result-level `depth_limited`, with a help line reading `N directories at --depth D were not expanded: raise --depth`. The probe reads each limit-depth directory once, so an unreadable one is now listed under `skipped` where before it was not read at all and not reported; a directory at the limit with nothing visible under it is neither marked nor counted, and `total_dirs` stays the count of directories visited. A tree that never hit the limit is unchanged.
- **`extract-lines --pattern` that matches no line says so, instead of returning what an empty file returns.** A pattern that matched nothing came back as `content: ""` and `lines: 0` with no `note`, so "no line matches" read the same as an empty file or a read that returned nothing — epic 24 had decided an empty pattern match adds neither field, and this reverses that. Such a run still exits `0`, but now carries `total_lines`, the file's line count (omitted for an empty file, as elsewhere), and a `note` reading `no line matches "<pattern>": the file has N lines` — the note says no line matched, not that a line is past the end — plus a next step running `search-code` over the file's directory with `--ignore-case`, because `extract-lines` matches case-sensitively while `search-code` widens. `--format text`, which printed the content alone and so said nothing at all when it was empty, now prints the note whenever the content is empty and a note is set, which also gives a `--lines 99` request and a past-the-end range the line they were missing. The note is for a pattern that was searched for and missed: a binary file's lines are never searched, and a pattern that matches is unchanged in every format.
- **A tree copy whose source cannot be read is refused before it writes, instead of writing the entries before it first.** The preflight that checks a directory copy's destination paths skipped the parts of the source tree it could not walk — it dropped a walk error, and the error resolving the source itself, as "nothing to refuse" — so with an unreadable directory mid-tree, `copy-file` and `move-file`'s cross-device fallback wrote the entries before it and only then failed, with `failed to copy directory` or `failed to move directory`. The failed copy removed what it had created, but an existing destination file it had already replaced was lost. Both now refuse the whole operation in preflight, exit `1` and name the unreadable path, before anything is written: the entries before the unreadable directory are no longer written, a destination entry that exists is left as it was, `move-file` keeps its source and removes the destination parent directories it created, and a readable source is unchanged.
- **A recursive delete that failed part way names what it removed and what remains.** `delete-file --recursive` was a single `RemoveAll` whose error said only why the delete stopped — `failed to delete directory: <reason>` — so a caller saw a failed delete of a tree that was already partly gone, with nothing naming the removed or the remaining paths. The delete is still attempted in full and still exits `1`, but the error now reads `failed to delete directory: <reason>; removed: <paths>; remaining: <paths>` — each list `none` when empty — with `; uninspected: <dirs>` appended for directories whose contents could not be read, and the TOON and JSON error and the `batch-file-operations` delete entry carry the same lists as `removed`, `remaining` and `uninspected` fields. Both inspections are best-effort and of the disk as it is: a path below an uninspected directory is never claimed as removed, a path that vanished during the delete is named by neither list, and a clean recursive delete is unchanged.
- **`sync-directories --dry-run` reports a source it cannot open as failed, as the real run does.** The preview planned every source without opening it, so one that could not be read was counted in `planned` and `files_copied` and reported `success: true` with exit `0`, while the real run failed that copy and exited `1` — a preview promising a copy the real run could not make. The dry run now opens each source it plans to copy for reading and closes it unread — opening, not reading or copying — and one it cannot open is counted in `failed` with its reason in `failures[]`, left out of `planned` and `files_copied`, and reported with `success: false` and exit `1`, so the preview and the real run agree on `success`, `failed` and the exit code. A dry run over a tree it can read is unchanged and still writes nothing.
- **A recursive delete of a large tree no longer stalls before it starts.** The walk that records what a `delete-file --recursive` removed checked each path against every path found before it, so a directory of 50,000 files spent about 9 seconds walking before anything was deleted, even when the delete then succeeded, and a failed delete took longer still to build its report. The walk and the report now take time in proportion to the size of the tree. The failure message lists at most 10 paths per list, then a count such as `removed (50000): <10 paths>, and 49990 more`. The TOON and JSON `removed`, `remaining` and `uninspected` fields still hold every path, and a list of 10 or fewer reads as before.
- **`search-code` no longer reads through a symlink that leads outside `--allowed-dirs`.** The walk checked its root but not the links below it, so with `in` allowed and `in/link.txt -> ../out/secret.txt`, a search over `in` returned the secret's lines — a miss outside the sandbox read as no match inside it. Each symlink is now resolved against the allowed directories before it is opened; a link whose target is outside them is listed under `skipped` with `search-and-replace`'s reason, `resolves to "<target>", which is outside the allowed directories`, and its target is never read. The read runs against that one resolved target, so retargeting the link after the check cannot move it; a link whose target is inside the allowed directories, and every run without `--allowed-dirs`, is searched as before. The binary-extension check still judges the link's own name: a text `link.txt -> real.exe` is searched, and a `link.exe -> real.txt` is skipped as a binary name.
- **`find-large-files` and `get-disk-usage` leave a symlink out and count it instead of listing its target text.** The walks did not follow a link, but they still listed it and counted it — `find-large-files` at the size of the link's own target text, a file that is not there, and `get-disk-usage` at that size in `total_size` and `total_files` — so a tree whose only large file was a link reported a file that did not exist, and a text total that excluded links read as the whole tree. Both walks now leave every link out of their lists and totals and report how many they left out in a new `symlinks` count, omitted when zero as `skipped` is, and the text header says it too (`(1 symlink left out of the totals)`), so a text reader of a tree whose only large file is a link sees "Found 0 files" with the trace of why.
- **A directory copy no longer renames over a pipe, socket or device nested in the destination tree.** `copy-file` of a directory — and `move-file`'s cross-device directory fallback — renamed over a FIFO, socket or device at a destination path the source also had, destroying a pipe a reader may have been waiting on and reporting success. A directory copy now preflights every destination path it would write, after the source-tree checks and before anything is written, and refuses the whole copy with `not a regular file: <path>` naming the first such path, exit `1`, leaving the entry and the source as they were. A backstop in the tree copy rechecks each destination before writing it, so a non-regular entry that appears mid-copy is refused too; `move-file` keeps its source on a refusal. `sync-directories` refuses the whole run over such a destination before it plans or writes, dry or real; its per-entry refusal remains only as a race backstop. The check is an `Lstat`, so a symlink at the destination is still replaced as a link, and a missing destination, a regular file and a directory behave as before.
- **A `sync-directories` run without `--confirm` can no longer replace an existing destination file it never counted.** The replacement gate ran before the walk, so a source entry that was a FIFO at the gate — which the gate skips — and a regular file when the copy ran could replace an existing destination file without confirmation. A real run now rechecks the destination with `Lstat` immediately before each copy, after the source is opened: an existing destination entry is recorded as a per-entry failure (`destination <path> already exists; replacing it requires --confirm`) and an unreadable one as a failure naming the path, with the destination left untouched either way. This closes the gate-to-copy window as a mitigation, not an atomic guarantee: a destination can still appear between the recheck and the final rename.
- **`write-file` and `large-write-file` name the destination, not the flags, when refusing a pipe, socket or device.** Both refused a FIFO, socket or device destination with the generic "Check the flags and what they mean" hint, though no flag was wrong and the destination was the whole problem. The refusal is unchanged — `not a regular file: <path>`, exit `1`, the entry left as it was — but its help now says "Write to a regular file: a pipe, socket or device cannot be written" in TOON and JSON alike. The hint rides this refusal only: `read-file`, `extract-lines` and the copy commands share the same error and keep the generic hint, and every other write error keeps it too.
- **`list-directory` offers `read-file` only when a listed entry is a file.** The listing's help offered "Read a listed file: llm-filesystem read-file --path <path>" for every listing — even one whose every entry is a directory, symlink, pipe, socket or device — a listing with no entry typed `file`. It now appears only when at least one listed entry has `type: file`; the rest of the help is unchanged.
- **The binary note's hex-dump command runs for a path the shell would split.** `read-file` and `extract-lines` say a binary file can be inspected with `xxd <path> | head`, and wrote the path unquoted, so a path holding a space, a `$` or a quote produced a command the shell split or expanded — one that does not run against the file that was read. The path is now single-quoted only when it holds a character outside `A-Za-z0-9/._-+:,@%=` (an embedded `'` becomes `'\''`), so a plain path's note is byte-identical to before.
- **`copy-file` and `move-file` refuse a destination that is a pipe, socket or device.** `rename(2)` onto a FIFO replaced the pipe and reported success, destroying a pipe a reader may have been waiting on. Both commands now `Lstat` the destination and exit `1` with `not a regular file: <path>` before anything is written, leaving the pipe, socket or device as it was and the source untouched. The check is of the destination entry itself, so a symlink destination is still replaced as a link, whatever it points at, and a missing destination, a regular file and a directory behave as before.
- **A failed `copy-file` removes what it created, and claims no overwrite it cannot see.** A directory copy that failed part-way left every file it had already written at the destination, and the error did not say the tree there was partial, so a caller saw a failed copy and a destination it believed untouched. `copy-file` now removes exactly the files, directories and destination parent directories the failed copy created — never anything that existed before — and the error (exit `1`, `failed to copy directory: <reason>; the source is intact at <src>…`) says the source is intact and names any existing file the copy overwrote as kept with the new content and not restorable; only a file `Lstat` found is claimed as overwritten, a parent chain that fails part-way removes the directories made so far, and if a cleanup removal fails the error names the partial destination path and the count of paths left behind.
- **A move that could not remove its source says so instead of reporting success.** The cross-filesystem fallback — and any move `rename` refused — copies first and then removes the source, and that removal's error was dropped, so a source in a read-only directory stayed in place while the command printed "Move completed successfully" and the caller believed the file had moved. Such a move now exits `1` with `move incomplete: <dest> holds a complete copy, but the source could not be removed, so the source is still in place at <src> and both exist`, naming the surviving source and the complete copy; both are kept — deleting either is the caller's decision, and the command rolls nothing back. A move that fails or is refused also removes the destination parent directories it created while they are still empty, so a refused move of a tree leaves no new directory behind.
- **A move whose copy fallback fails part-way removes what it wrote and names what it could not.** When `rename` failed and the fallback tree copy failed part-way, the files already copied stayed at the destination and the error did not say the tree there was partial. `move-file` (and a batch move) now remove exactly the files and directories the failed copy created, never anything that existed before, keep the source intact, and keep and name any existing file the copy overwrote as overwritten and not restorable — its old content is gone. If a cleanup removal fails, the error names the partial destination path and the count of paths left behind, so a failed move never leaves an unnamed partial tree.
- **`move-file`'s link warning compares resolved directories and treats a rooted target as safe.** `relative_target_may_break` compared the lexical parent directories of source and destination and used `filepath.IsAbs`, which rejects a volume-rooted path on Windows, so moving a relative link into an alias of the same real directory (destination behind a symlink) warned though the link stayed put, and a rooted target could be judged relative. The warning is now set only when the link's text is relative, the target is not rooted (a platform-correct check, tested as a pure string helper on every runner), and the resolved parent directories differ — falling back to the lexical comparison when a directory cannot be resolved — so alias moves and absolute targets no longer warn.
- **`sync-directories` refuses a destination that is the same file as its source.** A hard-linked source/destination pair reached `copyFile` unchallenged, whose temp-file rename split the link and counted the write as a copy; the pair is now left untouched and listed under `skipped` with `same file as the destination (a hard link); nothing was copied`, the same refusal `copy-file` and `move-file` already make, and the run still exits `0` when that is the only omission.
- **An edit through a symlink that leads outside `--allowed-dirs` names where it leads, and `search-and-replace` no longer writes through one.** `search-and-replace` checked only its root against `--allowed-dirs`, so with `in` allowed and `in/l -> ../out/o.txt`, a replace over `in` rewrote `out/o.txt` and reported it modified. Such a link is now listed under `skipped` with its target in the reason, and the target is neither read nor written. `edit-block`, `edit-blocks`, `edit-multiple-blocks`, `safe-edit`, `edit-file`, and `search-and-replace` given the link itself, already refused it, but named only the link; the refusal (exit `2`) now names the target too. A link to a file inside the allowed directories is edited as before.
- **`copy-file` and `move-file` refuse a destination that is the source file itself.** `rename(2)` onto the same file succeeds and does nothing, so a move used to report a success that had moved nothing. Both commands now exit `2` before any write with `source … and destination … are the same file; nothing was moved` (or `nothing was copied`), covering the same path, a cleaned version of it, and another name for the file such as a hard link — and for `copy-file`, a symlink source and its target. The refusal carries no `--confirm` hint because no flag makes the request mean anything, and a case-only rename of the source's own name still moves.
- **Reads and copies no longer hang on a FIFO, socket or device.** `read-file`, `read-multiple-files`, `extract-lines` and `copy-file` open through a guarded non-blocking open and refuse a non-regular file with `not a regular file`; a tree copy — `copy-file`, or the `move-file` copy fallback — preflights the source and refuses before any write. `sync-directories` and `compress-files` skip a non-regular entry, report it under `skipped`, and exit `0` when it is the only omission. `list-directory` lists a non-regular entry without opening it and reports it neither readable nor writable, since neither was checked.
- **`list-directory` types a FIFO, socket or device by its kind instead of as a file.** A FIFO, socket or device was listed as `type: file`, so a listing read a pipe as an ordinary file — and a write to a FIFO does not behave like one. `list-directory` now reports such an entry as `pipe`, `socket` or `device` in the TOON and JSON output and marks the text line with the kind; the entry is still listed without opening it, and its `is_readable` and `is_writable` stay `false`.
- **Writes refuse a FIFO, socket or device instead of hanging on it or replacing it.** `write-file` opened a FIFO destination for writing and blocked forever waiting for a reader, and `large-write-file` renamed a regular file over it and reported success. `write-file`, `write-multiple-files` and `large-write-file` now refuse a destination that exists and is not a regular file — including through a symlink — with `not a regular file: <path>`, exit `1`, before opening it, and leave it as it was; in `write-multiple-files` that entry fails and the others are still written. A missing destination, a regular file and a directory behave as before.
- **A permission-denied failure names the path, not the flags.** When a
  command fails because a path could not be opened for lack of permission —
  for example `get-disk-usage`, `find-large-files` or `get-directory-tree` on
  an unreadable root — the help line says to check that path's permissions
  and gives the `get-file-info` command that shows its mode, instead of
  pointing at `--help`.
- **`get-disk-usage`, `find-large-files` and `get-directory-tree` say what
  they could not read.** They exit `1` on a missing or unreadable root, and
  list unreadable entries below it under `skipped`, with the run still
  exiting `0`.
- **Concurrent edits to one file no longer lose each other's changes.** The
  read-transform-write cycle now holds the target directory's lock, so edits
  serialize instead of overwriting each other; when the lock cannot be taken,
  the result says so instead of presenting the edit as an ordinary atomic one.
- **`write-file --append` no longer loses its text to a concurrent edit.** It
  now takes the same lock as edits and `large-write-file --append`; before, an
  edit's rename could drop the appended text while both reported success.
- **`read-file` and `extract-lines` say when a request lands past the end of
  a file.** They used to print exactly the empty result an empty file prints;
  now a read or line request that returns nothing carries a `note` and the
  file's real extent (`total_size` for a byte offset, `total_lines` for a
  line), a range clipped at the end carries `total_lines`, and all of them
  still exit `0`; a reversed `--start`/`--end` range and a `--start` without
  `--end` are usage errors that exit `2` and name the values.
- **The text output of `write-file` and `search-and-replace` carries the
  edit-lock note.** `write-file` no longer drops the `append lock not taken`
  warning from its text output, which before made an unlocked `--append` read
  as an ordinary serialized write, and `search-and-replace` prints each
  distinct lock warning once per run instead of once per file.
- **`get-disk-usage` counts an unreadable subdirectory in `total_dirs`.** A
  directory it could not list was named under `skipped` but left out of
  `total_dirs`; it is now counted as well, as `get-directory-tree` already
  counts it.

### Security

- **`setup` keeps its final move inside a held project directory.** Directory
  creation, temporary-file creation and the final rename now go through
  `os.Root`, so swapping a directory for a symlink after the last path check
  cannot send a settings, skill, hooks or plugin file outside the project; the
  write is refused instead.
- **`setup` no longer unlinks through a swapped directory during cleanup.** If
  the rooted temporary-file removal is refused, the path-based fallback could
  follow the new symlink and unlink that file outside the project. Cleanup now
  stays inside the held project root, and the failed setup names the leftover
  temporary file by name while retaining exit `1`.
- **An edit through a symlink is pinned to the target it checked.** The edit
  commands resolved the final symlink once for the allowed-dirs check and again
  for the read and write, so a link retargeted between the check and the write
  could move the edit — and the reported `target_written` — outside what was
  checked. `edit-block`, `edit-blocks`, `edit-multiple-blocks`, `safe-edit`,
  `edit-file` and `search-and-replace` now resolve the link once and run the
  allowed-dirs check, the locked read, the write, the backup and the reported
  `target_written` against that one resolved target, so a mid-edit swap cannot
  move the write; a read error still names the path the caller supplied, and a
  regular file's edit is unchanged.

## [1.1.3] - 2026-12-03

### Changed

- **Demo GIF re-rendered on v1.1.2.** The tape uses the dark style the other
  llm-*-axi demos use (1000x620, Catppuccin Mocha, JetBrains Mono), and the GIF
  matches the tape again: its listing no longer passes the hidden `--axi` flag.
- **Documented replacement and archive extraction limits.** The editing commands'
  `--replace-all` flag and `extract-archive`'s `--max-bytes` and `--max-entries`
  flags are now covered in the agent-facing command guidance and reference.
- **AXI catalog entry and audit re-pinned to v1.1.2.** The catalog entry's
  `reviewed_revision` now names the commit tag v1.1.2 points at, every
  `file:line` it cites is moved to where that code sits at the tag, and it
  cites `delete-file`'s refusal of the root, HOME and the working directory.
  `docs/axi-audit.md` states its verdicts at v1.1.2: principle 6 lists
  `write-multiple-files`, `read-multiple-files` and `batch-file-operations`
  among the commands that exit `1` on a partial run, with the new
  `--confirm` gates, and principles 9 and 10 say what v1.1.2 added. Every
  observation was re-run on a build of the tag.

### Fixed

- **`setup` re-checks its write directory immediately before each final move.**
  A directory swapped for a symlink after the temporary file was written could
  send that move outside the project. The destination is now verified again
  after the temporary file is closed, so this race is refused with no file
  written outside the project.
- **A no-match `search-and-replace` over only non-regular files exits `0`,
  and a file swapped for a FIFO mid-run can no longer hang a search or
  replace.** Sockets, FIFOs and devices were never replaceable, so skipping
  them no longer fails a run that wrote nothing, and unreadable or unwritable
  entries still exit `1` for a replace that modifies nothing; read candidates
  are opened without blocking and checked through the open descriptor, so a
  non-regular file swapped in after the walk is listed under `skipped` as
  `not a regular file` instead of blocking forever.
- **Concurrent `large-write-file --append` calls no longer lose data.** The
  append now holds a lock on the target's directory across the read and the
  atomic rename, so two writers to one file serialize instead of one
  discarding the other's bytes; when the lock cannot be taken — or the
  platform has no advisory locks, as on Windows — the result says so instead
  of presenting the write as an ordinary atomic one.
- **The editing-commands table now shows the default form.** The four
  replacement examples in `docs/llm-filesystem-commands.md` ended in
  `--replace-all`, which read as required; they now show the default form that
  refuses an ambiguous match, leaving `--replace-all` to the paragraph below
  the table that introduces it as the opt-in.
- **Searches and replacement skip non-regular files and bound match content.**
  `search-code` and `search-and-replace` list FIFOs, sockets, devices and other
  non-regular files under `skipped` with the reason `not a regular file`;
  replacement also lists unreadable files and directories there instead of
  silently omitting them. `search-code` stores at most 8 MiB of match and
  context text and 1 MiB per line, marking cuts with `…[truncated]` and
  `content_truncated: true` while keeping match totals exact; the text format
  says so in its header line.
- **`large-write-file --backup --append` now makes and reports the backup.**
  Appending used to skip the requested backup and report none; it now saves the
  existing bytes and returns their path in `backup`. A backup that cannot be
  written still refuses the append and leaves the file unchanged.
- **`search-and-replace` reports files it leaves unchanged.** Every matched
  file it cannot write is now listed under `skipped` with its path and reason,
  while writable files are still replaced. A run that skips every matched file
  exits `1` instead of reporting success.
- **Search reports inputs it could not read and handles long lines.**
  `--max-results -1` now means no limit for `search-code` and `search-files`
  (`0` still selects the default 1000), and both report unreadable files and
  directories under `skipped` with a count and `path: reason` entries — a
  clean search has no `skipped` field — instead of silently dropping them.
  `search-code` reads lines up to 16 MiB instead of stopping at 64 KiB, so one
  over-long line no longer discards the file's earlier matches: they stay
  listed and counted while the file is reported under `skipped`.
- **The benchmark script no longer claims llm-filesystem has no MCP server.**
  `benchmarks/benchmark.sh` said the CLI "has no MCP server" in its header and
  in the handshake benchmark's banner; since epic 09 the server
  `llm-filesystem-mcp` ships beside the CLI. Both now say the CLI needs no
  handshake and `llm-filesystem-mcp` is not measured here, matching
  `benchmarks/README.md`, and a docs test guards the script against the stale
  claim returning.
- **`large-write-file` keeps the file it replaces.** An overwrite reset the
  file to `0644`, so a `0600` file became world-readable and a `0755` script
  lost its execute bits; it now keeps the original's mode, and a new file gets
  `0666` less the umask. `--append` replaced the file with the new content and
  exited `0`; it now keeps the existing bytes. Every write went through one
  fixed `<path>.tmp`, so two writes to one path could fail or collide; each
  now uses its own temp file. Under `--allowed-dirs`, a file with more than
  one hard link is refused with exit `2`, as `write-file` does. A requested
  backup that cannot be written now refuses the write with exit `1` and leaves
  the file unchanged, and a backup keeps the original's mode. A write that
  cannot be atomic (a hard-linked file, or a directory that is not writable)
  is written in place and reported as `in_place`. A path that is a symlink
  is written through to its target, leaving the link in place rather than
  replacing it with a regular file. `--verify` now reads the
  file back after the write; a mismatch exits `1` and names the backup that
  holds the previous content.
- **`safe-edit` and `edit-multiple-blocks` refuse an edit when a requested
  backup cannot be written.** Both commands exit `1` with the backup error and
  leave the original file unchanged instead of discarding the error, applying
  the edit and implying that the requested safety copy exists. When an atomic
  replacement is not possible, an edit is written in place and reported as
  `in_place` instead of appearing to be atomic.
- **`write-file` no longer writes through a hard link under `--allowed-dirs`.**
  With `A` allowed and `A/hl` a hard link to a file outside it, `write-file`
  (with or without `--append`) and `write-multiple-files` changed the outside
  file and exited `0`: a hard link has no target to resolve, so the
  allowed-dirs check passed it. Under `--allowed-dirs`, an existing file with
  more than one hard link is now left unchanged: `write-file` refuses it with
  exit `2`, and `write-multiple-files` reports the entry as failed and exits
  `1`, like any failed entry.
  Without `--allowed-dirs`, writes through hard links work as before.

## [1.1.2] - 2026-11-23

### Fixed

- **`--allowed-dirs` follows symlinks.** It compared text prefixes, so with
  `A` allowed and `A/link` pointing outside it, `write-file`,
  `large-write-file`, `write-multiple-files`, `copy-file`, `create-directory`,
  `delete-file`, `compress-files`, `extract-archive` and `sync-directories`
  wrote or deleted outside `A` with exit `0`, and a linked source copied
  outside data in. The path (its deepest existing parent, and a final or
  dangling link) and each allowed directory are now resolved before
  comparing. A directory being copied, synced or archived may not hold a
  link that leads outside, and a tree copy or sync may not write through a
  link already in the destination that leads outside. Removing or renaming a link itself is still
  allowed.
- **A directory cannot be copied into itself.** `copy-file --source d --dest
  d/sub/inner` (and the batch form) recursed until the path was too long,
  left hundreds of files and exited `1`; `sync-directories` with the
  destination inside the source ran too. A destination that is the source
  directory or inside it, for copy, move, batch copy or move, and sync, is
  now refused with exit `2` before anything is written.
- **`delete-file` refuses the filesystem root, HOME and the working
  directory.** `--path ~ --recursive --confirm` removed all of HOME and
  `--path .` the working directory. Those, and any directory holding one of
  them, are refused with exit `2`, alone or as a batch entry, as `setup`
  already refused HOME.
- **`edit-block` and `safe-edit` require `--new`; `edit-file` insert and
  replace require `--content`.** Left out, each read as `""`: `--old x`
  alone deleted the match with exit `0` (`safe-edit` too, leaving a `.bak`),
  and `edit-file` blanked the line or inserted an empty one. The flag is now
  required, exit `2`; `--new ""` and `--content ""` still work.
- **`compress-files` checks every input before touching `--output`, and
  replacing an existing `--output` needs `--confirm`.** An existing archive
  plus one missing input was truncated and left partial, exit `1`; an
  existing `--output` was replaced unasked. A missing input now exits `1`
  with nothing written, and an existing `--output` without `--confirm` exits
  `2`. A file that cannot be read inside a directory input is still a
  reported failure of a partial run.
- **`sync-directories` needs `--confirm` to replace files in the
  destination.** It replaced them, a newer file with older content
  included, without asking. A real run that would replace any exits `2`
  with nothing written unless given `--confirm`; `--dry-run` needs none.
- **More malformed invocations exit `2` rather than `1`:** an empty
  `--files`, `--edits` or `--operations` array, an unknown `edit-file`
  operation, an empty `--old`, and an empty required path, source,
  destination or pattern. `copy-file --dest ''` no longer draws a "would
  overwrite" refusal. A `write-file`, `large-write-file` or
  `write-multiple-files` path ending in a separator is refused rather than
  written as a file of that name, and two `write-multiple-files` entries for
  one path are refused rather than the last silently winning.
  `search-and-replace` skips `.git` directories, and `extract-archive`
  checks the archive before it creates `--dest`.
- **An edit without a replacement no longer deletes text.** `edit-blocks
  --edits '[{"old_string":"src"}]'` decoded the missing `new_string` to `""`,
  removed the matched text and exited `0`; `edit-multiple-blocks` did the same
  for `new_text`, and inserted an empty line for an `insert_before` or
  `insert_after` without it. The replacement key is now required (exit `2`,
  file untouched); `""` still works when given by name. An unknown edit `mode`
  is a usage error (exit `2`) rather than "none of 1 edits applied" (exit `1`).
- **`batch-file-operations` checks every entry before running any.** A
  missing key was not refused up front: a valid entry followed by a copy with
  no `destination` ran the first entry and then failed, an entry with no
  `operation` failed as `unknown operation:`, and a copy with no destination
  drew the wrong "overwrites an existing file" refusal. Each entry now needs
  `operation` (`copy`, `move` or `delete`), `source`, and for a move or copy
  `destination`, or the batch exits `2` with nothing run. Operations are
  numbered from 1 in messages, as edits are.
- **A dangling symlink at a move or copy destination needs `--confirm`.** The
  destination check followed the link, saw nothing, and let `copy-file`,
  `move-file` or a batch entry replace the link with a regular file, exit `0`.
  It now checks the link itself, as `delete-file` does.
- **A partial run names the failed entries and how to retry them.**
  `read-multiple-files`, `write-multiple-files` and `batch-file-operations`
  exited `1` with no `help[]`; they now list each failed entry with its reason
  and give a retry of only those, as `compress-files` does.
- **A bad key in a JSON payload names its entry.** `--edits`, `--files` and
  `--operations` printed the decoder's `json: unknown field "x"`; the message
  is now `edit 2: unknown key "x"`. Keys are matched case-sensitively, so
  `{"Path","Content"}` is refused with the expected spelling rather than
  silently accepted.
- **`write-multiple-files` no longer truncates a file on a wrong key.** An
  entry keyed `{"path","text"}` decoded to empty content, so the file it named
  was cut to 0 bytes and the command reported success with exit `0`. The JSON
  flags of `write-multiple-files`, `batch-file-operations`, `edit-blocks` and
  `edit-multiple-blocks` are now decoded strictly: an unknown key, a missing
  `content` or `path`, an edit with no `old_string`/`old_text`, or a line mode
  with no `line_number` is refused with exit `2` before anything runs, and the
  diagnostic shows the expected shape. Invalid JSON in those flags also exits
  `2` now (it was `1`).
- **`batch-file-operations` no longer lets `~` or a trailing slash past
  `--confirm`.** The gate checked the destination as typed while the copy or
  move used the normalized path, so a copy onto an existing `~/victim` or
  `victim/` overwrote it with exit `0`. The gate now checks the normalized
  path, as `move-file` and `copy-file` already did.
- **A run with failed entries exits `1`.** `write-multiple-files`,
  `batch-file-operations` and `read-multiple-files` printed `failed: N` and
  exited `0`, so the MCP server, which takes `isError` from the exit code,
  reported success. They now print the result and exit `1`, as
  `compress-files`, `extract-archive` and `sync-directories` already did.
- **Errors suggest the fixing command for the common failures.** A path that
  does not exist suggests `list-directory` on its parent, an edit whose old
  text matched nothing suggests `read-file` on the file, and a malformed JSON
  payload shows the expected shape. Other failures still point at the
  command's `--help`.
- **Release binaries are static.** The CLI imports `net` and `os/user`, so
  with cgo available the Linux binaries were dynamically linked although the
  docs said static. `make build`, `make build-all` and the release workflow
  set `CGO_ENABLED=0`, and the release check fails if the linux-amd64 pair is
  not statically linked.

### Changed

- **Every command's `--help` has an Examples block** of two or three
  invocations (AXI principle 10; only `setup` had one), each checked by a test
  against the command's flags and payload decoder. The skill says which
  commands apply the entries that work and then exit `1`, and that
  `edit-multiple-blocks` leaves a `<file>.bak.<timestamp>` backup unless
  passed `--backup=false`. The batch `--confirm` refusal tells an MCP caller
  to pass `confirm: true`. `make lint` now fails when `gofmt` would change a
  file; it printed the list and passed. The catalog entry's description is
  shortened and says "size-capped" (the budget is in characters), and its
  `write-file` exception is labelled principle 6, and it now lists the
  `compress-files` and `sync-directories` gates. The description is trimmed
  again, to 202 characters. The token table is
  re-measured on this release's final tree.
- **Docs from the first axi.md review round.** The skill documents
  `line_number` for the line modes of `edit-multiple-blocks`, links the routing
  guide by URL, and gives an install line for when the binary is not on
  `PATH`. The README pins v1.1.2, adds the `PATH` line to Quick start, gives the
  non-interactive `npx skills add ... --agent claude-code -y` form, and states
  which commands exit `1` on a partial run and that a partial `edit-blocks` or
  `edit-multiple-blocks` exits `0` with `unmatched`. Every example in
  `docs/llm-filesystem-commands.md` is now parsed by a test, which caught
  `find-large-files --min-size "1MB"` (the flag takes bytes). The token table
  in `docs/background.md` is re-measured on this release, with `search-code`
  no longer capped at 1000 matches.
- **AXI catalog entry and audit re-pinned to v1.1.1.** The catalog entry's
  `reviewed_revision` now names the commit tag v1.1.1 points at, and
  `docs/axi-audit.md` states its verdicts at v1.1.1. Every observation was
  re-run on a build of the tag; no cited line moved and no result changed.

## [1.1.1] - 2026-11-20

### Changed

- **Docs re-pinned to v1.1.0.** The AXI catalog entry's `reviewed_revision`
  now names the commit tag v1.1.0 points at, with every observation re-run on
  a build of it. `docs/axi-audit.md` restates one verdict per principle at
  v1.1.0, with the v1.0.0 audit kept under History. The README names v1.1.0
  as the first release with `llm-filesystem-mcp`, and its Performance table is
  re-measured on v1.1.0 (on a Linux x86_64 host, not the Apple M4 Pro the
  v1.0.2 table used).

### Fixed

- **`batch-file-operations --help` names every case `--confirm` gates.** The
  help text and the `--confirm` flag said only deletions need it, but a move or
  copy onto an existing path is refused without it too, as the docs already
  said. The wording now names both. No behaviour change.
- **`--json=false` and `--min=false` no longer pick JSON or text for a usage
  error.** When a flag error stops parsing, the output format is read from the
  raw arguments, and that scan counted any `--json` or `--min` as set, joined
  value or not. `read-file --path x --json=false --bogus` printed its
  diagnostic as JSON. The scan now reads the value the way the flag parser
  does, so that diagnostic is TOON.
- **The `[1.1.0]` entry no longer says errors go to stderr.** It described a
  README sentence that the same release replaced: errors go to stdout in every
  format. The entry now names only the benchmark script fix.
- **`docs/llm-filesystem-commands.md` names the `extract-archive` caps,**
  `--max-bytes` (1 GiB) and `--max-entries` (100,000), each `-1` for no limit.

## [1.1.0] - 2026-11-17

### Added

- **A thin MCP stdio server, `llm-filesystem-mcp`.** It exposes the CLI's
  operational commands as MCP tools by running the `llm-filesystem` binary,
  rather than maintaining a second filesystem implementation. Binary lookup
  uses `LLM_FILESYSTEM_BINARY`, then `PATH`, then the server's own directory.
- **The installer installs `llm-filesystem-mcp` beside the CLI.** Both release
  binaries are checksum- and version-checked before either is installed. A
  release without a server asset still installs the verified CLI with a
  visible skip notice; an invalid server asset installs neither binary.
- **Release assets include the MCP server for every supported platform.**
  Releases now build and version-stamp both `llm-filesystem` and
  `llm-filesystem-mcp` for Linux, macOS and Windows, and list all ten binaries
  in `SHA256SUMS.txt`.
- **`setup` also registers Codex.** It merges a SessionStart hook that runs
  `llm-filesystem` into the project's `.codex/hooks.json`, keeping every other
  hook. The hook names the binary by its absolute path unless `PATH` finds
  this same binary, and a later run repairs that path after the binary moves
  instead of adding a second hook. Nothing is written under `~/.codex`. Codex
  runs a project's hooks only once the project is trusted and the hook
  reviewed.
- **`setup` also registers OpenCode.** It writes a plugin to the project's
  `.opencode/plugins/llm-filesystem.js` that runs `llm-filesystem` once when
  OpenCode loads it and adds the home view to the system context; it adds no
  tool. The plugin names the binary the same way the Codex hook does, a later
  run rewrites it after the binary moves, and a file at that path that `setup`
  did not write is refused and left alone. Nothing is written under
  `~/.config/opencode`.

- **`VISION.md` states the project's scope and non-goals.** It gives proposed
  changes one place to check what belongs in `llm-filesystem-axi`.

- **`extract-archive --max-bytes` and `--max-entries`.** Extraction stops at
  1 GiB written in total or 100,000 entries by default; pass a larger value,
  or `-1` for no limit.

### Changed

- **The docs state the behaviour epic 10 shipped, and the one remaining gap
  carries its reason.** The audit page gains an epic 10 re-check listing the
  four closed gaps with their fixes and guarding tests; the README, the
  command reference, the agent routing guide and the Claude Code skill now
  state the `move-file`/`copy-file` overwrite gate and the exact search totals
  past `--max-results`; the session-end gap in the README and the catalog
  entry says why it stays (this CLI keeps no session history), and `setup
  --help` says the same. New tests pin each of those claims.

- **`move-file` and `copy-file` refuse to replace an existing destination
  without `--confirm`.** They used to overwrite silently and report success,
  while `delete-file` and destructive `batch-file-operations` entries already
  required confirmation for the same destruction. The refusal is a structured
  usage error naming `--confirm`, with a next step showing the confirmed
  command, exit 2, and nothing touched. A move or copy to a path that does not
  exist yet needs no confirmation, and `write-file` keeps replacing. The MCP
  tools take the same gate as `confirm: true`.

- **Errors go to stdout in every format, whatever the flag order.** With
  `--format text`, usage and tool errors used to go to stderr and leave stdout
  empty; they now print their `Error: <msg>` text on stdout, and nothing goes
  to stderr. A flag error listed before `--format`, as in
  `read-file --bogus --format text`, used to render in the default TOON; it
  now renders in the format asked for. Exit codes are unchanged: 1 for a
  failure, 2 for a usage error.

- **`VISION.md` now states the tool's role in the AXI family.** It names
  the file and archive operations and sibling boundaries, records the truth
  and edit-safety guarantees already present in the CLI, and rules out a
  daemon and file watcher.

- **The README is titled `llm-filesystem-axi`, after the repository,** and
  keeps `llm-filesystem` wherever it means the command. A new Origin section
  says where the project came from, and a `NOTICE` file credits
  fast-filesystem-mcp by efforthye (Apache-2.0).

- **The README's one-line description names AXI.** It now says the output
  is [AXI](https://axi.md)-compliant, and the GitHub repository description
  says the same in plain text.

- **Edits refuse an old string that matches more than once.** `edit-block`,
  `safe-edit`, `edit-blocks` and `edit-multiple-blocks` used to change the
  first occurrence silently and report success. They now exit 1 with
  `old_string matches N times` (for the batch commands, `edit K:` names the
  edit, checked against the content the earlier edits leave), change nothing,
  and their help names `--replace-all` or a longer old string. The new
  `--replace-all` flag replaces every occurrence and reports `replacements`.
  **Migration:** a call that relied on first-match replacement now fails;
  lengthen the old string with surrounding lines until it is unique, or pass
  `--replace-all` if every occurrence should change.

### Fixed

- **Search totals are exact when `--max-results` cuts the list.**
  `search-code` and `search-files` used to stop at the cap (default 1000) and
  report it as `total_matches` or `total`, so 1,500 matches read as 1000 with
  no marker. They now keep counting without storing the extra matches, and
  report the exact `total_matches`, `total_files` or `total`, plus `shown`,
  `truncated: true` and a help line naming `--max-results`. A search the cap
  did not cut carries no marker and no hint.

- **The release checklist's benchmark script name now matches the code.**
  `release/CHECKLIST.md` step 2 names `benchmarks/benchmark.sh` instead of a
  script that does not exist.

- **Empty search results are an empty list, not `null`.** `search-code` and
  `search-files` with no match printed `matches: null` (JSON
  `"matches": null`), and `find-large-files` with nothing to report printed
  `files: null` with no next step. They now print `matches[0]:` / `files[0]:`
  (JSON `[]`) beside a total of 0, as `list-directory` does, and
  `find-large-files` adds a `help[]` line.

- **The AXI catalog entry describes the current release.** Its
  `source_observations` in `docs/axi-catalog-entry.yaml` described v1.0.3,
  and four of them (Claude Code-only setup, `--format text` errors on stderr,
  a capped search reporting the cap as its total, and move/copy replacing a
  destination without `--confirm`) were no longer true. Every line is
  rewritten against the v1.1.0 code, and the MCP server is now among the
  reviewed components.

- **The demo no longer shows the hidden `--axi` flag.** The tape and
  `docs/demo/README.md` used `list-directory --axi`, a flag `--help` does not
  list. The committed GIF is re-rendered after the v1.1.0 tag.

- **`setup` PATH-verifies the Claude Code hook.** It wrote the bare command
  `llm-filesystem` into `.claude/settings.json` even when `PATH` did not find
  this binary, so the hook ran nothing or a different copy. It now names the
  binary the way the Codex hook does: by name only when `PATH` finds this same
  binary, by its absolute path otherwise. A later run repairs an existing
  llm-filesystem hook after the binary moves instead of adding a second one.

- **`delete-file` on a path that is already gone exits 0.** It used to print
  `error: true` / `path does not exist` and exit 1. The state asked for
  already holds, so it now reports `deleted: false`, `existed: false` and a
  message, and exits 0; a real delete reports `deleted: true`,
  `existed: true`. A missing parent directory, or a path outside
  `--allowed-dirs`, is still an error. A `batch-file-operations` delete entry
  follows the same rule. A dangling symlink is deleted, not reported missing.

- **An empty directory lists as an empty list.** `list-directory` printed
  `items: null`; it now prints `items[0]:` in TOON and `"items": []` in JSON,
  beside `total: 0`.

- **`extract-archive` had no decompression-bomb limit.** Each entry was
  copied with an unbounded `io.Copy`. The entry that crosses a cap now fails,
  is counted in `failed`, and its partial file is removed; the run stops,
  reports `truncated: true`, and exits 1.

- **Edits are atomic and keep backups' modes.** Every edit command wrote with
  a truncate-then-write, so a crash or full disk mid-write could leave a
  truncated file; they now write a temp file beside the target, fsync it,
  give it the original mode and rename it into place. A symlinked path is
  edited at its target, as before. `safe-edit` and `edit-multiple-blocks`
  backups used to be created `0644` whatever the original was, so a `0600`
  file's backup was world-readable; they now take the original's mode.

- **`-V` is shorthand-only.** Its hidden long name `--version-alias` was
  accepted as an undocumented third spelling of `--version`; it is now an
  unknown flag (exit 2).

- **`read-multiple-files` documents what `total_size` counts:** the files
  that exist. A missing path adds nothing and is counted in `failed`.

## [1.0.3] - 2026-11-11

### Fixed

- **`--version` on a `go install` binary reports the version installed.**
  `go install ...@vX.Y.Z` adds no version stamp, so the binary printed the
  default `1.0.0` whatever tag it was built from. An unstamped binary now
  prints the module version Go recorded for it; a stamped release build is
  unchanged.

### Changed

- **The README is rewritten to the standard's section order, checked against
  the released binary.** The long-form material — why Go, the token cost of
  the default output, and compatibility with the pre-AXI output — moves to
  `docs/background.md`. The README gains a Limits section that names the known
  AXI gaps, and the catalog entry's `exception` text states the same gaps,
  item for item.
- **The docs and the Claude Code integration are aligned with the new
  README.** The audit page re-checks its status lines against the released
  binary, and the Claude Code README gains the `npx skills add` install path.

### Added

- **A demo tape and a release checklist.** `docs/demo/` holds the VHS tape
  and the command that renders the demo GIF; `release/CHECKLIST.md` lists the
  release steps.
- **An AXI catalog entry in `catalog.yaml` form**
  (`docs/axi-catalog-entry.yaml`), pinned to the latest tag with an honest
  `exception` statement; it replaces `release/axi-catalog-entry.md`.
- **A benchmark handshake test and a generated results table.**
  `benchmarks/benchmark.sh` measures the MCP handshake against
  fast-filesystem-mcp and regenerates `results-performance.md`; fixture tests
  guard its failure checks.

### Fixed

- **Two false claims in the known-gaps statements.** The catalog entry's
  `exception` text and the README's Limits section now say that a batch
  `move` or `copy` onto an existing destination also requires `--confirm`
  (not only deletions), and that errors go to stderr only *once* `--format
  text` is parsed — `read-file --bogus --format text` hits the unknown flag
  first and renders in toon on stdout. A test pins both qualifiers, and an
  end-to-end test pins the flag-order behaviour against the real binary.

## [1.0.2] - 2026-11-10

### Added

- **`-v`, `-V` and `--version` print the bare version and exit `0`.** The
  version prints without its `v` prefix on one line, in every output mode.
  `read-file -V` stays a usage error.
- **An unknown-flag error lists the failing command's own flags.** The usage
  error now names that command's visible flags (sorted, with short forms) in
  `help[]`, and keeps the `--help` pointer.

### Fixed

- **`extract-archive` refuses an entry whose parent directory is a symlink
  leading outside `--dest`.** With `dest/sub` linked elsewhere, an entry
  `sub/a.txt` was written through the link, overwriting the outside file, while
  the run reported `failed: 0` and `success: true`. The entry's parent is now
  resolved and must stay inside the resolved `--dest`; otherwise the entry is
  counted in `failed`, named in `failures[]`, and the run exits `1`. No
  directory is created outside `--dest` either. Links that stay inside `--dest`,
  and a `--dest` that is itself a symlink, still work.

## [1.0.1] - 2026-11-09

### Fixed

- **`setup` refuses a symlinked target file and re-checks its write directory
  during the write.** A `.claude/settings.json` or
  `.claude/skills/llm-filesystem/SKILL.md` that is itself a symlink is no
  longer silently replaced by a regular file — the run is refused with exit 1
  and nothing is touched, because the rename would report "written" while the
  file the link pointed to stayed stale. Directory symlinks that stay inside
  the project are still followed. The directory the rename lands in is also
  re-checked after the temporary file is created, so a link swapped in between
  the plan and the write can no longer send a write outside the project.
- **The home view renders `bin` with `~` when the executable sits under the
  home directory**, matching `cwd` and axi.md principle 8.

### Added

- **`llm-filesystem setup` registers the tool with Claude Code in the working
  directory.** It merges a SessionStart hook that runs `llm-filesystem` into
  `.claude/settings.json`, keeping every other key and hook, and writes the
  Agent Skill to `.claude/skills/llm-filesystem/SKILL.md`. It supports
  `--dry-run`, is idempotent, never prompts, and writes only under the working
  directory — never the home directory. A `settings.json` that is not a JSON
  object, or whose `hooks` or `hooks.SessionStart` has the wrong type, is
  refused and left untouched. The agent setup docs (`README.md` and
  `integrations/claude-code/`) now lead with this command, and the routing
  guidance is fetched by URL instead of copied from a clone, so a user who
  installed the binary from the README needs no clone of this repo.
- **`--axi` is accepted as a hidden global flag.** It is a no-op alias for the
  TOON default, so a habit from the sibling AXI tools no longer exits 2. It
  changes no output and does not override `--format` or `--json`.
- **`docs/axi-audit.md`: a hand audit of the v1.0.0 binary against the ten
  principles on axi.md**, in the same format as the sibling tools. Each
  principle has a verdict and one line of evidence; the archive
  partial-failure finding fixed by epic 04 (not in the tag) and two
  unscheduled gaps (a `create-directory` false `created: true`, and the
  home view's `bin` path not tilde-rendered) are recorded with what closes
  them. Principle 7 was met only through the manual copy until `setup` landed
  in this release.

- **`install.sh` runs the binary before installing it, and says what it
  replaced.** The staged binary must answer `--version` within 10 seconds
  (bounded without `timeout`, which macOS lacks); one that fails or hangs is
  refused and nothing is installed, so a binary for the wrong architecture no
  longer passes its checksum and fails on first use. Re-running the installer
  over an existing binary prints the version installed and the one replaced.
  After installing it warns, naming the path, when another `llm-filesystem`
  earlier on `PATH` shadows the new one, and when a leftover
  `llm-filesystem-mcp` is still on `PATH`; it does not delete files it did not
  install. The `shasum` path macOS uses is now tested with `sha256sum` hidden.
  The README gains an **Upgrade** subsection under Install: re-running the
  installer is the upgrade path, `LLM_FILESYSTEM_VERSION` pins a release, and
  the shadowing warning is explained with its fix.

### Fixed — archive commands no longer report success for work that did not happen

- **`extract-archive` reports every entry it did not write.** An entry refused
  by the path-escape guard, an unsupported tar entry type such as a symlink, or
  a mkdir, open, create, copy or close failure is now counted in the new
  `failed` field with the entry name and reason in `failures[]`, and `success`
  is `false`. Files that replaced existing destination files are counted in
  `overwritten`. A partial run still prints the full result, then exits `1`.
- **`compress-files` reports every input it did not add.** A missing input
  path, a walk error or a per-file add error is counted in `failed` with the
  reason in `failures[]`, `success` is `false`, and the run exits `1`.
  `overwritten` reports whether `--output` already existed. The zip, gzip and
  tar writers are now closed explicitly and their errors returned, and the
  output file is removed when the archive could not be finished, so a
  truncated archive can no longer pass as a success.

### Fixed — read and edit previews that did not match what happened

- **`search-and-replace --dry-run`** reported each file with
  `message: "Modified"` although nothing was written. The per-file message is
  now `"Would modify"` in a dry run, so a preview no longer claims a write
  happened. The top-level `dry_run: true` marker is unchanged.
- **A truncated read whose last newline sat near the start of the file** could
  return 2 bytes against a 70,000-character budget (a file of `"a\n"` followed
  by a single 200,000-character line). The line-boundary preference in the
  budget cut is now abandoned when it would discard more than about half the
  budget, falling back to the rune cut, so a truncated preview keeps roughly
  the full budget of content. `next_offset` still resumes cleanly; the resume
  may now start mid-line where it previously restarted the same near-empty
  prefix.

### Fixed — three more reports that did not match what happened

- **`create-directory` on a directory that already exists** printed
  `created: true` and exited 0 though nothing was created. It now reports
  `created: false` / `exists: true`. A file at the path is still an error.
- **`compress-files` with an `--output` that is also an input** truncated the
  input before reading it, then reported success with the original gone. It now
  refuses before touching anything, including when the output reaches the input
  through a symlink.
- **`sync` capped `failed` at 100.** 150 failed copies reported `failed: 100`.
  `failed` is now the true count; only the `failures` sample is capped.

### Fixed — a help line that did not apply

- **`list-directory` no longer suggests removing `--pattern` when none was
  given.** A listing that found nothing carried "Drop the filter: remove
  `--pattern`" either way, so an unfiltered invocation was told to drop a
  filter it never applied — a step the caller cannot act on. A listing emptied
  by `--pattern` still offers it, and an unfiltered one still points at
  `--show-hidden`.

### Fixed — archive and sync stop claiming work they did not do

- **`sync-directories` exits `1` on a partial run.** It printed `success: false`
  with the failed paths in `failures[]` and still exited `0`, while
  `compress-files` and `extract-archive` exit `1` in the same case. The three
  commands now agree: the result is printed first, so the failures stay visible,
  then the run exits `1`. The text output also names the failed count and the
  help block names the paths that were not copied.
- **`sync-directories` reports the directories it created, not the ones it
  walked past.** `dirs_created` counted every source directory visited, because
  `MkdirAll` returns nil for one that already exists, so a sync into a populated
  destination claimed work it had not done. The `--dry-run` preview reproduces
  the same rule against the destination, so the two numbers still match.
- **`compress-files` no longer archives its own output.** An `--output` inside
  one of the `--paths` directories was walked into the archive, so the archive
  held a truncated copy of itself and counted it in `files_added`. The output is
  skipped while walking.
- **`extract-archive` refuses a symlink planted at an entry's target.** It wrote
  with `os.Create`, which follows a symlink, so an entry named like a link
  already sitting in `--dest` wrote outside the destination. The entry is now a
  reported failure and the link is left alone.
- **`extract-archive` refuses a zip symlink entry.** An entry whose mode said
  symlink was written as a regular file holding the link target as its text and
  counted in `files_extracted`, while the same tar entry was a reported failure.
  Both are now reported as an unsupported entry type.

### Changed — `compress-files` picks the archive type from `--output`

- The archive type now comes from the `--output` extension (`.zip`, `.tar.gz`,
  `.tgz`), so `compress-files --output release.tar.gz` writes a real gzip
  archive — previously it wrote a zip under that name, and `extract-archive`
  then failed on it. The command's local `--format` flag is renamed to
  `--archive-format`; **`--format zip|tar.gz|tgz` remains as a deprecated
  alias**, so the global `--format json|toon|text` works on this command again.
  An `--archive-format` that contradicts the extension, or an `--output` with
  no recognised extension and no `--archive-format`, is a usage error (exit 2)
  that names the accepted extensions and writes nothing.

### Fixed — documentation and benchmarks that claimed more than they measured

- **`integrations/cli/AGENTS.md` said TOON saved 62-94% of the tokens on a
  directory listing.** A fresh `benchmarks/tokens.sh` run measures
  **59.8-93.3%**, so the guide the tool ships to agents now states that range and
  names `benchmarks/results-tokens.md` as where it comes from.
- **`docs/axi-audit.md` corrections.** Principle 6 said "one gap" while listing
  two (6a and 6b), and credited `#26` — the `compress-files` archive-type
  feature — as docs and tests, when the docs are `#27` and the test `#28`.
  Principle 7 stated in the present tense that there is no `setup` command and
  cited a README line range that has since moved; it now says the tag had no
  `setup` command and names the PR that added it (`#29`, not yet released).
  Principle 10's command count notes the tag's 28 against the current 29.
- **The speed benchmark now reports the Python client's own start.** Its read
  and tree figures each include one Python process start that the Go figures do
  not, which flattered Go by that much; `benchmarks/benchmark.sh` measures it on
  every run and prints the TypeScript figure with it removed beside the raw one
  (a read is 91x, not 103x), and `benchmarks/README.md` says so in the table.
- **`benchmarks/results-tokens.md` explains the `get-directory-tree` case**
  where `json-min` also exceeds `json-full` (186 against 184 on `internal/`, 96
  against 70 on `/usr/bin`), not only the `search-code` one.

## [1.0.0] - 2026-11-01

First standalone release. `llm-filesystem` was extracted from the
[`llm-tools`](https://github.com/samestrin/llm-tools) monorepo into its own
repository so it can be released and versioned independently.

The single `1.0.0` version reconciles the previously divergent internal versions
(CLI `1.5.0`, MCP `1.7.0`) into one ldflags-stamped version. The MCP server does
not ship in this release; see *Removed — the MCP server* below.

### Added — AXI compliance

Adopted the [AXI](https://axi.md) design principles for agent-ergonomic CLIs:

- **Token-efficient TOON output by default** (`--format toon|json|text`). Measured
  with `benchmarks/tokens.sh` against `--full --format json`: a directory listing
  costs **60-93% fewer tokens** (91-93% on directories of 56-523 entries, about 60%
  on a handful), a tree 35-56% on directories with subdirectories to expand, and
  content-dominated commands such as `search-code` and `read-file` 6-38% —
  `read-file` is 6.0% on every target, while `search-code` runs 34.4% on this
  repository's `internal/` up to 38.3% on `/usr/share` — since no schema choice
  shrinks the bytes of a file you asked to read. TOON encoding alone accounts for
  0-48% of that (0% for the flat `/usr/bin` tree, 48% for `list-directory` on
  `/usr/share`); on large listings most of the saving comes from the minimal field
  set rather than the format.
- **Minimal default field sets** with a `--full` escape hatch. Listings, trees,
  and searches emit 3-4 fields by default; `--full` (or `LLM_FILESYSTEM_FULL=1`)
  restores every field.
- **Contextual disclosure** as a trailing `help[]` block on TOON output, written by go-axi. `--format json` keeps the `next_steps` payload field instead, since an appended TOON line would stop the output being one JSON document.
- **Structured errors that fail loud**, with exit codes from go-axi's shared constants: `0` success, `1` tool failure, `2` usage error. An unknown subcommand, an unknown flag, a missing required flag and an invalid `--format` each exit `2` with a diagnostic — previously all four exited `1` printing nothing at all.
- **Hardened TOON output** via [go-axi](https://github.com/samestrin/go-axi), replacing the raw codec. File names and contents are sanitized of ANSI escapes, `U+2028`/`U+2029`, lone C1 bytes and invalid UTF-8 before they reach a terminal, and a value the codec would emit as empty output is refused rather than printed as nothing with a zero exit.
- Backward compatible: `--full --format json` is byte-identical to the old
  `--json`, with one exception: `read-file` and `read-multiple-files` on
  over-budget files now return content where the old output was a
  `SizeExceededError` body; `--json`/`--min` remain as deprecated aliases.
- **Ambient context** (`integrations/claude-code/`): a CLAUDE.md routing snippet
  and an on-demand skill that position llm-filesystem as a complement to Claude's
  native Read/Write/Edit — single-file work stays native, batch/specialized work
  routes here.

### Fixed — failures that reported success

- **An over-budget read exited `0` under `--format json`** while printing an
  error body, so an agent checking the status was told the read had succeeded.
  TOON and text exited `1` for the identical condition. The refusal also wrote
  through `fmt.Println` to the real stdout, bypassing the renderer entirely,
  which is why no test could observe it.
- **`sync-directories` had never copied a file.** It called
  `copyFile(dstPath, path)` against a `copyFile(src, dst)` signature, opening a
  destination that did not exist; the walk discarded the error and reported
  `files_copied: 0` with `success: true`. The directories it did create left the
  destination looking populated.
- **A `safe-edit` or `search-and-replace` dry run looked like a real one in TOON
  and JSON.** Only the human text was prefixed `[DRY RUN]`; in the default and
  machine formats a `search-and-replace` preview was byte-identical to an
  applied run, and `safe-edit` differed only in a prose message. Both now carry
  `dry_run: true` in every format, as `sync-directories` does.

### Changed — reads truncate instead of refusing

- A read over the size budget returns a content prefix with `truncated`,
  `total_size` and `next_offset`, exits `0`, and carries a `help[]` block naming
  the exact resume command. `next_offset` is the literal `--start-offset` that
  continues the read. The cut prefers a line boundary and never splits a rune,
  and the budget is measured in encoded characters rather than raw bytes.
- `--full` extends from "all fields" to "all fields and all bytes". An explicit
  `--max-size` is more specific and still wins.
- `read-multiple-files` allocates its budget greedily, so the files requested
  first come back whole and anything past the budget is never opened.
- **Breaking:** usage errors (unknown flag, unknown command, missing required
  flag, invalid `--format`) now render as a structured document on **stdout** in
  the active format instead of plain text on stderr. Exit codes are unchanged.
  `--format text` keeps its `Error: <msg>` shape on stderr.
- **Breaking:** `SizeExceededError` and `TotalSizeExceededError` were removed.
  Size is no longer an error class.

### Added — the rest of AXI

- **Content-first landing page.** A bare `llm-filesystem` answers with live data
  — the running binary, the working directory, and what is in it — instead of a
  usage screen. `--help` still prints the full reference.
- **`--fields`**, selecting item fields by name. An unknown field exits `2` and
  the help block enumerates every valid one, so a wrong guess teaches the whole
  schema in a single turn. Mutually exclusive with an explicit `--full`.
- **Recovery guidance on errors.** Every diagnostic carries a next step, and
  result-aware `help[]` means a zero-result search no longer offers to open a
  match that does not exist.
- **Confirm gates.** `delete-file` requires `--confirm`, and
  `batch-file-operations` requires it when any operation is a delete — gating
  one without the other would be theatre. `sync-directories` gains `--dry-run`,
  with `dry_run` and `planned[]` visible in TOON and JSON rather than only in
  the human text.

### Fixed — found by review, before release

Two independent reviewers read the full diff. Everything below was reproduced against the built binary.

- **`sync-directories` could destroy destination data and report success.** `copyFile` called `os.Create`, which truncates, before copying a byte; a copy failing part-way — EISDIR, ENOSPC, a permission change — left the destination empty and the walk discarded the error. Copies are now written to a temporary file and renamed into place, so a destination is either replaced completely or untouched. Failures are counted and reported, and a destination that cannot be created no longer has its subtree attempted.
- **`batch-file-operations` let a `move` or `copy` overwrite a file with no confirmation.** The gate matched only `delete`, while `os.Rename` and `os.Create` both replace silently. Overwriting operations now require `--confirm`; ones that create something new do not.
- **`search-code` and `search-files` reported a missing path as an empty result** at exit 0, because the path was normalized and sandbox-checked but never stat-ed. A mistyped path is now a failure, not an absence.
- **`--fields` on an unsupported command performed the operation and then reported a usage error.** The check ran at render time, after the command body; `delete-file --confirm --fields path` deleted the file and exited 2, while exit 2 promises nothing was touched. It now runs before the command.
- **A binary file could produce an endless resume loop.** The rune-boundary backoff stripped every byte of an invalid-UTF-8 prefix, returning empty content with `next_offset` equal to the offset given. The backoff is now bounded.
- **The advertised resume read the whole file.** `--start-offset` reached the reader with no byte limit and called `os.ReadFile`: a 300 MB file peaked at 609 MB resident. It now seeks and streams — 8 MB.
- **`read-multiple-files` counters did not account for every file**, so `success + failed` could be less than the number of files requested, and its budget was spent in raw bytes while measured in encoded characters, overrunning the cap several times over on escape-heavy content.
- **Tool failures carried no `help[]`**, and the landing view exited non-zero when the working directory was unknowable. Both are acceptance criteria this release claims.
- **25 `OutputError` call sites were missing a `return`**, which became a nil-pointer panic once a search could fail.
- **`search-code --context N` silently discarded the context lines it was asked for.** The minimal projection dropped each match's `context` field, so default-mode output was byte-identical to a search with no `--context` at all and still exited `0`. An explicitly requested field is more specific than a default schema, so the projection now keeps `context` when, and only when, `--context` asked for it. The help line read "Add `--full` for surrounding context lines", but `--full` alone returns no context; it now names `--context`, and is omitted for a caller who already passed it.

### Changed — installation

- **`install.sh` no longer builds from source or needs sudo.** It downloads the
  release binary for the platform (Linux/macOS, amd64/arm64) and the release's
  `SHA256SUMS.txt`, verifies the checksum, and installs to `~/.local/bin`
  (override with `INSTALL_DIR`; pin a tag with `LLM_FILESYSTEM_VERSION`). A
  failed or stalled download or a checksum mismatch installs nothing and exits
  non-zero; the previous installer required root, a Go toolchain, and a
  checkout, and wrote to `/usr/local/bin`. The README's Install section
  documents the one-line `curl | bash` invocation, and a Support section
  states that support is best-effort via GitHub issues.
- **Reinstall over any pre-release copy.** An older `llm-filesystem` already on
  your machine — one installed to `/usr/local/bin` from before the AXI work —
  does not know `--confirm` and fails every delete routed through it. The new
  installer does not remove a stale `/usr/local/bin/llm-filesystem`; delete it
  yourself or make sure `$HOME/.local/bin` comes first on your `PATH`.

### Removed — the MCP server

- **`llm-filesystem-mcp` is gone, and so is `integrations/mcp/`.** It was a second front end that shelled out to this CLI, so every command change had to land twice, and the two drifted. AXI treats the command line as the agent interface; an agent that can run a command uses `llm-filesystem` directly. `make build` and `install.sh` now build one binary, and the README, the command reference and the Claude Code integration no longer tell you to install or register the server. Tests fail if the name comes back in the Go source, `go.mod`, the `Makefile`, `install.sh`, the CI workflows, or any Markdown, shell, JSON or YAML file other than this one.
- **The speed benchmark no longer speaks MCP to `llm-filesystem`.** Its read and tree benchmarks had been sending JSON-RPC to a server that no longer exists; they now time the CLI command, the MCP handshake benchmark and `benchmarks/mcp-client.sh` are deleted, and the README's speed and token figures were re-measured on 2026-10-31. The MCP client that still drives `fast-filesystem-mcp` now fails the run on an error response rather than timing a refused call as a read.

### Removed — a migration guide that documented an API this tool does not have

- **`docs/llm-filesystem-migration.md` is deleted.** It opened by calling this a "drop-in replacement with 100% API compatibility" and then listed its own Breaking Changes two lines later, which cannot both be true once `entries` is renamed to `items`. Checking the rest against the binary, about half of it described fields that have never existed here: `context_before`, `context_after`, `ripgrep_used`, `search_time_ms`, `continuation_token`, `auto_chunked`, `chunk_index`, `total_chunks` and `has_more` appear nowhere in the codebase. It also framed the project as a Go MCP server, which stopped being the primary interface with this release.

  A wrong map is worse than no map, and `--help` is generated from the binary and cannot drift. If migration demand appears, a short guide written from verified behaviour can replace it.

### Included

Everything that shipped as `llm-filesystem` inside `llm-tools` through mid-2026:

- **CLI (`llm-filesystem`)** — 28 commands for reading, writing, editing,
  directory operations, search, file operations, and archive handling.
- ~~**MCP server (`llm-filesystem-mcp`)**~~ — 17 batch/specialized tools under the
  `llm_filesystem_` prefix, wrapping the CLI over stdio. Removed before this
  release; see *Removed — the MCP server* above.
- Path sandboxing via `--allowed-dirs`.
- Size-aware reads with a `--max-size` budget (`0` = 70000-char default,
  `-1` = no limit). An over-budget read truncates rather than refusing — see
  the entry below.
- Pagination for large listings via `--page` and `--page-size`, reporting
  `page`, `page_size` and `total_pages`. Truncated reads resume with
  `next_offset`; there is no continuation token anywhere in the tool.
- Static single-binary builds for macOS, Linux, and Windows.

### Notes

- No behavior change from the final `llm-tools` filesystem code; this release is
  the same engine under a new module path (`github.com/samestrin/llm-filesystem-axi`).
- The full pre-extraction history lives in the `llm-tools` CHANGELOG under the
  `#### llm-filesystem` and `#### llm-filesystem-mcp` sections (first introduced
  in `llm-tools` v1.2.0).
