package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"streaming-cdn-sync/internal/bucket"
)

// Storage is the user's own S3-compatible storage. The secret key is kept
// protected for this Windows account (Protect / Unprotect), never in the
// clear in the settings file.
type Storage struct {
	Endpoint  string `json:"endpoint,omitempty"`
	Region    string `json:"region,omitempty"`
	Bucket    string `json:"bucket,omitempty"`
	Prefix    string `json:"prefix,omitempty"`
	AccessKey string `json:"accessKey,omitempty"`
	// SecretProtected is the secret key, protected with DPAPI: for this
	// computer (SecretMachine; the background program runs before anyone
	// signs in, when a user-scoped secret cannot be read), or, as older
	// versions kept it, for this Windows account.
	SecretProtected string `json:"secretProtected,omitempty"`
	SecretMachine   bool   `json:"secretMachine,omitempty"`
	// Share: the room's other computers get these settings too (never web pages).
	Share bool `json:"share"`
	// Removed: storage was turned off (passed on like any change, so another
	// computer does not turn it back on).
	Removed bool `json:"removed,omitempty"`
	// Updated: when these settings were made (Unix ms); the newest wins across the room.
	Updated int64 `json:"updated"`
}

// bucketConfig is the storage as the bucket client takes it, with the secret unprotected.
func (s *Storage) bucketConfig() (bucket.Config, bool) {
	if s == nil || s.Removed || s.Endpoint == "" || s.Bucket == "" || s.AccessKey == "" || s.SecretProtected == "" {
		return bucket.Config{}, false
	}
	secret, err := Unprotect(s.SecretProtected)
	if err != nil {
		return bucket.Config{}, false
	}
	return bucket.Config{Endpoint: s.Endpoint, Region: s.Region, Bucket: s.Bucket, Prefix: s.Prefix, AccessKey: s.AccessKey, SecretKey: secret}, true
}

// cloudOffer is what goes to the room's other computers (over the room's
// encrypted connection, to computers only), or nil.
func (s *Storage) cloudOffer() []byte {
	if s == nil || !s.Share {
		return nil
	}
	offer := map[string]any{"t": "cloud-config", "updated": s.Updated}
	if config, ok := s.bucketConfig(); ok {
		offer["endpoint"], offer["region"], offer["bucket"], offer["prefix"] = config.Endpoint, config.Region, config.Bucket, config.Prefix
		offer["accessKey"], offer["secretKey"] = config.AccessKey, config.SecretKey
	} else if s.Removed {
		offer["removed"] = true
	} else {
		return nil
	}
	data, _ := json.Marshal(offer)
	return data
}

// storageFromOffer reads another computer's settings.
func storageFromOffer(data []byte) (*Storage, error) {
	var offer struct {
		Endpoint, Region, Bucket, Prefix, AccessKey, SecretKey string
		Removed                                                bool
		Updated                                                int64
	}
	if err := json.Unmarshal(data, &offer); err != nil || offer.Updated <= 0 || offer.Updated > time.Now().Add(time.Hour).UnixMilli() {
		return nil, errors.New("unreadable storage settings")
	}
	if offer.Removed {
		return &Storage{Removed: true, Share: true, Updated: offer.Updated}, nil
	}
	if _, err := bucket.New(bucket.Config{Endpoint: offer.Endpoint, Region: offer.Region, Bucket: offer.Bucket, Prefix: offer.Prefix, AccessKey: offer.AccessKey, SecretKey: offer.SecretKey}); err != nil {
		return nil, err
	}
	protected, err := ProtectForMachine(offer.SecretKey)
	if err != nil {
		return nil, err
	}
	return &Storage{Endpoint: offer.Endpoint, Region: offer.Region, Bucket: offer.Bucket, Prefix: offer.Prefix, AccessKey: offer.AccessKey,
		SecretProtected: protected, SecretMachine: true, Share: true, Updated: offer.Updated}, nil
}

// StorageView is the storage as the settings page shows it (no secret).
type StorageView struct {
	Configured bool   `json:"configured"`
	Endpoint   string `json:"endpoint,omitempty"`
	Region     string `json:"region,omitempty"`
	Bucket     string `json:"bucket,omitempty"`
	Prefix     string `json:"prefix,omitempty"`
	AccessKey  string `json:"accessKey,omitempty"`
	Share      bool   `json:"share"`
}

func (s *Storage) view() StorageView {
	if _, ok := s.bucketConfig(); !ok {
		return StorageView{Share: s == nil || s.Share}
	}
	key := s.AccessKey
	if len(key) > 8 {
		key = key[:4] + "…" + key[len(key)-4:]
	}
	return StorageView{Configured: true, Endpoint: s.Endpoint, Region: s.Region, Bucket: s.Bucket, Prefix: s.Prefix, AccessKey: key, Share: s.Share}
}

// TestStorage checks the keys with a small write, read and delete, then
// lets the web page use signed links (CORS). A CORS refusal is returned as
// corsErr: storage works, but web pages cannot use it until it is allowed.
func TestStorage(ctx context.Context, config bucket.Config, origins []string) (client *bucket.Client, corsErr error, err error) {
	client, err = bucket.New(config)
	if err != nil {
		return nil, nil, err
	}
	if err := client.Check(ctx); err != nil {
		return nil, nil, err
	}
	return client, client.SetCORS(ctx, origins), nil
}

// webOrigins are the pages allowed to read storage through signed links.
func webOrigins(origin string) []string {
	origin = strings.TrimRight(origin, "/")
	return []string{origin}
}
