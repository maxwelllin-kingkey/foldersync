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
cleanup() { xcrun simctl shutdown "$udid" >/dev/null 2>&1 || true; xcrun simctl delete "$udid" >/dev/null 2>&1 || true; rm -rf "$work"; }
trap cleanup EXIT
xcrun simctl boot "$udid"
xcrun simctl bootstatus "$udid" -b >/dev/null
xcrun simctl status_bar "$udid" override --time 9:41 --dataNetwork wifi --wifiMode active --wifiBars 3   --cellularMode active --cellularBars 4 --batteryState charged --batteryLevel 100 || true
xcrun simctl addmedia "$udid" "$here"/e2e/photos/*
xcrun simctl privacy "$udid" grant photos app.foldersync || true
xcrun simctl install "$udid" "$app"
xcrun simctl privacy "$udid" grant all app.foldersync
xcrun simctl privacy "$udid" grant photos app.foldersync

# The computer, with a folder of its own the phone keeps a file of.
mkdir -p "$work/share/docs"
printf 'notes from the computer\n' > "$work/share/notes.txt"
printf 'not chosen\n' > "$work/share/docs/other.txt"
(cd "$sync" && FOLDERSYNC_PHONE_DIR="$work/computer" FOLDERSYNC_PHONE_LOCAL=1 FOLDERSYNC_PHONE_MINUTES=14 \
  FOLDERSYNC_PHONE_ROOM_FILE="$work/room" FOLDERSYNC_PHONE_ORIGIN_FILE="$work/origin" \
  FOLDERSYNC_PHONE_EXPECT_DIR="$here/e2e/photos" FOLDERSYNC_PHONE_SHARE="$work/share" FOLDERSYNC_PHONE_LINGER=240 \
  go test ./mobile -run TestComputerForPhone -v -count=1 -timeout 25m) > "$out/computer.log" 2>&1 &
computer=$!
for _ in $(seq 1 600); do [ -s "$work/room" ] && [ -s "$work/origin" ] && break; sleep 0.5; done
[ -s "$work/origin" ] || { cat "$out/computer.log"; exit 1; }

# The phone, used as a person would (the UI test allows the photos at iOS's prompt),
# its screen taken every few seconds (build/e2e/screens: the App Store's pictures).
mkdir -p "$out/screens"
( n=0; while sleep 4; do n=$((n + 1)); xcrun simctl io "$udid" screenshot "$out/screens/$(printf %03d $n).png" >/dev/null 2>&1 || true; done ) &
screens=$!
status=0
TEST_RUNNER_FOLDERSYNC_TEST_ORIGIN="$(cat "$work/origin")" TEST_RUNNER_FOLDERSYNC_TEST_ROOM="$(cat "$work/room")" \
  xcodebuild -quiet -project "$here/FolderSync.xcodeproj" -scheme FolderSync -destination "id=$udid" \
  -derivedDataPath "$here/build/derived" -resultBundlePath "$out/ui-test.xcresult" \
  MARKETING_VERSION="$(tr -d '[:space:]' < "$sync/VERSION")" test > "$out/ui-test.log" 2>&1 || status=$?
[ $status -eq 0 ] || { echo "--- UI test"; tail -n 40 "$out/ui-test.log"; }
kill "$screens" 2>/dev/null || true
wait "$computer" || status=$?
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
