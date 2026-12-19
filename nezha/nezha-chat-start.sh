#!/bin/sh
# Installed on the board, not the removable card. Never create the mountpoint.
set -eu
umask 077
export TMPDIR=/tmp
ready() {
    awk '$2=="/mnt/nezha" && $3=="ext4" {ok=1} END {exit !ok}' /proc/mounts || return 1
    [ "$(date +%Y)" -ge 2026 ] || return 1
    addr=$(ip -4 addr show br-lan | awk '$1=="inet" {split($2,a,"/"); print a[1]; exit}')
    [ -n "$addr" ]
}
until ready; do sleep 10; done
cd /mnt/nezha/assistant
test -x ./chat-d1
test -s pair/server.key
test -s pair/server.pem
test -s pair/ca.pem
sha256sum -c /etc/nezha-chat.sha256
exec ./chat-d1 -guard -bind "$addr"
