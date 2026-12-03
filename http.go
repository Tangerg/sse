package sse

import (
	"errors"
	"fmt"
	"net/http"
	"net/textproto"
	"strings"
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
	values := resp.Header.Values(contentTypeHeader)
	if len(values) == 0 {
		return nil, errors.New("sse: missing Content-Type header")
	}
	// MIME Sniffing uses the last supplied header. Only its essence matters
	// for SSE because the body is always decoded as UTF-8.
	contentType := values[len(values)-1]
	essence, _, _ := strings.Cut(contentType, ";")
	essence = textproto.TrimString(essence)
	// The length check excludes non-ASCII letters that EqualFold equates to ASCII.
	if len(essence) != len(eventStreamMediaType) || !strings.EqualFold(essence, eventStreamMediaType) {
		return nil, fmt.Errorf("sse: Content-Type must be %s, got %q", eventStreamMediaType, contentType)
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
