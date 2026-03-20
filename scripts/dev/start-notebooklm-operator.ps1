param(
    [string]$Host = "127.0.0.1",
    [string]$Port = "18120",
    [string]$ApiKey = "local-notebooklm-ops-key",
    [string]$McpCommand = "npx",
    [string]$McpArgs = "-y notebooklm-mcp@latest"
)

$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
$worker = Join-Path $root "workers\notebooklm_operator"

Set-Location $worker
if (-not (Test-Path (Join-Path $worker "node_modules"))) {
    npm install
}

$env:NOTEBOOKLM_OPERATOR_HOST = $Host
$env:NOTEBOOKLM_OPERATOR_PORT = $Port
$env:NOTEBOOKLM_OPERATOR_API_KEY = $ApiKey
$env:NOTEBOOKLM_MCP_COMMAND = $McpCommand
$env:NOTEBOOKLM_MCP_ARGS = $McpArgs

node main.mjs
