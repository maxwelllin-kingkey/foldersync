# Builds the sync (the Go package foldersync, ../) into app/libs/foldersync.aar
# with gomobile, for phones (arm64, and 32-bit arm ones) and the emulator (x86_64). Needs Go, the
# Android SDK with its NDK, and gomobile:
#   go install golang.org/x/mobile/cmd/gomobile@latest golang.org/x/mobile/cmd/gobind@latest
$ErrorActionPreference = "Stop"
$here = $PSScriptRoot
$sdk = if ($env:ANDROID_HOME) { $env:ANDROID_HOME } else { Join-Path $env:LOCALAPPDATA "Android\Sdk" }
if (-not $env:ANDROID_NDK_HOME) {
  $ndk = Get-ChildItem (Join-Path $sdk "ndk") -Directory | Sort-Object Name -Descending | Select-Object -First 1
  if (-not $ndk) { throw "The Android NDK was not found (sdkmanager `"ndk;27.1.12297006`")" }
  $env:ANDROID_NDK_HOME = $ndk.FullName
}
# The generated Java carries the Go comments: read as UTF-8 whatever the system's code page.
$env:JAVA_TOOL_OPTIONS = "-Dfile.encoding=UTF-8"
New-Item -ItemType Directory -Force (Join-Path $here "app\libs") | Out-Null
Push-Location (Join-Path $here "..\..")
try {
  # -checklinkname=0: pion's Android network-interface workaround (wlynxg/anet)
  # reaches into the standard library, which Go 1.23+ refuses by default.
  # max-page-size: phones with 16 KB memory pages (Google Play requires it).
  gomobile bind -target="android/arm64,android/arm,android/amd64" -androidapi 29 -ldflags "-s -w -checklinkname=0 -extldflags=-Wl,-z,max-page-size=16384" `
    -o (Join-Path $here "app\libs\foldersync.aar") ./mobile
  if ($LASTEXITCODE -ne 0) { throw "gomobile bind failed" }
} finally { Pop-Location }
Remove-Item (Join-Path $here "app\libs\foldersync-sources.jar") -ErrorAction SilentlyContinue
