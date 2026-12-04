# Makes sure the Computer Use binary for this plugin version is cached, then
# prints its path on stdout (computer-use-mcp.cmd runs it). On first run it
# downloads the binary for this CPU from the matching GitHub release and checks
# its SHA-256. Messages go to stderr: stdout belongs to MCP.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
function Say($m) { [Console]::Error.WriteLine("computer-use: $m") }

if ($env:COMPUTER_USE_BIN) { Write-Output $env:COMPUTER_USE_BIN; exit 0 }

$root = if ($env:CLAUDE_PLUGIN_ROOT) { $env:CLAUDE_PLUGIN_ROOT } else { Split-Path -Parent $PSScriptRoot }
$version = (Get-Content -Raw (Join-Path $root '.claude-plugin/plugin.json') | ConvertFrom-Json).version
$repo = if ($env:COMPUTER_USE_REPO) { $env:COMPUTER_USE_REPO } else { 'yosoyjaff/computer-use' }
$arch = switch ($env:PROCESSOR_ARCHITECTURE) { 'AMD64' { 'amd64' } 'ARM64' { 'arm64' } default { Say "unsupported CPU $env:PROCESSOR_ARCHITECTURE"; exit 1 } }

$base = if ($env:CLAUDE_PLUGIN_DATA) { $env:CLAUDE_PLUGIN_DATA } else { Join-Path $env:LOCALAPPDATA 'computer-use' }
$cache = Join-Path $base $version
$bin = Join-Path $cache 'computer-use.exe'

if (-not (Test-Path $bin)) {
    [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
    $asset = "computer-use-windows-$arch.zip"
    $releaseBase = if ($env:COMPUTER_USE_RELEASE_BASE) { $env:COMPUTER_USE_RELEASE_BASE } else { "https://github.com/$repo/releases/download" }
    $url = "$releaseBase/v$version/$asset"
    $tmp = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid())
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        Say "downloading $asset (v$version)"
        Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile (Join-Path $tmp $asset)
        Invoke-WebRequest -UseBasicParsing -Uri "$url.sha256" -OutFile (Join-Path $tmp "$asset.sha256")
        $want = ((Get-Content -Raw (Join-Path $tmp "$asset.sha256")).Trim() -split '\s+')[0].ToLower()
        $got = (Get-FileHash -Algorithm SHA256 (Join-Path $tmp $asset)).Hash.ToLower()
        if ($want -ne $got) { Say "checksum mismatch for $asset"; exit 1 }
        New-Item -ItemType Directory -Force -Path $cache | Out-Null
        Expand-Archive -Force -Path (Join-Path $tmp $asset) -DestinationPath $cache
    } catch {
        Say "download failed: $url ($($_.Exception.Message))"
        exit 1
    } finally {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }
}
Write-Output $bin
