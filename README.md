# FolderSync

**English** · [繁體中文](README.zh-TW.md) · [简体中文](README.zh-CN.md) · [日本語](README.ja.md) · [한국어](README.ko.md)

Free peer-to-peer file sync and sharing for Windows, Mac, Linux, Android and
iPhone. Choose folders, enter the same room code on each device, and they stay
the same; phones also back up their new photos to your computers. Files go directly from
one computer to another over an encrypted connection and are never stored on a
server. Any file can become a share link that opens in a browser.

[Download and product page](https://streaming-cdn.ewin888.com/products/foldersync) ·
[Web version](https://streaming-cdn.ewin888.com/foldersync) ·
[Google Play](https://play.google.com/store/apps/details?id=app.foldersync) ·
[App Store](https://apps.apple.com/app/id6843937914) ·
[Releases](https://github.com/maxwelllin-kingkey/foldersync/releases)

How it compares with Syncthing and a cloud drive, limits included:
[FolderSync vs Syncthing vs Dropbox](https://streaming-cdn.ewin888.com/guides/foldersync-vs-syncthing-dropbox).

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
- The desktop app follows the system's language: English, Chinese (Traditional
  and Simplified), Japanese, Korean, German, French, Spanish, Portuguese,
  Vietnamese, Indonesian or Thai. The phone apps come in more than 30
  languages, the web version in English and Chinese.
- Devices find each other through the service at `streaming-cdn.ewin888.com`,
  run by the makers of [Streaming CDN](https://streaming-cdn.ewin888.com/),
  low-latency live streaming to browsers over the same WebRTC technology.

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
Start menu shortcut and starts it at sign-in, then creates the startup task that
syncs before anyone signs in (Windows asks for administrator confirmation
once). Remove it from Settings → Apps; synced folders and files stay
where they are. The package is built from `installer/FolderSync.wxs` with WiX 5.

## Mac and Linux

On a Mac, download `FolderSync.dmg` from the FolderSync page (FolderSync.app, one program for Apple silicon and Intel, made by `cmd/makemacapp` + `installer/make-dmg.sh`, signed with a Developer ID and notarized by Apple by `installer/sign-mac.sh`) and open the app: it copies itself into `~/Applications`, starts at sign-in and opens its settings in your browser. It updates itself as a whole app (the signed `FolderSync-mac.zip`), so it stays signed. The command below works on a Mac too.

On a Mac (macOS 12 or later) or 64-bit Linux (Intel or ARM), run this in Terminal. The script downloads the program for your computer, checks its size and SHA-256 against the published version list, and installs it for your account only (no administrator password): Linux in `~/.local/share/FolderSync` with the command `foldersync`, the Mac as `~/Applications/FolderSync.app`. A background program syncs and updates itself, starts at sign-in, and its settings open in your browser. Folders are full copies (no File Explorer status icons). Remove it with `foldersync --uninstall` (Mac: `~/Applications/FolderSync.app/Contents/MacOS/FolderSync --uninstall`); synced folders stay.

```sh
curl -fsSL https://streaming-cdn.ewin888.com/downloads/foldersync-install.sh | sh
```

The Mac and Linux programs build from Windows too (no cgo), for example:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o FolderSync-linux-amd64 ./cmd/foldersync
```

## License

[MIT](LICENSE)
