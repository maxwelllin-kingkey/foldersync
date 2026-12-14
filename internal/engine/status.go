package engine

import "sort"

// Status is what the app shows: who is connected and what is still moving.
type Status struct {
	Devices []DeviceStatus `json:"devices"`
	Folders []FolderStatus `json:"folders"`
	// Pending counts files waiting to download (or to be deleted) here, all folders.
	Pending int `json:"pending"`
	// RelayUsed / RelayLimit: today's relayed bytes on this device, and its allowance.
	RelayUsed  int64       `json:"relayUsed"`
	RelayLimit int64       `json:"relayLimit"`
	Cloud      CloudStatus `json:"cloud"`
	// Served counts the file pieces sent to other devices since the engine
	// started, ServedBytes their bytes; FetchedBytes, the bytes of the pieces
	// they sent here.
	Served       int64 `json:"served"`
	ServedBytes  int64 `json:"servedBytes"`
	FetchedBytes int64 `json:"fetchedBytes"`
	// InRoom: in the room now; Others: how many others are there (connected or still being reached).
	InRoom bool `json:"inRoom"`
	Others int  `json:"others"`
}

// DeviceStatus is one connected device.
type DeviceStatus struct {
	Name    string `json:"name"`
	Relayed bool   `json:"relayed"`
}

// FolderStatus is one synced folder.
type FolderStatus struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Files    int    `json:"files"`
	Pending  int    `json:"pending"`
	Incoming int    `json:"incoming"`
}

// Status reports the engine's state now.
func (e *Engine) Status() Status {
	var status Status
	status.RelayUsed, status.RelayLimit = e.config.Relay.Usage()
	status.Cloud = e.cloudStatus()
	status.Served, status.ServedBytes = e.transfers.served.Load(), e.transfers.servedBytes.Load()
	status.FetchedBytes = e.transfers.fetchedBytes.Load()
	if e.room != nil {
		status.InRoom, status.Others = e.room.Presence()
	}
	for _, peer := range e.syncPeers() {
		e.mu.Lock()
		name := peer.name
		e.mu.Unlock()
		if name == "" {
			name = peer.peer.Name
		}
		status.Devices = append(status.Devices, DeviceStatus{Name: name, Relayed: peer.peer.Relayed()})
	}
	sort.Slice(status.Devices, func(i, j int) bool { return status.Devices[i].Name < status.Devices[j].Name })
	pending := e.transfers.pending()
	for _, folder := range e.folderList() {
		files := 0
		for _, record := range folder.index.All() {
			if !record.Deleted {
				files++
			}
		}
		folder.mu.Lock()
		incoming := 0
		for _, list := range folder.incoming {
			incoming += len(list)
		}
		folder.mu.Unlock()
		incoming += len(folder.index.Incoming())
		status.Folders = append(status.Folders, FolderStatus{
			ID: folder.config.ID, Name: folder.config.Name, Path: folder.config.Path,
			Files: files, Pending: len(pending[folder.config.ID]), Incoming: incoming,
		})
		status.Pending += len(pending[folder.config.ID])
	}
	return status
}

// Folders lists the synced folders (configured and accepted).
func (e *Engine) Folders() []FolderConfig {
	list := []FolderConfig{}
	for _, folder := range e.folderList() {
		folder.mu.Lock()
		config := folder.config
		folder.mu.Unlock()
		list = append(list, config)
	}
	return list
}
