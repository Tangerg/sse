package sse

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newResp(contentTypes ...string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": contentTypes},
		Body:       io.NopCloser(strings.NewReader("data: café\xff\n\n")),
	}
}

func TestHTTPReaderRequiresStatusOK(t *testing.T) {
	resp := newResp("text/event-stream")
	resp.StatusCode = http.StatusNoContent
	if _, err := NewHTTPReader(resp); err == nil {
		t.Errorf("NewHTTPReader() accepted status %d, want error", resp.StatusCode)
	}
}

func TestHTTPReaderContentType(t *testing.T) {
	for _, tc := range []struct {
		name         string
		contentTypes []string
		accepted     bool
	}{
		{"missing", nil, false},
		{"wrong_type", []string{"application/json"}, false},
		{"similar_prefix", []string{"text/event-streaming"}, false},
		{"embedded_space", []string{"text/ event-stream"}, false},
		{"non_HTTP_whitespace", []string{"\u00a0text/event-stream"}, false},
		{"non_ASCII_letter", []string{"text/event-ſtream"}, false},
		{"SSE", []string{"text/event-stream"}, true},
		{"mixed_case_and_HTTP_whitespace", []string{" \tText/Event-Stream \t"}, true},
		{"trailing_semicolon", []string{"text/event-stream;"}, true},
		{"UTF8_charset", []string{"text/event-stream; charset=utf-8"}, true},
		{"other_charset", []string{"text/event-stream; charset=windows-1252"}, true},
		{"incomplete_parameter", []string{"text/event-stream; charset"}, true},
		{"repeated_parameter", []string{"text/event-stream; charset=a; charset=b"}, true},
		{"last_header_SSE", []string{"text/plain", "text/event-stream"}, true},
		{"last_header_plain_text", []string{"text/event-stream", "text/plain"}, false},
		{"last_header_invalid", []string{"text/event-stream", "invalid"}, false},
		{"comma_in_subtype", []string{"text/plain, text/event-stream"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := NewHTTPReader(newResp(tc.contentTypes...))
			if (err == nil) != tc.accepted {
				t.Fatalf("Content-Type %q: got error %v, want accepted=%t", tc.contentTypes, err, tc.accepted)
			}
			if tc.accepted {
				msgs, err := collectMessages(r)
				if err != nil || len(msgs) != 1 || string(msgs[0].Data) != "café�" {
					t.Errorf("decoded %s, %v, want one message with data %q", describe(msgs), err, "café\uFFFD")
				}
			}
		})
	}
}

func TestHTTPWriterHeaders(t *testing.T) {
	rr := httptest.NewRecorder()
	NewHTTPWriter(rr)
	for name, want := range map[string]string{
		"Content-Type":  "text/event-stream; charset=utf-8",
		"Cache-Control": "no-cache",
		// Connection is a hop-by-hop header that HTTP/2 forbids.
		"Connection": "",
	} {
		if got := rr.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestHTTPWriterKeepsCacheControl(t *testing.T) {
	rr := httptest.NewRecorder()
	rr.Header().Set("Cache-Control", "no-store")
	NewHTTPWriter(rr)
	if got := rr.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want %q", got, "no-store")
	}
}

// nonFlusher hides the underlying ResponseWriter's Flusher (it exposes only the
// ResponseWriter interface and no Unwrap), so flushing through
// http.ResponseController is unsupported.
type nonFlusher struct {
	http.ResponseWriter
}

type wrappedResponseWriter struct{ http.ResponseWriter }

func (w wrappedResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

type shortResponseWriter struct{ *httptest.ResponseRecorder }

func (w shortResponseWriter) Write(p []byte) (int, error) {
	return w.ResponseRecorder.Write(p[:len(p)-1])
}

func TestHTTPWriterFlushesOnlyCompleteFrames(t *testing.T) {
	rec := httptest.NewRecorder()
	err := NewHTTPWriter(shortResponseWriter{rec}).WriteComment("heartbeat")
	if !errors.Is(err, io.ErrShortWrite) || rec.Flushed {
		t.Errorf("short write: error %v, flushed %t, want %v, false", err, rec.Flushed, io.ErrShortWrite)
	}
}

type flushRecorder struct {
	*httptest.ResponseRecorder
	flushes int
	err     error
}

func (r *flushRecorder) FlushError() error {
	r.flushes++
	return r.err
}

func TestHTTPWriterFlushFailureIsTerminal(t *testing.T) {
	want := errors.New("flush failed")
	rec := &flushRecorder{ResponseRecorder: httptest.NewRecorder(), err: want}
	w := NewHTTPWriter(wrappedResponseWriter{rec})
	if err := w.WriteComment("first"); !errors.Is(err, want) {
		t.Fatalf("first flush returned %v, want %v", err, want)
	}
	rec.err = nil
	if err := w.WriteRetry(0); !errors.Is(err, want) {
		t.Errorf("next frame returned %v, want %v", err, want)
	}
	if rec.flushes != 1 || rec.Body.String() != ": first\n" {
		t.Errorf("flushes = %d, body = %q, want 1, %q", rec.flushes, rec.Body, ": first\n")
	}
}

type errorResponseWriter struct {
	header http.Header
	err    error
}

func (w *errorResponseWriter) Header() http.Header       { return w.header }
func (*errorResponseWriter) WriteHeader(int)             {}
func (w *errorResponseWriter) Write([]byte) (int, error) { return 0, w.err }

// Flushability is not probed at construction, so the first write reports it.
func TestHTTPWriterRequiresFlusher(t *testing.T) {
	w := NewHTTPWriter(&nonFlusher{httptest.NewRecorder()})
	if err := w.Write(Message{Data: []byte("x")}); !errors.Is(err, http.ErrNotSupported) {
		t.Errorf("Write() error = %v, want %v", err, http.ErrNotSupported)
	}
}

func TestHTTPWriterPropagatesWriteFailure(t *testing.T) {
	want := errors.New("connection closed")
	rw := &errorResponseWriter{header: make(http.Header), err: want}
	if err := NewHTTPWriter(rw).Write(Message{Data: []byte("x")}); !errors.Is(err, want) {
		t.Errorf("Write() error = %v, want %v", err, want)
	}
}
