#!/bin/sh
# Periodic memory/session/log retention for the Open-XiaoAI voice assistant.
# Paths can be overridden with MAINT_WORKSPACE / MAINT_BACKUP for isolated tests.
set -u
WS=${MAINT_WORKSPACE:-/overlay/oh2p/pico/home/workspace}
BK=${MAINT_BACKUP:-/overlay/oh2p/backup/memory}
LOGDIR=${MAINT_LOGDIR:-/overlay/oh2p}
NOW=$(date +%Y%m%d-%H%M%S)
TODAY=$(date +%Y%m%d)
MEM="$WS/memory/MEMORY.md"
mkdir -p "$BK/daily" "$BK/sessions-archive" "$WS/memory/archive" || exit 1
chmod 700 "$BK" "$BK/daily" "$BK/sessions-archive" 2>/dev/null || true

# 1) Daily memory backup, retaining seven newest days.
if [ "$(cat "$BK/.last-daily" 2>/dev/null || true)" != "$TODAY" ]; then
    d="$BK/daily/$TODAY"
    mkdir -p "$d"
    [ -d "$WS/memory" ] && cp -a "$WS/memory" "$d/"
    for f in AGENT.md SOUL.md USER.md; do
        [ -f "$WS/$f" ] && cp -p "$WS/$f" "$d/"
    done
    [ -f "$WS/cron/jobs.json" ] && mkdir -p "$d/cron" && cp -p "$WS/cron/jobs.json" "$d/cron/"
    chmod -R go-rwx "$d" 2>/dev/null || true
    printf '%s\n' "$TODAY" > "$BK/.last-daily"
    # keep the newest seven daily backup directories
    n=0
    for old in $(ls -1d "$BK/daily/"* 2>/dev/null | sort -r); do
        n=$((n + 1))
        if [ "$n" -gt 7 ]; then rm -rf "$old"; fi
    done
fi

# 2) Enforce MEMORY.md size (4KB-8KB target): archive full copy, keep recent tail.
if [ -f "$MEM" ]; then
    size=$(wc -c < "$MEM" | tr -d ' ')
    if [ "$size" -gt 8192 ]; then
        cp -p "$MEM" "$BK/pre-change-MEMORY-$NOW.md"
        arch="$WS/memory/archive/MEMORY-$NOW.md"
        cp -p "$MEM" "$arch"
        tmp="$WS/memory/.MEMORY.tmp.$$"
        {
            printf '# 长期记忆（精简版 %s）\n\n' "$(date +%Y-%m-%d)"
            printf '> 较早的完整内容已归档到 memory/archive/%s。\n\n' "$(basename "$arch")"
            tail -c 4096 "$MEM" | sed '1d'
        } > "$tmp"
        chmod 600 "$tmp"
        mv -f "$tmp" "$MEM"
        printf '%s MEMORY_MD_COMPACTED old=%s new=%s archive=%s\n' "$NOW" "$size" "$(wc -c < "$MEM")" "$arch"
    fi
    chmod 600 "$MEM" 2>/dev/null || true
    # Exact duplicate content lines are removed while preserving headers and
    # order; semantic merging still requires model/manual review.
    tmp="$WS/memory/.MEMORY.dedupe.$$"
    awk '/^[[:space:]]*#/ {print; next} NF && !seen[$0]++ {print} !NF {print}' "$MEM" > "$tmp"
    if ! cmp -s "$MEM" "$tmp"; then
        cp -p "$MEM" "$BK/pre-change-MEMORY-dedupe-$NOW.md"
        chmod 600 "$tmp"
        mv -f "$tmp" "$MEM"
        printf '%s MEMORY_DEDUPED exact_duplicate_lines_removed\n' "$NOW"
    else
        rm -f "$tmp"
    fi
fi

# 3) Archive daily notes older than 60 days (within the 30-90 day rule).
find "$WS/memory" -mindepth 2 -maxdepth 2 -type f -name '20*.md' 2>/dev/null | while IFS= read -r f; do
    [ -n "$(find "$f" -mtime +60 2>/dev/null)" ] || continue
    rel=${f#"$WS/memory/"}
    dest="$WS/memory/archive/daily/$(dirname "$rel")"
    mkdir -p "$dest"
    mv -f "$f" "$dest/"
    printf '%s DAILY_ARCHIVED %s\n' "$NOW" "$rel"
done

# 4) Archive non-active sessions older than 30 days; cap at 200 sessions.
SESS="$WS/sessions"
if [ -d "$SESS" ]; then
    dest="$BK/sessions-archive/$NOW"
    for f in "$SESS"/*.jsonl; do
        [ -f "$f" ] || continue
        base=${f%.jsonl}
        meta="$base.meta.json"
        if grep -q 'nezha-main' "$meta" 2>/dev/null; then continue; fi
        if [ -n "$(find "$f" -mtime +30 2>/dev/null)" ]; then
            mkdir -p "$dest"
            mv -f "$base.jsonl" "$dest/" 2>/dev/null || true
            [ -f "$meta" ] && mv -f "$meta" "$dest/" 2>/dev/null || true
            printf '%s SESSION_ARCHIVED %s\n' "$NOW" "$(basename "$f")"
        fi
    done
    count=0
    for f in $(ls -1tr "$SESS"/*.jsonl 2>/dev/null); do
        [ -f "$f" ] || continue
        base=${f%.jsonl}
        meta="$base.meta.json"
        if grep -q 'nezha-main' "$meta" 2>/dev/null; then continue; fi
        count=$((count + 1))
        if [ "$count" -gt 200 ]; then
            mkdir -p "$dest"
            mv -f "$base.jsonl" "$dest/" 2>/dev/null || true
            [ -f "$meta" ] && mv -f "$meta" "$dest/" 2>/dev/null || true
            printf '%s SESSION_COUNT_CLEANED %s\n' "$NOW" "$(basename "$f")"
        fi
    done
fi

# 5) Copy-truncate active logs larger than 1 MiB; the running process keeps
# appending to the same inode safely with O_APPEND.
for log in "$LOGDIR/chat.log" "$LOGDIR/pico/pico.log"; do
    [ -f "$log" ] || continue
    size=$(wc -c < "$log" | tr -d ' ')
    if [ "$size" -gt 1048576 ]; then
        cp -p "$log" "$log.1"
        : > "$log"
        printf '%s LOG_ROTATED %s %s\n' "$NOW" "$(basename "$log")" "$size"
    fi
done
printf '%s MAINT_OK\n' "$NOW"
