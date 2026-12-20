#!/bin/sh
# Open-XiaoAI speaker client autostart (invoked by patched /etc/rc.local).
sleep 5
cd /data/open-xiaoai || exit 1
mkdir -p /data/open-xiaoai/logs
(
    while true; do
        sleep 3600
        log=/data/open-xiaoai/logs/client.log
        if [ -f "$log" ] && [ "$(wc -c < "$log")" -gt 262144 ]; then
            cp -p "$log" "$log.1"
            : > "$log"
        fi
    done
) &
while true; do
    log=/data/open-xiaoai/logs/client.log
    if [ -f "$log" ] && [ "$(wc -c < "$log")" -gt 262144 ]; then
        cp -p "$log" "$log.1"
        : > "$log"
    fi
    ./oh2p-client -host 192.168.1.6 >> "$log" 2>&1
    sleep 5
done &
