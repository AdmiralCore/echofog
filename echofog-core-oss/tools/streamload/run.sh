#!/bin/bash
# STREAM-LOAD-1 stand. One command:  tools/streamload/run.sh <scenario|all|small|selfcheck> [--minutes N] [--repeat R]
# Runs in WSL Ubuntu as root (Docker Desktop on Windows is broken here). Heavy: the caller must hold
# locks/heavy.lock (research_notes/2026-11-v2-tasks, tools/lock.sh) with the word "стенд" in its line.
# Extra flags go to slrun.py: --resume --run-id <id> (continue after a cut), --psi-max, --busy-max (see README).
# Output: $SL_OUT (default /mnt/d/tmp/streamload/runs)/<run>/ with summary.json and summary.md.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
core="$(cd "$here/../.." && pwd)"
export SL_OUT="${SL_OUT:-/mnt/d/tmp/streamload/runs}"
export SL_TRACES="${SL_TRACES:-/mnt/d/tmp/streamload/traces}"
export SL_BIN="${SL_BIN:-/mnt/d/tmp/streamload/bin}"
export PATH=/opt/gosdk/go/bin:$PATH
LOCKS="${SL_LOCKS:-/mnt/c/projects/echofog-dev/research_notes/2026-11-v2-tasks/locks}"
if [ "${SL_NOLOCKCHECK:-0}" != 1 ]; then
  # process v4: one lock; its line must carry the word "стенд" (the others then keep quiet), see AGENTS.md section 0
  if ! grep -q "стенд" "$LOCKS/heavy.lock" 2>/dev/null; then
    echo "run.sh: $LOCKS/heavy.lock is not held with the word 'стенд' (tools/lock.sh take heavy \"<who> <task> стенд\")" >&2
    exit 2
  fi
fi
mkdir -p "$SL_BIN" "$SL_OUT"
if [ "${SL_NOBUILD:-0}" != 1 ]; then
  ( cd "$core" && GOWORK=off GOFLAGS="-mod=mod -buildvcs=false" CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
      go build -o "$SL_BIN/efv2" ./cmd/efv2 )
  cp "$here/Dockerfile" "$SL_BIN/Dockerfile"
  docker build -q -t efv2-streamload:latest "$SL_BIN" >/dev/null
fi
exec python3 "$here/slrun.py" "$@"
