// Package bucket talks to the user's own S3-compatible storage (any
// service speaking the S3 API) with Signature Version 4: uploads files as
// they are, reads them back, and signs time-limited links other members of
// a room use to download (or upload) without the keys.
package bucket

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	algorithm       = "AWS4-HMAC-SHA256"
	unsignedPayload = "UNSIGNED-PAYLOAD"
	emptySHA256     = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// signingKey derives the day's key for a region and service.
func signingKey(secret, day, region, service string) []byte {
	key := hmacSHA256([]byte("AWS4"+secret), day)
	key = hmacSHA256(key, region)
	key = hmacSHA256(key, service)
	return hmacSHA256(key, "aws4_request")
}

// uriEncode is SigV4's encoding: unreserved characters stay, everything
// else is %XX (uppercase); "/" stays when encoding a path.
func uriEncode(value string, path bool) string {
	var out strings.Builder
	for _, b := range []byte(value) {
		switch {
		case b >= 'A' && b <= 'Z', b >= 'a' && b <= 'z', b >= '0' && b <= '9', b == '-', b == '_', b == '.', b == '~':
			out.WriteByte(b)
		case b == '/' && path:
			out.WriteByte(b)
		default:
			out.WriteString("%" + strings.ToUpper(hex.EncodeToString([]byte{b})))
		}
	}
	return out.String()
}

func canonicalQuery(query url.Values) string {
	keys := make([]string, 0, len(query))
	for key := range query {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var parts []string
	for _, key := range keys {
		values := append([]string(nil), query[key]...)
		sort.Strings(values)
		for _, value := range values {
			parts = append(parts, uriEncode(key, false)+"="+uriEncode(value, false))
		}
	}
	return strings.Join(parts, "&")
}

// signature signs a canonical request: method, encoded path, query,
// headers (lowercase names → trimmed values) and the payload hash.
func signature(secret, region, method, path string, query url.Values, headers map[string]string, payloadHash string, at time.Time) (signed, signedHeaders string) {
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	var canonicalHeaders strings.Builder
	for _, name := range names {
		canonicalHeaders.WriteString(name + ":" + strings.TrimSpace(headers[name]) + "\n")
	}
	signedHeaders = strings.Join(names, ";")
	request := strings.Join([]string{method, path, canonicalQuery(query), canonicalHeaders.String(), signedHeaders, payloadHash}, "\n")
	day := at.Format("20060102")
	scope := day + "/" + region + "/s3/aws4_request"
	toSign := strings.Join([]string{algorithm, at.Format("20060102T150405Z"), scope, sha256Hex([]byte(request))}, "\n")
	return hex.EncodeToString(hmacSHA256(signingKey(secret, day, region, "s3"), toSign)), signedHeaders
}
