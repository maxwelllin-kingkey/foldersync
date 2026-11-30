package bucket

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is where the files go: the service's endpoint, a bucket, an
// optional folder (prefix) inside it, and a key pair allowed to read and
// write it.
type Config struct {
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region,omitempty"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix,omitempty"`
	AccessKey string `json:"accessKey"`
	SecretKey string `json:"secretKey"`
}

// Complete: every field a request needs is there.
func (c Config) Complete() bool {
	return c.Endpoint != "" && c.Bucket != "" && c.AccessKey != "" && c.SecretKey != ""
}

// Client signs and sends requests for one bucket.
type Client struct {
	config Config
	base   *url.URL
	// virtualHost: the bucket is part of the host name (Amazon's endpoints);
	// other services take it as the first path segment.
	virtualHost bool
	http        *http.Client
	now         func() time.Time
}

// MaxLinkLifetime is the longest a signed link may last (the S3 API's limit).
const MaxLinkLifetime = 7 * 24 * time.Hour

// partSize: larger files go up in parts of this size (a single upload is
// limited to 5 GiB, and parts let a failed upload stop costing less).
const partSize = 64 << 20

// New checks the configuration and makes a client.
func New(config Config) (*Client, error) {
	config.Endpoint = strings.TrimRight(strings.TrimSpace(config.Endpoint), "/")
	config.Bucket = strings.TrimSpace(config.Bucket)
	config.Prefix = strings.Trim(strings.TrimSpace(config.Prefix), "/")
	config.AccessKey = strings.TrimSpace(config.AccessKey)
	config.SecretKey = strings.TrimSpace(config.SecretKey)
	if !strings.Contains(config.Endpoint, "://") {
		config.Endpoint = "https://" + config.Endpoint
	}
	base, err := url.Parse(config.Endpoint)
	if err != nil || base.Host == "" || (base.Scheme != "https" && !(base.Scheme == "http" && isLocal(base.Hostname()))) {
		return nil, errors.New("endpoint must be an https address")
	}
	if !config.Complete() {
		return nil, errors.New("endpoint, bucket and both keys are required")
	}
	if config.Region == "" {
		config.Region = "auto"
		// Amazon's own endpoints name their region: s3.<region>.amazonaws.com.
		if parts := strings.Split(base.Hostname(), "."); len(parts) >= 4 && parts[0] == "s3" && strings.HasSuffix(base.Hostname(), ".amazonaws.com") {
			config.Region = parts[1]
		} else if strings.HasSuffix(base.Hostname(), ".amazonaws.com") {
			config.Region = "us-east-1"
		}
	}
	return &Client{
		config: config, base: base,
		virtualHost: strings.HasSuffix(base.Hostname(), ".amazonaws.com") && !strings.Contains(config.Bucket, "."),
		http:        &http.Client{Timeout: 0},
		now:         time.Now,
	}, nil
}

func isLocal(host string) bool { return host == "127.0.0.1" || host == "localhost" || host == "::1" }

// UseHTTP replaces the HTTP client (tests trusting a test server's certificate).
func (c *Client) UseHTTP(client *http.Client) { c.http = client }

// Config is the client's configuration (as normalized).
func (c *Client) Config() Config { return c.config }

// Key is the object name for a path below the configured prefix.
func (c *Client) Key(path string) string {
	if c.config.Prefix == "" {
		return path
	}
	return c.config.Prefix + "/" + path
}

// target is the URL and the canonical path for an object (key "" is the bucket itself).
func (c *Client) target(key string) (*url.URL, string) {
	u := *c.base
	path := strings.TrimRight(u.Path, "/")
	if c.virtualHost {
		u.Host = c.config.Bucket + "." + u.Host
	} else {
		path += "/" + uriEncode(c.config.Bucket, false)
	}
	if key != "" {
		path += "/" + uriEncode(key, true)
	} else if c.virtualHost {
		path += "/"
	}
	u.RawPath, u.Path = path, path
	if unescaped, err := url.PathUnescape(path); err == nil {
		u.Path = unescaped
	}
	return &u, path
}

// do signs and sends a request. body may be nil; size is its length.
func (c *Client) do(ctx context.Context, method, key string, query url.Values, headers map[string]string, body io.Reader, size int64, payloadHash string) (*http.Response, error) {
	u, path := c.target(key)
	if query != nil {
		u.RawQuery = canonicalQuery(query)
	}
	at := c.now().UTC()
	if payloadHash == "" {
		payloadHash = unsignedPayload
	}
	signed := map[string]string{"host": u.Host, "x-amz-date": at.Format("20060102T150405Z"), "x-amz-content-sha256": payloadHash}
	for name, value := range headers {
		signed[strings.ToLower(name)] = value
	}
	sig, signedHeaders := signature(c.config.SecretKey, c.config.Region, method, path, query, signed, payloadHash, at)
	request, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	request.URL.RawPath = path
	if body != nil {
		request.ContentLength = size
	}
	for name, value := range signed {
		if name != "host" {
			request.Header.Set(name, value)
		}
	}
	request.Header.Set("Authorization", fmt.Sprintf("%s Credential=%s/%s/%s/s3/aws4_request, SignedHeaders=%s, Signature=%s",
		algorithm, c.config.AccessKey, at.Format("20060102"), c.config.Region, signedHeaders, sig))
	return c.http.Do(request)
}

// Error is the service's refusal, with its code ("AccessDenied", "NoSuchBucket"…).
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("storage answered %d %s: %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("storage answered %d", e.Status)
}

func check(response *http.Response, err error) (*http.Response, error) {
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return response, nil
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	var parsed struct {
		Code    string `xml:"Code"`
		Message string `xml:"Message"`
	}
	_ = xml.Unmarshal(data, &parsed)
	return nil, &Error{Status: response.StatusCode, Code: parsed.Code, Message: parsed.Message}
}

// NotFound: the object (or the bucket) is not there.
func NotFound(err error) bool {
	var refusal *Error
	return errors.As(err, &refusal) && refusal.Status == http.StatusNotFound
}

// PutBytes stores a small object.
func (c *Client) PutBytes(ctx context.Context, key string, data []byte, contentType string, meta map[string]string) error {
	headers := map[string]string{"content-type": contentType}
	for name, value := range meta {
		headers["x-amz-meta-"+name] = value
	}
	response, err := check(c.do(ctx, http.MethodPut, key, nil, headers, bytes.NewReader(data), int64(len(data)), sha256Hex(data)))
	if err != nil {
		return err
	}
	return response.Body.Close()
}

// PutFile uploads a file as it is, in parts if it is large. meta goes into
// the object's x-amz-meta-* headers.
func (c *Client) PutFile(ctx context.Context, key, file string, meta map[string]string) error {
	source, err := os.Open(file)
	if err != nil {
		return err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return err
	}
	headers := map[string]string{"content-type": "application/octet-stream"}
	for name, value := range meta {
		headers["x-amz-meta-"+name] = value
	}
	if info.Size() <= partSize {
		response, err := check(c.do(ctx, http.MethodPut, key, nil, headers, io.NewSectionReader(source, 0, info.Size()), info.Size(), ""))
		if err != nil {
			return err
		}
		return response.Body.Close()
	}
	return c.putParts(ctx, key, source, info.Size(), headers)
}

func (c *Client) putParts(ctx context.Context, key string, source *os.File, size int64, headers map[string]string) error {
	response, err := check(c.do(ctx, http.MethodPost, key, url.Values{"uploads": {""}}, headers, nil, 0, emptySHA256))
	if err != nil {
		return err
	}
	var started struct {
		UploadID string `xml:"UploadId"`
	}
	err = xml.NewDecoder(response.Body).Decode(&started)
	response.Body.Close()
	if err != nil || started.UploadID == "" {
		return errors.New("storage did not start the upload")
	}
	type part struct {
		Number int    `xml:"PartNumber"`
		ETag   string `xml:"ETag"`
	}
	var parts []part
	abort := func() {
		if response, err := c.do(context.Background(), http.MethodDelete, key, url.Values{"uploadId": {started.UploadID}}, nil, nil, 0, emptySHA256); err == nil {
			response.Body.Close()
		}
	}
	for number, offset := 1, int64(0); offset < size; number, offset = number+1, offset+partSize {
		length := int64(partSize)
		if offset+length > size {
			length = size - offset
		}
		query := url.Values{"partNumber": {strconv.Itoa(number)}, "uploadId": {started.UploadID}}
		response, err := check(c.do(ctx, http.MethodPut, key, query, nil, io.NewSectionReader(source, offset, length), length, ""))
		if err != nil {
			abort()
			return err
		}
		parts = append(parts, part{Number: number, ETag: response.Header.Get("ETag")})
		response.Body.Close()
	}
	body, _ := xml.Marshal(struct {
		XMLName xml.Name `xml:"CompleteMultipartUpload"`
		Parts   []part   `xml:"Part"`
	}{Parts: parts})
	response, err = check(c.do(ctx, http.MethodPost, key, url.Values{"uploadId": {started.UploadID}}, map[string]string{"content-type": "application/xml"}, bytes.NewReader(body), int64(len(body)), sha256Hex(body)))
	if err != nil {
		abort()
		return err
	}
	// A completion can fail inside a 200 answer.
	data, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	response.Body.Close()
	if bytes.Contains(data, []byte("<Error>")) {
		abort()
		return errors.New("storage could not complete the upload")
	}
	return nil
}

// Head returns an object's size and x-amz-meta-* values (lowercase names, without the prefix).
func (c *Client) Head(ctx context.Context, key string) (int64, map[string]string, error) {
	response, err := check(c.do(ctx, http.MethodHead, key, nil, nil, nil, 0, emptySHA256))
	if err != nil {
		return 0, nil, err
	}
	response.Body.Close()
	meta := map[string]string{}
	for name, values := range response.Header {
		if lower := strings.ToLower(name); strings.HasPrefix(lower, "x-amz-meta-") && len(values) > 0 {
			meta[strings.TrimPrefix(lower, "x-amz-meta-")] = values[0]
		}
	}
	return response.ContentLength, meta, nil
}

// Get reads length bytes from offset (length < 0: to the end).
func (c *Client) Get(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error) {
	headers := map[string]string{}
	if offset > 0 || length >= 0 {
		end := ""
		if length >= 0 {
			end = strconv.FormatInt(offset+length-1, 10)
		}
		headers["range"] = fmt.Sprintf("bytes=%d-%s", offset, end)
	}
	response, err := check(c.do(ctx, http.MethodGet, key, nil, headers, nil, 0, emptySHA256))
	if err != nil {
		return nil, err
	}
	return response.Body, nil
}

// Delete removes an object (gone already is fine).
func (c *Client) Delete(ctx context.Context, key string) error {
	response, err := check(c.do(ctx, http.MethodDelete, key, nil, nil, nil, 0, emptySHA256))
	if err != nil {
		if NotFound(err) {
			return nil
		}
		return err
	}
	return response.Body.Close()
}

// Presign makes a link anyone may use until it expires, for method on key
// (GET to download, PUT to upload). No key leaves this device.
func (c *Client) Presign(method, key string, lifetime time.Duration) string {
	if lifetime > MaxLinkLifetime {
		lifetime = MaxLinkLifetime
	}
	u, path := c.target(key)
	at := c.now().UTC()
	query := url.Values{
		"X-Amz-Algorithm":     {algorithm},
		"X-Amz-Credential":    {c.config.AccessKey + "/" + at.Format("20060102") + "/" + c.config.Region + "/s3/aws4_request"},
		"X-Amz-Date":          {at.Format("20060102T150405Z")},
		"X-Amz-Expires":       {strconv.Itoa(int(lifetime / time.Second))},
		"X-Amz-SignedHeaders": {"host"},
	}
	sig, _ := signature(c.config.SecretKey, c.config.Region, method, path, query, map[string]string{"host": u.Host}, unsignedPayload, at)
	query.Set("X-Amz-Signature", sig)
	u.RawQuery = canonicalQuery(query)
	return u.String()
}

// SetCORS lets web pages from origins read and upload with signed links.
func (c *Client) SetCORS(ctx context.Context, origins []string) error {
	type rule struct {
		Origins []string `xml:"AllowedOrigin"`
		Methods []string `xml:"AllowedMethod"`
		Headers []string `xml:"AllowedHeader"`
		Expose  []string `xml:"ExposeHeader"`
		MaxAge  int      `xml:"MaxAgeSeconds"`
	}
	body, _ := xml.Marshal(struct {
		XMLName xml.Name `xml:"CORSConfiguration"`
		Rules   []rule   `xml:"CORSRule"`
	}{Rules: []rule{{Origins: origins, Methods: []string{"GET", "PUT", "HEAD"}, Headers: []string{"*"}, Expose: []string{"ETag", "Content-Length", "Content-Range"}, MaxAge: 3600}}})
	sum := md5.Sum(body)
	headers := map[string]string{"content-type": "application/xml", "content-md5": base64.StdEncoding.EncodeToString(sum[:])}
	response, err := check(c.do(ctx, http.MethodPut, "", url.Values{"cors": {""}}, headers, bytes.NewReader(body), int64(len(body)), sha256Hex(body)))
	if err != nil {
		return err
	}
	return response.Body.Close()
}

// Check writes, reads back and removes a small object: the keys work for this bucket.
func (c *Client) Check(ctx context.Context) error {
	key := c.Key(".foldersync/check-" + strconv.FormatInt(c.now().UnixNano(), 36))
	payload := []byte("FolderSync storage check")
	if err := c.PutBytes(ctx, key, payload, "text/plain", nil); err != nil {
		return err
	}
	reader, err := c.Get(ctx, key, 0, -1)
	if err != nil {
		return err
	}
	data, _ := io.ReadAll(io.LimitReader(reader, 1024))
	reader.Close()
	if !bytes.Equal(data, payload) {
		return errors.New("storage returned something else than was written")
	}
	return c.Delete(ctx, key)
}
