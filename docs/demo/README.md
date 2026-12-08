# Demo

`llm-filesystem.gif` is rendered from `llm-filesystem.tape` with [VHS](https://github.com/charmbracelet/vhs). The GIF is committed to the repo; it is not hosted anywhere else.

The session is an install check (`--version`), one read, one search and one directory listing. The committed GIF was rendered from the current tape on 2026-12-03 with a `make build VERSION=v1.1.3` binary; at the tape's playback speed it runs 12.64 seconds.

## Render it again

```bash
docs/demo/render.sh
```

Run it from the repository root, with `vhs`, `ttyd` and `ffmpeg` installed and JetBrains Mono available to fontconfig. The script refuses to start when the font is missing — VHS falls back to a serif font with no error — builds the binary the tape runs (`make build`) and puts it first on `PATH`, then renders the tape. It rewrites `docs/demo/llm-filesystem.gif`.

Re-render whenever a command the tape shows changes. The tape builds its fixture in `/tmp/demo`.
