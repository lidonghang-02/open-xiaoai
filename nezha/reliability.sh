#!/bin/sh
# Runs only from the isolated directory prepared by check-board.ps1.
set -eu
umask 077
export TMPDIR="$PWD"
ip=${2:-127.0.0.2}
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
  *播报测试*) ./test-client-d1 -lab-detach & echo STARTED >>played; sleep 6; echo LATE >>played ;;
  *暂时离线*) echo OFFLINE >>played ;;
  *) exit 1 ;;
esac
SH
chmod 700 lab-tts
: >lab-instruction.log
: >played
mkdir -m 700 nezha-chat
dd if=/dev/zero of="$chat" bs=1024 count=256 2>/dev/null
echo "$ip" >address
./chat-d1 -guard -bind @address &
server=$!
sleep 1
test -s "$chat.1"
test "$(wc -c <"$chat.1")" -le 262144
if ./chat-d1 -guard -bind "$ip"; then exit 1; fi
echo "PASS log rotation and single instance"
./test-client-d1 -guard -host @address -lab &
client=$!
expect "$speaker" LISTENING 1
answer 1
sample connected
if [ "${3:-0}" -gt 0 ]; then
    initial=$(cat nezha-chat/child.pid nezha-speaker/child.pid)
    i=0
    while [ "$i" -lt "$3" ]; do
        i=$((i+1))
        if [ "$((i%2))" = 1 ]; then
            send "问哪吒负载测试$i"
            expect "$chat" TTS_FAILED "$(((i+1)/2))"
        else
            answer "$((1+i/2))"
        fi
        if [ "$((i%25))" = 0 ]; then sample "$i"; fi
    done
    test "$(cat nezha-chat/child.pid nezha-speaker/child.pid)" = "$initial"
    test "$(count "$speaker" LISTENING)" = 1
    sample after_load
    echo "PASS $i alternating success and failure turns"
    echo RELIABILITY_PASS
    exit 0
fi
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
test -s detached.pid
send "停止"
expect "$chat" TTS_SUPERSEDED 1
test ! -e "/proc/$(cat detached.pid)"
echo "PASS detached player cleanup"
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
sleep 1
send "问哪吒，离线一"
send "问哪吒，离线二"
expect played OFFLINE 1 4
expect "$speaker" LISTENING 3 40
test "$(count played OFFLINE)" = 1
echo "PASS offline notice and rate limit"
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
test ! -e detached.late
sleep 3
./chat-d1 -health | grep 'peers=1 cert=VALID'
./test-client-d1 -health | grep 'peers=1 cert=VALID'
echo "PASS health"
echo 127.0.0.3 >address.new
mv address.new address
expect "$speaker" LISTENING 5 30
answer 5
echo "PASS address change"
pid=$(cat nezha-chat/child.pid)
kill -STOP "$pid"
expect "$chat" WATCHDOG 1 45
expect "$speaker" LISTENING 6 45
test "$(cat nezha-chat/child.pid)" != "$pid"
answer 6
echo "PASS watchdog recovery"
kill "$client" "$server"
wait "$client" || true
wait "$server" || true
client=
server=
./chat-d1 -renew
if ./chat-d1 -renew; then exit 1; fi
mv pair pair.old
mv pair.next pair
./chat-d1 -bind "$ip" &
server=$!
sleep 1
./test-client-d1 -host "$ip" -check
kill "$server"
wait "$server" || true
server=
echo "PASS renewed pair"
cp chat-d1 chat-d1.previous
export NEZHA_PREVIOUS_SHA256="$(sha256sum chat-d1.previous)"
mv pair/server.key pair/held.key
./chat-d1 -guard -bind "$ip" &
server=$!
expect "$chat" ROLLBACK 1 35
mv pair/held.key pair/server.key
sleep 7
test "$(readlink /proc/$(cat nezha-chat/child.pid)/exe)" = "$PWD/chat-d1.previous"
./test-client-d1 -host "$ip" -check
echo "PASS verified rollback"
echo RELIABILITY_PASS
