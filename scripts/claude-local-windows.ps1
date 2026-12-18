<#
.SYNOPSIS
    Launch Claude Code on Windows connected to a remote Mac running oMLX and chrome-search-mcp.
.DESCRIPTION
    - Points Claude Code to the remote oMLX Anthropic-compatible endpoint (ANTHROPIC_BASE_URL).
    - Loads chrome-search-mcp ONLY for this local-LLM session via --mcp-config (so normal `claude`
      stays completely unaffected and keeps using Anthropic's built-in WebSearch/WebFetch).
    - Hides built-in WebSearch/WebFetch via --disallowedTools so the local LLM uses chrome-search MCP.
.EXAMPLE
    .\scripts\claude-local-windows.ps1 -MacHost "192.168.0.50"
    .\scripts\claude-local-windows.ps1 -MacHost "192.168.0.50" -HttpToken "my-secret" -Model "qwen3-coder"
    .\scripts\claude-local-windows.ps1 -MacHost "mac-mini.local" -- -p "Search latest Go release notes"
#>
param(
    [string]$MacHost = $(if ($env:OMLX_MAC_HOST) { $env:OMLX_MAC_HOST } else { "192.168.0.50" }),
    [int]$OmlxPort = $(if ($env:OMLX_PORT) { [int]$env:OMLX_PORT } else { 8000 }),
    [int]$McpPort = $(if ($env:CHROME_MCP_HTTP_PORT) { [int]$env:CHROME_MCP_HTTP_PORT } else { 18766 }),
    [string]$HttpToken = $env:CHROME_MCP_HTTP_TOKEN,
    [string]$Model = $env:OMLX_MODEL,
    [string]$McpConfigPath = $env:CLAUDE_OMLX_MCP_CONFIG,
    [Parameter(ValueFromRemainingArguments = $true)]
    [string[]]$ClaudeArgs
)

$ErrorActionPreference = "Stop"

$OmlxBaseUrl = "http://${MacHost}:${OmlxPort}"
$McpUrl = "http://${MacHost}:${McpPort}/mcp"
$HealthUrl = "http://${MacHost}:${McpPort}/health"

# Optional quick health check so connection/firewall issues are caught immediately.
try {
    $health = Invoke-RestMethod -Uri $HealthUrl -TimeoutSec 3
    if ($health.bridge -and -not $health.bridge.connected) {
        Write-Warning "chrome-search-mcp is reachable ($HealthUrl), but Chrome Extension is NOT connected yet on the Mac."
    }
} catch {
    Write-Warning "Could not reach chrome-search-mcp at $HealthUrl ($_). Make sure start-mcp-server-macos.sh is running on the Mac and port $McpPort is open."
}

$TempConfig = $null
if (-not $McpConfigPath) {
    $serverCfg = @{
        type = "http"
        url  = $McpUrl
    }
    if ($HttpToken) {
        $serverCfg["headers"] = @{
            Authorization = "Bearer $HttpToken"
        }
    }
    $configObj = @{
        mcpServers = @{
            "chrome-search" = $serverCfg
        }
    }
    $TempConfig = Join-Path ([System.IO.Path]::GetTempPath()) ("claude-chrome-search-mcp-" + [System.Guid]::NewGuid().ToString("N") + ".json")
    $jsonText = $configObj | ConvertTo-Json -Depth 5
    [System.IO.File]::WriteAllText($TempConfig, $jsonText, [System.Text.UTF8Encoding]::new($false))
    $McpConfigPath = $TempConfig
}

$prevBaseUrl = $env:ANTHROPIC_BASE_URL
$prevApiKey = $env:ANTHROPIC_API_KEY

try {
    $env:ANTHROPIC_BASE_URL = $OmlxBaseUrl
    if (-not $env:ANTHROPIC_API_KEY) {
        $env:ANTHROPIC_API_KEY = "omlx-local"
    }

    $argsList = @(
        "--mcp-config", $McpConfigPath,
        "--disallowedTools", "WebSearch,WebFetch"
    )
    if ($Model) {
        $argsList += @("--model", $Model)
    }
    if ($ClaudeArgs) {
        $argsList += $ClaudeArgs
    }

    Write-Host "Launching Claude Code (Local oMLX + Remote chrome-search-mcp)"
    Write-Host "  oMLX API:  $OmlxBaseUrl"
    Write-Host "  MCP URL:   $McpUrl"
    Write-Host ""

    & claude @argsList
} finally {
    $env:ANTHROPIC_BASE_URL = $prevBaseUrl
    $env:ANTHROPIC_API_KEY = $prevApiKey
    if ($TempConfig -and (Test-Path $TempConfig)) {
        Remove-Item -Path $TempConfig -Force -ErrorAction SilentlyContinue
    }
}
