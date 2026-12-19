#!/bin/sh
# Runs only from the isolated directory prepared by check-board.ps1.
set -eu
umask 077
export TMPDIR="$PWD"
test -f pair/ca.pem
chat=nezha-chat/service.log
speaker=nezha-speaker/service.log
server=
client=
cleanup() {
    if [ -n "$client" ]; then kill "$client" 2>/dev/null || true; fi
    if [ -n "$server" ]; then kill "$server" 2>/dev/null || true; fi
    wait || true
    tail -12 "$chat" "$speaker" 2>/dev/null || true
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP
count() { grep -c "^$2$" "$1" 2>/dev/null || true; }
expect() {
    n=0
    until [ "$(count "$1" "$2")" = "$3" ]; do
        n=$((n+1))
        if [ "$n" -ge "${4:-20}" ]; then echo "FAIL expected $2 x$3"; exit 1; fi
        sleep 1
    done
}
sample() {
    echo "SAMPLE $1 $(date +%s)"
    for role in chat speaker; do
        pid=$(cat "nezha-$role/child.pid")
        echo "$role pid=$pid fd=$(ls /proc/$pid/fd | wc -l)"
        grep -E '^(VmRSS|VmHWM|Threads):' "/proc/$pid/status"
    done
}
send() {
    echo "{\"header\":{\"namespace\":\"SpeechRecognizer\",\"name\":\"RecognizeResult\"},\"payload\":{\"is_final\":true,\"results\":[{\"text\":\"$1\"}]}}" >>lab-instruction.log
}
answer() {
    send "问哪吒连接测试"
    expect "$chat" TTS_OK "$1"
    expect played OK "$1"
}
cat >lab-tts <<'SH'
#!/bin/sh
case "$1" in
  *连接测试*|*语音测试成功*) echo OK >>played ;;
  *播报测试*) echo STARTED >>played; sleep 6; echo LATE >>played ;;
  *) exit 1 ;;
esac
SH
chmod 700 lab-tts
: >lab-instruction.log
: >played
mkdir -m 700 nezha-chat
dd if=/dev/zero of="$chat" bs=1024 count=256 2>/dev/null
./chat-d1 -guard -bind 127.0.0.1 &
server=$!
sleep 1
test -s "$chat.1"
test "$(wc -c <"$chat.1")" -le 262144
if ./chat-d1 -guard -bind 127.0.0.1; then exit 1; fi
echo "PASS log rotation and single instance"
./test-client-d1 -guard -host 127.0.0.1 -lab &
client=$!
expect "$speaker" LISTENING 1
answer 1
sample connected
if [ "${1:-0}" -gt 0 ]; then
    # Leave the same connection untouched for the entire idle interval.
    initial=$(cat nezha-chat/child.pid nezha-speaker/child.pid)
    mins=0
    while [ "$mins" -lt "$1" ]; do
        sleep 60
        mins=$((mins+1))
        sample "$mins"
        test "$(cat nezha-chat/child.pid nezha-speaker/child.pid)" = "$initial"
        test "$(count "$speaker" LISTENING)" = 1
    done
    answer 2
    sample after_answer
    echo "PASS idle $mins minutes without reconnect"
    echo RELIABILITY_PASS
    exit 0
fi
send "问哪吒播报测试"
expect played STARTED 1
send "停止"
expect "$chat" TTS_SUPERSEDED 1
send "问哪吒异常测试"
expect "$chat" TTS_FAILED 1
echo "PASS interrupt and helper failure"

# No changes to Ethernet, Wi-Fi, ADB or system firewall. Simulate a silent peer.
pid=$(cat nezha-chat/child.pid)
kill -STOP "$pid"
sleep 28
kill -CONT "$pid"
grep -q DISCONNECTED "$speaker"
expect "$speaker" LISTENING 2 35
test "$(count played LATE)" = 0
answer 2
echo "PASS stalled peer and first answer"

kill -KILL "$pid"
expect "$speaker" LISTENING 3 40
test "$(cat nezha-chat/child.pid)" != "$pid"
answer 3
echo "PASS server crash recovery"
pid=$(cat nezha-speaker/child.pid)
kill -KILL "$pid"
expect "$speaker" LISTENING 4
test "$(cat nezha-speaker/child.pid)" != "$pid"
answer 4
echo "PASS client crash recovery"
sample recovered
echo RELIABILITY_PASS
