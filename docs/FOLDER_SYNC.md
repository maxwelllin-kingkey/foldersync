# FolderSync design

**English** · [繁體中文](FOLDER_SYNC.zh-TW.md)

This document explains how the FolderSync desktop app and the web version work.

FolderSync is a Windows desktop app: choose one or more folders, join a room
code, and the computers in the same room keep those folders in sync. It is built
on PCP/1 ([PEER_CHANNEL_PROTOCOL.md](PEER_CHANNEL_PROTOCOL.md)).

## 1. Principles

- **Serverless.** File contents never pass through or rest on the service's
  servers. The server only does signaling so computers can find each other.
  Files go directly between computers; when a direct connection fails they go
  through a relay, which only forwards end-to-end encrypted packets.
- **Your own backup.** Users can add their own S3-compatible storage. Files are
  uploaded as they are and can be browsed and downloaded in the bucket's own
  console. The credentials stay on the user's computer; the service never gets
  them. The backup also keeps a room in sync when no other computer is online.
- **Works like a local folder.** New files from other computers first appear in
  File Explorer as placeholders marked "syncing", then "synced" once downloaded.
- **Never lose data.** When two computers change the same file at once, both
  versions are kept; deleted files go to the Recycle Bin first.

## 2. Scope

| Item | Current version |
| --- | --- |
| Operating system | Windows 10 1809 or later (Cloud Files API) |
| Direction | Two-way: adds, edits, deletes and renames on any computer reach all others |
| Rooms | One room code can share many folders; at most 12 computers (signaling room limit) |
| Interface | Notification-area icon and menu, settings window, sync status in File Explorer |
| Backup | Optional: any S3-compatible storage |
| Web version | Join the same room from a browser: browse, download, upload, and share with other members |

## 3. Architecture

```
┌──────────── FolderSync (Go, single executable) ────────────┐
│ Notification-area icon / settings window                    │
│ Sync engine: index, version vectors, diff, conflicts, deletes│
│ Transport: PCP/1 peer (pion WebRTC) + piece exchange        │
│ File system: change notifications (ReadDirectoryChangesW)   │
│ File Explorer: Cloud Files API (placeholders, sync status)  │
│ Backup: S3-compatible API                                   │
└─────────────────────────────────────────────────────────────┘
        │ signaling (WSS, connection data only)
        ▼
   /api/drop/rooms/<room code>/socket
```

**Self-contained.** The app is a single `.exe` built with pure Go (no cgo). It
needs no Python, Java, .NET, VC++ runtime or WebView2, only what Windows
provides: the notification area, file change notifications, the Cloud Files API
(built in since Windows 10 1809), DPAPI and the standard file dialogs. WebRTC is
pion, in pure Go.

### 3.1 Detecting changes: immediate, but never half-written

- Every synced folder is watched with Windows change notifications
  (ReadDirectoryChangesW, including subfolders). A notification triggers a check
  of **that file** only, not a rescan of the folder.
- A file is indexed and announced to other computers only when both hold:
  - its size and modification time have not changed for 0.5 seconds;
  - no program holds it open for writing (opening it with "deny write" succeeds).

  An ordinary save goes out within about 0.5 seconds. A large file that is still
  being copied or downloaded is hashed once, after it is complete, so the flood
  of notifications while it is written does not cause repeated hashing and
  half-written content is never sent.
- After hashing, size and time are checked again; if the file changed meanwhile
  the result is discarded and the check repeats later. Large files are hashed in
  the background one after another without blocking other files.
- Files still being written are first announced with `sync-incoming` (name and
  current size), so other computers show them in File Explorer as syncing right
  away; the content follows when the write finishes.
- A file must be missing for 0.5 seconds before it counts as deleted: many
  programs save by writing a new file and renaming it over the old one, so the
  old file is briefly absent.
- When the notification buffer overflows (many changes at once) a full scan
  runs; a full scan also runs every 10 minutes to catch anything missed.

## 4. Protocol extension: `sync/1`

FolderSync peers handshake with `app: "drop"` and add `sync/1` to `caps`. Web
peers ignore capabilities and packets they do not know, so chat and file
transfer keep working in the same room. The packets below (control channel,
JSON) are exchanged only when both sides announce `sync/1`.

### 4.1 Folders

Each shared folder has a `folderId` (16 base64url characters, random at
creation) and a display name. A folder shared by any computer in the room is
synced by the others into their FolderSync root (by default
`%USERPROFILE%\FolderSync\<folder name>`); users can pick another location or
choose not to sync it.

### 4.2 File entries

| Field | Meaning |
| --- | --- |
| `path` | Relative path separated by `/`; must not contain `..`, drive letters, control characters or reserved Windows names |
| `size` | Bytes |
| `mtime` | Modification time (Unix milliseconds), for display only |
| `root` | Root hash of the content (PCP/1 §9.2); empty for deletions |
| `pieceSize` | Piece size (PCP/1 §7.3) |
| `deleted` | Whether this is a deletion record (tombstone) |
| `version` | Version vector: `{ device ID: counter }` |
| `by` | Name of the device that changed it last, for display only |

The device ID is a random value created at installation, not the peer ID
(which changes on every connection).

### 4.3 Packets

| t | Fields | Meaning |
| --- | --- | --- |
| `sync-folders` | `folders` | Folders I share or sync, `{ folderId, name, access? }`; `access` appears only for share-link folders (§4.6) |
| `sync-index-request` | `folderId`, `since` | Ask for the index; `since` is the last index sequence received from that peer, 0 for everything |
| `sync-index` | `folderId`, `entries`, `seq`, `more` | The index (or changes since `since`), at most 240 KiB each; `more` means another batch follows |
| `sync-changed` | `folderId`, `seq` | My index changed; fetch it with `sync-index-request` |
| `sync-incoming` | `folderId`, `files` | Files still being written, `{ path, size }`; the other side creates placeholders shown as syncing; an empty list means all are done |

File contents use the PCP/1 piece exchange (`manifest-request`, `have`,
`piece-request`, …). The sync `fileId` is `s` followed by the hex of the first
20 bytes of the root hash (PCP/1 §7.2 allows only letters, digits and `-`), so
identical content has the same ID in every folder on every computer, and any
holder can provide pieces.

### 4.4 Merge rules

An incoming entry is compared with the local entry for the same path by version
vector:

- The remote one is newer (dominates): take it, downloading the content or
  applying the deletion.
- The local one is newer: do nothing; the other side will fetch it from us.
- Concurrent (neither dominates):
  - both are deletions, or the content is identical: merge the version vectors;
  - one deleted, one modified: keep the modification;
  - different content: after merging the version vectors, the remote version
    becomes the file and the local one is renamed to
    `name (conflict device-name 2026-11-29 1530).ext` ("衝突" instead of
    "conflict" when the file's or the device's name has Chinese characters: the
    word depends on the names alone, so every computer writes the same);
    both are synced to everyone. The rule for choosing which copy keeps the name
    is the same on every computer (it compares device IDs), so all reach the same
    result.

Every local change (add, edit, delete) increments the device's own counter. A
rename is a delete of the old path plus an add of the new one; since the content
hash is the same, the new path needs no transfer.

### 4.5 Security

- The room code is the shared secret: codes generated by the service are 10
  random characters and 2 check characters (PCP/1 §4.1), so a mistyped or
  made-up code does not open a room. Old codes (no check) move to their new code
  when the settings load; a share link keeps its ID and joins the room of its ID
  plus the check.
- Every received path is validated and can never be written outside the synced
  folder.
- Every piece is verified by hash; wrong data from any peer is dropped.

### 4.6 Share links

A few files in a synced folder can become a separate link for someone else (who
needs no FolderSync, just a browser at `/foldersync/s/<link code>`).

- Each link is its own room with a code of 20 random characters (31 possible
  characters, about 99 bits) and 2 check characters, which cannot be guessed. The sharing computer joins that room
  with a separate engine that offers only the files in the link.
- That engine's folder is the original synced folder, restricted with `Only` to
  those files: only they are scanned, listed and served; other files never
  appear in its index and cannot be fetched by `fileId`. When the files come
  from several synced folders, each gets its own share folder (ID `sh` plus a hash).
- `access` is `read` or `edit`, enforced by the sharing computer, not by the page:
  - `read`: no change from members is accepted.
  - `edit`: only new versions of files in the link are accepted; new files and
    deletions are not. The page's "upload new version" sends the current version
    vector plus one, so it replaces the file directly; concurrent edits produce a
    conflict copy as in §4.4, and the copy is added to the link too.
- New versions are written into the original synced folder, and the room's own
  engine syncs them to the other computers like any local edit; edits from those
  computers show up in the link as well.
- Links can expire after 1, 7 or 30 days, or be stopped at any time; then the
  sharing computer leaves the room, the link stops working immediately and its
  index is deleted.
- Link members count toward the relay allowance (§4.7).

### 4.6.1 The web version is a full member

The web version (`/foldersync/<room>`, `/foldersync/s/<link>`) uses the PCP/1 §8
piece exchange:

- Downloaded and uploaded files are stored as pieces in the browser (OPFS) and
  shared with everyone in the room while the page is open. Downloads resume
  where they stopped; files are cleared after saving, and unsaved ones are kept
  for 30 days.
- Downloads ask every holder for pieces, rarest first. Computers hold whole files
  (known from their index); pages announce what they hold with `have`.
- Lists are passed on as well: a page forwards the folders it knows
  (`sync-folders` with `web: true`) and their entries to other pages, so after
  the original computer shuts down, newcomers still see the list and download
  from other members. Computers receive only entries changed on the web (with a
  `web-` device in the version vector); computers exchange their own entries
  themselves. Share-link entries not confirmed by the sharing computer are
  marked "passed on by another member".
- Several files or whole folders can be downloaded at once: straight into a
  folder the user chooses where the browser supports it, otherwise as one ZIP
  (stored, up to 4 GB). Uploads accept multiple files, whole folders and drag and drop.
- The desktop app also understands `have`: it requests pieces from pages that
  hold part of a file, downloads from several members at once, keeps verified
  pieces when interrupted (a hidden `.dropsync-part` file) and resumes later.

### 4.6.2 The web version keeps a full copy of the room

- While open, the page downloads every file in the room (small files first, 3 at
  a time), keeps them in the browser and shares them with other members; old
  versions that were replaced or deleted are cleaned up. "Sync all files
  automatically" can be turned off. When browser storage runs out, files that do
  not fit are skipped with a notice.
- "Save as" only copies a file out; the copy in the page stays and keeps being shared.
- The interface is a file explorer: folder tree, list or icon view, the state of
  every file (on this device / downloading / on other members or in storage /
  nobody has it right now), a context menu, drag-and-drop upload and a status bar.
- The status bar shows sync progress and the bandwidth used to share with
  others. "Pause sharing" stops serving other members (only your own uploads are
  still offered) for people who just want to manage files.
- Staying awake: while open the page keeps the screen on (Wake Lock);
  "background sync" plays silent audio so the page keeps running when a phone is
  locked or the page is in the background (the first time needs a tap on the page).

### 4.7 Relay allowance

The only thing the service pays for is relay traffic (TURN, used when a direct
connection fails). Limits:

- 8 relay credentials per network per day, each valid for one hour
  (`/api/drop/relay`).
- 200 MB per file over a relay (piece requests get `piece-reject` `relay_limit`).
- 2 GB per computer per day (UTC), the room and all share links together, both
  directions. After that, relayed requests get `piece-reject` `relay_quota`;
  direct connections keep working. The count is stored in `relay.json` and
  survives restarts.

## 5. File Explorer integration

Each synced folder is registered as a sync root with the Windows Cloud Files API
(`cldapi.dll`):

- Files the other side has and this computer does not: a placeholder is created
  (correct size, time and icon, content not yet downloaded), marked "not in
  sync", shown with the syncing icon.
- The sync engine downloads the content in the background into the placeholder
  and then marks it "in sync" (green check).
- If the user opens a placeholder before it is downloaded, Windows calls our
  callback and that file is downloaded first.
- Every file is fully downloaded to every computer (like "Always keep on this
  device"); there is no online-only mode.

## 6. Your own storage

Implemented in `internal/bucket` (pure-Go SigV4, checked against the test vectors
in the S3 documentation) and `internal/engine/cloud.go`.

- Configured in the desktop app only: endpoint, region (optional; detected for
  Amazon endpoints, `auto` otherwise), bucket, folder (prefix) and keys. The
  secret is stored encrypted with DPAPI. "Test and save" writes, reads back and
  deletes a small object, and sets CORS (GET/PUT/HEAD from the web version's
  origin); if CORS is refused the settings are still saved and the user is told
  to set it manually.
- By default the settings are passed to the other computers in the same room
  (`cloud-config`, computers only, never pages; the newest `updated` wins;
  disabling is passed on too).
- The room's engine uploads every file as it is to `<folder name>/<path>`
  (metadata carries the root hash), with the piece list in
  `.foldersync/pieces/<fileId>.json`; deleted files are deleted from storage
  too. A HEAD request comes first, and identical content is skipped, so several
  computers sharing one bucket do not upload twice.
- When a member can reach this computer only through a relay:
  - the computer answers its piece requests with `piece-reject` `use_cloud`; the
    member sends `cloud-request` and the computer answers `cloud-source`
    (signed download URLs for the file and its piece list, valid 3 days). Pages
    pass the links on to other pages and use them to answer others'
    `cloud-request`.
  - pages treat the storage as a source holding every piece (HTTP Range),
    ranked after direct members and before relayed ones; with a link, no pieces
    are requested from relayed members at all.
  - when a computer needs a file from a page it reaches only through a relay, it
    sends `cloud-put` (a signed upload URL for `.foldersync/incoming/<fileId>`,
    valid one hour); the page uploads and answers `cloud-put-done`, and the
    computer fetches the file from storage and deletes the temporary object. If
    the page cannot, it answers `cloud-put-failed` and the relay is used.
  - between computers: a computer with storage waits up to 10 minutes for the
    file to appear in storage before using the relay.
- Without storage, the relay allowance in §4.7 applies.

## 7. Settings window

- A native Windows window (`internal/ui`, made with plain Win32 controls in
  `internal/win/gui_windows.go`: list views, text boxes, buttons, drop-downs,
  the system font and DPI scaling), with pages on the left: General, Synced
  folders, Share links, Cloud storage, Connection.
- Folder and file pickers use the Windows IFileOpenDialog, owned by the settings
  window.
- Starting the app again brings up the running copy's settings window
  (`Local\<name>-Show` event).
- The notification-area menu has an "Open folder location" submenu listing every
  synced folder and the folders shared by other computers; "Add synced folder…"
  and "Share links…" open the matching page.
- Only a light theme for now.

## 8. Background program and automatic updates

- The app runs as two processes: the background program (`--service`: sync,
  sharing and updates; its settings API listens on 127.0.0.1 behind a secret
  path, and its address is written to `service.json` in the data folder) and,
  after sign-in, the notification-area icon with the settings window
  (`app.Remote` talks to the background program; pickers run in the interface
  and the chosen paths are sent with the request). The interface starts the
  background program if it is not running; there is only one per user
  (`service.lock`, an exclusive lock).
- Starting at boot: a Task Scheduler task (`win.CreateStartupTask`), triggered at
  boot and checked every 5 minutes (it exits immediately if already running),
  running as the installing user with S4U (no password, no sign-in needed), and
  restarted 1 minute after a failure. Creating it needs one administrator
  confirmation (asked at installation; if declined, the settings window offers
  "Enable background sync after boot"). The definition is validated with Task
  Scheduler's own parser (`TestStartupTaskDefinition`).
- So that it can be read before sign-in, the storage secret uses machine-scope
  DPAPI (`SecretMachine`; older user-scope secrets are converted when the app
  starts while signed in).
- Automatic updates (`internal/update`): one minute after start and every 6 hours
  the background program reads `downloads/foldersync-manifest.json` from the
  website. If the version is newer it downloads it, checks the size and SHA-256,
  renames the running program to `.old`, puts the new one in its place, starts it
  with `--service --after <pid>` and exits; the interface restarts with the new
  version when it sees the background program's version change. Only release
  builds in the installed location update themselves (not `-dev` builds or
  portable mode; `FOLDERSYNC_UPDATE_TEST` is for testing). The settings window
  has "Check for updates now".
- Uninstalling stops the background program and (after confirmation) deletes the
  startup task.
