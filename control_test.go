package sse

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWriterWriteRetry(t *testing.T) {
	for _, tc := range []struct {
		name  string
		delay time.Duration
		want  string
	}{
		{"seconds", 5 * time.Second, "retry: 5000\n\n"},
		{"zero", 0, "retry: 0\n\n"},
		{"sub_millisecond_rounds_up", 500 * time.Microsecond, "retry: 1\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := NewWriter(&buf).WriteRetry(tc.delay); err != nil {
				t.Fatal(err)
			}
			if got := buf.String(); got != tc.want {
				t.Errorf("WriteRetry(%v) sent %q, want %q", tc.delay, got, tc.want)
			}
		})
	}

	t.Run("negative", func(t *testing.T) {
		var buf bytes.Buffer
		if err := NewWriter(&buf).WriteRetry(-time.Second); err == nil {
			t.Error("WriteRetry(-1s) succeeded, want error")
		}
		if buf.Len() != 0 {
			t.Errorf("WriteRetry(-1s) sent %q, want nothing", buf.Bytes())
		}
	})
}

// A duration near math.MaxInt64 must not overflow into a negative
// retry, and must round-trip to a positive (clamped) value.
func TestWriterWriteRetryMaxDuration(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf)
	if err := w.WriteRetry(time.Duration(math.MaxInt64)); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if strings.Contains(out, "-") {
		t.Fatalf("WriteRetry(max) sent %q, want a positive delay", out)
	}

	r := NewReader(strings.NewReader(out))
	if _, err := collectMessages(r); err != nil {
		t.Fatal(err)
	}
	d, ok := r.Retry()
	if !ok || d != time.Duration(math.MaxInt64) {
		t.Errorf("Retry() = (%v, %t), want (%v, true)", d, ok, time.Duration(math.MaxInt64))
	}
}

func TestWriterWriteLastEventID(t *testing.T) {
	for _, tc := range []struct{ id, wire string }{
		{"", "id:\n\n"},
		{" 7:東京", "id:  7:東京\n\n"},
	} {
		var buf bytes.Buffer
		if err := NewWriter(&buf).WriteLastEventID(tc.id); err != nil {
			t.Fatal(err)
		}
		if got := buf.String(); got != tc.wire {
			t.Fatalf("wire = %q, want %q", got, tc.wire)
		}
		buf.WriteString("data: next\n\n")
		r := NewReader(&buf)
		msgs, err := collectMessages(r)
		if err != nil || len(msgs) != 1 || msgs[0].ID != tc.id || r.LastEventID() != tc.id {
			t.Errorf("got %s, last ID %q, error %v, want one message with ID %q", describe(msgs), r.LastEventID(), err, tc.id)
		}
	}
}

func TestRetryMillisecondsRelay(t *testing.T) {
	for _, digits := range []string{"0", "00042", "9223372036855", strings.Repeat("9", 80)} {
		r := NewReader(strings.NewReader("retry: " + digits + "\rretry: invalid\nretry: 1"))
		if got, ok := r.RetryMilliseconds(); got != "" || ok {
			t.Fatalf("RetryMilliseconds() before reading = (%q, %t), want (\"\", false)", got, ok)
		}
		msgs, err := collectMessages(r)
		if err != nil || len(msgs) != 0 {
			t.Fatalf("retry-only stream yielded %s, %v, want no messages", describe(msgs), err)
		}
		received, ok := r.RetryMilliseconds()
		if !ok {
			t.Fatalf("RetryMilliseconds() reported no delay, want %q", digits)
		}
		var dst bytes.Buffer
		if err := NewWriter(&dst).WriteRetryMilliseconds(received); err != nil {
			t.Fatal(err)
		}
		if got, want := dst.String(), "retry: "+digits+"\n\n"; got != want {
			t.Errorf("forwarded %q, want %q", got, want)
		}
	}
}

func TestRetryMillisecondsSnapshot(t *testing.T) {
	r := NewReader(strings.NewReader("retry: 0010\ndata: a\n\nretry: 0020\ndata: b\n\n"))
	var delays []string
	for _, err := range r.Messages() {
		if err != nil {
			t.Fatal(err)
		}
		delay, _ := r.RetryMilliseconds()
		delays = append(delays, delay)
	}
	if want := []string{"0010", "0020"}; !slices.Equal(delays, want) {
		t.Errorf("delays = %q, want %q", delays, want)
	}
}

func TestReaderRetry(t *testing.T) {
	for _, tc := range []struct {
		name   string
		input  string
		want   time.Duration
		wantOK bool
	}{
		{"unset", "data: x\n\n", 0, false},
		{"milliseconds", "retry: 3000\ndata: x\n\n", 3 * time.Second, true},
		{"non_digits_ignored", "retry: 3s\ndata: x\n\n", 0, false},
		{"standalone_frame_at_EOF", "data: x\n\nretry: 7000\n\n", 7 * time.Second, true},
		{"largest_whole_millisecond", fmt.Sprintf("retry: %d\n", maxRetryMS), time.Duration(maxRetryMS) * time.Millisecond, true},
		{"one_millisecond_over_saturates", fmt.Sprintf("retry: %d\n", maxRetryMS+1), math.MaxInt64, true},
		{"beyond_uint64_saturates", "retry: " + strings.Repeat("9", 25) + "\n", math.MaxInt64, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := NewReader(strings.NewReader(tc.input))
			if _, err := collectMessages(r); err != nil {
				t.Fatal(err)
			}
			if got, ok := r.Retry(); got != tc.want || ok != tc.wantOK {
				t.Errorf("Retry() = (%v, %t), want (%v, %t)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestReaderLastEventID(t *testing.T) {
	t.Run("dispatched_id", func(t *testing.T) {
		r := NewReader(strings.NewReader("id: 5\ndata: x\n\n"))
		if _, err := collectMessages(r); err != nil {
			t.Fatal(err)
		}
		if got := r.LastEventID(); got != "5" {
			t.Errorf("LastEventID() = %q, want %q", got, "5")
		}
	})

	// An id in a trailing event that never dispatched must not change the
	// reconnection state (spec: last event ID string is set at dispatch).
	t.Run("incomplete_event_ignored", func(t *testing.T) {
		r := NewReader(strings.NewReader("id: 1\ndata: first\n\nid: 2\ndata: orphan"))
		msgs, err := collectMessages(r)
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 1 {
			t.Fatalf("got %d messages, want 1", len(msgs))
		}
		if got := r.LastEventID(); got != "1" {
			t.Errorf("LastEventID() = %q, want %q (id:2 never dispatched)", got, "1")
		}
	})

	// A standalone id reset frame updates the reconnection state even though it
	// dispatches no event.
	t.Run("standalone_reset", func(t *testing.T) {
		r := NewReader(strings.NewReader("id: 5\ndata: x\n\nid:\n\n"))
		msgs, err := collectMessages(r)
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 1 || msgs[0].ID != "5" {
			t.Fatalf("got %s, want one message with ID 5", describe(msgs))
		}
		if got := r.LastEventID(); got != "" {
			t.Errorf("LastEventID() = %q, want empty after the reset frame", got)
		}
	})
}

func TestReaderMaxEventBytes(t *testing.T) {
	for _, tc := range []struct{ input, data string }{
		{"data: hello\n\n", "hello"},
		{"data: a\ndata: b\n\n", "a\nb"},
		{"data\ndata\n\n", "\n"},
		{"data: \xff\n\n", "�"},
	} {
		r := NewReader(strings.NewReader(tc.input))
		r.MaxEventBytes = len(tc.data)
		msgs, err := collectMessages(r)
		if err != nil || len(msgs) != 1 || string(msgs[0].Data) != tc.data {
			t.Errorf("reading %q at its %d-byte limit: got %s, %v, want one message with data %q",
				tc.input, r.MaxEventBytes, describe(msgs), err, tc.data)
		}
	}

	t.Run("over_limit_is_terminal", func(t *testing.T) {
		r := NewReader(strings.NewReader("id: last\n\nid: pending\ndata: aaaa\ndata: bbbb\n\n"))
		r.MaxEventBytes = len("aaaa\nbbbb") - 1
		for range 2 {
			msgs, err := collectMessages(r)
			if len(msgs) != 0 || !errors.Is(err, ErrEventTooLarge) {
				t.Fatalf("got %s, %v, want only %v", describe(msgs), err, ErrEventTooLarge)
			}
			if id := r.LastEventID(); id != "last" {
				t.Fatalf("LastEventID() after the failed event = %q, want %q", id, "last")
			}
		}
	})

	t.Run("within_limit", func(t *testing.T) {
		r := NewReader(strings.NewReader("data: aaaa\n\n"))
		r.MaxEventBytes = 100
		msgs, err := collectMessages(r)
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 1 || string(msgs[0].Data) != "aaaa" {
			t.Errorf("got %s, want one message with data %q", describe(msgs), "aaaa")
		}
	})

	t.Run("zero_means_unlimited", func(t *testing.T) {
		big := strings.Repeat("data: x\n", 10000) + "\n"
		r := NewReader(strings.NewReader(big))
		r.MaxEventBytes = 0
		msgs, err := collectMessages(r)
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 1 {
			t.Fatalf("got %d messages, want 1", len(msgs))
		}
	})
}

func TestControlFrameRoundTrip(t *testing.T) {
	t.Run("retry", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewWriter(&buf)
		if err := w.WriteRetry(7 * time.Second); err != nil {
			t.Fatal(err)
		}
		r := NewReader(&buf)
		msgs, err := collectMessages(r)
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 0 {
			t.Errorf("got %d messages, want 0 (control frame dispatches nothing)", len(msgs))
		}
		if d, ok := r.Retry(); !ok || d != 7*time.Second {
			t.Errorf("Retry() = (%v, %v), want (7s, true)", d, ok)
		}
	})

	t.Run("last_event_id_reset", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewWriter(&buf)
		if err := w.Write(Message{ID: eventID("5"), Data: []byte("x")}); err != nil {
			t.Fatal(err)
		}
		if err := w.WriteLastEventID(""); err != nil {
			t.Fatal(err)
		}
		r := NewReader(&buf)
		msgs, err := collectMessages(r)
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 1 || msgs[0].ID != "5" {
			t.Fatalf("got %s, want one message with ID 5", describe(msgs))
		}
		if got := r.LastEventID(); got != "" {
			t.Errorf("LastEventID() = %q, want empty after reset", got)
		}
	})
}
