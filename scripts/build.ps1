param([string]$Version = (Get-Content -Raw (Join-Path $PSScriptRoot "..\VERSION")).Trim())
# Builds dist/FolderSync.exe: tests, the icon and version resources, then the program.
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
  go test ./...
  if ($LASTEXITCODE -ne 0) { throw "tests failed" }
  New-Item -ItemType Directory -Force -Path dist, .release | Out-Null
  go run ./cmd/makeicon .release/FolderSync.ico
  if ($LASTEXITCODE -ne 0) { throw "icon failed" }
  Push-Location cmd/foldersync
  try {
    Remove-Item *.syso -ErrorAction SilentlyContinue
    go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --icon ../../.release/FolderSync.ico --manifest gui `
      --product-name FolderSync --file-description "FolderSync" --product-version $Version --file-version $Version `
      --copyright "FolderSync authors" --original-filename FolderSync.exe
    if ($LASTEXITCODE -ne 0) { throw "resources failed" }
  } finally { Pop-Location }
  $env:CGO_ENABLED = "0"; $env:GOOS = "windows"; $env:GOARCH = "amd64"
  go build -trimpath -ldflags "-s -w -H windowsgui -X main.version=$Version" -o dist/FolderSync.exe ./cmd/foldersync
  if ($LASTEXITCODE -ne 0) { throw "build failed" }
  (Get-FileHash dist/FolderSync.exe -Algorithm SHA256).Hash.ToLowerInvariant()
} finally { Pop-Location }
