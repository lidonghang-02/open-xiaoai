#!/bin/sh
# Run maintenance hourly. PicoClaw keeps running; only memory/log files are handled.
log=/overlay/oh2p/maint.log
while true; do
    if [ -f "$log" ] && [ "$(wc -c < "$log")" -gt 262144 ]; then
        mv -f "$log" "$log.1"
    fi
    /bin/sh /overlay/oh2p/memory-maintain.sh >> "$log" 2>&1
    sleep 3600
done
