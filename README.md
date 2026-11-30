# FolderSync

Free, serverless file sync and sharing for Windows. Choose folders, enter the
same room code on each computer, and they stay the same; files go directly
from one computer to another over an encrypted connection and are never
stored on a server. Any file can become a share link that opens in a browser.

[下載與說明（官網）](https://streaming-cdn.ewin888.com/products/foldersync) ·
[網頁版](https://streaming-cdn.ewin888.com/foldersync)

## 功能

- 雙向同步多個資料夾，衝突時兩個版本都保留，刪除的檔案先移到這台電腦的回收區。
- 檔案總管裡直接顯示同步狀態（Windows 雲端檔案 API）。
- 分享連結：幾個檔案做成一個連結，唯讀或可上傳新版本，可設到期。
- 選填：使用者自己的 S3 相容儲存空間，檔案照原樣備份；無法直接連線時改從這裡傳。
- 背景程式在開機後、登入前就開始同步；有新版本時自動更新。

## 運作方式

- 程式只向服務交換「讓裝置找到彼此」的連線資訊（房間代碼、裝置名稱、WebRTC 連線描述）；檔案內容在裝置之間以 WebRTC（DTLS 加密）直接傳送。兩台裝置無法直接連線時，加密的封包經由中繼轉送，中繼無法解讀內容。詳見 [PRIVACY.md](PRIVACY.md)。
- 協定規格：[docs/PEER_CHANNEL_PROTOCOL.md](docs/PEER_CHANNEL_PROTOCOL.md)；設計：[docs/FOLDER_SYNC.md](docs/FOLDER_SYNC.md)。

## 建置

需要 Go 1.26 與 Windows：

```powershell
./scripts/build.ps1 -Version 0.5.1
```

產出 `dist/FolderSync.exe`（單一執行檔，不需要其他軟體）。測試：`go test ./...`。

## 安裝與移除

執行 `FolderSync.exe` 會安裝到 `%LOCALAPPDATA%\Programs\FolderSync`，在開始功能表建立捷徑，並詢問是否建立開機工作（需要系統管理員確認一次）。從「設定 → 應用程式」移除，或執行 `FolderSync.exe --uninstall`；同步過的資料夾和檔案都會留在原處。

## 授權

[MIT](LICENSE)
