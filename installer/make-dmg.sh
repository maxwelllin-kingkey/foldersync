#!/bin/sh
# Makes the Mac installer, FolderSync.dmg, from the app the website offers
# (FolderSync-mac.zip): a disk image whose window shows the app and the
# Applications folder with an arrow between them, to drag one onto the other.
# On a Mac (hdiutil); uses create-dmg (Homebrew) to lay out the window.
#
#   sh installer/make-dmg.sh FolderSync-mac.zip FolderSync.dmg
set -eu
zip="$1"; out="$2"
root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
mkdir "$work/source"
ditto -x -k "$zip" "$work/source"
test -x "$work/source/FolderSync.app/Contents/MacOS/FolderSync"
(cd "$root" && go run ./cmd/makemacapp --background "$work/background.png")
command -v create-dmg >/dev/null 2>&1 || brew install create-dmg
rm -f "$out"
# create-dmg lays out the window through Finder, which can be slow to answer on
# a fresh machine: tried again once.
for attempt in 1 2; do
  if create-dmg --volname FolderSync --volicon "$work/source/FolderSync.app/Contents/Resources/FolderSync.icns" \
    --background "$work/background.png" --window-pos 200 120 --window-size 640 400 \
    --icon-size 128 --icon FolderSync.app 170 190 --hide-extension FolderSync.app \
    --app-drop-link 470 190 --no-internet-enable "$out" "$work/source"; then
    break
  fi
  [ "$attempt" = 2 ] && exit 1
  rm -f "$out"; sleep 5
done
hdiutil verify "$out"
echo "made $out"
