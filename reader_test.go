package sse

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

type errorReader struct {
	err error
}

func (r errorReader) Read([]byte) (int, error) {
	return 0, r.err
}

type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

func TestReaderDispatchesBeforeNextRead(t *testing.T) {
	src := io.MultiReader(strings.NewReader("data: live\r\r"), readFunc(func([]byte) (int, error) {
		t.Fatal("read past the blank line before yielding the event")
		return 0, io.EOF
	}))
	for msg, err := range NewReader(src).Messages() {
		if err != nil || string(msg.Data) != "live" {
			t.Fatalf("got %q, %v, want %q", msg.Data, err, "live")
		}
		return
	}
	t.Fatal("missing event")
}

func TestReaderPreservesTransportError(t *testing.T) {
	for _, input := range []string{"da", "\uFEFF", "retry: 1500\ndata: ok\n\nretry: 2"} {
		t.Run(strconv.Quote(input), func(t *testing.T) {
			src := strings.NewReader(input)
			r := NewReader(readFunc(func(p []byte) (int, error) {
				n, err := src.Read(p)
				if n > 0 && src.Len() == 0 {
					return n, io.ErrUnexpectedEOF
				}
				return n, err
			}))
			msgs, err := collectMessages(r)
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("Messages() error = %v, want %v", err, io.ErrUnexpectedEOF)
			}
			if strings.HasPrefix(input, "retry:") {
				if len(msgs) != 1 || string(msgs[0].Data) != "ok" {
					t.Fatalf("completed events = %s, want one with data %q", describe(msgs), "ok")
				}
				if d, ok := r.Retry(); !ok || d != 1500*time.Millisecond {
					t.Errorf("Retry() after a truncated field = (%v, %v), want (1.5s, true)", d, ok)
				}
			}
		})
	}
}

func TestReaderLineLimitBetweenEvents(t *testing.T) {
	r := NewReader(strings.NewReader("data:a\n\ndata:longer\n\n"))
	r.MaxLineBytes = len("data:a")
	for msg, err := range r.Messages() {
		if err != nil || string(msg.Data) != "a" {
			t.Fatalf("first event = %q, %v, want %q", msg.Data, err, "a")
		}
		break
	}
	r.MaxLineBytes = len("data:longer")
	msgs, err := collectMessages(r)
	if err != nil || len(msgs) != 1 || string(msgs[0].Data) != "longer" {
		t.Fatalf("after raising the limit: got %s, %v, want one event with data %q", describe(msgs), err, "longer")
	}
}

func TestReaderMessagesOwnTheirData(t *testing.T) {
	r := NewReader(strings.NewReader("data: first\n\ndata: later\n\n"))
	msgs, err := collectMessages(r)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("got %s, %v, want 2 messages", describe(msgs), err)
	}
	msgs[1].Data[0] = 'L'
	if got := string(msgs[0].Data); got != "first" {
		t.Errorf("first payload = %q after editing the second, want %q", got, "first")
	}
}

func requireMessages(t *testing.T, input string, count int) []ReceivedMessage {
	t.Helper()
	msgs, err := collectMessages(NewReader(strings.NewReader(input)))
	if err != nil {
		t.Fatalf("reading %q: %v", input, err)
	}
	if len(msgs) != count {
		t.Fatalf("reading %q yielded %s, want %d messages", input, describe(msgs), count)
	}
	return msgs
}

func TestDecodeUTF8(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
		want string
	}{
		{"valid", []byte("hello 世界"), "hello 世界"},
		{"valid_widths_after_malformed_byte", []byte{0xff, 'A', 0xc2, 0xa2, 0xe1, 0x80, 0x80, 0xf1, 0x80, 0x80, 0x80}, "�A¢က\U00040000"},
		{"E0_lower_boundary", []byte{0xe0, 0x80, 0x80}, "���"},
		{"ED_upper_boundary", []byte{0xed, 0xa0, 0x80}, "���"},
		{"F0_lower_boundary", []byte{0xf0, 0x80, 0x80, 0x80}, "����"},
		{"F4_upper_boundary", []byte{0xf4, 0x90, 0x80, 0x80}, "����"},
		{"continuation_error_reprocesses_byte", []byte{0xe1, 0x80, 'A'}, "�A"},
		{"truncated_at_EOF", []byte{0xf1, 0x80, 0x80}, "�"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(decodeUTF8(tt.in)); got != tt.want {
				t.Errorf("decodeUTF8(% x) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestNilArgumentsPanic(t *testing.T) {
	for _, tc := range []struct {
		name string
		call func()
	}{
		{"NewReader", func() { NewReader(nil) }},
		{"NewWriter", func() { NewWriter(nil) }},
		{"NewHTTPReader", func() { NewHTTPReader(nil) }},
		{"NewHTTPReader_Body", func() { NewHTTPReader(&http.Response{StatusCode: http.StatusOK}) }},
		{"NewHTTPWriter", func() { NewHTTPWriter(nil) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Errorf("%s with a nil argument returned, want panic", tc.name)
				}
			}()
			tc.call()
		})
	}
}

func TestReaderYieldsInitialReadError(t *testing.T) {
	want := errors.New("read failed")
	if _, err := collectMessages(NewReader(errorReader{err: want})); !errors.Is(err, want) {
		t.Errorf("Messages() error = %v, want %v", err, want)
	}
}

func TestReaderReportsWrappedEOF(t *testing.T) {
	wrapped := fmt.Errorf("connection lost: %w", io.EOF)
	if _, err := collectMessages(NewReader(errorReader{err: wrapped})); !errors.Is(err, wrapped) {
		t.Errorf("Messages() error = %v, want %v", err, wrapped)
	}
}

func TestReaderMaxLineBytes(t *testing.T) {
	const limit = 16
	atLimit := "data: " + strings.Repeat("x", limit-len("data: "))
	aboveDefault := "data: " + strings.Repeat("x", 128*1024)
	for _, tc := range []struct {
		name         string
		line         string
		ending       string
		maxLineBytes int
		wantErr      error
	}{
		{"exact_limit_LF", atLimit, "\n", limit, nil},
		{"exact_limit_CR", atLimit, "\r", limit, nil},
		{"exact_limit_CRLF", atLimit, "\r\n", limit, nil},
		{"one_byte_over", atLimit + "x", "\n", limit, ErrLineTooLarge},
		{"zero_uses_default", "data: hello", "\n", 0, nil},
		{"above_default", aboveDefault, "\n", 0, ErrLineTooLarge},
		{"raised_limit", aboveDefault, "\n", 256 * 1024, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewReader(strings.NewReader(tc.line + tc.ending + tc.ending))
			r.MaxLineBytes = tc.maxLineBytes
			msgs, err := collectMessages(r)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) || len(msgs) != 0 {
					t.Fatalf("got %d messages, error %v, want only %v", len(msgs), err, tc.wantErr)
				}
				return
			}
			want := strings.TrimPrefix(tc.line, "data: ")
			if err != nil || len(msgs) != 1 || string(msgs[0].Data) != want {
				t.Errorf("got %d messages, error %v, want one message with the %d-byte payload", len(msgs), err, len(want))
			}
		})
	}
}

func collectMessages(r *Reader) ([]ReceivedMessage, error) {
	var msgs []ReceivedMessage
	for msg, err := range r.Messages() {
		if err != nil {
			return msgs, err
		}
		msgs = append(msgs, msg)
	}
	return msgs, nil
}

func TestReaderMessagesCalledTwice(t *testing.T) {
	r := NewReader(strings.NewReader("id: 1\ndata: hello\n\n"))

	first, err := collectMessages(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 {
		t.Fatalf("first call: got %d messages, want 1", len(first))
	}

	second, err := collectMessages(r)
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if len(second) != 0 {
		t.Errorf("second call: got %d messages, want 0", len(second))
	}
}

func TestReaderReadPrimitive(t *testing.T) {
	r := NewReader(strings.NewReader(": heartbeat\n\nretry: 1500\n\ndata: first\n\ndata: second\n\n"))

	first, err := r.read()
	if err != nil {
		t.Fatal(err)
	}
	if got := string(first.Data); got != "first" {
		t.Errorf("first Data = %q, want %q", got, "first")
	}
	if retry, ok := r.Retry(); !ok || retry != 1500*time.Millisecond {
		t.Errorf("Retry() = (%v, %v), want (1.5s, true)", retry, ok)
	}

	second, err := r.read()
	if err != nil {
		t.Fatal(err)
	}
	if got := string(second.Data); got != "second" {
		t.Errorf("second Data = %q, want %q", got, "second")
	}

	if _, err := r.read(); err != io.EOF {
		t.Errorf("third read error = %v, want io.EOF", err)
	}
	if _, err := r.read(); err != io.EOF {
		t.Errorf("read after EOF error = %v, want io.EOF", err)
	}
}

func TestReaderReadPrimitiveSharesPosition(t *testing.T) {
	r := NewReader(strings.NewReader("data: first\n\ndata: second\n\n"))
	if _, err := r.read(); err != nil {
		t.Fatal(err)
	}

	msgs, err := collectMessages(r)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || string(msgs[0].Data) != "second" {
		t.Errorf("Messages() after read = %s, want only the second event", describe(msgs))
	}
}

func TestReaderMessages(t *testing.T) {
	hello := []ReceivedMessage{{Event: "message", Data: []byte("hello")}}
	for _, tc := range []struct {
		name  string
		input string
		want  []ReceivedMessage
	}{
		{"default_event_type", "data: hello\n\n", hello},
		{"named_event", "event: update\ndata: hello\n\n", []ReceivedMessage{{Event: "update", Data: []byte("hello")}}},
		{"id", "id: 42\ndata: hello\n\n", []ReceivedMessage{{ID: "42", IDSet: true, Event: "message", Data: []byte("hello")}}},
		{"id_persists", "id: 1\ndata: first\n\ndata: second\n\n", []ReceivedMessage{
			{ID: "1", IDSet: true, Event: "message", Data: []byte("first")},
			{ID: "1", Event: "message", Data: []byte("second")},
		}},
		{"id_with_NUL_ignored", "id: bad\x00id\ndata: hello\n\n", hello},
		{"comment_ignored", ": this is a comment\ndata: hello\n\n", hello},
		{"no_data_no_dispatch", "event: ping\n\n", nil},
		{"incomplete_event_at_EOF", "data: hello", nil},
		{"multiline_data", "data: line1\ndata: line2\ndata: line3\n\n", []ReceivedMessage{{Event: "message", Data: []byte("line1\nline2\nline3")}}},
		{"BOM", "\uFEFFdata: hello\n\n", hello},
		{"CRLF", "data: hello\r\n\r\n", hello},
		{"CR", "data: hello\r\r", hello},
		{"several_events", "data: a\n\ndata: b\n\ndata: c\n\n", []ReceivedMessage{
			{Event: "message", Data: []byte("a")},
			{Event: "message", Data: []byte("b")},
			{Event: "message", Data: []byte("c")},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msgs, err := collectMessages(NewReader(strings.NewReader(tc.input)))
			if err != nil {
				t.Fatalf("reading %q: %v", tc.input, err)
			}
			if got, want := describe(msgs), describe(tc.want); got != want {
				t.Errorf("reading %q yielded %s, want %s", tc.input, got, want)
			}
		})
	}
}

// describe renders payloads as text, which %v prints as byte values.
func describe(msgs []ReceivedMessage) string {
	var b strings.Builder
	for _, msg := range msgs {
		fmt.Fprintf(&b, "{ID:%q IDSet:%t Event:%q Data:%q}", msg.ID, msg.IDSet, msg.Event, msg.Data)
	}
	return cmp.Or(b.String(), "no messages")
}

func TestEventIDPresenceIsLocalToTheDispatchedBlock(t *testing.T) {
	input := "id: checkpoint\n\ndata: inherited\n\n" +
		"data: repeated\nid: checkpoint\nid: bad\x00id\n\n" +
		"id: bad\x00id\ndata: ignored\n\n" +
		"id: first\nid\ndata: reset\n\n" +
		"data: empty\n\n"
	want := []struct {
		id  string
		set bool
	}{{"checkpoint", false}, {"checkpoint", true}, {"checkpoint", false}, {"", true}, {"", false}}
	for i, msg := range requireMessages(t, input, len(want)) {
		if msg.ID != want[i].id || msg.IDSet != want[i].set {
			t.Errorf("%s: ID %q, IDSet %t, want %+v", msg.Data, msg.ID, msg.IDSet, want[i])
		}
	}
}

func TestReconnectKeepsCommittedState(t *testing.T) {
	r := NewReader(strings.NewReader("id: previous\nretry: 25\n\nid: partial\ndata: incomplete\n"))
	r.MaxBlockBytes = 64
	if messages, err := collectMessages(r); err != nil || len(messages) != 0 {
		t.Fatalf("unfinished event: got %s, %v, want no messages", describe(messages), err)
	}
	r.Reconnect(strings.NewReader(": heartbeat\n\n"))
	if _, err := collectMessages(r); err != nil {
		t.Fatalf("after heartbeat: %v", err)
	}
	if retry, _ := r.RetryMilliseconds(); r.LastEventID() != "previous" || retry != "25" {
		t.Fatalf("after heartbeat: ID %q, retry %q, want %q, %q", r.LastEventID(), retry, "previous", "25")
	}
	r.Reconnect(strings.NewReader("data: resumed\n\nid:\n\n"))
	events, err := collectMessages(r)
	if err != nil {
		t.Fatalf("resumption: %v", err)
	}
	want := []ReceivedMessage{{ID: "previous", Event: "message", Data: []byte("resumed")}}
	if describe(events) != describe(want) || r.LastEventID() != "" {
		t.Fatalf("resumption: got %s, last ID %q, want %s, last ID %q", describe(events), r.LastEventID(), describe(want), "")
	}
	r.Reconnect(strings.NewReader(strings.Repeat(":\n", 33)))
	if _, err := collectMessages(r); !errors.Is(err, ErrBlockTooLarge) {
		t.Fatalf("unbounded comments: got error %v, want %v", err, ErrBlockTooLarge)
	}
	r.Reconnect(strings.NewReader("data: next\n\n"))
	if events, err := collectMessages(r); err != nil || len(events) != 1 || events[0].ID != "" {
		t.Fatalf("after reset: got %s, %v, want one event without an ID", describe(events), err)
	}
}

func TestReaderWireBlockBudget(t *testing.T) {
	partial := NewReader(strings.NewReader(":\r\n"))
	partial.MaxBlockBytes = 2
	if _, err := collectMessages(partial); !errors.Is(err, ErrBlockTooLarge) {
		t.Fatalf("oversized CRLF field at EOF: got error %v, want %v", err, ErrBlockTooLarge)
	}
	for _, lineEnd := range []string{"\n", "\r", "\r\n"} {
		block := strings.Join([]string{": note", "other: field", "id: x", "data: a", "", ""}, lineEnd)
		r := NewReader(strings.NewReader("\ufeff" + block + block))
		r.MaxBlockBytes = len(block)
		if lineEnd == "\r\n" {
			r.MaxBlockBytes--
		}
		if events, err := collectMessages(r); err != nil || len(events) != 2 {
			t.Fatalf("ending %q at the limit: got %s, %v, want 2 messages", lineEnd, describe(events), err)
		}
		r.MaxBlockBytes--
		r.Reconnect(strings.NewReader(block))
		if events, err := collectMessages(r); len(events) != 0 || !errors.Is(err, ErrBlockTooLarge) {
			t.Fatalf("ending %q over the limit: got %s, %v, want only %v", lineEnd, describe(events), err, ErrBlockTooLarge)
		}
	}
}
