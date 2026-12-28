#!/bin/bash
# The iOS app backs up photos to a computer, on a simulator: a stand-in
# computer (the Go test TestComputerForPhone, with a website of its own on
# this Mac) makes a room; the simulator gets the photos in e2e/photos, the
# app (built by build.sh) joins the room with them allowed; the test passes
# when the computer has an exact copy of each, and the app has deleted its
# copies made for sending. Leaves its screenshot and logs in build/e2e.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
sync="$(cd "$here/../.." && pwd)"
out="$here/build/e2e"
work="$(mktemp -d)"
rm -rf "$out" && mkdir -p "$out"
app="$here/build/derived/Build/Products/Debug-iphonesimulator/FolderSync.app"
[ -d "$app" ] || { echo "build the app first (build.sh)" >&2; exit 1; }
[ -d "$here/FolderSync.xcodeproj" ] || { echo "make the project first (build.sh)" >&2; exit 1; }

# The phone: an iPhone on the newest iOS the simulator has.
read -r runtime type < <(xcrun simctl list runtimes -j | python3 -c '
import json, sys
runtimes = [r for r in json.load(sys.stdin)["runtimes"] if r.get("platform") == "iOS" and r.get("isAvailable")]
runtime = runtimes[-1]
phones = [t["identifier"] for t in runtime["supportedDeviceTypes"] if t["productFamily"] == "iPhone"]
# The largest iPhone (a Pro Max): its screenshots are the 6.9-inch ones App Store Connect asks for.
largest = [p for p in phones if p.endswith("-Pro-Max")]
print(runtime["identifier"], (largest or phones)[-1])')
echo "simulator: $type on $runtime"
udid="$(xcrun simctl create foldersync-e2e "$type" "$runtime")"
# An iPad too (the largest: the App Store's 13-inch pictures), started now, used at the end.
pad_type="$(xcrun simctl list runtimes -j | python3 -c '
import json, sys
runtime = [r for r in json.load(sys.stdin)["runtimes"] if r.get("platform") == "iOS" and r.get("isAvailable")][-1]
pads = [t["identifier"] for t in runtime["supportedDeviceTypes"] if t["productFamily"] == "iPad"]
large = [p for p in pads if "13-inch" in p or "12-9-inch" in p]
print((large or pads or [""])[-1])')"
pad=""
[ -n "$pad_type" ] && pad="$(xcrun simctl create foldersync-e2e-ipad "$pad_type" "$runtime")"
cleanup() {
  for device in "$udid" $pad; do xcrun simctl shutdown "$device" >/dev/null 2>&1 || true; xcrun simctl delete "$device" >/dev/null 2>&1 || true; done
  rm -rf "$work"
}
trap cleanup EXIT
[ -n "$pad" ] && xcrun simctl boot "$pad" || true
xcrun simctl boot "$udid"
xcrun simctl bootstatus "$udid" -b >/dev/null
xcrun simctl status_bar "$udid" override --time 9:41 --dataNetwork wifi --wifiMode active --wifiBars 3   --cellularMode active --cellularBars 4 --batteryState charged --batteryLevel 100 || true
xcrun simctl addmedia "$udid" "$here"/e2e/photos/*
xcrun simctl privacy "$udid" grant photos app.foldersync || true
xcrun simctl install "$udid" "$app"
xcrun simctl privacy "$udid" grant all app.foldersync
xcrun simctl privacy "$udid" grant photos app.foldersync

# The UI test built first: the stand-in computer waits only so long for the phone.
xcodebuild -quiet -project "$here/FolderSync.xcodeproj" -scheme FolderSync -destination "id=$udid" \
  -derivedDataPath "$here/build/derived" MARKETING_VERSION="$(tr -d '[:space:]' < "$sync/VERSION")" \
  build-for-testing > "$out/ui-build.log" 2>&1 || { echo "--- UI test build"; tail -n 40 "$out/ui-build.log"; exit 1; }

# The computer, with a folder of its own the phone keeps a file of.
mkdir -p "$work/share/docs"
printf 'notes from the computer\n' > "$work/share/notes.txt"
printf 'not chosen\n' > "$work/share/docs/other.txt"
(cd "$sync" && FOLDERSYNC_PHONE_DIR="$work/computer" FOLDERSYNC_PHONE_LOCAL=1 FOLDERSYNC_PHONE_MINUTES=14 \
  FOLDERSYNC_PHONE_ROOM_FILE="$work/room" FOLDERSYNC_PHONE_ORIGIN_FILE="$work/origin" \
  FOLDERSYNC_PHONE_EXPECT_DIR="$here/e2e/photos" FOLDERSYNC_PHONE_SHARE="$work/share" FOLDERSYNC_PHONE_LINGER=900 \
  go test ./mobile -run TestComputerForPhone -v -count=1 -timeout 35m) > "$out/computer.log" 2>&1 &
computer=$!
for _ in $(seq 1 600); do [ -s "$work/room" ] && [ -s "$work/origin" ] && break; sleep 0.5; done
[ -s "$work/origin" ] || { cat "$out/computer.log"; exit 1; }

# The phone, used as a person would (the UI test allows the photos at iOS's prompt),
# its screen taken every few seconds (build/e2e/screens: the App Store's pictures).
mkdir -p "$out/screens"
( n=0; while sleep 4; do n=$((n + 1)); xcrun simctl io "$udid" screenshot "$out/screens/$(printf %03d $n).png" >/dev/null 2>&1 || true; done ) &
screens=$!
status=0
ui_test() {
  rm -rf "$out/ui-test.xcresult"
  TEST_RUNNER_FOLDERSYNC_TEST_ORIGIN="$(cat "$work/origin")" TEST_RUNNER_FOLDERSYNC_TEST_ROOM="$(cat "$work/room")" \
    xcodebuild -quiet -project "$here/FolderSync.xcodeproj" -scheme FolderSync -destination "id=$udid" \
    -derivedDataPath "$here/build/derived" -resultBundlePath "$out/ui-test.xcresult" \
    MARKETING_VERSION="$(tr -d '[:space:]' < "$sync/VERSION")" test-without-building > "$out/ui-test.log" 2>&1
}
ui_test || status=$?
# On a slow Mac the test's own process can be ended before any test starts: only that is tried again.
if [ $status -ne 0 ] && grep -q "before starting test execution" "$out/ui-test.log"; then
  echo "the UI test never started; once more"
  status=0
  ui_test || status=$?
fi
[ $status -eq 0 ] || { echo "--- UI test"; tail -n 40 "$out/ui-test.log"; }
kill "$screens" 2>/dev/null || true
# While the computer is still in the room: the App Store's pictures (build/e2e/store): the app in the room, in several
# languages, on the iPhone and on an iPad that joins the same room.
store_shots() {
  local device="$1" name="$2"
  xcrun simctl status_bar "$device" override --time 9:41 --dataNetwork wifi --wifiMode active --wifiBars 3 --batteryState charged --batteryLevel 100 >/dev/null 2>&1 || true
  for language in zh-Hant en ja ko zh-Hans es fr de pt-BR it ru; do
    xcrun simctl terminate "$device" app.foldersync >/dev/null 2>&1 || true
    SIMCTL_CHILD_FOLDERSYNC_TEST_ORIGIN="$(cat "$work/origin")" SIMCTL_CHILD_FOLDERSYNC_TEST_ROOM="$(cat "$work/room")" \
      xcrun simctl launch "$device" app.foldersync -AppleLanguages "($language)" >/dev/null 2>&1 || continue
    sleep 8
    xcrun simctl io "$device" screenshot "$out/store/$name-$language.png" >/dev/null 2>&1 || true
  done
}
mkdir -p "$out/store"
store_shots "$udid" iphone || true
if [ -n "$pad" ]; then
  xcrun simctl bootstatus "$pad" -b >/dev/null 2>&1 || true
  xcrun simctl addmedia "$pad" "$here"/e2e/photos/* >/dev/null 2>&1 || true
  # Photos granted before the first launch, as on the iPhone: no prompt over the pictures.
  xcrun simctl privacy "$pad" grant photos app.foldersync >/dev/null 2>&1 || true
  xcrun simctl install "$pad" "$app" && xcrun simctl privacy "$pad" grant all app.foldersync >/dev/null 2>&1 || true
  xcrun simctl privacy "$pad" grant photos app.foldersync >/dev/null 2>&1 || true
  # iOS still asks for full access on first use: a UI test answers it, as on the iPhone.
  TEST_RUNNER_FOLDERSYNC_ALLOW_ONLY=1 TEST_RUNNER_FOLDERSYNC_TEST_ORIGIN="$(cat "$work/origin")" TEST_RUNNER_FOLDERSYNC_TEST_ROOM="$(cat "$work/room")" \
    xcodebuild -quiet -project "$here/FolderSync.xcodeproj" -scheme FolderSync -destination "id=$pad" \
    -derivedDataPath "$here/build/derived" -only-testing:FolderSyncUITests/BackupUITests/testAllowsPhotos \
    MARKETING_VERSION="$(tr -d '[:space:]' < "$sync/VERSION")" test > "$out/ipad-allow.log" 2>&1 || echo "the iPad's photo prompt was not answered (build/e2e/ipad-allow.log)"
  store_shots "$pad" ipad || true
fi
wait "$computer" || status=$?
# A photo is sent once (the iPad's app is ended again and again for its pictures):
# one sent again arrives under a numbered name.
again="$(find "$work/computer/received" -type f -name '* ([0-9]*).*' 2>/dev/null | wc -l | tr -d ' ')"
if [ "$again" != 0 ]; then echo "$again photos were sent again"; status=1; fi
data="$(xcrun simctl get_app_container "$udid" app.foldersync data)"
support="$data/Library/Application Support/FolderSync"
# The copies made for sending go once the computer has them.
if [ $status -eq 0 ]; then
  for _ in $(seq 1 30); do
    left="$(find "$support/photos" -type f -not -path '*/.incoming/*' | wc -l | tr -d ' ')"
    [ "$left" = 0 ] && break
    sleep 1
  done
  if [ "$left" != 0 ]; then echo "the app kept $left copies after the computer had them"; status=1; fi
  # The file chosen is on the phone (in Documents: the Files app), the other not.
  kept="$data/Documents/share"
  if [ "$(cat "$kept/notes.txt" 2>/dev/null)" != "notes from the computer" ]; then echo "the chosen file is not on the phone"; status=1; fi
  if [ -e "$kept/docs" ]; then echo "a folder not chosen came to the phone"; status=1; fi
fi
xcrun simctl io "$udid" screenshot "$out/phone.png" >/dev/null 2>&1 || true

cp "$support/core/log.txt" "$out/app-log.txt" 2>/dev/null || true
cp "$support/photos-ledger.json" "$out/" 2>/dev/null || true
find "$work/computer/received" -type f > "$out/received.txt" 2>/dev/null || true
find "$data/Documents" > "$out/documents.txt" 2>/dev/null || true
grep -E "devices,|not arrived|PASS|FAIL|ok " "$out/computer.log" || true
if [ $status -ne 0 ]; then
  echo "--- computer"; tail -n 40 "$out/computer.log"
  echo "--- app"; tail -n 40 "$out/app-log.txt" 2>/dev/null || true
  exit $status
fi
echo "the photos are backed up, and the chosen file is on the phone"
