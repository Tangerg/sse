package sse

import (
	"bytes"
	"cmp"
	"errors"
	"io"
	"iter"
	"math"
	"time"
)

const maxRetryMS = uint64(math.MaxInt64 / int64(time.Millisecond))

// ErrEventTooLarge is yielded by [Reader.Messages] when a single event's
// buffered data exceeds [Reader.MaxEventBytes]; ErrLineTooLong when a single
// line exceeds [Reader.MaxLineBytes]. Both are matchable with [errors.Is].
var (
	ErrEventTooLarge = errors.New("sse: event too large")
	ErrLineTooLong   = errors.New("sse: line exceeds MaxLineBytes")
)

// Reader parses an SSE event stream (§9.2.6), yielding one Message per
// blank-line dispatch boundary.
//
// A Reader is not safe for concurrent use.
type Reader struct {
	// MaxLineBytes caps the size in bytes of a single line (one field), excluding
	// its CR/LF terminator. A value of zero or less uses the 64 KiB default. A
	// change between events takes effect on the next line.
	// Raise it when a single data field may exceed 64 KiB (e.g. a large JSON
	// payload).
	MaxLineBytes int

	// MaxEventBytes caps the byte length of Message.Data after UTF-8 decoding
	// and joining data lines with LF. A value of zero or less means unlimited.
	MaxEventBytes int

	lines       lineReader
	err         error // terminal result, including io.EOF
	lastEventID string
	retry       *time.Duration
	data        bytes.Buffer
}

// NewReader returns a Reader that parses the SSE stream from r. It panics if r
// is nil. No I/O happens during construction; the stream is read lazily on the
// first call to Messages.
func NewReader(r io.Reader) *Reader {
	if r == nil {
		panic("sse: reader cannot be nil")
	}
	return &Reader{lines: newLineReader(r)}
}

// Retry reports the stream's current reconnection time and whether the stream
// has set one. Because a retry field may arrive on its own (without an event)
// and then the connection ends, callers should read this after Messages returns
// to obtain the final reconnection hint. Retry is stream-level state and
// persists across events (§9.2.6).
func (r *Reader) Retry() (time.Duration, bool) {
	if r.retry == nil {
		return 0, false
	}
	return *r.retry, true
}

// LastEventID reports the last event ID string (§9.2.6): the id in effect at the
// most recent dispatch, suitable for a Last-Event-ID header on reconnection. An
// id in a trailing event that never dispatched does not affect it.
func (r *Reader) LastEventID() string {
	return r.lastEventID
}

func (r *Reader) read() (Message, error) {
	msg := Message{ID: r.lastEventID}
	for r.err == nil {
		line, err := r.lines.readLine(r.MaxLineBytes)
		r.err = err
		if line == nil {
			break
		}
		if len(line) > 0 {
			if err := r.applyField(&msg, line); err != nil {
				r.err = err
			}
			continue
		}

		// A blank line commits the ID even for a control-only block.
		r.lastEventID = msg.ID
		if data := r.data.Bytes(); len(data) > 0 {
			// The final LF marks a present data field, including an empty one.
			// Each caller owns its payload while the stream reuses the assembly buffer.
			msg.Data = bytes.Clone(data[:len(data)-1])
			r.data.Reset()
			msg.Event = cmp.Or(msg.Event, defaultEvent)
			return msg, nil
		}
		msg.Event = ""
	}
	r.data = bytes.Buffer{}
	return Message{}, r.err
}

// Messages returns an iterator over every event in the stream.
//
// The iterator scans line by line: non-empty lines update the field buffers and
// blank lines dispatch the accumulated event (§9.2.6). A blank line whose data
// buffer is empty dispatches nothing and is skipped.
//
// The pair yielded on failure carries a zero Message and a non-nil error (an
// I/O error, ErrLineTooLong, or ErrEventTooLarge); the iterator then stops. A
// clean end of stream yields nothing.
//
// There is no context parameter: to interrupt a read that is blocked on a
// stalled connection, close the underlying reader (e.g. resp.Body.Close());
// to stop consuming, break out of the range loop. A later call resumes at the next event.
func (r *Reader) Messages() iter.Seq2[Message, error] {
	return func(yield func(Message, error) bool) {
		for {
			msg, err := r.read()
			if err == io.EOF {
				return
			}
			if !yield(msg, err) || err != nil {
				return
			}
		}
	}
}

func (r *Reader) applyField(msg *Message, line []byte) error {
	field, value, _ := bytes.Cut(line, []byte{colon})
	value = bytes.TrimPrefix(value, []byte{space})
	switch string(field) {
	case fieldID:
		if bytes.IndexByte(value, nul) < 0 {
			msg.ID = string(decodeUTF8(value))
		}
	case fieldEvent:
		msg.Event = string(decodeUTF8(value))
	case fieldData:
		value = decodeUTF8(value)
		if limit := r.MaxEventBytes; limit > 0 && len(value) > limit-r.data.Len() {
			return ErrEventTooLarge
		}
		r.data.Grow(len(value) + 1)
		r.data.Write(value)
		r.data.WriteByte(lf)
	case fieldRetry:
		if delay, ok := parseRetry(value); ok {
			if r.retry == nil {
				r.retry = new(time.Duration)
			}
			*r.retry = delay
		}
	}
	return nil
}

func parseRetry(value []byte) (time.Duration, bool) {
	if len(value) == 0 {
		return 0, false
	}
	var ms uint64
	for _, c := range value {
		if c < '0' || c > '9' {
			return 0, false
		}
		// One millisecond beyond the duration range still fits in uint64
		// with room for the next digit, so even a saturated field is validated.
		ms = min(ms*10+uint64(c-'0'), maxRetryMS+1)
	}
	if ms > maxRetryMS {
		return time.Duration(math.MaxInt64), true
	}
	return time.Duration(ms) * time.Millisecond, true
}
