//go:build windows

package ui

import "streaming-cdn-sync/internal/win"

// layout places the controls of the tab shown (96-DPI units) and hides the
// rest. Labels and buttons take the room their text needs, which differs a
// lot between languages.
func (v *window) layout(width, height int) {
	if width <= 0 || height <= 0 {
		return
	}
	v.lastWidth, v.lastHeight = width, height
	navWidth := 200
	for _, name := range v.sections {
		navWidth = max(navWidth, v.nav.TextWidth(name)+52)
	}
	v.nav.Move(0, 0, navWidth, height)
	current := max(0, v.nav.SelectedIndex())
	v.title.SetText(v.sections[current])
	v.title.Move(navWidth+28, 18, width-navWidth-56, 40)
	visible := map[*win.Control]bool{}
	show := func(controls ...*win.Control) {
		for _, c := range controls {
			visible[c] = true
		}
	}
	x, y, cw := navWidth+28, 72, width-navWidth-56
	right := x + cw
	bottom := height - 16
	inRoom := v.state.Room != ""

	// label shows wrapped text and returns the height it took.
	label := func(c *win.Control, x, y, width int) int {
		show(c)
		h := c.Height(width)
		c.Move(x, y, width, h)
		return h
	}
	// button shows a button and returns where the next one goes; before ends one at right.
	button := func(c *win.Control, x, y int) int {
		show(c)
		w := c.Width()
		c.Move(x, y, w, 30)
		return x + w + 10
	}
	before := func(c *win.Control, right, y int) int {
		show(c)
		w := c.Width()
		c.Move(right-w, y, w, 30)
		return right - w - 10
	}
	// widest: the room a column of labels needs.
	widest := func(labels ...*win.Control) int {
		w := 60
		for _, c := range labels {
			w = max(w, c.Width())
		}
		return w + 12
	}

	switch current {
	case TabGeneral:
		label(v.deviceHead, x, y, cw)
		y += 30
		column := widest(v.nameLabel)
		label(v.nameLabel, x, y+5, column)
		show(v.deviceName)
		v.deviceName.Move(x+column, y+2, 260, 26)
		button(v.renameDevice, x+column+270, y)
		y += 44
		label(v.roomHeading, x, y, cw)
		y += 30
		if !inRoom {
			y += label(v.roomIntro, x, y, cw) + 12
			button(v.createRoom, x, y)
			y += 44
			column := widest(v.joinLabel)
			label(v.joinLabel, x, y+5, column)
			show(v.roomInput)
			v.roomInput.Move(x+column, y+2, 200, 26)
			button(v.joinRoom, x+column+210, y)
			y += 44
		} else {
			show(v.roomCode, v.phoneQR, v.webLink)
			// The QR code for a phone on the right, the rest beside it.
			const qr = 172
			lw := cw - qr - 20
			top := y
			v.phoneQR.Move(right-qr, top, qr, qr)
			under := label(v.phoneLabel, right-qr, top+qr+4, qr)
			v.showPhoneQR(v.w.Pixels(qr))
			codeWidth := min(v.roomCode.Width()+16, lw-v.copyCode.Width()-10)
			v.roomCode.Move(x, y, codeWidth, 40)
			button(v.copyCode, x+codeWidth, y+5)
			y += 48
			y += label(v.roomNote, x, y, lw) + 12
			y += label(v.webLabel, x, y, lw) + 4
			v.webLink.Move(x, y, lw, 26)
			y += 34
			next := button(v.copyWeb, x, y)
			next = button(v.openWeb, next, y)
			if next+v.leaveRoom.Width() > x+lw {
				y += 38
				next = x
			}
			button(v.leaveRoom, next, y)
			y = max(y+42, top+qr+4+under+10)
		}
		y += label(v.summary, x, y, cw) + 18
		label(v.programHead, x, y, cw)
		y += 30
		h := label(v.version, x, y, before(v.checkUpdate, right, y)-x)
		y += max(h, 30) + 10
		if !v.state.Background {
			h = label(v.background, x, y, before(v.enableBackground, right, y)-x)
			y += max(h, 30) + 10
		} else {
			y += label(v.background, x, y, cw) + 10
		}
		// A check box's text wraps beside its box.
		show(v.errorReports)
		v.errorReports.Move(x, y, cw, v.errorReports.Height(cw-24)+6)

	case TabFolders:
		show(v.folders)
		y += label(v.folderIntro, x, y, cw) + 10
		placeWidth := cw - v.moveAccept.Width() - 10
		place := bottom - max(30, v.acceptRoot.Height(placeWidth))
		label(v.acceptRoot, x, place, placeWidth)
		before(v.moveAccept, right, place)
		buttons := place - 42
		button(v.removeFolder, button(v.openFolder, button(v.addFolder, x, buttons), buttons), buttons)
		v.folders.Move(x, y, cw, buttons-y-10)

	case TabShares:
		show(v.shares, v.shareGroup, v.link, v.shareName, v.access, v.expiry, v.files)
		y += label(v.shareIntro, x, y, cw) + 10
		v.shares.Move(x, y, cw, 118)
		y += 126
		button(v.stopShare, button(v.createShare, x, y), y)
		y += 40
		v.shareGroup.Move(x, y, cw, bottom-y)
		gx, gy, gr := x+12, y+24, right-12
		column := widest(v.linkLabel, v.shareNameLabel, v.accessLabel, v.expiryLabel)
		fx := gx + column
		label(v.linkLabel, gx, gy+5, column)
		v.link.Move(fx, gy+2, before(v.copyLink, gr, gy)-fx, 26)
		gy += 36
		label(v.shareNameLabel, gx, gy+5, column)
		v.shareName.Move(fx, gy+2, before(v.renameShare, gr, gy)-fx, 26)
		gy += 36
		label(v.accessLabel, gx, gy+5, column)
		v.access.Move(fx, gy+2, min(340, gr-fx), 26)
		gy += 36
		label(v.expiryLabel, gx, gy+5, column)
		v.expiry.Move(fx, gy+2, min(340, gr-fx), 26)
		gy += 38
		buttons := bottom - 40
		v.files.Move(gx, gy, gr-gx, buttons-gy-8)
		button(v.removeFile, button(v.addFiles, gx, buttons), buttons)

	case TabStorage:
		y += label(v.storageIntro, x, y, cw) + 14
		if v.state.Storage.Configured && !v.editingStorage {
			y += label(v.storageSummary, x, y, cw) + 8
			y += label(v.storageStatus, x, y, cw) + 12
			button(v.disableStorage, button(v.editStorage, x, y), y)
			y += 44
		} else {
			column := widest(v.storageLabels[:]...)
			for index := range v.storageLabels {
				show(v.storageFields[index])
				label(v.storageLabels[index], x, y+4, column)
				v.storageFields[index].Move(x+column, y, cw-column, 26)
				y += 34
			}
			show(v.storageShare)
			h := v.storageShare.Height(cw-column-24) + 6
			v.storageShare.Move(x+column, y, cw-column, h)
			y += h + 10
			next := button(v.saveStorage, x+column, y)
			if v.state.Storage.Configured {
				button(v.cancelStorage, next, y)
			}
			y += 42
		}
		label(v.storageNote, x, y, cw)

	case TabDevices:
		show(v.devices)
		y += label(v.devicesNote, x, y, cw) + 10
		// From the bottom up: the relay's line, the check and its button.
		relayTop := bottom - v.relay.Height(cw)
		label(v.relay, x, relayTop, cw)
		routesTop := relayTop - 12 - v.routes.Height(cw)
		label(v.routes, x, routesTop, cw)
		button(v.checkNet, x, routesTop-38)
		v.devices.Move(x, y, cw, max(60, routesTop-38-y-10))
	}
	for _, page := range v.pages {
		for _, c := range page {
			c.Show(visible[c])
		}
	}
}
