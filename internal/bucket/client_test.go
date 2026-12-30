package bucket

import (
	"net/url"
	"testing"
	"time"
)

// The S3 documentation's own examples: a request signed in its header, and a presigned link.
func TestSignatureVectors(t *testing.T) {
	at := time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC)
	secret := "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	sig, signed := signature(secret, "us-east-1", "GET", "/test.txt", nil, map[string]string{
		"host": "examplebucket.s3.amazonaws.com", "range": "bytes=0-9",
		"x-amz-content-sha256": emptySHA256, "x-amz-date": "20130524T000000Z",
	}, emptySHA256, at)
	if signed != "host;range;x-amz-content-sha256;x-amz-date" || sig != "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41" {
		t.Fatalf("header signature %s %s", signed, sig)
	}
	client, err := New(Config{Endpoint: "https://s3.amazonaws.com", Bucket: "examplebucket", AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: secret})
	if err != nil {
		t.Fatal(err)
	}
	client.now = func() time.Time { return at }
	link, _ := url.Parse(client.Presign("GET", "test.txt", 24*time.Hour))
	if link.Host != "examplebucket.s3.amazonaws.com" || link.Query().Get("X-Amz-Signature") != "aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404" {
		t.Fatalf("presigned %s", link)
	}
}

