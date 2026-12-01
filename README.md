# FolderSync

**English** · [繁體中文](README.zh-TW.md) · [简体中文](README.zh-CN.md) · [日本語](README.ja.md) · [한국어](README.ko.md)

Free, serverless file sync and sharing for Windows. Choose folders, enter the
same room code on each computer, and they stay the same. Files go directly from
one computer to another over an encrypted connection and are never stored on a
server. Any file can become a share link that opens in a browser.

[Download and product page](https://streaming-cdn.ewin888.com/products/foldersync) ·
[Web version](https://streaming-cdn.ewin888.com/foldersync)

## Features

- Two-way sync of several folders. When two computers change the same file, both
  versions are kept; deleted files go to this computer's Recycle Bin first.
- Sync status shown right in File Explorer (Windows Cloud Files API).
- Share links: turn a few files into one link, read-only or open to new
  versions, with an optional expiry.
- Optional: your own S3-compatible storage. Files are backed up as they are, and
  used for transfers when two devices cannot connect directly.
- A background task starts syncing after boot, before anyone signs in, and the
  app updates itself when a new version is released.

## How it works

- The app exchanges only what devices need to find each other with the service:
  the room code, the device name and WebRTC connection descriptions. File
  contents travel directly between devices over WebRTC (DTLS encrypted). When two
  devices cannot connect directly, the encrypted packets pass through a relay,
  which cannot read them. See [PRIVACY.md](PRIVACY.md).
- Protocol: [docs/PEER_CHANNEL_PROTOCOL.md](docs/PEER_CHANNEL_PROTOCOL.md).
  Design: [docs/FOLDER_SYNC.md](docs/FOLDER_SYNC.md).
  Traditional Chinese versions: [protocol](docs/PEER_CHANNEL_PROTOCOL.zh-TW.md),
  [design](docs/FOLDER_SYNC.zh-TW.md).
- The app's interface is currently in Traditional Chinese.

## Building

Requires Go 1.26 on Windows:

```powershell
./scripts/build.ps1
```

This produces `dist/FolderSync.exe`, a single executable with no other
dependencies. Run the tests with `go test ./...`.

## Installing and removing

Install with `FolderSync.msi` (Windows Installer, per user, no administrator
needed): it puts the program in `%LOCALAPPDATA%\Programs\FolderSync`, adds a
Start menu shortcut and starts it at sign-in, then asks once whether to create
the startup task that syncs before anyone signs in (one administrator
confirmation). Remove it from Settings → Apps; synced folders and files stay
where they are. The package is built from `installer/FolderSync.wxs` with WiX 5.

## License

[MIT](LICENSE)
