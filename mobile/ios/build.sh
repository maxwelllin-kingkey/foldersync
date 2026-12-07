#!/bin/bash
# Builds the iOS app on a Mac: the sync (the Go package foldersync, ../) as
# Frameworks/Foldersync.xcframework with gomobile, the Xcode project with
# XcodeGen, then the app, unsigned: for the simulator, and with "device" for
# iPhones too (signing and the App Store need the developer account's team,
# DEVELOPMENT_TEAM in project.yml). Needs Xcode, Go and XcodeGen
# (brew install xcodegen).
#   ./build.sh [simulator] [device] [appstore]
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
    appstore)
      # The App Store build, signed with the team's Apple Distribution key
      # (in the keychain) and App Store profile (installed), sent to App Store
      # Connect with an API key. From the environment: TEAM_ID, PROFILE_NAME,
      # BUILD_NUMBER (higher than any build sent before), ASC_KEY_PATH,
      # ASC_KEY_ID, ASC_ISSUER.
      xcodebuild -quiet -project FolderSync.xcodeproj -scheme FolderSync -configuration Release         -destination 'generic/platform=iOS' -archivePath build/FolderSync.xcarchive         MARKETING_VERSION="$version" CURRENT_PROJECT_VERSION="$BUILD_NUMBER"         DEVELOPMENT_TEAM="$TEAM_ID" CODE_SIGN_STYLE=Manual CODE_SIGN_IDENTITY="Apple Distribution"         PROVISIONING_PROFILE_SPECIFIER="$PROFILE_NAME" archive
      cat > build/ExportOptions.plist <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>method</key><string>app-store-connect</string>
  <key>destination</key><string>upload</string>
  <key>teamID</key><string>$TEAM_ID</string>
  <key>signingStyle</key><string>manual</string>
  <key>signingCertificate</key><string>Apple Distribution</string>
  <key>provisioningProfiles</key>
  <dict><key>app.foldersync</key><string>$PROFILE_NAME</string></dict>
  <key>uploadSymbols</key><true/>
  <key>manageAppVersionAndBuildNumber</key><false/>
</dict>
</plist>
PLIST
      xcodebuild -exportArchive -archivePath build/FolderSync.xcarchive -exportOptionsPlist build/ExportOptions.plist         -exportPath build/export -authenticationKeyPath "$ASC_KEY_PATH"         -authenticationKeyID "$ASC_KEY_ID" -authenticationKeyIssuerID "$ASC_ISSUER"
      echo "FolderSync $version ($BUILD_NUMBER) sent to App Store Connect"
      continue ;;
    *) echo "unknown: $kind" >&2; exit 2 ;;
  esac
  xcodebuild -quiet -project FolderSync.xcodeproj -scheme FolderSync -configuration Debug \
    -destination "$destination" -derivedDataPath build/derived \
    MARKETING_VERSION="$version" CODE_SIGNING_ALLOWED=NO build
done
ls -d build/derived/Build/Products/*/FolderSync.app 2>/dev/null || true
