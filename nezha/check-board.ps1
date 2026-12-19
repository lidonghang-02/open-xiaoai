param(
    [Parameter(Mandatory)][string]$Serial,
    [string]$Adb = 'adb',
    [switch]$Reliability,
    [ValidateRange(0,10080)][int]$IdleMinutes = 0
)
$ErrorActionPreference = 'Stop'
$dir = '/tmp/oh2p-' + [guid]::NewGuid().ToString('N')
& $adb -s $serial shell "umask 077; mkdir $dir"
if ($LASTEXITCODE) { throw 'board unavailable' }
try {
    & $adb -s $serial push -Z "$PSScriptRoot/dist/chat-d1" "$PSScriptRoot/dist/test-client-d1" "$dir/"
    if ($LASTEXITCODE) { throw 'upload failed' }
    $script = @'
set -e
umask 077
cd WORKDIR
chmod 700 chat-d1 test-client-d1
uname -m
date
sha256sum chat-d1 test-client-d1
./chat-d1 -pair
mkdir other
(cd other && ../chat-d1 -pair)
cp pair/ca.pem other/pair/ca.pem
./chat-d1 >status 2>&1 &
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
    $result = & $adb -s $serial shell ($script.Replace('WORKDIR',$dir).Replace("`r",''))
    $result | Tee-Object "$PSScriptRoot/board.log"
    if ($LASTEXITCODE -or !($result -match '^BOARD_PASS\s*$')) {throw 'board check incomplete'}
    if ($Reliability -or $IdleMinutes) {
        & $adb -s $serial push -Z "$PSScriptRoot/reliability.sh" "$dir/reliability.sh"
        if ($LASTEXITCODE) {throw 'test fixture upload failed'}
        $result = & $adb -s $serial shell "cd $dir && sh reliability.sh $IdleMinutes"
        $result | Tee-Object "$PSScriptRoot/reliability-$IdleMinutes.log"
        if ($LASTEXITCODE -or !($result -match '^RELIABILITY_PASS\s*$')) {throw 'reliability check incomplete'}
    }
} finally {
    & $adb -s $serial shell "rm -rf '$dir'"
}
