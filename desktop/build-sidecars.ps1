$ErrorActionPreference = "Stop"

$Root = Split-Path -Parent $PSScriptRoot
$BinDir = Join-Path $PSScriptRoot "src-tauri\binaries"
New-Item -ItemType Directory -Force -Path $BinDir | Out-Null

$HostLine = (& rustc -vV | Select-String "^host:").ToString()
$TargetTriple = ($HostLine -replace "^host:\s*", "").Trim()
$Ext = if ($TargetTriple -like "*windows*") { ".exe" } else { "" }

if ($TargetTriple -like "x86_64-*") { $env:GOARCH = "amd64" }
elseif ($TargetTriple -like "aarch64-*") { $env:GOARCH = "arm64" }

Write-Host "Building Go sidecars for $TargetTriple (GOARCH=$env:GOARCH)..."

Push-Location (Join-Path $Root "server")
try {
    & go build -ldflags="-s -w" -o (Join-Path $BinDir "vaultguard-server-$TargetTriple$Ext") ./cmd/api
} finally {
    Pop-Location
}

Push-Location (Join-Path $Root "agent")
try {
    & go build -ldflags="-s -w" -o (Join-Path $BinDir "vaultguard-agent-$TargetTriple$Ext") ./cmd/agent
} finally {
    Pop-Location
}

Write-Host "Sidecars ready in $BinDir"
