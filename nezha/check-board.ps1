param(
    [Parameter(Mandatory)][string]$Serial,
    [string]$Adb = 'adb',
    [switch]$Reliability,
    [switch]$CrashLoop,
    [ValidateRange(0,10000)][int]$Turns = 0,
    [ValidateRange(2,254)][int]$Loopback = 2,
    [ValidateRange(0,10080)][int]$IdleMinutes = 0
)
$ErrorActionPreference = 'Stop'
if ($Turns -and $IdleMinutes) {throw 'Run idle and load tests separately'}
if ($Reliability -and $Loopback -eq 3) {throw 'Loopback 3 is reserved for address migration'}
$dir = '/tmp/oh2p-' + [guid]::NewGuid().ToString('N')
& $adb -s $serial shell "umask 077; mkdir $dir"
if ($LASTEXITCODE) { throw 'board unavailable' }
try {
    & $adb -s $serial push -Z "$PSScriptRoot/dist/chat-d1" "$PSScriptRoot/dist/test-client-d1" "$dir/"
    if ($LASTEXITCODE) { throw 'upload failed' }
    & $adb -s $serial push -Z "$PSScriptRoot/nezha-chat-start.sh" "$dir/start.sh"
    if ($LASTEXITCODE) {throw 'launcher upload failed'}
    & $Adb -s $Serial push -Z "$PSScriptRoot/../docs/shells/tts_play.sh" "$dir/stock.txt"
    if ($LASTEXITCODE) {throw 'TTS fixture upload failed'}
    $script = @'
set -e
umask 077
cd WORKDIR
chmod 700 chat-d1 test-client-d1
uname -m
date
sha256sum chat-d1 test-client-d1
./chat-d1 -pair
./test-client-d1 -lab-recovery
tr -d '\r' <stock.txt >tts_play.sh
cat >ubus <<'STUB'
#!/bin/sh
test "$1 $2 $3" = 'call mibrain text_to_speech' || exit 1
printf '%s' "$4" >payload
: >fixture.wav
printf '%s\n' '{"info":"{\"path\":\"fixture.wav\"}"}'
STUB
cat >miplayer <<'STUB'
#!/bin/sh
test "$1 $2" = '-f fixture.wav' || exit 2
if test -e fail; then echo failed >played; exit 7; fi
echo ok >played
STUB
chmod 700 ubus miplayer tts_play.sh
PATH="$PWD:$PATH" ./test-client-d1 -lab-stock-tts
cat >events.jsonl <<'EVENTS'
{"header":{"namespace":"SpeechRecognizer","name":"RecognizeResult"},"payload":{"is_final":true,"results":[{"text":"打开灯"}]}}
{"header":{"namespace":"SpeechRecognizer","name":"RecognizeResult"},"payload":{"isFinal":true,"results":[{"text":"问哪吒连接测试"}]}}
{"header":{"namespace":"SpeechRecognizer","name":"RecognizeResult"},"payload":{"is_final":false,"isFinal":true,"results":[{"text":"问哪吒中间结果"}]}}
{"header":{"namespace":"SpeechRecognizer","name":"RecognizeResult"},"payload":{"isFinal":"true","results":[{"text":"问哪吒错误类型"}]}}
{"header":{"namespace":"SpeechRecognizer","name":"RecognizeResult"},"payload":{"results":[{"text":"问哪吒未结束"}]}}
{"header":{"namespace":"Other","name":"RecognizeResult"},"payload":{"is_final":true,"results":[{"text":"问哪吒错误事件"}]}}
EVENTS
test "$(./test-client-d1 -native-sample < events.jsonl)" = "lines=6 final=2 routed=1"
echo '{"tts_helper":"/bin/sh"}' >native.json
if ./test-client-d1 -native-check; then exit 1; fi
echo '{"instruction_log":"WORKDIR/instruction.log"}' >native.json
echo '{}' >instruction.log
./test-client-d1 -native-check >probe.log 2>&1 &
observer=$!
sleep 1
cat events.jsonl >>instruction.log
wait "$observer" || true
grep '^lines=6 final=2 routed=1$' probe.log
if grep -q 'tts_executable=false' probe.log; then grep -q 'TTS helper unavailable' probe.log; fi
rm native.json events.jsonl instruction.log probe.log
echo 'PASS native ASR variants, routing, observer and helper restrictions'
sh -n start.sh
# Only replace mount/network inputs and final exec in this isolated fixture.
sed -e 's|/proc/mounts|mounts|' -e 's|cd /mnt/nezha/assistant|cd .|' -e 's|/etc/nezha-chat|./nezha-chat|g' -e 's|exec ./chat-d1|echo RUN chat-d1|' start.sh > fixture.sh
echo 'card /mnt/nezha ext4 rw 0 0' >mounts
sha256sum chat-d1 >nezha-chat.sha256
sh fixture.sh | grep '^RUN chat-d1 -guard -bind auto$'
ln chat-d1 chat-d1.previous
sha256sum chat-d1.previous >nezha-chat.previous.sha256
echo bad >nezha-chat.sha256
sh fixture.sh 2>&1 | grep '^RUN chat-d1.previous -guard -bind auto$'
echo bad >nezha-chat.previous.sha256
if sh fixture.sh 2>&1 | grep -q '^RUN'; then exit 1; fi
rm chat-d1.previous
echo 'PASS startup selection and invalid manifest rejection'
mkdir other
(cd other && ../chat-d1 -pair)
cp pair/ca.pem other/pair/ca.pem
./chat-d1 -bind 127.0.0.1 >status 2>&1 &
pid=$!
trap 'kill "$pid" 2>/dev/null || true; cat status' EXIT
sleep 1
kill -0 "$pid"
if (cd other && ../test-client-d1 -host 127.0.0.1 -check); then exit 1; fi
echo 'unpaired client rejected'
./test-client-d1 -host 127.0.0.1 -check
./test-client-d1 -host 127.0.0.1 -check
sleep 1
test "$(grep -c '^TTS_OK$' status)" = 6
test "$(grep -c '^TTS_FAILED$' status)" = 2
test "$(grep -c '^STOP_FAILED$' status)" = 2
test "$(grep -c '^TTS_SUPERSEDED$' status)" = 2
echo BOARD_PASS
'@
    $result = & $adb -s $serial shell ($script.Replace('WORKDIR',$dir).Replace('127.0.0.1',"127.0.0.$Loopback").Replace("`r",''))
    $result | Tee-Object "$PSScriptRoot/board.log"
    if ($LASTEXITCODE -or !($result -match '^BOARD_PASS\s*$')) {throw 'board check incomplete'}
    if ($CrashLoop) {
        $crash = @'
set -eu
cd WORKDIR
export TMPDIR="$PWD"
umask 077
mv pair/server.key pair/held.key
cp chat-d1 chat-d1.previous
export NEZHA_PREVIOUS_SHA256='invalid  chat-d1.previous'
./chat-d1 -guard -bind LOOPBACK &
pid=$!
trap 'kill "$pid" 2>/dev/null || true; wait "$pid" || true' EXIT
for delay in 5s 15s 1m0s 5m0s; do
    n=0
    until grep -q "^RESTART $delay$" nezha-chat/service.log 2>/dev/null; do
        n=$((n+1)); test "$n" -lt 80
        sleep 1
    done
    echo "PASS backoff $delay"
done
if grep -q ROLLBACK nezha-chat/service.log; then exit 1; fi
mv pair/held.key pair/server.key
n=0
until [ -s nezha-chat/beat ]; do
    n=$((n+1)); test "$n" -lt 320
    sleep 1
done
./test-client-d1 -host LOOPBACK -check
echo CRASH_LOOP_PASS
'@
        $result = & $adb -s $serial shell ($crash.Replace('WORKDIR',$dir).Replace('LOOPBACK',"127.0.0.$Loopback").Replace("`r",''))
        $result | Tee-Object "$PSScriptRoot/crash-loop.log"
        if ($LASTEXITCODE -or !($result -match '^CRASH_LOOP_PASS\s*$')) {throw 'crash loop check incomplete'}
    }
    if ($Reliability -or $IdleMinutes -or $Turns) {
        & $adb -s $serial push -Z "$PSScriptRoot/reliability.sh" "$dir/reliability.sh"
        if ($LASTEXITCODE) {throw 'test fixture upload failed'}
        $result = & $adb -s $serial shell "cd $dir && sh reliability.sh $IdleMinutes 127.0.0.$Loopback $Turns"
        $label = if ($Turns) {"turns-$Turns"} else {$IdleMinutes}
        $result | Tee-Object "$PSScriptRoot/reliability-$label.log"
        if ($LASTEXITCODE -or !($result -match '^RELIABILITY_PASS\s*$')) {throw 'reliability check incomplete'}
    }
} finally {
    & $adb -s $serial shell "rm -rf '$dir'"
}
