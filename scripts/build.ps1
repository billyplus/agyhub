param(
    [string]$Version = "0.1.0"
)

$ErrorActionPreference = "Stop"
$Root = Split-Path -Parent $PSScriptRoot

Write-Host "==> Building Web UI..." -ForegroundColor Cyan
Push-Location (Join-Path $Root "web")
npm run build
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
Pop-Location

$BinDir = Join-Path $Root "bin"
New-Item -ItemType Directory -Force -Path $BinDir | Out-Null

$LdFlags = "-s -w -X agyhub/internal/config.Version=$Version"

$Targets = @(
    @{ GOOS = "windows"; GOARCH = "amd64"; Out = "agyhub-windows-amd64.exe" },
    @{ GOOS = "linux";   GOARCH = "amd64"; Out = "agyhub-linux-amd64" },
    @{ GOOS = "linux";   GOARCH = "arm64"; Out = "agyhub-linux-arm64" },
    @{ GOOS = "darwin";  GOARCH = "amd64"; Out = "agyhub-darwin-amd64" },
    @{ GOOS = "darwin";  GOARCH = "arm64"; Out = "agyhub-darwin-arm64" }
)

Push-Location $Root
foreach ($t in $Targets) {
    $env:CGO_ENABLED = "0"
    $env:GOOS = $t.GOOS
    $env:GOARCH = $t.GOARCH
    $OutPath = Join-Path $BinDir $t.Out
    Write-Host "==> Building $($t.Out) ($($t.GOOS)/$($t.GOARCH))..." -ForegroundColor Cyan
    go build -ldflags $LdFlags -o $OutPath ./cmd/agyhub
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
}
Remove-Item Env:\CGO_ENABLED, Env:\GOOS, Env:\GOARCH -ErrorAction SilentlyContinue
Pop-Location

Write-Host "==> Done! Binaries written to $BinDir" -ForegroundColor Green
