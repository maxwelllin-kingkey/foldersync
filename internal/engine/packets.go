package engine

import "streaming-cdn-sync/internal/index"

// The sync/1 control packets (docs/FOLDER_SYNC.md §4.3).

type folderInfo struct {
	FolderID string `json:"folderId"`
	Name     string `json:"name"`
	// Access: "" for a synced folder; "read" or "edit" for a share link's.
	Access string `json:"access,omitempty"`
}

type syncFolders struct {
	T          string       `json:"t"`
	Device     string       `json:"device"`
	DeviceName string       `json:"deviceName"`
	Folders    []folderInfo `json:"folders"`
	// Web: the member is a web page (it never gets the storage settings).
	Web bool `json:"web,omitempty"`
}

type syncIndexRequest struct {
	T        string `json:"t"`
	FolderID string `json:"folderId"`
	Since    uint64 `json:"since"`
}

type syncIndex struct {
	T        string        `json:"t"`
	FolderID string        `json:"folderId"`
	Entries  []index.Entry `json:"entries"`
	Seq      uint64        `json:"seq"`
	More     bool          `json:"more"`
}

type syncChanged struct {
	T        string `json:"t"`
	FolderID string `json:"folderId"`
	Seq      uint64 `json:"seq"`
}

type syncIncoming struct {
	T        string           `json:"t"`
	FolderID string           `json:"folderId"`
	Files    []index.Incoming `json:"files"`
}

// The PCP/1 content packets (§6.3, §8).

type manifestRequest struct {
	T      string `json:"t"`
	FileID string `json:"fileId"`
}

type manifest struct {
	T      string   `json:"t"`
	FileID string   `json:"fileId"`
	Hashes []string `json:"hashes"`
}

type pieceRequest struct {
	T         string `json:"t"`
	FileID    string `json:"fileId"`
	Index     int    `json:"index"`
	RequestID uint32 `json:"requestId"`
}

type pieceReject struct {
	T         string `json:"t"`
	RequestID uint32 `json:"requestId"`
	Reason    string `json:"reason"`
}

type pieceMarker struct {
	T         string `json:"t"`
	RequestID uint32 `json:"requestId"`
	Size      int    `json:"size,omitempty"`
}

// indexBatchBytes keeps a sync-index under the 240 KiB control limit with room to spare.
const indexBatchBytes = 180 << 10
