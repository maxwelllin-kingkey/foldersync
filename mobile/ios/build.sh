#!/bin/bash
# Builds the iOS app on a Mac: the sync (the Go package foldersync, ../) as
# Frameworks/Foldersync.xcframework with gomobile, the Xcode project with
# XcodeGen, then the app, unsigned: for the simulator, and with "device" for
# iPhones too (signing and the App Store need the developer account's team,
# DEVELOPMENT_TEAM in project.yml). Needs Xcode, Go and XcodeGen
# (brew install xcodegen).
#   ./build.sh [simulator] [device]
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
sync="$(cd "$here/../.." && pwd)"
version="$(tr -d '[:space:]' < "$sync/VERSION")"

cd "$sync"
go install golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind
export PATH="$(go env GOPATH)/bin:$PATH"
# -checklinkname=0: pion's network-interface workaround (wlynxg/anet)
# reaches into the standard library, which Go 1.23+ refuses by default.
gomobile bind -target=ios,iossimulator -iosversion 17.0 -ldflags "-s -w -checklinkname=0" \
  -o "$here/Frameworks/Foldersync.xcframework" ./mobile

cd "$here"
command -v xcodegen >/dev/null || brew install xcodegen
xcodegen generate --quiet
for kind in "${@:-simulator}"; do
  case "$kind" in
    simulator) destination='generic/platform=iOS Simulator' ;;
    device) destination='generic/platform=iOS' ;;
    *) echo "unknown: $kind" >&2; exit 2 ;;
  esac
  xcodebuild -quiet -project FolderSync.xcodeproj -scheme FolderSync -configuration Debug \
    -destination "$destination" -derivedDataPath build/derived \
    MARKETING_VERSION="$version" CODE_SIGNING_ALLOWED=NO build
done
ls -d build/derived/Build/Products/*/FolderSync.app
