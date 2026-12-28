package sse

import (
	"bytes"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzReader(f *testing.F) {
	seeds := []string{
		"",
		"\uFEFF",
		"data: hello\n\n",
		"event: x\ndata: y\nid: 1\nretry: 100\n\n",
		": comment\n\n",
		"data\r\ndata\rdata\n\n",
		"id: a\x00b\ndata: x\n\n",
		"retry: 99999999999999999999999\n\n",
		"data: no trailing blank line",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}

	f.Fuzz(func(t *testing.T, in []byte) {
		r := NewReader(bytes.NewReader(in))
		r.MaxLineBytes = len(in)
		for msg, err := range r.Messages() {
			if err != nil {
				t.Fatal(err)
			}
			if !utf8.ValidString(msg.ID) || !utf8.ValidString(msg.Event) || !utf8.Valid(msg.Data) {
				t.Fatalf("decoded %s, want valid UTF-8", describe([]ReceivedMessage{msg}))
			}
			if msg.Event == "" || msg.ID != r.LastEventID() {
				t.Fatalf("dispatched %s with last ID %q, want a type and the last ID", describe([]ReceivedMessage{msg}), r.LastEventID())
			}
		}
	})
}

// chunkReader returns at most n bytes per Read, forcing tokens (and line endings
// such as CRLF) to straddle Read boundaries.
type chunkReader struct {
	data []byte
	n    int
}

func (d *chunkReader) Read(p []byte) (int, error) {
	if len(d.data) == 0 {
		return 0, io.EOF
	}
	k := min(len(p), d.n, len(d.data))
	copy(p, d.data[:k])
	d.data = d.data[k:]
	return k, nil
}

func FuzzChunking(f *testing.F) {
	for _, s := range []string{
		"data: a\r\n\r\n",
		"data: a\rdata: b\r\n\r\n",
		"data: x\n\ndata: y\r\r",
		"\uFEFFdata: bom\n\n",
		"id: 1\ndata: hi\r\n\r\n",
		"retry: 00099999999999999999999999\r\nretry: invalid\n",
	} {
		f.Add([]byte(s), 1, 0, 0)
	}

	f.Add([]byte("id: 1\n\ndata: first\n\ndata: too long\n\n"), 2, len("data: first"), 0)
	f.Add([]byte("data:a\rdata:b\r\r"), 1, 0, 2)

	f.Fuzz(func(t *testing.T, in []byte, chunk, lineLimit, eventLimit int) {
		whole := NewReader(bytes.NewReader(in))
		split := NewReader(&chunkReader{data: in, n: max(1, chunk)})
		for _, r := range []*Reader{whole, split} {
			r.MaxLineBytes = lineLimit
			r.MaxEventBytes = eventLimit
		}
		want, wantErr := collectMessages(whole)
		got, gotErr := collectMessages(split)
		if !errors.Is(gotErr, wantErr) || !reflect.DeepEqual(got, want) {
			t.Fatalf("chunk size %d: got %s, %v, want %s, %v", chunk, describe(got), gotErr, describe(want), wantErr)
		}
		wantRetry, _ := whole.RetryMilliseconds()
		gotRetry, _ := split.RetryMilliseconds()
		if split.LastEventID() != whole.LastEventID() || gotRetry != wantRetry {
			t.Errorf("chunk size %d: ID %q, retry %q, want ID %q, retry %q",
				chunk, split.LastEventID(), gotRetry, whole.LastEventID(), wantRetry)
		}
	})
}

// FuzzRoundTrip checks that any Data payload survives a write→read cycle, up to
// the spec-mandated normalisation of line endings to LF (the writer splits on
// CR/LF/CRLF and the reader rejoins with LF).
func FuzzRoundTrip(f *testing.F) {
	for _, s := range []string{"", "hello", "a\nb", "a\r\nb", "a\rb", "line\n", "\n", "a\x00b", "🚀"} {
		f.Add([]byte(s))
	}

	normalise := func(b []byte) string {
		s := string(b)
		s = strings.ReplaceAll(s, "\r\n", "\n")
		s = strings.ReplaceAll(s, "\r", "\n")
		return s
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		var buf bytes.Buffer
		w := NewWriter(&buf)
		err := w.Write(Message{Data: data})
		if !utf8.Valid(data) {
			if err == nil {
				t.Fatal("Write accepted invalid UTF-8")
			}
			if buf.Len() != 0 {
				t.Fatalf("Write produced %q for invalid UTF-8", buf.Bytes())
			}
			return
		}
		if err != nil {
			t.Fatalf("Write: %v", err)
		}

		r := NewReader(&buf)
		r.MaxLineBytes = buf.Len()
		msgs, err := collectMessages(r)
		if err != nil {
			t.Fatalf("read back: %v", err)
		}
		if len(msgs) != 1 {
			t.Fatalf("got %d messages, want 1", len(msgs))
		}
		if got, want := string(msgs[0].Data), normalise(data); got != want {
			t.Errorf("round-trip: got %q, want %q (from %q)", got, want, data)
		}
	})
}
