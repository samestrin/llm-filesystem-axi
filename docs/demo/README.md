# Demo

`llm-filesystem.gif` is rendered from `llm-filesystem.tape` with [VHS](https://github.com/charmbracelet/vhs). The GIF is committed to the repo; it is not hosted anywhere else.

The session is an install check (`--version`), one read, one search and one directory listing. The committed GIF was rendered from the current tape on 2026-12-03 with a `make build VERSION=v1.1.3` binary; at the tape's playback speed it runs 12.64 seconds.

## Render it again

```bash
vhs docs/demo/llm-filesystem.tape
```

Run it from the repository root, with `llm-filesystem` (v1.1.3 or later) on your `PATH` and `vhs`, `ttyd` and `ffmpeg` installed. It rewrites `docs/demo/llm-filesystem.gif`.

Re-render whenever a command the tape shows changes. The tape builds its fixture in `/tmp/demo`.
