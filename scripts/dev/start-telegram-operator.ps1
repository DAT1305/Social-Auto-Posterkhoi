param(
    [string]$SessionPath = "E:\tools\autocontentuploadai\222990783_telethon_operator.session",
    [string]$ApiId = "",
    [string]$ApiHash = "",
    [string]$ApiKey = "local-telegram-ops-key",
    [string]$Port = "18100"
)

if ([string]::IsNullOrWhiteSpace($ApiId)) {
    $ApiId = $env:TG_API_ID
}
if ([string]::IsNullOrWhiteSpace($ApiHash)) {
    $ApiHash = $env:TG_API_HASH
}
if ([string]::IsNullOrWhiteSpace($ApiId) -or [string]::IsNullOrWhiteSpace($ApiHash)) {
    throw "TG_API_ID and TG_API_HASH are required. Pass them as params or set them in the environment."
}

$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$runtime = Join-Path $root ".runtime"
$log = Join-Path $runtime "telegram-operator.log"
$errLog = Join-Path $runtime "telegram-operator.err.log"

New-Item -ItemType Directory -Force -Path $runtime | Out-Null

Get-CimInstance Win32_Process |
    Where-Object { $_.CommandLine -like '*workers\\telegram_operator\\main.py*' } |
    ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }

$command = @"
`$env:TG_API_ID='$ApiId'
`$env:TG_API_HASH='$ApiHash'
`$env:TG_SESSION_PATH='$SessionPath'
`$env:TELEGRAM_OPS_API_KEY='$ApiKey'
`$env:TELEGRAM_OPS_PORT='$Port'
py '$root\workers\telegram_operator\main.py'
"@

$proc = Start-Process powershell -ArgumentList @(
    '-NoProfile',
    '-ExecutionPolicy', 'Bypass',
    '-Command', $command
) -WorkingDirectory $root -RedirectStandardOutput $log -RedirectStandardError $errLog -PassThru

Write-Output "telegram_operator_pid=$($proc.Id)"
Write-Output "telegram_operator_log=$log"
