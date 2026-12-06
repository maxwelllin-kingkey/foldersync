package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{{"0.5.0", "0.4.9", true}, {"0.4.10", "0.4.9", true}, {"1.0.0", "0.9.9", true}, {"0.4.1", "0.4.1", false}, {"0.4.1", "0.5.0", false}, {"0.5.0", "0.5.0-dev", false}}
	for _, c := range cases {
		if Newer(c.a, c.b) != c.want {
			t.Errorf("Newer(%s, %s) != %v", c.a, c.b, c.want)
		}
	}
}

func serve(t *testing.T, version string, program []byte, sum string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/downloads/" + ManifestFor(runtime.GOOS, runtime.GOARCH):
			_ = json.NewEncoder(w).Encode(Manifest{Version: version, File: "FolderSync.exe", Size: int64(len(program)), SHA256: sum})
		case "/downloads/FolderSync.exe":
			_, _ = w.Write(program)
		default:
			http.NotFound(w, r)
		}
	}))
}

// A newer version is downloaded, checked and put in place; the old one is set aside.
func TestUpdateInstalls(t *testing.T) {
	program := []byte("the new program")
	sum := sha256.Sum256(program)
	server := serve(t, "0.6.0", program, hex.EncodeToString(sum[:]))
	defer server.Close()
	exe := filepath.Join(t.TempDir(), "FolderSync.exe")
	_ = os.WriteFile(exe, []byte("the old program"), 0o755)
	installed := ""
	updater := &Updater{Origin: func() string { return server.URL }, Exe: exe, Current: "0.5.0", Installed: func(v string) { installed = v }}
	done, err := updater.Check(context.Background())
	if err != nil || !done || installed != "0.6.0" {
		t.Fatalf("check: %v %v %q", done, err, installed)
	}
	if data, _ := os.ReadFile(exe); string(data) != "the new program" {
		t.Fatalf("installed %q", data)
	}
	if data, _ := os.ReadFile(exe + ".old"); string(data) != "the old program" {
		t.Fatal("the old program was not kept aside")
	}
	Tidy(exe)
	if _, err := os.Stat(exe + ".old"); err == nil {
		t.Fatal("tidy left the old program")
	}
}

// A download that does not match its checksum is never installed; the same version is left alone.
func TestUpdateRefuses(t *testing.T) {
	program := []byte("tampered")
	server := serve(t, "0.6.0", program, "0000000000000000000000000000000000000000000000000000000000000000")
	defer server.Close()
	exe := filepath.Join(t.TempDir(), "FolderSync.exe")
	_ = os.WriteFile(exe, []byte("the old program"), 0o755)
	updater := &Updater{Origin: func() string { return server.URL }, Exe: exe, Current: "0.5.0"}
	if done, err := updater.Check(context.Background()); done || err == nil || updater.Status().State != "failed" {
		t.Fatalf("a bad download was accepted: %v %v", done, err)
	}
	if data, _ := os.ReadFile(exe); string(data) != "the old program" {
		t.Fatal("the program was replaced by a bad download")
	}
	current := &Updater{Origin: func() string { return server.URL }, Exe: exe, Current: "0.6.0"}
	if done, err := current.Check(context.Background()); done || err != nil || current.Status().State != "current" {
		t.Fatalf("the same version: %v %v %+v", done, err, current.Status())
	}
}
