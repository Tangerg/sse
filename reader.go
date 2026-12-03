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

var (
	// ErrEventTooLarge means the decoded payload exceeds [Reader.MaxEventBytes].
	ErrEventTooLarge = errors.New("sse: event too large")
	// ErrLineTooLong means a wire line exceeds [Reader.MaxLineBytes].
	ErrLineTooLong = errors.New("sse: line exceeds MaxLineBytes")
)

// Reader parses an SSE event stream and tracks its reconnection state.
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

// NewReader returns a Reader that parses r when iteration begins. It panics if
// r is nil.
func NewReader(r io.Reader) *Reader {
	if r == nil {
		panic("sse: reader cannot be nil")
	}
	return &Reader{lines: newLineReader(r)}
}

// Retry reports the last valid reconnection delay and whether one has been
// received. A completed retry line takes effect even when no event follows.
func (r *Reader) Retry() (time.Duration, bool) {
	if r.retry == nil {
		return 0, false
	}
	return *r.retry, true
}

// LastEventID reports the ID committed at the most recent blank line,
// including an ID received in a standalone control frame.
func (r *Reader) LastEventID() string {
	return r.lastEventID
}

func (r *Reader) read() (Message, error) {
	msg := Message{ID: r.lastEventID}
	for r.err == nil {
		line, err := r.lines.readLine(r.MaxLineBytes)
		if err != nil {
			r.err = err
			break
		}
		if len(line) > 0 {
			r.err = r.applyField(&msg, line)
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

// Messages yields complete events in order. Breaking the loop leaves the next
// event available to a later iteration. Closing the underlying stream can
// interrupt a blocked read.
//
// Clean EOF ends iteration. On failure, the iterator yields a zero Message and
// the error, then stops. Later iterations report the same error.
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
