<#
.SYNOPSIS
    Launch an isolated Chrome instance for chrome-search-mcp on Windows.
.DESCRIPTION
    Uses a dedicated --user-data-dir so cookies, logins, and sessions never mix
    with your regular Chrome profile.
.EXAMPLE
    .\scripts\launch-chrome-windows.ps1
    .\scripts\launch-chrome-windows.ps1 -Headless
    .\scripts\launch-chrome-windows.ps1 -ProfileDir "D:\chrome-mcp-profile"
#>
param(
    [string]$ProfileDir = $(if ($env:CHROME_MCP_PROFILE_DIR) { $env:CHROME_MCP_PROFILE_DIR } else { Join-Path $env:LOCALAPPDATA "chrome-search-mcp-profile" }),
    [string]$ChromeBin = $env:CHROME_BIN,
    [switch]$Headless
)

$ErrorActionPreference = "Stop"

$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$RepoDir = Split-Path -Parent $ScriptDir
$ExtDir = Join-Path $RepoDir "extension"

function Find-ChromeBinary {
    param([string]$Explicit)
    if ($Explicit -and (Test-Path $Explicit)) {
        return $Explicit
    }
    $candidates = @(
        (Join-Path $env:ProgramFiles "Google\Chrome\Application\chrome.exe"),
        (Join-Path ${env:ProgramFiles(x86)} "Google\Chrome\Application\chrome.exe"),
        (Join-Path $env:LOCALAPPDATA "Google\Chrome\Application\chrome.exe"),
        (Join-Path $env:LOCALAPPDATA "Chromium\Application\chrome.exe"),
        (Join-Path $env:ProgramFiles "BraveSoftware\Brave-Browser\Application\brave.exe")
    )
    foreach ($c in $candidates) {
        if ($c -and (Test-Path $c)) {
            return $c
        }
    }
    return $null
}

$ChromePath = Find-ChromeBinary -Explicit $ChromeBin
if (-not $ChromePath) {
    Write-Error "Could not find Chrome or Chromium. Pass -ChromeBin or set CHROME_BIN."
    exit 1
}

if (-not (Test-Path $ProfileDir)) {
    New-Item -ItemType Directory -Path $ProfileDir -Force | Out-Null
}

Write-Host "Launching isolated Chrome for chrome-search-mcp..."
Write-Host "  Binary:    $ChromePath"
Write-Host "  Profile:   $ProfileDir"
Write-Host "  Extension: $ExtDir"
Write-Host ""
Write-Host "Note: If your Chrome version (137+) ignores --load-extension,"
Write-Host "open chrome://extensions in this isolated window, enable Developer Mode,"
Write-Host "and click 'Load unpacked' -> select $ExtDir (only needed once)."

$argsList = @(
    "--user-data-dir=$ProfileDir",
    "--load-extension=$ExtDir",
    "--no-first-run",
    "--no-default-browser-check",
    "--disable-background-timer-throttling"
)

if ($Headless) {
    $argsList += "--headless=new"
}

$argsList += "about:blank"

Start-Process -FilePath $ChromePath -ArgumentList $argsList
