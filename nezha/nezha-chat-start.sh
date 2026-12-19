#!/bin/sh
# Installed on the board, not the removable card. Never create the mountpoint.
set -eu
umask 077
export TMPDIR=/tmp
ready() {
    awk '$2=="/mnt/nezha" && $3=="ext4" {ok=1} END {exit !ok}' /proc/mounts || return 1
    addr=$(ip -4 addr show br-lan | awk '$1=="inet" {split($2,a,"/"); print a[1]; exit}')
    [ -n "$addr" ]
}
until ready; do sleep 10; done
cd /mnt/nezha/assistant
test -s pair/server.key
test -s pair/server.pem
test -s pair/ca.pem
if [ -r /etc/nezha-chat.previous.sha256 ]; then
    export NEZHA_PREVIOUS_SHA256="$(cat /etc/nezha-chat.previous.sha256)"
fi
if [ -x ./chat-d1 ] && sha256sum -c /etc/nezha-chat.sha256; then
    exec ./chat-d1 -guard -bind auto
fi
sha256sum -c /etc/nezha-chat.previous.sha256
unset NEZHA_PREVIOUS_SHA256
exec ./chat-d1.previous -guard -bind auto
