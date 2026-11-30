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
for a new version, and installs a download only after its size and SHA-256 match.

## Your own storage

If you set up S3-compatible storage, files are uploaded to it as they are. The
keys stay on your computer (encrypted with Windows DPAPI) and are never sent to
the service or to the web version.
