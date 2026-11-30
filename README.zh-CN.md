# FolderSync

[English](README.md) · [繁體中文](README.zh-TW.md) · **简体中文** · [日本語](README.ja.md) · [한국어](README.ko.md)

免费、不经服务器的 Windows 文件同步与分享。选好文件夹，在每台电脑输入同一个房间代码，文件夹就会保持一致；文件以加密连接从一台电脑直接传到另一台，不会存放在任何服务器上。任何文件都能做成分享链接，用浏览器打开。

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
- 程序界面目前为繁体中文。

## 构建

需要 Go 1.26 与 Windows：

```powershell
./scripts/build.ps1
```

生成 `dist/FolderSync.exe`（单一可执行文件，不需要其他软件）。测试：`go test ./...`。

## 安装与卸载

运行 `FolderSync.exe` 会安装到 `%LOCALAPPDATA%\Programs\FolderSync`，在开始菜单创建快捷方式，并询问是否创建开机任务（需要管理员确认一次）。从“设置 → 应用”卸载，或运行 `FolderSync.exe --uninstall`；同步过的文件夹和文件都会保留在原处。

## 许可

[MIT](LICENSE)
