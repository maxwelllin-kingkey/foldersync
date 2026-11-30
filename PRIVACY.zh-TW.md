# 隱私說明

[English](PRIVACY.md) · **繁體中文** · [简体中文](PRIVACY.zh-CN.md) · [日本語](PRIVACY.ja.md) · [한국어](PRIVACY.ko.md)

FolderSync 不會把你的檔案送到或存放在任何伺服器上。

## 送到服務的資料

為了讓同一個房間的裝置找到彼此，程式會連線到 `streaming-cdn.ewin888.com`，送出：

- 房間代碼（或分享連結的代碼）與這台裝置的名稱；
- 建立 WebRTC 連線所需的描述（SDP、ICE 候選位址），由服務轉給同房間的其他裝置；
- 無法直接連線時，取得中繼的臨時憑證。

服務不記錄檔案名稱、檔案內容或資料夾結構。檔案清單與內容只在房間裡的裝置之間直接傳送（DTLS 加密）；經由中繼時，中繼只轉送無法解讀的加密封包。

## 自動更新

程式會定期讀取 `https://streaming-cdn.ewin888.com/downloads/foldersync-manifest.json` 確認是否有新版本，下載後比對大小與 SHA-256 才會安裝。

## 你自己的儲存空間

如果你設定了 S3 相容儲存空間，檔案會照原樣上傳到你的儲存空間；金鑰只存在你的電腦上（以 Windows DPAPI 加密），不會送到服務或網頁。
