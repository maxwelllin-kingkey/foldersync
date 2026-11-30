package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/index"
)

func (c *Config) share(id string) *Share {
	for i := range c.Shares {
		if c.Shares[i].ID == id {
			return &c.Shares[i]
		}
	}
	return nil
}

// pickShareFiles asks for files and finds each in a synced folder.
func (s *Settings) pickShareFiles(paths []string) ([]ShareFile, error) {
	folders := s.runner.State().Folders
	if len(folders) == 0 {
		return nil, errors.New("先新增一個同步資料夾，再分享其中的檔案")
	}
	if len(paths) == 0 {
		if s.desktop.PickFiles == nil {
			return nil, errors.New("這台電腦無法選擇檔案")
		}
		picked, ok := s.desktop.PickFiles("選擇要分享的檔案（可以多選）", folders[0].Path)
		if !ok {
			return nil, nil
		}
		paths = picked
	}
	files, outside := shareFilesFor(paths, folders)
	if len(files) == 0 {
		return nil, errors.New("只能分享同步資料夾裡的檔案")
	}
	if outside > 0 {
		return files, fmt.Errorf("有 %d 個檔案不在同步資料夾裡，沒有加入", outside)
	}
	return files, nil
}

// shareFilesFor: the picked paths that are files in a synced folder, and how many were not.
func shareFilesFor(paths []string, folders []engine.FolderConfig) ([]ShareFile, int) {
	var files []ShareFile
	outside := 0
	for _, picked := range paths {
		picked = filepath.Clean(picked)
		found := false
		for _, folder := range folders {
			relative, err := filepath.Rel(filepath.Clean(folder.Path), picked)
			if err != nil || relative == "." || strings.HasPrefix(relative, "..") {
				continue
			}
			relative = filepath.ToSlash(relative)
			if _, err := index.CleanPath(relative); err != nil || index.Ignored(filepath.Base(picked)) || strings.Contains(relative, "/.drop-sync") || strings.HasPrefix(relative, ".drop-sync") {
				continue
			}
			files = append(files, ShareFile{FolderID: folder.ID, Path: relative})
			found = true
			break
		}
		if !found {
			outside++
		}
	}
	return files, outside
}

func shareName(files []ShareFile) string {
	name := filepath.Base(filepath.FromSlash(files[0].Path))
	if len(files) > 1 {
		name = fmt.Sprintf("%s 等 %d 個檔案", name, len(files))
	}
	if runes := []rune(name); len(runes) > 60 {
		name = string(runes[:60])
	}
	return name
}

func addFiles(share *Share, files []ShareFile) error {
	for _, file := range files {
		duplicate := false
		for _, have := range share.Files {
			if have == file {
				duplicate = true
				break
			}
		}
		if !duplicate {
			share.Files = append(share.Files, file)
		}
	}
	if len(share.Files) > MaxShareFiles {
		return fmt.Errorf("一個分享連結最多 %d 個檔案", MaxShareFiles)
	}
	return nil
}

func (s *Settings) createShare(paths []string) error {
	files, pickErr := s.pickShareFiles(paths)
	if len(files) == 0 {
		return pickErr
	}
	err := s.runner.ChangeShares(func(c *Config) error {
		if len(c.Shares) >= MaxShares {
			return fmt.Errorf("最多 %d 個分享連結，請先停止不用的", MaxShares)
		}
		share := Share{ID: NewShareCode(), Name: shareName(files), Access: engine.AccessRead, Created: time.Now().UnixMilli()}
		if err := addFiles(&share, files); err != nil {
			return err
		}
		c.Shares = append([]Share{share}, c.Shares...)
		return nil
	})
	if err != nil {
		return err
	}
	return pickErr
}

func (s *Settings) addToShare(id string, paths []string) error {
	files, pickErr := s.pickShareFiles(paths)
	if len(files) == 0 {
		return pickErr
	}
	err := s.runner.ChangeShares(func(c *Config) error {
		share := c.share(id)
		if share == nil {
			return errors.New("找不到這個分享連結")
		}
		return addFiles(share, files)
	})
	if err != nil {
		return err
	}
	return pickErr
}

func (s *Settings) updateShare(id, name, access string, days int) error {
	return s.runner.ChangeShares(func(c *Config) error {
		share := c.share(id)
		if share == nil {
			return errors.New("找不到這個分享連結")
		}
		if name = strings.TrimSpace(name); name != "" {
			if len([]rune(name)) > 60 {
				return errors.New("名稱最多 60 個字")
			}
			share.Name = name
		}
		switch access {
		case "":
		case engine.AccessRead, engine.AccessEdit:
			share.Access = access
		default:
			return errors.New("權限只能是唯讀或可修改")
		}
		switch {
		case days == 0:
			share.Expires = 0
		case days > 0 && days <= 365:
			share.Expires = time.Now().Add(time.Duration(days) * 24 * time.Hour).UnixMilli()
		case days == -1:
		default:
			return errors.New("到期天數是 1–365 天")
		}
		return nil
	})
}
