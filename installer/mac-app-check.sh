#!/bin/sh
# The Mac download, checked on a Mac (CI): the zip the website offers,
# unpacked as Finder does, holds one program for Apple silicon and Intel;
# opened from the Downloads folder, the app copies itself into
# ~/Applications, starts at sign-in from there, and its background program
# runs from there. Everything happens in a home folder of its own.
#
#   sh installer/mac-app-check.sh                 (the app built from this source)
#   sh installer/mac-app-check.sh <FolderSync.app> (that app, opened where it is,
#                                                   e.g. in the mounted disk image)
# With MAC_SIGNED=1 the app must also stay signed with the Developer ID once
# it has moved, and macOS must accept it as notarized.
set -eu
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
home="$work/home"
mkdir -p "$home/Downloads"
if [ $# -gt 0 ]; then
  downloaded="$1"
else
  cd "$root"
  for arch in arm64 amd64; do
    CGO_ENABLED=0 GOOS=darwin GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=0.0.1" -o "$work/FolderSync-$arch" ./cmd/foldersync
  done
  go run ./cmd/makeicon "$work/FolderSync.icns"
  go run ./cmd/makemacapp "$work/FolderSync-mac.zip" 0.0.1 "$work/FolderSync.icns" "$work/FolderSync-arm64" "$work/FolderSync-amd64"
  ditto -x -k "$work/FolderSync-mac.zip" "$home/Downloads"
  downloaded="$home/Downloads/FolderSync.app"
fi
archs="$(lipo -archs "$downloaded/Contents/MacOS/FolderSync")"
echo "processors: $archs"
case "$archs" in *arm64*x86_64*|*x86_64*arm64*) ;; *) echo "not both processors" >&2; exit 1 ;; esac
plutil -lint "$downloaded/Contents/Info.plist"

# Opened (from the shell: --background, as there is no browser to open here).
HOME="$home" "$downloaded/Contents/MacOS/FolderSync" --background
placed="$home/Applications/FolderSync.app/Contents/MacOS/FolderSync"
test -x "$placed" || { echo "the app did not move into ~/Applications" >&2; exit 1; }
grep -q "<string>$placed</string>" "$home/Library/LaunchAgents/app.foldersync.plist" || { echo "sign-in start does not name the moved app" >&2; exit 1; }
sleep 2
pgrep -f "$placed --service" >/dev/null || { echo "the background program is not running from the moved app" >&2; ps ax | grep -i foldersync >&2; exit 1; }
codesign --verify --strict "$home/Applications/FolderSync.app"
if [ "${MAC_SIGNED:-}" = 1 ]; then
  codesign -dv --verbose=2 "$home/Applications/FolderSync.app" 2>&1 | grep -q "Authority=Developer ID Application" ||
    { echo "the moved app lost its Developer ID signature" >&2; exit 1; }
  spctl --assess --type execute --verbose=2 "$home/Applications/FolderSync.app"
fi
HOME="$home" "$placed" --quit
echo "the Mac app checks out"
