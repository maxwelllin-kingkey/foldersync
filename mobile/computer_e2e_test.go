package foldersync

import (
	"crypto/sha256"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"streaming-cdn-sync/internal/app"
	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/testroom"
)

// TestComputerForPhone is a computer for trying a phone app: it makes a room
// on the website, writes its code to FOLDERSYNC_PHONE_ROOM_FILE, and syncs
// for FOLDERSYNC_PHONE_MINUTES (default 20), listing what the phone backed
// up into FOLDERSYNC_PHONE_DIR every few seconds. Skipped unless
// FOLDERSYNC_PHONE_DIR is set.
//
// For an automatic test (an iOS simulator on CI): FOLDERSYNC_PHONE_LOCAL=1
// runs a website of its own on this machine (its address written to
// FOLDERSYNC_PHONE_ORIGIN_FILE), and FOLDERSYNC_PHONE_EXPECT=n passes as soon
// as n files have arrived (and fails if they have not in time);
// FOLDERSYNC_PHONE_EXPECT_DIR, as soon as an exact copy of each file in that
// folder has.
//
// FOLDERSYNC_PHONE_SHARE=path shares that folder (named after it) with the
// room, for trying the phone's choice of files to keep; and
// FOLDERSYNC_PHONE_LINGER=seconds stays that long once the files expected
// have arrived (for the phone to choose some); FOLDERSYNC_PHONE_DEBUG=1 logs
// the connection states too.
//
//	FOLDERSYNC_PHONE_DIR=… FOLDERSYNC_PHONE_ROOM_FILE=… go test ./mobile -run TestComputerForPhone -v -timeout 60m
func TestComputerForPhone(t *testing.T) {
	base := os.Getenv("FOLDERSYNC_PHONE_DIR")
	if base == "" {
		t.Skip("a hand test: set FOLDERSYNC_PHONE_DIR")
	}
	minutes, _ := strconv.Atoi(os.Getenv("FOLDERSYNC_PHONE_MINUTES"))
	if minutes <= 0 {
		minutes = 20
	}
	data, received := filepath.Join(base, "computer"), filepath.Join(base, "received")
	config, err := app.LoadConfig(data)
	if err != nil {
		t.Fatal(err)
	}
	if config.Room == "" {
		config.Room = app.NewRoomCode()
	}
	config.DeviceName, config.AcceptRoot = "Test computer", received
	if share := os.Getenv("FOLDERSYNC_PHONE_SHARE"); share != "" && len(config.Folders) == 0 {
		config.Folders = []engine.FolderConfig{{ID: "phoneShare01", Name: filepath.Base(share), Path: share}}
	}
	if origin := os.Getenv("FOLDERSYNC_PHONE_ORIGIN"); origin != "" {
		config.Origin = origin
	}
	if os.Getenv("FOLDERSYNC_PHONE_LOCAL") == "1" {
		server := testroom.Start()
		defer server.Close()
		config.Origin = server.URL
		if file := os.Getenv("FOLDERSYNC_PHONE_ORIGIN_FILE"); file != "" {
			_ = os.WriteFile(file, []byte(server.URL), 0o600)
		}
	}
	expect, _ := strconv.Atoi(os.Getenv("FOLDERSYNC_PHONE_EXPECT"))
	linger, _ := strconv.Atoi(os.Getenv("FOLDERSYNC_PHONE_LINGER"))
	done := func() {
		if linger > 0 {
			t.Logf("all arrived; staying %d s", linger)
			time.Sleep(time.Duration(linger) * time.Second)
		}
	}
	expectDir := os.Getenv("FOLDERSYNC_PHONE_EXPECT_DIR")
	if err := config.Save(data); err != nil {
		t.Fatal(err)
	}
	if file := os.Getenv("FOLDERSYNC_PHONE_ROOM_FILE"); file != "" {
		_ = os.WriteFile(file, []byte(config.Room), 0o600)
	}
	t.Logf("room %s, received into %s", config.Room, received)
	level := slog.LevelInfo
	if os.Getenv("FOLDERSYNC_PHONE_DEBUG") != "" {
		level = slog.LevelDebug // connection states, for a connection that does not come up
	}
	runner, err := app.NewRunner(data, nil, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
	if err != nil {
		t.Fatal(err)
	}
	runner.Start()
	defer runner.Stop()
	last := ""
	for end := time.Now().Add(time.Duration(minutes) * time.Minute); time.Now().Before(end); time.Sleep(3 * time.Second) {
		files, bytes := 0, int64(0)
		_ = filepath.WalkDir(received, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.Type().IsRegular() {
				if info, err := entry.Info(); err == nil {
					files, bytes = files+1, bytes+info.Size()
				}
			}
			return nil
		})
		state := runner.State()
		line := strconv.Itoa(len(state.Sync.Devices)) + " devices, " + strconv.Itoa(files) + " files, " + strconv.FormatInt(bytes, 10) + " bytes"
		if line != last {
			t.Log(line)
			last = line
		}
		if expect > 0 && files >= expect {
			done()
			return
		}
		if expectDir != "" && len(missing(expectDir, received)) == 0 {
			done()
			return
		}
	}
	if expect > 0 {
		t.Fatalf("%d of %d files arrived", countFiles(received), expect)
	}
	if expectDir != "" {
		t.Fatalf("not arrived: %v", missing(expectDir, received))
	}
}

// missing lists the files in want without an exact copy in got.
func missing(want, got string) []string {
	have := map[[32]byte]bool{}
	_ = filepath.WalkDir(got, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			if data, err := os.ReadFile(path); err == nil {
				have[sha256.Sum256(data)] = true
			}
		}
		return nil
	})
	var out []string
	entries, _ := os.ReadDir(want)
	for _, entry := range entries {
		if data, err := os.ReadFile(filepath.Join(want, entry.Name())); err == nil && entry.Type().IsRegular() && !have[sha256.Sum256(data)] {
			out = append(out, entry.Name())
		}
	}
	return out
}

func countFiles(root string) int {
	files := 0
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			files++
		}
		return nil
	})
	return files
}
