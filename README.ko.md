# FolderSync

[English](README.md) · [繁體中文](README.zh-TW.md) · [简体中文](README.zh-CN.md) · [日本語](README.ja.md) · **한국어**

서버를 거치지 않는 무료 파일 동기화·공유 도구입니다(Windows, Mac, Linux). 폴더를 고르고 각 컴퓨터에서 같은 방 코드를 입력하면 폴더 내용이 같게 유지됩니다. 파일은 암호화된 연결로 컴퓨터끼리 직접 전송되며 서버에 저장되지 않습니다. 어떤 파일이든 브라우저에서 열리는 공유 링크로 만들 수 있습니다.

[다운로드 및 제품 페이지](https://streaming-cdn.ewin888.com/products/foldersync) ·
[웹 버전](https://streaming-cdn.ewin888.com/foldersync)

## 기능

- 여러 폴더의 양방향 동기화. 두 컴퓨터에서 같은 파일을 바꾸면 두 버전을 모두 남기고, 삭제된 파일은 먼저 이 컴퓨터의 휴지통으로 옮깁니다.
- 파일 탐색기에 동기화 상태를 바로 표시(Windows 클라우드 파일 API).
- 공유 링크: 몇 개의 파일을 하나의 링크로 묶고, 읽기 전용 또는 새 버전 업로드 허용을 선택하며 만료 기간도 정할 수 있습니다.
- 선택 사항: 내 S3 호환 스토리지. 파일을 그대로 백업하고, 직접 연결이 안 될 때 전송에도 사용합니다.
- 백그라운드 작업이 부팅 후 로그인 전부터 동기화를 시작하고, 새 버전이 나오면 자동으로 업데이트합니다.

## 작동 방식

- 앱이 서비스와 주고받는 것은 기기들이 서로를 찾는 데 필요한 정보(방 코드, 기기 이름, WebRTC 연결 정보)뿐입니다. 파일 내용은 WebRTC(DTLS 암호화)로 기기 사이에서 직접 전송됩니다. 직접 연결이 안 되면 암호화된 패킷이 릴레이를 거치지만, 릴레이는 내용을 읽을 수 없습니다. 자세한 내용은 [PRIVACY.ko.md](PRIVACY.ko.md)를 참고하세요.
- 프로토콜: [docs/PEER_CHANNEL_PROTOCOL.md](docs/PEER_CHANNEL_PROTOCOL.md)(영어), 설계: [docs/FOLDER_SYNC.md](docs/FOLDER_SYNC.md)(영어).
- 데스크톱 앱은 시스템 언어로 표시됩니다(한국어, 영어, 일본어, 중국어 등 12개 언어).

## 빌드

Windows와 Go 1.26이 필요합니다:

```powershell
./scripts/build.ps1
```

`dist/FolderSync.exe`(다른 소프트웨어가 필요 없는 단일 실행 파일)가 만들어집니다. 테스트: `go test ./...`.

## 설치와 제거

`FolderSync.msi`(Windows Installer, 현재 사용자만, 관리자 권한 불필요)로 설치합니다. 프로그램은 `%LOCALAPPDATA%\Programs\FolderSync`에 설치되고, 시작 메뉴 바로 가기를 만들어 로그인할 때 시작하며, 로그인 전부터 동기화하는 시작 작업을 만듭니다(Windows가 관리자 확인을 한 번 요청합니다). "설정 → 앱"에서 제거할 수 있으며, 동기화한 폴더와 파일은 그대로 남습니다.

## Mac과 Linux

Mac에서는 FolderSync 페이지에서 `FolderSync.dmg`를 내려받아(FolderSync.app, Apple 실리콘과 Intel 공용 프로그램 하나, `cmd/makemacapp` + `installer/make-dmg.sh`으로 생성하고 `installer/sign-mac.sh`로 Developer ID 서명과 Apple 공증) 앱을 여세요. 스스로 `~/Applications`에 복사되고, 로그인할 때 시작되며, 설정이 브라우저에서 열립니다. 앱 전체(서명된 `FolderSync-mac.zip`)로 자동 업데이트하므로 서명이 그대로 유지됩니다. 아래 명령은 Mac에서도 동작합니다.

Mac(macOS 12 이상) 또는 64비트 Linux(Intel/ARM)에서는 터미널에서 다음을 실행하세요. 스크립트가 이 컴퓨터용 프로그램을 내려받아 공개된 버전 목록과 크기·SHA-256을 대조한 뒤 내 계정에만 설치합니다(관리자 암호 불필요). Linux는 `~/.local/share/FolderSync`(명령은 `foldersync`), Mac은 `~/Applications/FolderSync.app`입니다. 백그라운드 프로그램이 동기화와 자동 업데이트를 맡고, 로그인할 때 시작되며, 설정은 브라우저에서 열립니다. 폴더는 전체 사본입니다(파일 탐색기 동기화 상태 아이콘 없음). 제거는 `foldersync --uninstall`(Mac: `~/Applications/FolderSync.app/Contents/MacOS/FolderSync --uninstall`)이며, 동기화한 폴더는 남습니다.

```sh
curl -fsSL https://streaming-cdn.ewin888.com/downloads/foldersync-install.sh | sh
```

Mac과 Linux 버전도 Windows에서 빌드할 수 있습니다(cgo 불필요). 예:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o FolderSync-linux-amd64 ./cmd/foldersync
```

## 라이선스

[MIT](LICENSE)
