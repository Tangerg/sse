package sse

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
)

const (
	eventStreamMediaType = "text/event-stream"
	contentTypeHeader    = "Content-Type"
	cacheControlHeader   = "Cache-Control"
)

// NewHTTPReader accepts a 200 OK response with the text/event-stream media
// type. The caller owns resp.Body and closes it even if validation fails.
func NewHTTPReader(resp *http.Response) (*Reader, error) {
	if resp == nil {
		return nil, errors.New("sse: http.Response cannot be nil")
	}
	if resp.Body == nil {
		return nil, errors.New("sse: http.Response.Body cannot be nil")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("sse: HTTP status must be 200 OK, got %d", resp.StatusCode)
	}
	ct := resp.Header.Get(contentTypeHeader)
	if ct == "" {
		return nil, errors.New("sse: missing Content-Type header")
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return nil, fmt.Errorf("sse: invalid Content-Type %q: %w", ct, err)
	}
	if mediaType != eventStreamMediaType {
		return nil, fmt.Errorf("sse: Content-Type must be %s, got %q", eventStreamMediaType, mediaType)
	}
	return NewReader(resp.Body), nil
}

// NewHTTPWriter sets the event-stream response headers and flushes each complete
// frame through [http.ResponseController]. Middleware can expose the underlying
// response writer via Unwrap. Flush errors surface on the frame that triggered
// them. NewHTTPWriter panics if rw is nil.
func NewHTTPWriter(rw http.ResponseWriter) *Writer {
	if rw == nil {
		panic("sse: http.ResponseWriter cannot be nil")
	}
	h := rw.Header()
	h.Set(contentTypeHeader, eventStreamMediaType+"; charset=utf-8")
	if h.Get(cacheControlHeader) == "" {
		h.Set(cacheControlHeader, "no-cache")
	}
	w := NewWriter(rw)
	w.flush = http.NewResponseController(rw).Flush
	return w
}
