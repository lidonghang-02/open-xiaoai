#!/bin/sh
# Restore MEMORY.md, memory notes and cron jobs from a daily backup directory.
set -eu
WS=${MAINT_WORKSPACE:-/overlay/oh2p/pico/home/workspace}
BK=${MAINT_BACKUP:-/overlay/oh2p/backup/memory}
if [ "${1:-}" = "" ]; then
    echo "usage: $0 <backup-day-directory>"
    echo "available:"
    ls -1dt "$BK/daily/"* 2>/dev/null || true
    exit 2
fi
SRC=$1
[ -d "$SRC" ] || { echo "missing backup directory: $SRC"; exit 1; }
[ "$(basename "$SRC")" != "." ] && [ "$(basename "$SRC")" != ".." ] || exit 1
if [ ! -f "$SRC/memory/MEMORY.md" ]; then
    echo "backup has no memory/MEMORY.md: $SRC"
    exit 1
fi
# Keep a pre-restore copy before replacing the live files.
mkdir -p "$BK/pre-restore"
stamp=$(date +%Y%m%d-%H%M%S)
if [ -d "$WS/memory" ]; then
    cp -a "$WS/memory" "$BK/pre-restore/memory-$stamp"
fi
rm -rf "$WS/memory"
cp -a "$SRC/memory" "$WS/memory"
chmod 600 "$WS/memory/MEMORY.md" 2>/dev/null || true
if [ -f "$SRC/cron/jobs.json" ]; then
    mkdir -p "$WS/cron"
    cp -p "$SRC/cron/jobs.json" "$WS/cron/jobs.json"
fi
for f in AGENT.md SOUL.md USER.md; do
    [ -f "$SRC/$f" ] && cp -p "$SRC/$f" "$WS/$f"
done
echo "restored memory from $SRC"
wc -c "$WS/memory/MEMORY.md"
