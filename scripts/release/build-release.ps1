param(
  [string]$Version = "",
  [string]$OutputDir = ""
)

$ErrorActionPreference = "Stop"

$root = Split-Path -Parent (Split-Path -Parent $PSScriptRoot)
if (-not $Version) {
  try {
    $Version = (git -C $root rev-parse --short HEAD).Trim()
  } catch {
    $Version = (Get-Date -Format "yyyyMMddHHmmss")
  }
}

if (-not $OutputDir) {
  $OutputDir = Join-Path $root ".dist"
}

$releaseName = "social-auto-poster-ubuntu-amd64-$Version"
$releaseRoot = Join-Path $OutputDir $releaseName
$bundleRoot = Join-Path $releaseRoot "social-auto-poster"

if (Test-Path $releaseRoot) {
  Remove-Item -Recurse -Force $releaseRoot
}

New-Item -ItemType Directory -Force -Path $bundleRoot | Out-Null
New-Item -ItemType Directory -Force -Path (Join-Path $bundleRoot "bin") | Out-Null

$env:GOOS = "linux"
$env:GOARCH = "amd64"
go build -o (Join-Path $bundleRoot "bin/autocontentd") (Join-Path $root "cmd/autocontentd")
go build -o (Join-Path $bundleRoot "bin/weboperator") (Join-Path $root "cmd/weboperator")

$copyItems = @(
  ".env.example",
  ".gitignore",
  "AGENTS.md",
  "LICENSE",
  "README.md",
  "db",
  "deploy",
  "internal",
  "skills",
  "workers",
  "scripts/release"
)

foreach ($item in $copyItems) {
  Copy-Item -Recurse -Force (Join-Path $root $item) (Join-Path $bundleRoot $item)
}

Set-Location $releaseRoot
tar -czf "$releaseName.tar.gz" "social-auto-poster"

Write-Host "Release ready:"
Write-Host "  Folder: $bundleRoot"
Write-Host "  Archive: $(Join-Path $releaseRoot "$releaseName.tar.gz")"
