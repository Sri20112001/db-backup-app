<#
.SYNOPSIS
Opens VS Code and runs the VaultGuard API server, web client, and backup agent
as split panes in one Windows Terminal tab.
Wrapper around scripts/dev-terminals.ps1, which documents the options:
-NoAgent, -NoVSCode, -DatabaseUrl.
#>
& (Join-Path $PSScriptRoot 'scripts\dev-terminals.ps1') @args
exit $LASTEXITCODE
