#!/usr/bin/env bash
# Builds the window with wails; arguments go to "wails build" (for example -o EchoFog-test.exe).
# ENTRY_LIST and ENTRY_LIST_KEY put a signed entry list into it: ../echofog-core-oss/scripts/entry-list.sh.
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
source "$here/../echofog-core-oss/scripts/entry-list.sh"
cd "$here"
if [ -n "$ENTRY_LDFLAGS" ]; then
  exec wails build -clean -trimpath -ldflags "$ENTRY_LDFLAGS" "$@"
fi
exec wails build -clean -trimpath "$@"
