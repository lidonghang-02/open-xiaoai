#!/bin/sh
cd /overlay/oh2p || exit 1
ip=$(ip -4 addr show br-lan | sed -n 's/.*inet \([0-9.]*\).*/\1/p' | head -n 1)
[ -n "$ip" ] || exit 1
log=/overlay/oh2p/chat.log
if [ -f "$log" ] && [ "$(wc -c < "$log")" -gt 1048576 ]; then
    mv -f "$log" "$log.1"
fi
exec ./chat-d1 -bind "$ip" -pico-config /overlay/oh2p/pico/bridge.json >> "$log" 2>&1
