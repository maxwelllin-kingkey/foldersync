package engine

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

var linkClient = &http.Client{Timeout: 2 * time.Minute}

// validLink: an https link (storage links are; anything else is refused).
func validLink(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" && parsed.Host != "" && len(raw) < 4096
}

// httpRange reads length bytes from offset of a signed link (length < 0: all of it).
func httpRange(ctx context.Context, link string, offset, length int64) (io.ReadCloser, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	if length >= 0 {
		request.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, offset+length-1))
	}
	response, err := linkClient.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusPartialContent {
		response.Body.Close()
		return nil, fmt.Errorf("storage link answered %d", response.StatusCode)
	}
	if length >= 0 && response.StatusCode == http.StatusOK && offset > 0 {
		// No range support: skip to the offset.
		if _, err := io.CopyN(io.Discard, response.Body, offset); err != nil {
			response.Body.Close()
			return nil, err
		}
	}
	return response.Body, nil
}
