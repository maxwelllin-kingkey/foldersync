# Privacy

**English** · [繁體中文](PRIVACY.zh-TW.md) · [简体中文](PRIVACY.zh-CN.md) · [日本語](PRIVACY.ja.md) · [한국어](PRIVACY.ko.md)

FolderSync never sends your files to a server or stores them on one.

## What the app sends to the service

So that devices in the same room can find each other, the app connects to
`streaming-cdn.ewin888.com` and sends:

- the room code (or a share link's code) and this device's name;
- the descriptions needed to set up a WebRTC connection (SDP and ICE candidate
  addresses), which the service passes on to the other devices in the room;
- when a direct connection is not possible, a request for temporary relay
  credentials.

The service does not record file names, file contents or folder structure. File
lists and contents travel only between the devices in the room, directly and
DTLS encrypted; through a relay, the relay only forwards encrypted packets it
cannot read.

## Automatic updates

The app regularly reads
`https://streaming-cdn.ewin888.com/downloads/foldersync-manifest.json` to check
for a new version, and installs a download only after its size and SHA-256 match. The phone apps are updated by the
App Store or Google Play and never install anything themselves.

## Your own storage

If you set up S3-compatible storage, files are uploaded to it as they are. The
keys stay on your computer (on Windows encrypted with DPAPI; on Mac and Linux in a file only your account can read) and are never sent to
the service or to the web version.

## Error reports

When the app crashes or logs an error, it sends a report to
`streaming-cdn.ewin888.com` so the fault can be found and fixed: the error
message and stack, the last lines of the app's log, the app version, the
operating system and its version and a random number made for this copy of the app (only to
count how many computers a fault reaches). File names, paths, room codes,
device and folder names, web and IP addresses and keys are removed before
sending. Reports are kept 90 days. Turn them off in Settings → General.

## The phone app (Android and iPhone)

The phone app backs up the photos and videos you choose to your own computers
in your room. It reads your photo library only with your permission, and sends
photos and videos only to the devices in your room, in the same way as above:
never to a server. It uses mobile data only if you allow it, up to the daily
limit you set. Its error reports are the same as the computers' and can be
turned off in the app.
It uses the camera only while you scan a room's QR code: the picture is read
on the phone and never kept or sent.

## No account, no tracking

FolderSync has no account, no advertising and no analytics. It does not track
you across apps or websites and does not sell or share any data with third
parties.

## Questions

Questions about privacy: the contact form at
https://streaming-cdn.ewin888.com/#contact.
