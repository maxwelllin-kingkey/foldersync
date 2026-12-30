# FolderSync

[English](README.md) · [繁體中文](README.zh-TW.md) · [简体中文](README.zh-CN.md) · **日本語** · [한국어](README.ko.md)

無料で、サーバーを経由しないファイル同期・共有ツールです（Windows・Mac・Linux）。フォルダーを選び、各パソコンで同じルームコードを入力するだけで、フォルダーの内容がそろいます。ファイルは暗号化された接続でパソコン同士で直接やり取りされ、サーバーには保存されません。どのファイルもブラウザーで開ける共有リンクにできます。

[ダウンロードと製品ページ](https://streaming-cdn.ewin888.com/products/foldersync) ·
[Web 版](https://streaming-cdn.ewin888.com/foldersync)

## 機能

- 複数フォルダーの双方向同期。同じファイルが同時に変更された場合は両方のバージョンを残し、削除されたファイルはまずこのパソコンのごみ箱に移します。
- エクスプローラーに同期状態を直接表示（Windows クラウド ファイル API）。
- 共有リンク：いくつかのファイルを 1 つのリンクにまとめ、読み取り専用か新しいバージョンのアップロード可を選べます。有効期限も設定できます。
- オプション：自分の S3 互換ストレージ。ファイルをそのままバックアップし、直接接続できないときの転送にも使います。
- バックグラウンドのタスクが起動後、サインイン前から同期を始め、新しいバージョンが出ると自動更新します。

## しくみ

- アプリがサービスとやり取りするのは、端末同士が互いを見つけるための情報（ルームコード、端末名、WebRTC の接続情報）だけです。ファイルの内容は WebRTC（DTLS 暗号化）で端末間を直接転送されます。直接接続できない場合は暗号化されたパケットがリレーを通りますが、リレーは内容を読めません。詳しくは [PRIVACY.ja.md](PRIVACY.ja.md) をご覧ください。
- プロトコル：[docs/PEER_CHANNEL_PROTOCOL.md](docs/PEER_CHANNEL_PROTOCOL.md)（英語）、設計：[docs/FOLDER_SYNC.md](docs/FOLDER_SYNC.md)（英語）。
- デスクトップアプリはシステムの言語で表示されます（日本語、英語、中国語、韓国語など 12 言語）。

## ビルド

Windows と Go 1.26 が必要です：

```powershell
./scripts/build.ps1
```

`dist/FolderSync.exe`（ほかのソフトウェアが不要な単一の実行ファイル）が作られます。テストは `go test ./...` です。

## インストールと削除

`FolderSync.msi`（Windows Installer、現在のユーザーのみ、管理者権限は不要）でインストールします。プログラムは `%LOCALAPPDATA%\Programs\FolderSync` に置かれ、スタートメニューにショートカットを作成してサインイン時に起動し、サインイン前から同期する起動時タスクを作成します（Windows が管理者の確認を 1 回求めます）。「設定 → アプリ」から削除できます。同期したフォルダーとファイルはそのまま残ります。

## Mac と Linux

Mac では FolderSync のページから `FolderSync.dmg` をダウンロードし（FolderSync.app、Apple シリコンと Intel 共通の 1 つのプログラム、`cmd/makemacapp` + `installer/make-dmg.sh` で作成し、`installer/sign-mac.sh` で Developer ID 署名と Apple の公証）、アプリを開きます。自分で `~/Applications` にコピーされ、サインイン時に起動し、設定がブラウザーで開きます。アプリ全体（署名済みの `FolderSync-mac.zip`）で自動更新するので、署名はそのまま保たれます。下のコマンドは Mac でも使えます。

Mac（macOS 12 以降）または 64 ビット Linux（Intel / ARM）では、ターミナルで次を実行します。スクリプトはこのパソコン用のプログラムをダウンロードし、公開しているバージョン一覧とサイズ・SHA-256 を照合して、あなたのアカウントにだけインストールします（管理者パスワード不要）。Linux は `~/.local/share/FolderSync`（コマンドは `foldersync`）、Mac は `~/Applications/FolderSync.app` です。バックグラウンドのプログラムが同期と自動更新を行い、サインイン時に起動し、設定はブラウザーで開きます。フォルダーは完全なコピーです（エクスプローラーの同期状態アイコンはありません）。削除は `foldersync --uninstall`（Mac: `~/Applications/FolderSync.app/Contents/MacOS/FolderSync --uninstall`）で、同期したフォルダーは残ります。

```sh
curl -fsSL https://streaming-cdn.ewin888.com/downloads/foldersync-install.sh | sh
```

Mac と Linux 版も Windows 上でビルドできます（cgo 不要）。例:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o FolderSync-linux-amd64 ./cmd/foldersync
```

## ライセンス

[MIT](LICENSE)
