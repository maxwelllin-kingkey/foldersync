package bucket

import (
	"net/http"
	"strings"
	"time"
)

// Verify checks a request's signature (in its Authorization header or its
// link) against secret: what a storage service does, for tests that stand
// in for one.
func Verify(r *http.Request, secret, region string) bool {
	path := r.URL.EscapedPath()
	query := r.URL.Query()
	if sig := query.Get("X-Amz-Signature"); sig != "" {
		query.Del("X-Amz-Signature")
		at, err := time.Parse("20060102T150405Z", query.Get("X-Amz-Date"))
		if err != nil {
			return false
		}
		want, _ := signature(secret, region, r.Method, path, query, map[string]string{"host": r.Host}, unsignedPayload, at)
		return want == sig
	}
	auth := r.Header.Get("Authorization")
	start := strings.Index(auth, "SignedHeaders=")
	if start < 0 {
		return false
	}
	signedPart := auth[start+len("SignedHeaders="):]
	end := strings.Index(signedPart, ",")
	if end < 0 {
		return false
	}
	headers := map[string]string{}
	for _, name := range strings.Split(signedPart[:end], ";") {
		if name == "host" {
			headers[name] = r.Host
		} else {
			headers[name] = r.Header.Get(name)
		}
	}
	at, err := time.Parse("20060102T150405Z", r.Header.Get("x-amz-date"))
	if err != nil {
		return false
	}
	want, _ := signature(secret, region, r.Method, path, r.URL.Query(), headers, r.Header.Get("x-amz-content-sha256"), at)
	return strings.HasSuffix(auth, "Signature="+want)
}
