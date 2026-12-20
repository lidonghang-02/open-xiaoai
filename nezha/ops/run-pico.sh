#!/bin/sh
cd /overlay/oh2p/pico || exit 1
export HOME=/overlay/oh2p/pico/home
export PICOCLAW_HOME=/overlay/oh2p/pico/home
export SSL_CERT_FILE=/overlay/oh2p/pico/ca.pem
log=/overlay/oh2p/pico/pico.log
if [ -f "$log" ] && [ "$(wc -c < "$log")" -gt 1048576 ]; then
    mv -f "$log" "$log.1"
fi
exec ./pico-d1 gateway >> "$log" 2>&1
