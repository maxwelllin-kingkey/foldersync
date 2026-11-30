# 隐私说明

[English](PRIVACY.md) · [繁體中文](PRIVACY.zh-TW.md) · **简体中文** · [日本語](PRIVACY.ja.md) · [한국어](PRIVACY.ko.md)

FolderSync 不会把你的文件发送到或存放在任何服务器上。

## 发送给服务的数据

为了让同一个房间的设备找到彼此，程序会连接到 `streaming-cdn.ewin888.com`，发送：

- 房间代码（或分享链接的代码）与这台设备的名称；
- 建立 WebRTC 连接所需的描述（SDP、ICE 候选地址），由服务转给同房间的其他设备；
- 无法直接连接时，获取中继的临时凭证。

服务不记录文件名称、文件内容或文件夹结构。文件列表与内容只在房间里的设备之间直接传送（DTLS 加密）；经由中继时，中继只转发无法解读的加密数据包。

## 自动更新

程序会定期读取 `https://streaming-cdn.ewin888.com/downloads/foldersync-manifest.json` 检查是否有新版本，下载后核对大小与 SHA-256 才会安装。

## 你自己的存储空间

如果你设置了 S3 兼容存储空间，文件会按原样上传到你的存储空间；密钥只存在你的电脑上（以 Windows DPAPI 加密），不会发送给服务或网页。
