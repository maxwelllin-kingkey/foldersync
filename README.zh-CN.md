# FolderSync

[English](README.md) · [繁體中文](README.zh-TW.md) · **简体中文** · [日本語](README.ja.md) · [한국어](README.ko.md)

免费、不经服务器的文件同步与分享，支持 Windows、Mac 与 Linux。选好文件夹，在每台电脑输入同一个房间代码，文件夹就会保持一致；文件以加密连接从一台电脑直接传到另一台，不会存放在任何服务器上。任何文件都能做成分享链接，用浏览器打开。

[下载与说明（官网）](https://streaming-cdn.ewin888.com/products/foldersync) ·
[网页版](https://streaming-cdn.ewin888.com/foldersync)

## 功能

- 双向同步多个文件夹，冲突时两个版本都保留，删除的文件先移到这台电脑的回收站。
- 在文件资源管理器里直接显示同步状态（Windows 云文件 API）。
- 分享链接：几个文件做成一个链接，只读或可上传新版本，可设置过期时间。
- 可选：使用自己的 S3 兼容存储空间，文件按原样备份；无法直接连接时改从这里传输。
- 后台程序在开机后、登录前就开始同步；有新版本时自动更新。

## 工作原理

- 程序只向服务交换“让设备找到彼此”的连接信息（房间代码、设备名称、WebRTC 连接描述）；文件内容在设备之间以 WebRTC（DTLS 加密）直接传送。两台设备无法直接连接时，加密的数据包经由中继转发，中继无法解读内容。详见 [PRIVACY.zh-CN.md](PRIVACY.zh-CN.md)。
- 协议规范：[docs/PEER_CHANNEL_PROTOCOL.md](docs/PEER_CHANNEL_PROTOCOL.md)（英文）；设计：[docs/FOLDER_SYNC.md](docs/FOLDER_SYNC.md)（英文）。
- 桌面程序跟随系统语言显示（简体中文、繁体中文、英文、日文、韩文等 12 种语言）。

## 构建

需要 Go 1.26 与 Windows：

```powershell
./scripts/build.ps1
```

生成 `dist/FolderSync.exe`（单一可执行文件，不需要其他软件）。测试：`go test ./...`。

## 安装与卸载

用 `FolderSync.msi` 安装（Windows Installer，只为当前用户安装，不需要管理员）：程序放在 `%LOCALAPPDATA%\Programs\FolderSync`，创建开始菜单快捷方式并在登录时启动，接着创建开机任务（登录前也同步；Windows 会请你以管理员身份确认一次）。从“设置 → 应用”卸载；同步过的文件夹和文件都会保留在原处。

## Mac 与 Linux

Mac 从 FolderSync 页面下载 `FolderSync.dmg`（FolderSync.app，Apple 芯片与 Intel 共用一个程序，由 `cmd/makemacapp` + `installer/make-dmg.sh` 生成，并由 `installer/sign-mac.sh` 以 Developer ID 签名、经 Apple 公证），打开 App 即可：它会自己复制到 `~/Applications`、登录时启动，并在浏览器打开设置页。它以整个 App（已签名的 `FolderSync-mac.zip`）自动更新，签名因此一直保留。下面的命令在 Mac 上也能用。

Mac（macOS 12 以上）或 64 位 Linux（Intel／ARM）在终端执行下面这行。脚本会下载适合这台电脑的程序，用公布的版本清单核对大小与 SHA-256，只安装到你的账号（不需要管理员密码）：Linux 装在 `~/.local/share/FolderSync`，命令是 `foldersync`；Mac 装成 `~/Applications/FolderSync.app`。后台程序负责同步与自动更新、登录时启动，设置页在浏览器打开。文件夹是完整副本（没有资源管理器的同步状态图标）。卸载：`foldersync --uninstall`（Mac：`~/Applications/FolderSync.app/Contents/MacOS/FolderSync --uninstall`），同步的文件夹会保留。

```sh
curl -fsSL https://streaming-cdn.ewin888.com/downloads/foldersync-install.sh | sh
```

Mac 与 Linux 版也能在 Windows 上构建（不用 cgo），例如：

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o FolderSync-linux-amd64 ./cmd/foldersync
```

## 许可

[MIT](LICENSE)
