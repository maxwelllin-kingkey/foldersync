# FolderSync

[English](README.md) · **繁體中文** · [简体中文](README.zh-CN.md) · [日本語](README.ja.md) · [한국어](README.ko.md)

免費、不經伺服器的檔案同步與分享，支援 Windows、Mac 與 Linux。選好資料夾，在每台電腦輸入同一個房間代碼，資料夾就會保持一致；檔案以加密連線從一台電腦直接傳到另一台，不會存放在任何伺服器上。任何檔案都能做成分享連結，用瀏覽器開啟。

[下載與說明（官網）](https://streaming-cdn.ewin888.com/products/foldersync) ·
[網頁版](https://streaming-cdn.ewin888.com/foldersync)

## 功能

- 雙向同步多個資料夾，衝突時兩個版本都保留，刪除的檔案先移到這台電腦的資源回收筒。
- 檔案總管裡直接顯示同步狀態（Windows 雲端檔案 API）。
- 分享連結：幾個檔案做成一個連結，唯讀或可上傳新版本，可設到期。
- 選填：使用者自己的 S3 相容儲存空間，檔案照原樣備份；無法直接連線時改從這裡傳。
- 背景程式在開機後、登入前就開始同步；有新版本時自動更新。

## 運作方式

- 程式只向服務交換「讓裝置找到彼此」的連線資訊（房間代碼、裝置名稱、WebRTC 連線描述）；檔案內容在裝置之間以 WebRTC（DTLS 加密）直接傳送。兩台裝置無法直接連線時，加密的封包經由中繼轉送，中繼無法解讀內容。詳見 [PRIVACY.zh-TW.md](PRIVACY.zh-TW.md)。
- 協定規格：[docs/PEER_CHANNEL_PROTOCOL.zh-TW.md](docs/PEER_CHANNEL_PROTOCOL.zh-TW.md)；設計：[docs/FOLDER_SYNC.zh-TW.md](docs/FOLDER_SYNC.zh-TW.md)。

## 建置

需要 Go 1.26 與 Windows：

```powershell
./scripts/build.ps1
```

產出 `dist/FolderSync.exe`（單一執行檔，不需要其他軟體）。測試：`go test ./...`。

## 安裝與移除

用 `FolderSync.msi` 安裝（Windows Installer，只裝給目前的使用者，不需要系統管理員）：程式放在 `%LOCALAPPDATA%\Programs\FolderSync`，建立開始功能表捷徑並在登入時啟動，接著建立開機工作（登入前也同步；Windows 會請你以系統管理員身分確認一次）。從「設定 → 應用程式」移除；同步過的資料夾和檔案都會留在原處。

## Mac 與 Linux

Mac 從 FolderSync 頁面下載 `FolderSync.dmg`（FolderSync.app，Apple 晶片與 Intel 共用一個程式，由 `cmd/makemacapp` + `installer/make-dmg.sh` 產生，並由 `installer/sign-mac.sh` 以 Developer ID 簽章、經 Apple 公證），打開 App 即可：它會自己複製到 `~/Applications`、登入時啟動，並在瀏覽器打開設定頁。它以整個 App（已簽章的 `FolderSync-mac.zip`）自動更新，簽章因此一直保留。下面的指令在 Mac 上也能用。

Mac（macOS 12 以上）或 64 位元 Linux（Intel／ARM）在終端機執行下面這行。腳本會下載適合這台電腦的程式，用公布的版本清單核對大小與 SHA-256，只安裝到您的帳號（不需要系統管理員密碼）：Linux 裝在 `~/.local/share/FolderSync`，指令是 `foldersync`；Mac 裝成 `~/Applications/FolderSync.app`。背景程式負責同步與自動更新、登入時啟動，設定頁在瀏覽器開啟。資料夾是完整副本（沒有檔案總管的同步狀態圖示）。移除：`foldersync --uninstall`（Mac：`~/Applications/FolderSync.app/Contents/MacOS/FolderSync --uninstall`），同步的資料夾會保留。

```sh
curl -fsSL https://streaming-cdn.ewin888.com/downloads/foldersync-install.sh | sh
```

Mac 與 Linux 版也能在 Windows 上建置（不用 cgo），例如：

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o FolderSync-linux-amd64 ./cmd/foldersync
```

## 授權

[MIT](LICENSE)
