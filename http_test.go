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

func TestNewHTTPReader(t *testing.T) {
	t.Run("nil response", func(t *testing.T) {
		if _, err := NewHTTPReader(nil); err == nil {
			t.Error("expected error, got nil")
		}
	})

	t.Run("nil body", func(t *testing.T) {
		resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/event-stream"}}}
		if _, err := NewHTTPReader(resp); err == nil {
			t.Error("expected error for nil Body, got nil")
		}
	})

	t.Run("non-200 status", func(t *testing.T) {
		resp := newResp("text/event-stream")
		resp.StatusCode = http.StatusNoContent
		if _, err := NewHTTPReader(resp); err == nil {
			t.Error("expected error for status 204, got nil")
		}
	})
}

func TestHTTPReaderContentType(t *testing.T) {
	for _, tc := range []struct {
		name         string
		contentTypes []string
		accepted     bool
	}{
		{"missing", nil, false},
		{"wrong type", []string{"application/json"}, false},
		{"similar prefix", []string{"text/event-streaming"}, false},
		{"embedded space", []string{"text/ event-stream"}, false},
		{"non-HTTP whitespace", []string{"\u00a0text/event-stream"}, false},
		{"non-ASCII letter", []string{"text/event-ſtream"}, false},
		{"SSE", []string{"text/event-stream"}, true},
		{"mixed case and HTTP whitespace", []string{" \tText/Event-Stream \t"}, true},
		{"trailing semicolon", []string{"text/event-stream;"}, true},
		{"UTF-8 charset", []string{"text/event-stream; charset=utf-8"}, true},
		{"other charset", []string{"text/event-stream; charset=windows-1252"}, true},
		{"incomplete parameter", []string{"text/event-stream; charset"}, true},
		{"repeated parameter", []string{"text/event-stream; charset=a; charset=b"}, true},
		{"last header is SSE", []string{"text/plain", "text/event-stream"}, true},
		{"last header is plain text", []string{"text/event-stream", "text/plain"}, false},
		{"last header is invalid", []string{"text/event-stream", "invalid"}, false},
		{"comma in subtype", []string{"text/plain, text/event-stream"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := NewHTTPReader(newResp(tc.contentTypes...))
			if (err == nil) != tc.accepted {
				t.Fatalf("Content-Type %q: got error %v, want accepted=%t", tc.contentTypes, err, tc.accepted)
			}
			if tc.accepted {
				msgs, err := collectMessages(r)
				if err != nil || len(msgs) != 1 || string(msgs[0].Data) != "café�" {
					t.Errorf("decoded messages = %+v, %v", msgs, err)
				}
			}
		})
	}
}

func TestHTTPWriterHeaders(t *testing.T) {
	t.Run("sets Content-Type and Cache-Control", func(t *testing.T) {
		rr := httptest.NewRecorder()
		NewHTTPWriter(rr)
		h := rr.Header()
		if got := h.Get("Content-Type"); got != "text/event-stream; charset=utf-8" {
			t.Errorf("Content-Type = %q", got)
		}
		if got := h.Get("Cache-Control"); got != "no-cache" {
			t.Errorf("Cache-Control = %q", got)
		}
	})

	t.Run("does not set a Connection header", func(t *testing.T) {
		rr := httptest.NewRecorder()
		NewHTTPWriter(rr)
		h := rr.Header()
		if got := h.Get("Connection"); got != "" {
			t.Errorf("Connection = %q, want empty (hop-by-hop, forbidden under HTTP/2)", got)
		}
	})

	t.Run("does not override existing Cache-Control", func(t *testing.T) {
		rr := httptest.NewRecorder()
		h := rr.Header()
		h.Set("Cache-Control", "no-store")
		NewHTTPWriter(rr)
		if got := h.Get("Cache-Control"); got != "no-store" {
			t.Errorf("Cache-Control = %q, want %q", got, "no-store")
		}
	})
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
	err := NewHTTPWriter(shortResponseWriter{rec}).Comment("heartbeat")
	if !errors.Is(err, io.ErrShortWrite) || rec.Flushed {
		t.Errorf("short write: err = %v, flushed = %t", err, rec.Flushed)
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
	if err := w.Comment("first"); !errors.Is(err, want) {
		t.Fatalf("first flush returned %v, want %v", err, want)
	}
	rec.err = nil
	if err := w.Retry(0); !errors.Is(err, want) {
		t.Errorf("next frame returned %v, want %v", err, want)
	}
	if rec.flushes != 1 || rec.Body.String() != ": first\n" {
		t.Errorf("flushes = %d, body = %q", rec.flushes, rec.Body)
	}
}

type errorResponseWriter struct {
	header http.Header
	err    error
}

func (w *errorResponseWriter) Header() http.Header       { return w.header }
func (*errorResponseWriter) WriteHeader(int)             {}
func (w *errorResponseWriter) Write([]byte) (int, error) { return 0, w.err }

func TestNewHTTPWriter(t *testing.T) {
	t.Run("nil ResponseWriter panics", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Error("expected panic, got none")
			}
		}()
		NewHTTPWriter(nil)
	})

	t.Run("valid ResponseWriter sets SSE headers", func(t *testing.T) {
		rr := httptest.NewRecorder()
		w := NewHTTPWriter(rr)
		if w == nil {
			t.Error("expected non-nil Writer")
		}
		if got := rr.Header().Get("Content-Type"); got != "text/event-stream; charset=utf-8" {
			t.Errorf("Content-Type = %q", got)
		}
	})

	// Flushability is not probed at construction; a non-flushable writer surfaces
	// the error on the first write instead.
	t.Run("non-flushable writer errors on first write", func(t *testing.T) {
		w := NewHTTPWriter(&nonFlusher{httptest.NewRecorder()})
		if err := w.Write(Message{Data: []byte("x")}); err == nil {
			t.Error("expected flush error on write, got nil")
		}
	})

	t.Run("ResponseWriter error is propagated", func(t *testing.T) {
		want := errors.New("connection closed")
		rw := &errorResponseWriter{header: make(http.Header), err: want}
		if err := NewHTTPWriter(rw).Write(Message{Data: []byte("x")}); !errors.Is(err, want) {
			t.Errorf("error = %v, want %v", err, want)
		}
	})
}
