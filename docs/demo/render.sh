#!/usr/bin/env bash
# Render docs/demo/llm-filesystem.gif from docs/demo/llm-filesystem.tape.
#
# Why this exists: VHS falls back to a serif font and still exits 0 when
# JetBrains Mono is not installed, so a render can "succeed" with the wrong
# font. The tape sets `Set FontFamily "JetBrains Mono"`; this script checks
# that font is actually installed before a render is spent on it.
set -euo pipefail

FONT="JetBrains Mono"
TAPE="docs/demo/llm-filesystem.tape"

# The tape path and the build output are relative to the repository root.
cd "$(dirname "$0")/../.."

if [ ! -f "$TAPE" ]; then
  echo "error: $TAPE not found; run this script from its place in the repo" >&2
  exit 1
fi

for tool in vhs ttyd ffmpeg; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "error: '$tool' is not on PATH; vhs needs vhs, ttyd and ffmpeg. Install them and re-run." >&2
    exit 1
  fi
done

if ! command -v fc-list >/dev/null 2>&1; then
  echo "error: 'fc-list' (fontconfig) is not on PATH; cannot check that '$FONT' is installed" >&2
  exit 1
fi

if ! fc-list | grep -q "JetBrains Mono"; then
  echo "error: '$FONT' is not installed. VHS would silently fall back to a serif font and still succeed. Install it first (for example 'apt install fonts-jetbrains-mono', or from https://www.jetbrains.com/lp/mono/) and re-run." >&2
  exit 1
fi

echo "Building the binary the tape runs..."
make build

# The tape types 'llm-filesystem ...', so put the binary just built at the
# front of PATH and the render uses it, not whatever is installed here.
PATH="$PWD/build:$PATH" vhs "$TAPE"
