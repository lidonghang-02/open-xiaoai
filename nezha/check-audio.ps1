param(
    [Parameter(Mandatory)][string]$Serial,
    [string]$Adb='adb',
    [ipaddress]$Speaker,
    [switch]$Tone,
    [switch]$Meter,
    [switch]$Duplex
)
$ErrorActionPreference='Stop'
if ($Duplex -and ($Tone -or $Meter)) {throw 'Run -Duplex separately'}
$dir='/tmp/oh2p-audio-'+[guid]::NewGuid().ToString('N')
& $Adb -s $Serial shell "umask 077; mkdir $dir"
if ($LASTEXITCODE) {throw 'board unavailable'}
try {
    & $Adb -s $Serial push "$PSScriptRoot/dist/oh2p-audio-d1" "$dir/"
    if ($LASTEXITCODE) {throw 'upload failed'}
    $cmd="cd $dir && chmod 700 oh2p-audio-d1 && ./oh2p-audio-d1 -check"
    if ($Speaker) {
        if ($Speaker.AddressFamily -ne 'InterNetwork') {throw 'IPv4 required'}
        $cmd+=" && ./oh2p-audio-d1 -renderer $Speaker"
    }
    $cmd+=" && ./oh2p-audio-d1"
    if ($Tone) {$cmd+=' -tone'}
    if ($Meter) {$cmd+=' -meter'}
    if ($Duplex) {$cmd+=' -duplex'}
    $result = & $Adb -s $Serial shell "$cmd && echo USB_CHECK_COMPLETE"
    $result
    if ($LASTEXITCODE -or !($result -match '^USB_CHECK_COMPLETE\s*$')) {throw 'board audio check incomplete'}
} finally {
    & $Adb -s $Serial shell "rm -rf '$dir'"
}
