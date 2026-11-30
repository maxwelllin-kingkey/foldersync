// Package buckettest is a small S3-compatible storage for tests: it checks
// every signature and keeps objects in memory.
package buckettest

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"

	"streaming-cdn-sync/internal/bucket"
)

// Store is the storage; Server serves it (TLS, so signed links are https).
type Store struct {
	Server *httptest.Server
	Secret string

	mu      sync.Mutex
	objects map[string][]byte
	meta    map[string]http.Header
	parts   map[string]map[int][]byte
	CORS    []byte
	// Requests counts requests by method.
	Requests map[string]int
}

// Start runs a store for bucket "bucket" with the given secret.
func Start(secret string) *Store {
	store := &Store{Secret: secret, objects: map[string][]byte{}, meta: map[string]http.Header{}, parts: map[string]map[int][]byte{}, Requests: map[string]int{}}
	store.Server = httptest.NewTLSServer(store)
	return store
}

// Close stops the server.
func (s *Store) Close() { s.Server.Close() }

// Config is a client configuration for this store.
func (s *Store) Config(prefix string) bucket.Config {
	return bucket.Config{Endpoint: s.Server.URL, Bucket: "bucket", Prefix: prefix, AccessKey: "AK", SecretKey: s.Secret}
}

// Object returns a stored object's bytes (key without the bucket).
func (s *Store) Object(key string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, ok := s.objects[key]
	return data, ok
}

// Keys lists the stored objects.
func (s *Store) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]string, 0, len(s.objects))
	for key := range s.objects {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (s *Store) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		return
	}
	if !bucket.Verify(r, s.Secret, "auto") {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "<Error><Code>SignatureDoesNotMatch</Code><Message>bad signature</Message></Error>")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Requests[r.Method]++
	key := strings.TrimPrefix(r.URL.Path, "/bucket/")
	query := r.URL.Query()
	switch {
	case r.Method == http.MethodPut && query.Has("cors"):
		s.CORS, _ = io.ReadAll(r.Body)
	case r.Method == http.MethodPost && query.Has("uploads"):
		s.parts[key] = map[int][]byte{}
		s.meta[key] = r.Header.Clone()
		_, _ = io.WriteString(w, "<InitiateMultipartUploadResult><UploadId>u1</UploadId></InitiateMultipartUploadResult>")
	case r.Method == http.MethodPut && query.Has("partNumber"):
		number, _ := strconv.Atoi(query.Get("partNumber"))
		s.parts[key][number], _ = io.ReadAll(r.Body)
		w.Header().Set("ETag", fmt.Sprintf("\"p%d\"", number))
	case r.Method == http.MethodPost && query.Has("uploadId"):
		numbers := []int{}
		for number := range s.parts[key] {
			numbers = append(numbers, number)
		}
		sort.Ints(numbers)
		var whole []byte
		for _, number := range numbers {
			whole = append(whole, s.parts[key][number]...)
		}
		s.objects[key] = whole
		_, _ = io.WriteString(w, "<CompleteMultipartUploadResult/>")
	case r.Method == http.MethodPut:
		s.objects[key], _ = io.ReadAll(r.Body)
		s.meta[key] = r.Header.Clone()
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		data, ok := s.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		for name, values := range s.meta[key] {
			if strings.HasPrefix(strings.ToLower(name), "x-amz-meta-") {
				w.Header()[name] = values
			}
		}
		if spec := r.Header.Get("Range"); spec != "" {
			var start, end int
			if _, err := fmt.Sscanf(spec, "bytes=%d-%d", &start, &end); err != nil || end >= len(data) {
				end = len(data) - 1
			}
			data = data[start : end+1]
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		}
		if r.Method == http.MethodGet {
			_, _ = w.Write(data)
		}
	case r.Method == http.MethodDelete:
		delete(s.objects, key)
		w.WriteHeader(http.StatusNoContent)
	}
}
