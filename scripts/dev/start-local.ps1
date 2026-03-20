param(
    [Parameter(Mandatory = $true)]
    [string]$TelegramBotToken,
    [string]$AgentBaseUrl = "",
    [string]$AgentApiKey = "",
    [string]$AgentModel = "mock-model",
    [string]$AppPort = "8080",
    [string]$TelegramOpsBaseUrl = "",
    [string]$TelegramOpsApiKey = "",
    [string]$WebOperatorBaseUrl = "",
    [string]$WebOperatorApiKey = "",
    [string]$NotebookLMOperatorBaseUrl = "",
    [string]$NotebookLMOperatorApiKey = ""
)

$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$runtime = Join-Path $root ".runtime"
$pgData = Join-Path $runtime "pgdata"
$pgLog = Join-Path $runtime "postgres.log"
$appLog = Join-Path $runtime "app.log"
$appErrLog = Join-Path $runtime "app.err.log"
$agentLog = Join-Path $runtime "mock-agent.log"
$agentErrLog = Join-Path $runtime "mock-agent.err.log"
$webLog = Join-Path $runtime "web-operator.log"
$webErrLog = Join-Path $runtime "web-operator.err.log"
$notebookLMLog = Join-Path $runtime "notebooklm-operator.log"
$notebookLMErrLog = Join-Path $runtime "notebooklm-operator.err.log"
$pidFile = Join-Path $runtime "pids.json"

New-Item -ItemType Directory -Force -Path $runtime | Out-Null

if (Test-Path $pidFile) {
    $existing = Get-Content $pidFile | ConvertFrom-Json
    foreach ($procId in @($existing.app_pid, $existing.mock_agent_pid, $existing.web_operator_pid, $existing.notebooklm_operator_pid)) {
        if ($procId) {
            Stop-Process -Id $procId -Force -ErrorAction SilentlyContinue
        }
    }
}

Get-CimInstance Win32_Process |
    Where-Object { $_.ExecutablePath -eq (Join-Path $runtime 'autocontentd.exe') } |
    ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }

Get-CimInstance Win32_Process |
    Where-Object { $_.ExecutablePath -eq (Join-Path $runtime 'weboperator.exe') } |
    ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }

if (-not (Test-Path (Join-Path $pgData "PG_VERSION"))) {
    & 'H:\postsql\bin\initdb.exe' -D $pgData -U postgres -A trust --encoding=UTF8 --locale=C | Out-Null
}

$pgReady = Get-NetTCPConnection -LocalPort 55432 -ErrorAction SilentlyContinue
if (-not $pgReady) {
    & 'H:\postsql\bin\pg_ctl.exe' -D $pgData -l $pgLog -o ' -p 55432' start | Out-Null
    Start-Sleep -Seconds 2
}

& 'H:\postsql\bin\psql.exe' -h 127.0.0.1 -p 55432 -U postgres -d postgres -f (Join-Path $root 'db\schema.sql') | Out-Null
& go build -o (Join-Path $runtime 'autocontentd.exe') ./cmd/autocontentd
& go build -o (Join-Path $runtime 'weboperator.exe') ./cmd/weboperator

$mock = $null
$webOperator = $null
$notebookLMOperator = $null
if ([string]::IsNullOrWhiteSpace($AgentBaseUrl)) {
    $AgentBaseUrl = 'http://127.0.0.1:18080/v1'
    $AgentApiKey = 'mock-key'
    $mock = Start-Process powershell -ArgumentList @(
        '-NoProfile',
        '-ExecutionPolicy', 'Bypass',
        '-File', (Join-Path $root 'scripts\dev\mock-agent.ps1')
    ) -WorkingDirectory $root -RedirectStandardOutput $agentLog -RedirectStandardError $agentErrLog -PassThru
}

if ([string]::IsNullOrWhiteSpace($WebOperatorBaseUrl)) {
    $WebOperatorBaseUrl = 'http://127.0.0.1:18110'
}
if (-not [string]::IsNullOrWhiteSpace($WebOperatorBaseUrl) -and $WebOperatorBaseUrl -eq 'http://127.0.0.1:18110') {
    if ([string]::IsNullOrWhiteSpace($WebOperatorApiKey)) {
        $WebOperatorApiKey = 'local-web-ops-key'
    }
    $webCommand = @"
`$env:WEB_OPERATOR_ADDR='127.0.0.1:18110'
`$env:WEB_OPERATOR_API_KEY='$WebOperatorApiKey'
& '$runtime\weboperator.exe'
"@
    $webOperator = Start-Process powershell -ArgumentList @(
        '-NoProfile',
        '-ExecutionPolicy', 'Bypass',
        '-Command', $webCommand
    ) -WorkingDirectory $root -RedirectStandardOutput $webLog -RedirectStandardError $webErrLog -PassThru
}

if ([string]::IsNullOrWhiteSpace($NotebookLMOperatorBaseUrl)) {
    $NotebookLMOperatorBaseUrl = 'http://127.0.0.1:18120'
}
if (-not [string]::IsNullOrWhiteSpace($NotebookLMOperatorBaseUrl) -and $NotebookLMOperatorBaseUrl -eq 'http://127.0.0.1:18120') {
    if ([string]::IsNullOrWhiteSpace($NotebookLMOperatorApiKey)) {
        $NotebookLMOperatorApiKey = 'local-notebooklm-ops-key'
    }
    $notebookCommand = @"
`$env:NOTEBOOKLM_OPERATOR_HOST='127.0.0.1'
`$env:NOTEBOOKLM_OPERATOR_PORT='18120'
`$env:NOTEBOOKLM_OPERATOR_API_KEY='$NotebookLMOperatorApiKey'
Set-Location '$root\\workers\\notebooklm_operator'
if (-not (Test-Path (Join-Path '$root\\workers\\notebooklm_operator' 'node_modules'))) { npm install | Out-Null }
node main.mjs
"@
    $notebookLMOperator = Start-Process powershell -ArgumentList @(
        '-NoProfile',
        '-ExecutionPolicy', 'Bypass',
        '-Command', $notebookCommand
    ) -WorkingDirectory $root -RedirectStandardOutput $notebookLMLog -RedirectStandardError $notebookLMErrLog -PassThru
}

$command = @"
`$env:DATABASE_URL='postgres://postgres@127.0.0.1:55432/postgres?sslmode=disable'
`$env:WORKSPACE_DEFAULT_NAME='default'
`$env:WORKSPACE_DEFAULT_TIMEZONE='Asia/Ho_Chi_Minh'
`$env:TELEGRAM_BOT_TOKEN='$TelegramBotToken'
`$env:AGENT_BASE_URL='$AgentBaseUrl'
`$env:AGENT_API_KEY='$AgentApiKey'
`$env:AGENT_MODEL='$AgentModel'
`$env:APP_PORT='$AppPort'
`$env:TELEGRAM_OPS_BASE_URL='$TelegramOpsBaseUrl'
`$env:TELEGRAM_OPS_API_KEY='$TelegramOpsApiKey'
`$env:WEB_OPERATOR_BASE_URL='$WebOperatorBaseUrl'
`$env:WEB_OPERATOR_API_KEY='$WebOperatorApiKey'
`$env:NOTEBOOKLM_OPERATOR_BASE_URL='$NotebookLMOperatorBaseUrl'
`$env:NOTEBOOKLM_OPERATOR_API_KEY='$NotebookLMOperatorApiKey'
& '$runtime\autocontentd.exe'
"@

$app = Start-Process powershell -ArgumentList @(
    '-NoProfile',
    '-ExecutionPolicy', 'Bypass',
    '-Command', $command
) -WorkingDirectory $root -RedirectStandardOutput $appLog -RedirectStandardError $appErrLog -PassThru

@{
    mock_agent_pid = if ($mock) { $mock.Id } else { $null }
    web_operator_pid = if ($webOperator) { $webOperator.Id } else { $null }
    notebooklm_operator_pid = if ($notebookLMOperator) { $notebookLMOperator.Id } else { $null }
    app_pid        = $app.Id
    started_at     = (Get-Date).ToString("o")
} | ConvertTo-Json | Set-Content -Path $pidFile

Write-Output "mock_agent_pid=$(if ($mock) { $mock.Id } else { '' })"
Write-Output "web_operator_pid=$(if ($webOperator) { $webOperator.Id } else { '' })"
Write-Output "notebooklm_operator_pid=$(if ($notebookLMOperator) { $notebookLMOperator.Id } else { '' })"
Write-Output "app_pid=$($app.Id)"
Write-Output "app_log=$appLog"
