<#
.SYNOPSIS
Opens VS Code and runs the VaultGuard dev stack in Windows Terminal split panes.

.DESCRIPTION
  Server  http://localhost:7541              reads server\.env, needs PostgreSQL
  Client  http://localhost:7540/vaultguard/  Vite, proxies the API to the server
  Agent   starts once the server answers     reads agent\agent.env

The server and agent reload on change when "air" is installed, and use "go run"
otherwise. Without Windows Terminal, each app gets its own PowerShell window.

.PARAMETER NoAgent
Skip the backup agent, e.g. when it already runs as a Windows service.

.PARAMETER NoVSCode
Skip opening VS Code.

.PARAMETER DatabaseUrl
Use this database instead of DATABASE_URL from server\.env.
#>
[CmdletBinding()]
param(
    [switch]$NoAgent,
    [switch]$NoVSCode,
    [string]$DatabaseUrl
)

# Must stay compatible with Windows PowerShell 5.1 (dev.bat runs powershell.exe).
$ErrorActionPreference = 'Stop'

$Root = Split-Path -Parent $PSScriptRoot
$ServerDir = Join-Path $Root 'server'
$ClientDir = Join-Path $Root 'client'
$AgentDir = Join-Path $Root 'agent'

function Test-Tool([string]$Name) {
    [bool](Get-Command $Name -CommandType Application -ErrorAction SilentlyContinue)
}

foreach ($tool in 'go', 'npm.cmd') {
    if (-not (Test-Tool $tool)) {
        Write-Host "ERROR: $tool not found on PATH." -ForegroundColor Red
        exit 1
    }
}
if (-not (Test-Path (Join-Path $ServerDir '.env'))) {
    Write-Host 'ERROR: server\.env is missing. Copy server\.env.example to server\.env and fill it in.' -ForegroundColor Red
    exit 1
}
if (-not $NoAgent -and -not (Test-Path (Join-Path $AgentDir 'agent.env'))) {
    Write-Host 'WARNING: agent\agent.env is missing, so the agent uses its defaults. See agent\agent.env.example.' -ForegroundColor Yellow
}

$useAir = Test-Tool 'air'
$serverCommand = if ($useAir) { 'air' } else { 'go run ./cmd/api' }
$agentCommand = if ($useAir) { 'air' } else { 'go run ./cmd/agent' }

if ($DatabaseUrl) {
    # The process environment wins over server\.env.
    $serverCommand = "`$env:DATABASE_URL = '" + $DatabaseUrl.Replace("'", "''") + "'; " + $serverCommand
}

# npm.cmd, not npm: npm.ps1 can be blocked by the execution policy.
$clientCommand = 'npm.cmd run dev'
if (-not (Test-Path (Join-Path $ClientDir 'node_modules'))) {
    $clientCommand = 'npm.cmd install; if ($LASTEXITCODE -eq 0) { npm.cmd run dev }'
}

# A first-time agent registers once at startup and does not retry, so wait for
# the server (its first start also compiles). Start anyway after 3 minutes.
$agentCommand = @'
Write-Host 'Waiting for the server on port 7541...'
$deadline = (Get-Date).AddMinutes(3)
while ((Get-Date) -lt $deadline) {
    $tcp = New-Object Net.Sockets.TcpClient
    try { $tcp.Connect('localhost', 7541); break } catch { Start-Sleep -Seconds 1 } finally { $tcp.Dispose() }
}
'@ + "`n" + $agentCommand

$apps = @(
    @{ Title = 'VaultGuard Server'; Dir = $ServerDir; Command = $serverCommand; Pane = 'new-tab' }
    @{ Title = 'VaultGuard Client'; Dir = $ClientDir; Command = $clientCommand; Pane = 'split-pane -V' }
)
if (-not $NoAgent) {
    $apps += @{ Title = 'VaultGuard Agent'; Dir = $AgentDir; Command = $agentCommand; Pane = 'split-pane -H' }
}

# Base64 keeps quotes and semicolons away from wt, which splits on ";".
function Get-ShellArguments([string]$Command) {
    $encoded = [Convert]::ToBase64String([Text.Encoding]::Unicode.GetBytes($Command))
    "-NoLogo -NoExit -ExecutionPolicy Bypass -EncodedCommand $encoded"
}

if (-not $NoVSCode) {
    if (Test-Tool 'code.cmd') {
        & code.cmd --new-window $Root
    } else {
        Write-Host "WARNING: 'code' is not on PATH, skipping VS Code." -ForegroundColor Yellow
    }
}

if (Test-Tool 'wt.exe') {
    $panes = foreach ($app in $apps) {
        '{0} --title "{1}" --suppressApplicationTitle -d "{2}" powershell.exe {3}' -f `
            $app.Pane, $app.Title, $app.Dir, (Get-ShellArguments $app.Command)
    }
    Start-Process wt.exe -ArgumentList ('-w new ' + ($panes -join ' ; '))
} else {
    foreach ($app in $apps) {
        $command = "`$Host.UI.RawUI.WindowTitle = '$($app.Title)'; " + $app.Command
        Start-Process powershell.exe -WorkingDirectory $app.Dir -ArgumentList (Get-ShellArguments $command)
    }
}

Write-Host 'Server: http://localhost:7541/vaultguard/api/health'
Write-Host 'Client: http://localhost:7540/vaultguard/'
if (-not $NoAgent) { Write-Host 'Agent:  starts once the server answers' }
Write-Host 'Press Ctrl+C in a pane to stop that app.'
exit 0
