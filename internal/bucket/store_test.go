package bucket_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"streaming-cdn-sync/internal/bucket"
	"streaming-cdn-sync/internal/bucket/buckettest"
)

func TestAgainstATestStore(t *testing.T) {
	store := buckettest.Start("s3cret")
	defer store.Close()
	client, err := bucket.New(store.Config("/backup/"))
	if err != nil {
		t.Fatal(err)
	}
	client.UseHTTP(store.Server.Client())
	ctx := context.Background()
	if err := client.Check(ctx); err != nil {
		t.Fatal("check:", err)
	}
	// A large file goes up in parts; its name has spaces and Chinese.
	big := make([]byte, 64<<20+12345)
	_, _ = rand.Read(big)
	file := filepath.Join(t.TempDir(), "big.bin")
	_ = os.WriteFile(file, big, 0o644)
	key := client.Key("報告 2026/大 檔案.bin")
	if err := client.PutFile(ctx, key, file, map[string]string{"root": "abc"}); err != nil {
		t.Fatal("put:", err)
	}
	if data, _ := store.Object("backup/報告 2026/大 檔案.bin"); !bytes.Equal(data, big) {
		t.Fatal("the parts did not make the file")
	}
	size, meta, err := client.Head(ctx, key)
	if err != nil || size != int64(len(big)) || meta["root"] != "abc" {
		t.Fatalf("head %d %v %v", size, meta, err)
	}
	reader, err := client.Get(ctx, key, 100, 50)
	if err != nil {
		t.Fatal(err)
	}
	part, _ := io.ReadAll(reader)
	reader.Close()
	if !bytes.Equal(part, big[100:150]) {
		t.Fatal("range read")
	}
	// A signed link works without the keys.
	response, err := store.Server.Client().Get(client.Presign("GET", key, time.Hour))
	if err != nil || response.StatusCode != 200 {
		t.Fatalf("link %v", err)
	}
	response.Body.Close()
	request, _ := http.NewRequest(http.MethodPut, client.Presign("PUT", client.Key("incoming/x"), time.Hour), strings.NewReader("uploaded"))
	if response, err := store.Server.Client().Do(request); err != nil || response.StatusCode != 200 {
		t.Fatalf("upload link %v", err)
	}
	if data, _ := store.Object("backup/incoming/x"); string(data) != "uploaded" {
		t.Fatal("upload by link")
	}
	if err := client.SetCORS(ctx, []string{"https://example.com"}); err != nil || !bytes.Contains(store.CORS, []byte("<AllowedOrigin>https://example.com</AllowedOrigin>")) {
		t.Fatalf("cors %v %s", err, store.CORS)
	}
	if err := client.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.Head(ctx, key); !bucket.NotFound(err) {
		t.Fatalf("deleted object still there: %v", err)
	}
	wrongConfig := store.Config("")
	wrongConfig.SecretKey = "wrong"
	wrong, _ := bucket.New(wrongConfig)
	wrong.UseHTTP(store.Server.Client())
	if err := wrong.Check(ctx); err == nil || !strings.Contains(err.Error(), "SignatureDoesNotMatch") {
		t.Fatalf("a wrong key: %v", err)
	}
}
