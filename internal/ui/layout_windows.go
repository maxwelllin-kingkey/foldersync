//go:build windows

package ui

import "streaming-cdn-sync/internal/win"

// layout places the controls of the tab shown (96-DPI units) and hides the rest.
func (v *window) layout(width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	v.lastWidth, v.lastHeight = width, height
	const navWidth = 200
	v.nav.Move(0, 0, navWidth, height)
	current := max(0, v.nav.SelectedIndex())
	v.title.SetText(sections[current])
	v.title.Move(navWidth+28, 18, width-navWidth-56, 40)
	px, py, pw, ph := navWidth+12, 64, width-navWidth-24, height-64-8
	visible := map[*win.Control]bool{}
	show := func(controls ...*win.Control) {
		for _, c := range controls {
			visible[c] = true
		}
	}
	x, y, cw := px+16, py+12, pw-32
	bottom := py + ph - 12
	inRoom := v.state.Room != ""

	switch current {
	case TabGeneral:
		show(v.deviceHead, v.nameLabel, v.deviceName, v.renameDevice, v.roomHeading, v.summary)
		v.deviceHead.Move(x, y, cw, 24)
		y += 32
		v.nameLabel.Move(x, y+4, 60, 20)
		v.deviceName.Move(x+64, y, 260, 26)
		v.renameDevice.Move(x+334, y-1, 80, 28)
		y += 46
		v.roomHeading.Move(x, y, cw, 24)
		y += 32
		if !inRoom {
			show(v.roomIntro, v.createRoom, v.joinLabel, v.roomInput, v.joinRoom)
			v.roomIntro.Move(x, y, cw, 40)
			y += 46
			v.createRoom.Move(x, y, 140, 30)
			y += 46
			v.joinLabel.Move(x, y+4, 160, 20)
			v.roomInput.Move(x+164, y, 200, 26)
			v.joinRoom.Move(x+374, y-1, 80, 28)
			y += 46
		} else {
			show(v.roomCode, v.copyCode, v.roomNote, v.phoneQR, v.phoneLabel, v.webLabel, v.webLink, v.copyWeb, v.openWeb, v.leaveRoom)
			// The QR code for a phone on the right, the rest beside it.
			const qr = 172
			lw := cw - qr - 20
			top := y
			v.phoneQR.Move(x+cw-qr, top, qr, qr)
			v.phoneLabel.Move(x+cw-qr, top+qr+4, qr, 22)
			v.showPhoneQR(v.w.Pixels(qr))
			v.roomCode.Move(x, y, min(360, lw-110), 44)
			v.copyCode.Move(x+min(370, lw-100), y+7, 100, 30)
			y += 54
			v.roomNote.Move(x, y, lw, 40)
			y += 48
			v.webLabel.Move(x, y, lw, 20)
			y += 24
			v.webLink.Move(x, y, lw-220, 26)
			v.copyWeb.Move(x+lw-210, y-1, 100, 28)
			v.openWeb.Move(x+lw-100, y-1, 100, 28)
			y += 46
			v.leaveRoom.Move(x, y, 120, 30)
			y = max(y+46, top+qr+34)
		}
		v.summary.Move(x, y, cw, 40)
		y += 44
		show(v.programHead, v.version, v.checkUpdate, v.background)
		v.programHead.Move(x, y, cw, 24)
		y += 32
		v.version.Move(x, y+5, cw-150, 40)
		v.checkUpdate.Move(x+cw-140, y, 140, 30)
		y += 40
		v.background.Move(x, y+5, cw-210, 40)
		if !v.state.Background {
			show(v.enableBackground)
			v.enableBackground.Move(x+cw-200, y, 200, 30)
		}
		y += 40
		show(v.errorReports)
		v.errorReports.Move(x, y, cw, 24)

	case TabFolders:
		show(v.folderIntro, v.folders, v.addFolder, v.openFolder, v.removeFolder, v.acceptRoot, v.moveAccept)
		v.folderIntro.Move(x, y, cw, 36)
		y += 42
		buttons := bottom - 82
		v.folders.Move(x, y, cw, buttons-y-10)
		v.addFolder.Move(x, buttons, 130, 30)
		v.openFolder.Move(x+140, buttons, 140, 30)
		v.removeFolder.Move(x+290, buttons, 110, 30)
		v.acceptRoot.Move(x, buttons+40, cw-130, 40)
		v.moveAccept.Move(x+cw-120, buttons+42, 120, 30)

	case TabShares:
		show(v.shareIntro, v.shares, v.createShare, v.stopShare, v.shareGroup, v.linkLabel, v.link, v.copyLink,
			v.shareNameLabel, v.shareName, v.renameShare, v.accessLabel, v.access, v.expiryLabel, v.expiry, v.files, v.addFiles, v.removeFile)
		v.shareIntro.Move(x, y, cw, 36)
		y += 42
		v.shares.Move(x, y, cw, 140)
		y += 148
		v.createShare.Move(x, y, 140, 30)
		v.stopShare.Move(x+150, y, 110, 30)
		y += 40
		v.shareGroup.Move(x, y, cw, bottom-y)
		gx, gy, gw := x+12, y+26, cw-24
		v.linkLabel.Move(gx, gy+4, 60, 20)
		v.link.Move(gx+64, gy, gw-64-110, 26)
		v.copyLink.Move(gx+gw-100, gy-1, 100, 28)
		gy += 36
		v.shareNameLabel.Move(gx, gy+4, 60, 20)
		v.shareName.Move(gx+64, gy, 220, 26)
		v.renameShare.Move(gx+292, gy-1, 70, 28)
		v.accessLabel.Move(gx+380, gy+4, 40, 20)
		v.access.Move(gx+424, gy, gw-424, 26)
		gy += 36
		v.expiryLabel.Move(gx, gy+4, 60, 20)
		v.expiry.Move(gx+64, gy, 298, 26)
		gy += 36
		buttons := bottom - 42
		v.files.Move(gx, gy, gw, buttons-gy-8)
		v.addFiles.Move(gx, buttons, 110, 30)
		v.removeFile.Move(gx+120, buttons, 150, 30)

	case TabStorage:
		show(v.storageIntro, v.storageNote)
		v.storageIntro.Move(x, y, cw, 80)
		y += 88
		if v.state.Storage.Configured && !v.editingStorage {
			show(v.storageSummary, v.storageStatus, v.editStorage, v.disableStorage)
			v.storageSummary.Move(x, y, cw, 40)
			y += 46
			v.storageStatus.Move(x, y, cw, 40)
			y += 48
			v.editStorage.Move(x, y, 100, 30)
			v.disableStorage.Move(x+110, y, 100, 30)
			y += 44
		} else {
			for index := range v.storageLabels {
				show(v.storageLabels[index], v.storageFields[index])
				v.storageLabels[index].Move(x, y+4, 150, 20)
				v.storageFields[index].Move(x+160, y, cw-160, 26)
				y += 34
			}
			show(v.storageShare, v.saveStorage)
			v.storageShare.Move(x+160, y, cw-160, 24)
			y += 34
			v.saveStorage.Move(x+160, y, 120, 30)
			if v.state.Storage.Configured {
				show(v.cancelStorage)
				v.cancelStorage.Move(x+290, y, 80, 30)
			}
			y += 42
		}
		v.storageNote.Move(x, y, cw, 40)

	case TabDevices:
		show(v.devicesNote, v.devices, v.checkNet, v.routes, v.relay)
		v.devicesNote.Move(x, y, cw, 36)
		y += 42
		relayTop := bottom - 64
		routesHeight := 64
		if v.state.Network.Routes != nil {
			routesHeight = 196 // nine lines and a verdict of two
		}
		routesTop := relayTop - 8 - routesHeight
		checkTop := routesTop - 38
		v.devices.Move(x, y, cw, max(60, checkTop-y-10))
		v.checkNet.Move(x, checkTop, 150, 30)
		v.routes.Move(x, routesTop, cw, routesHeight)
		v.relay.Move(x, relayTop, cw, 60)
	}
	for _, page := range v.pages {
		for _, c := range page {
			c.Show(visible[c])
		}
	}
}
