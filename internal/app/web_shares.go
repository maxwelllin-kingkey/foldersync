package app

import (
	"path/filepath"
	"strings"
	"time"

	"streaming-cdn-sync/internal/engine"
	"streaming-cdn-sync/internal/index"
	"streaming-cdn-sync/internal/lang"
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
func (s *Settings) pickShareFiles(paths []string, words *lang.Table) ([]ShareFile, error) {
	folders := s.runner.State().Folders
	if len(folders) == 0 {
		return nil, lang.Error("err_share_no_folder")
	}
	if len(paths) == 0 {
		if s.desktop.PickFiles == nil {
			return nil, lang.Error(errNoFilePicker)
		}
		picked, ok := s.desktop.PickFiles(words.T("pick_share_files"), folders[0].Path)
		if !ok {
			return nil, nil
		}
		paths = picked
	}
	files, outside := shareFilesFor(paths, folders)
	if len(files) == 0 {
		return nil, lang.Error("err_share_outside")
	}
	if outside > 0 {
		return files, lang.Error("err_share_some_outside", outside)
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

func shareName(files []ShareFile, words *lang.Table) string {
	name := filepath.Base(filepath.FromSlash(files[0].Path))
	if len(files) > 1 {
		name = words.T("share_name_many", name, len(files))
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
		return lang.Error("err_share_files_max", MaxShareFiles)
	}
	return nil
}

func (s *Settings) createShare(paths []string, words *lang.Table) error {
	files, pickErr := s.pickShareFiles(paths, words)
	if len(files) == 0 {
		return pickErr
	}
	err := s.runner.ChangeShares(func(c *Config) error {
		if len(c.Shares) >= MaxShares {
			return lang.Error("err_shares_max", MaxShares)
		}
		share := Share{ID: NewShareCode(), Name: shareName(files, words), Access: engine.AccessRead, Created: time.Now().UnixMilli()}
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

func (s *Settings) addToShare(id string, paths []string, words *lang.Table) error {
	files, pickErr := s.pickShareFiles(paths, words)
	if len(files) == 0 {
		return pickErr
	}
	err := s.runner.ChangeShares(func(c *Config) error {
		share := c.share(id)
		if share == nil {
			return lang.Error("err_no_share")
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
			return lang.Error("err_no_share")
		}
		if name = strings.TrimSpace(name); name != "" {
			if len([]rune(name)) > 60 {
				return lang.Error("err_share_name")
			}
			share.Name = name
		}
		switch access {
		case "":
		case engine.AccessRead, engine.AccessEdit:
			share.Access = access
		default:
			return lang.Error("err_share_access")
		}
		switch {
		case days == 0:
			share.Expires = 0
		case days > 0 && days <= 365:
			share.Expires = time.Now().Add(time.Duration(days) * 24 * time.Hour).UnixMilli()
		case days == -1:
		default:
			return lang.Error("err_share_days")
		}
		return nil
	})
}
