package foldersync

import "testing"

func TestWithApp(t *testing.T) {
	data := "/var/mobile/Containers/Data/Application/BBBB-NEW/Library/Application Support/FolderSync"
	for path, want := range map[string]string{
		"/private/var/mobile/Containers/Data/Application/AAAA-OLD/Library/Application Support/FolderSync/photos": "/var/mobile/Containers/Data/Application/BBBB-NEW/Library/Application Support/FolderSync/photos",
		"/var/mobile/Containers/Data/Application/AAAA-OLD/Documents/Work":                                        "/var/mobile/Containers/Data/Application/BBBB-NEW/Documents/Work",
		"/var/mobile/Containers/Data/Application/BBBB-NEW/Documents/Work":                                        "/var/mobile/Containers/Data/Application/BBBB-NEW/Documents/Work",
		"/storage/emulated/0/DCIM/Camera":                                                                        "/storage/emulated/0/DCIM/Camera",
	} {
		if got := withApp(path, data); got != want {
			t.Errorf("withApp(%q) = %q, want %q", path, got, want)
		}
	}
	if got := withApp("/data/user/0/app.foldersync/files/photos", "/data/user/0/app.foldersync/files"); got != "/data/user/0/app.foldersync/files/photos" {
		t.Errorf("an Android path moved: %q", got)
	}
}
