package sse

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

type errorWriter struct {
	err error
}

func (w errorWriter) Write([]byte) (int, error) {
	return 0, w.err
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) {
	return len(p) - 1, nil
}

type writeFunc func([]byte) (int, error)

func (f writeFunc) Write(p []byte) (int, error) { return f(p) }

func TestWriterStopsAfterPartialFrame(t *testing.T) {
	writeErr := errors.New("connection interrupted")
	for _, tc := range []struct {
		name string
		err  error
		want error
	}{
		{"partial_write", writeErr, writeErr},
		{"short_write", nil, io.ErrShortWrite},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var wire bytes.Buffer
			calls := 0
			w := NewWriter(writeFunc(func(p []byte) (int, error) {
				calls++
				if calls == 1 {
					n, _ := wire.Write(p[:len(p)-1])
					return n, tc.err
				}
				return wire.Write(p)
			}))
			if err := w.Write(Message{Data: []byte("first")}); !errors.Is(err, tc.want) {
				t.Fatalf("partial write returned %v, want %v", err, tc.want)
			}
			for _, err := range []error{
				w.WriteComment("ping"), w.WriteRetry(0), w.WriteRetryMilliseconds("invalid"),
				w.WriteLastEventID(""), w.Write(Message{}),
			} {
				if !errors.Is(err, tc.want) {
					t.Errorf("operation on failed stream returned %v, want %v", err, tc.want)
				}
			}
			if calls != 1 {
				t.Errorf("destination received %d writes, want 1", calls)
			}
			msgs, err := collectMessages(NewReader(&wire))
			if err != nil || len(msgs) != 0 {
				t.Errorf("incomplete frame yielded %s, %v, want no messages", describe(msgs), err)
			}
		})
	}
}

func TestWriterCanContinueAfterInvalidInput(t *testing.T) {
	var wire bytes.Buffer
	w := NewWriter(&wire)
	for _, err := range []error{
		w.Write(Message{ID: eventID("first"), Data: []byte{0xff}}),
		w.WriteComment("\xff"),
		w.WriteRetry(-1),
		w.WriteRetryMilliseconds(""),
		w.WriteRetryMilliseconds("１"),
		w.WriteRetryMilliseconds("1\ndata: injected"),
		w.WriteLastEventID("bad\nid"),
		w.WriteLastEventID("bad\x00id"),
		w.WriteLastEventID("\xff"),
	} {
		if err == nil {
			t.Fatal("invalid input accepted")
		}
	}
	if err := w.Write(Message{ID: eventID("next"), Data: []byte("ok")}); err != nil {
		t.Fatal(err)
	}
	if got, want := wire.String(), "id: next\ndata: ok\n\n"; got != want {
		t.Errorf("wire = %q, want %q", got, want)
	}
}

func TestForwardedMessagesPreserveLastEventID(t *testing.T) {
	in := NewReader(strings.NewReader("id: 7\ndata: first\n\ndata: inherited\n\nid:\n\ndata: reset\n\n"))
	var wire bytes.Buffer
	out := NewWriter(&wire)
	for msg, err := range in.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		if err := out.Write(Message{ID: &msg.ID, Event: msg.Event, Data: msg.Data}); err != nil {
			t.Fatal(err)
		}
	}
	msgs, err := collectMessages(NewReader(&wire))
	if err != nil || len(msgs) != 3 {
		t.Fatalf("forwarded messages = %s, %v, want 3 messages", describe(msgs), err)
	}
	for i, want := range []string{"7", "7", ""} {
		if msgs[i].ID != want {
			t.Errorf("forwarded message %d: ID = %q, want %q", i, msgs[i].ID, want)
		}
	}
}

func eventID(id string) *string { return &id }

func writeMessage(t *testing.T, msg Message) string {
	t.Helper()
	var buf bytes.Buffer
	w := NewWriter(&buf)
	if err := w.Write(msg); err != nil {
		t.Fatalf("Write: %v", err)
	}
	return buf.String()
}

func renderComment(t *testing.T, comment string) string {
	t.Helper()
	var buf bytes.Buffer
	w := NewWriter(&buf)
	if err := w.WriteComment(comment); err != nil {
		t.Fatalf("WriteComment: %v", err)
	}
	return buf.String()
}

func TestWriterWrite(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  Message
		want string
	}{
		{"data", Message{Data: []byte("hello")}, "data: hello\n\n"},
		{"event", Message{Event: "update", Data: []byte("hello")}, "event: update\ndata: hello\n\n"},
		{"id", Message{ID: eventID("42"), Data: []byte("hello")}, "id: 42\ndata: hello\n\n"},
		{"empty_id_resets_receiver", Message{ID: eventID(""), Data: []byte("hello")}, "id:\ndata: hello\n\n"},
		{"multiline_data", Message{Data: []byte("line1\nline2")}, "data: line1\ndata: line2\n\n"},
		// A message carrying only a type must still produce a dispatchable event.
		{"empty_data", Message{Event: "refresh"}, "event: refresh\ndata:\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := writeMessage(t, tc.msg); got != tc.want {
				t.Errorf("Write() sent %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWriterWriteRejectsInvalidMessage(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  Message
	}{
		{"id_LF", Message{ID: eventID("a\nb"), Data: []byte("x")}},
		{"id_CR", Message{ID: eventID("a\rb"), Data: []byte("x")}},
		{"id_NUL", Message{ID: eventID("a\x00b"), Data: []byte("x")}},
		{"id_invalid_UTF8", Message{ID: eventID("\xff"), Data: []byte("x")}},
		{"event_LF", Message{Event: "a\nb", Data: []byte("x")}},
		{"event_CR", Message{Event: "a\rb", Data: []byte("x")}},
		{"event_invalid_UTF8", Message{Event: "\xff", Data: []byte("x")}},
		{"data_invalid_UTF8", Message{Data: []byte{0xff}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := NewWriter(&buf).Write(tc.msg); err == nil {
				t.Error("Write() succeeded, want error")
			}
			if buf.Len() != 0 {
				t.Errorf("Write() sent %q, want nothing", buf.Bytes())
			}
		})
	}
}

func TestWriterWriteComment(t *testing.T) {
	for _, tc := range []struct{ name, comment, want string }{
		{"text", "heartbeat", ": heartbeat\n"},
		{"empty", "", ":\n"},
		{"LF", "a\nb", ": a\n: b\n"},
		{"CRLF", "a\r\nb", ": a\n: b\n"},
		{"trailing_LF", "a\n", ": a\n:\n"},
		{"trailing_CR", "a\r", ": a\n:\n"},
		{"trailing_CRLF", "a\r\n", ": a\n:\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := renderComment(t, tc.comment); got != tc.want {
				t.Errorf("WriteComment(%q) sent %q, want %q", tc.comment, got, tc.want)
			}
		})
	}

	t.Run("invalid_UTF8", func(t *testing.T) {
		var buf bytes.Buffer
		if err := NewWriter(&buf).WriteComment("\xff"); err == nil {
			t.Error("WriteComment() succeeded, want error")
		}
		if buf.Len() != 0 {
			t.Errorf("WriteComment() sent %q, want nothing", buf.Bytes())
		}
	})
}

func TestWriterPropagatesWriteFailures(t *testing.T) {
	want := errors.New("write failed")
	operations := []struct {
		name string
		do   func(*Writer) error
	}{
		{"Write", func(w *Writer) error { return w.Write(Message{Data: []byte("x")}) }},
		{"WriteComment", func(w *Writer) error { return w.WriteComment("ping") }},
		{"WriteRetry", func(w *Writer) error { return w.WriteRetry(1) }},
		{"WriteRetryMilliseconds", func(w *Writer) error { return w.WriteRetryMilliseconds("0") }},
		{"WriteLastEventID", func(w *Writer) error { return w.WriteLastEventID("1") }},
	}
	for _, op := range operations {
		t.Run(op.name, func(t *testing.T) {
			if err := op.do(NewWriter(errorWriter{err: want})); !errors.Is(err, want) {
				t.Errorf("error = %v, want %v", err, want)
			}
		})
	}

	t.Run("short_write", func(t *testing.T) {
		err := NewWriter(shortWriter{}).Write(Message{Data: []byte("x")})
		if !errors.Is(err, io.ErrShortWrite) {
			t.Errorf("error = %v, want io.ErrShortWrite", err)
		}
	})
}

func TestRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		msg  Message
	}{
		{"data", Message{Data: []byte("hello")}},
		{"all_fields", Message{ID: eventID("1"), Event: "update", Data: []byte("hello world")}},
		{"multiline_data", Message{Data: []byte("line1\nline2\nline3")}},
		{"trailing_newline", Message{Data: []byte("hello\n")}},
		{"NUL_in_event_and_data", Message{Event: "x\x00y", Data: []byte("a\x00b")}},
		{"empty_data", Message{Event: "refresh"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			w := NewWriter(&buf)
			if err := w.Write(tt.msg); err != nil {
				t.Fatal(err)
			}

			msgs := requireMessages(t, buf.String(), 1)

			got := msgs[0]
			if string(got.Data) != string(tt.msg.Data) {
				t.Errorf("data = %q, want %q", got.Data, tt.msg.Data)
			}
			var wantID string
			if tt.msg.ID != nil {
				wantID = *tt.msg.ID
			}
			if wantSet := tt.msg.ID != nil; got.ID != wantID || got.IDSet != wantSet {
				t.Errorf("ID = %q, IDSet = %t, want %q, %t", got.ID, got.IDSet, wantID, wantSet)
			}
			wantEvent := tt.msg.Event
			if wantEvent == "" {
				wantEvent = defaultEvent
			}
			if got.Event != wantEvent {
				t.Errorf("event = %q, want %q", got.Event, wantEvent)
			}
		})
	}
}
