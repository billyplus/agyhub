param(
    [string]$Version = "0.1.0",
    [switch]$Console
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot

Write-Host "==> Building Web UI..." -ForegroundColor Cyan
Push-Location (Join-Path $Root "web")
npm run build
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
Pop-Location

$BinDir = Join-Path $Root "bin\desktop"
New-Item -ItemType Directory -Force -Path $BinDir | Out-Null

$GuiFlag = "-H windowsgui "
if ($Console) {
    $GuiFlag = ""
}
$LdFlags = "-s -w ${GuiFlag}-X agyhub/internal/config.Version=$Version"
$OutPath = Join-Path $BinDir "AgyHub.exe"

Push-Location $Root
$env:CGO_ENABLED = "0"
$env:GOOS = "windows"
$env:GOARCH = "amd64"
Write-Host "==> Building AgyHub.exe (Wails v3 Windows Desktop, v$Version)..." -ForegroundColor Cyan
go build -ldflags $LdFlags -o $OutPath ./cmd/agyhub-desktop
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
Remove-Item Env:\CGO_ENABLED, Env:\GOOS, Env:\GOARCH -ErrorAction SilentlyContinue
Pop-Location

Write-Host "==> Done! Windows Desktop written to $OutPath" -ForegroundColor Green
