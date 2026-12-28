package sse_test

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"github.com/Tangerg/sse"
)

// Example reads a short event stream and prints each dispatched event. Multiple
// data lines in one event are joined with a newline.
func Example() {
	stream := "event: greeting\ndata: hello\n\n" +
		"data: line one\ndata: line two\n\n"

	r := sse.NewReader(strings.NewReader(stream))
	for msg, err := range r.Messages() {
		if err != nil {
			fmt.Println("error:", err)
			return
		}
		fmt.Printf("[%s] %q\n", msg.Event, msg.Data)
	}
	// Output:
	// [greeting] "hello"
	// [message] "line one\nline two"
}

// ExampleWriter encodes one event. The frame ends with a blank line, which is
// what tells the receiver to dispatch the event.
func ExampleWriter() {
	var buf bytes.Buffer
	w := sse.NewWriter(&buf)
	id := "42"
	if err := w.Write(sse.Message{ID: &id, Event: "update", Data: []byte("payload")}); err != nil {
		fmt.Println("error:", err)
		return
	}
	fmt.Printf("%q", buf.String())
	// Output: "id: 42\nevent: update\ndata: payload\n\n"
}

// ExampleWriter_multiline shows that a Data value containing newlines is split
// into one data line each; the receiver rejoins them with a newline.
func ExampleWriter_multiline() {
	var buf bytes.Buffer
	w := sse.NewWriter(&buf)
	if err := w.Write(sse.Message{Data: []byte("first\nsecond")}); err != nil {
		fmt.Println("error:", err)
		return
	}
	fmt.Printf("%q", buf.String())
	// Output: "data: first\ndata: second\n\n"
}

// ExampleWriter_WriteComment writes a comment line. Receivers ignore comments; a
// periodic comment keeps idle proxies from closing the connection.
func ExampleWriter_WriteComment() {
	var buf bytes.Buffer
	w := sse.NewWriter(&buf)
	if err := w.WriteComment("keep-alive"); err != nil {
		fmt.Println("error:", err)
		return
	}
	fmt.Printf("%q", buf.String())
	// Output: ": keep-alive\n"
}

// ExampleWriter_WriteRetry writes a standalone control frame that sets the client's
// reconnection time without dispatching an event.
func ExampleWriter_WriteRetry() {
	var buf bytes.Buffer
	w := sse.NewWriter(&buf)
	if err := w.WriteRetry(3 * time.Second); err != nil {
		fmt.Println("error:", err)
		return
	}
	fmt.Printf("%q", buf.String())
	// Output: "retry: 3000\n\n"
}

// ExampleReader_Retry recovers the reconnection state after the stream ends —
// including a retry that arrived in its own frame carrying no event.
func ExampleReader_Retry() {
	stream := "id: 7\ndata: tick\n\nretry: 5000\n\n"

	r := sse.NewReader(strings.NewReader(stream))
	for _, err := range r.Messages() {
		if err != nil {
			fmt.Println("error:", err)
			return
		}
	}

	retry, ok := r.Retry()
	fmt.Printf("last id = %q, retry = %v (set: %t)\n", r.LastEventID(), retry, ok)
	// Output: last id = "7", retry = 5s (set: true)
}

func ExampleNewHTTPWriter() {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := sse.NewHTTPWriter(w)
		id := "1"
		if err := sw.Write(sse.Message{ID: &id, Event: "update", Data: []byte("hello")}); err != nil {
			fmt.Println(err)
		}
	})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/events", nil))
	fmt.Println(rec.Header().Get("Content-Type"))
	fmt.Printf("%q\n", rec.Body.String())
	// Output:
	// text/event-stream; charset=utf-8
	// "id: 1\nevent: update\ndata: hello\n\n"
}

func ExampleNewHTTPReader() {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		if _, err := io.WriteString(w, "data: hello\n\n"); err != nil {
			fmt.Println(err)
		}
	}))
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer resp.Body.Close()

	r, err := sse.NewHTTPReader(resp)
	if err != nil {
		fmt.Println(err)
		return
	}
	for msg, err := range r.Messages() {
		if err != nil {
			fmt.Println(err)
			return
		}
		fmt.Printf("%s: %s\n", msg.Event, msg.Data)
	}
	// Output: message: hello
}
