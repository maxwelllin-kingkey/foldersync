#!/bin/sh
# Signs the Mac app and its installer with a Developer ID and has Apple
# notarize them (then the ticket is stapled on), so macOS opens them without
# asking. On a Mac (CI: .github/workflows/mac-installer.yml).
#
#   sh installer/sign-mac.sh keychain          the signing key into a keychain of its own
#   sh installer/sign-mac.sh app <FolderSync.app>
#   sh installer/sign-mac.sh dmg <FolderSync.dmg>
#
# From the environment:
#   MAC_SIGN_P12, MAC_SIGN_PASSWORD   the Developer ID Application key and certificate (PKCS#12, base64)
#   NOTARY_KEY, NOTARY_KEY_ID, NOTARY_ISSUER   an App Store Connect API key (the .p8 text)
set -eu
work="${RUNNER_TEMP:-${TMPDIR:-/tmp}}"
keychain="$work/foldersync-sign.keychain-db"

identity() {
  security find-identity -v -p codesigning "$keychain" | awk '/Developer ID Application/ { print $2; exit }'
}

notarize() {
  key="$work/notary.p8"
  printf '%s\n' "$NOTARY_KEY" > "$key"
  set +e
  result="$(xcrun notarytool submit "$1" --key "$key" --key-id "$NOTARY_KEY_ID" --issuer "$NOTARY_ISSUER" \
    --wait --timeout 30m --output-format json)"
  set -e
  echo "$result"
  id="$(echo "$result" | python3 -c 'import json, sys; print(json.load(sys.stdin).get("id", ""))' 2>/dev/null || true)"
  status="$(echo "$result" | python3 -c 'import json, sys; print(json.load(sys.stdin).get("status", ""))' 2>/dev/null || true)"
  if [ "$status" != "Accepted" ]; then
    [ -n "$id" ] && xcrun notarytool log "$id" --key "$key" --key-id "$NOTARY_KEY_ID" --issuer "$NOTARY_ISSUER" || true
    rm -f "$key"
    echo "notarization: ${status:-no answer}" >&2
    exit 1
  fi
  rm -f "$key"
}

case "$1" in
keychain)
  password="$(openssl rand -hex 16)"
  security create-keychain -p "$password" "$keychain"
  security set-keychain-settings -lut 7200 "$keychain"
  security unlock-keychain -p "$password" "$keychain"
  printf '%s' "$MAC_SIGN_P12" | base64 --decode > "$work/sign.p12"
  security import "$work/sign.p12" -k "$keychain" -P "$MAC_SIGN_PASSWORD" -T /usr/bin/codesign
  rm -f "$work/sign.p12"
  # The certificate's issuer (Apple's Developer ID authority), for the chain.
  curl -fsSL https://www.apple.com/certificateauthority/DeveloperIDG2CA.cer -o "$work/DeveloperIDG2CA.cer"
  security import "$work/DeveloperIDG2CA.cer" -k "$keychain" || true
  security set-key-partition-list -S apple-tool:,apple:,codesign: -s -k "$password" "$keychain" >/dev/null
  # shellcheck disable=SC2046
  security list-keychains -d user -s "$keychain" $(security list-keychains -d user | tr -d '"')
  test -n "$(identity)" || { echo "no Developer ID Application identity" >&2; exit 1; }
  echo "signing key ready"
  ;;
app)
  app="$2"
  # The hardened runtime (Apple requires it to notarize) and a secure time stamp.
  codesign --force --options runtime --timestamp --keychain "$keychain" --sign "$(identity)" "$app"
  codesign --verify --strict --verbose=2 "$app"
  zip="$work/notarize-app.zip"
  rm -f "$zip"
  ditto -c -k --norsrc --noextattr --keepParent "$app" "$zip"
  notarize "$zip"
  rm -f "$zip"
  xcrun stapler staple "$app"
  xcrun stapler validate "$app"
  spctl --assess --type execute --verbose=2 "$app"
  ;;
dmg)
  dmg="$2"
  codesign --force --timestamp --keychain "$keychain" --sign "$(identity)" "$dmg"
  notarize "$dmg"
  xcrun stapler staple "$dmg"
  xcrun stapler validate "$dmg"
  spctl --assess --type open --context context:primary-signature --verbose=2 "$dmg"
  ;;
*)
  echo "usage: sign-mac.sh keychain | app <FolderSync.app> | dmg <FolderSync.dmg>" >&2
  exit 2
  ;;
esac
