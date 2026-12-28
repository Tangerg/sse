package sse

import (
	"bytes"
	"cmp"
	"errors"
	"io"
	"iter"
)

var (
	// ErrBlockTooLarge means one event block exceeds [Reader.MaxBlockBytes].
	ErrBlockTooLarge = errors.New("sse: block exceeds MaxBlockBytes")
	// ErrEventTooLarge means the decoded payload exceeds [Reader.MaxEventBytes].
	ErrEventTooLarge = errors.New("sse: event exceeds MaxEventBytes")
	// ErrLineTooLarge means a wire line exceeds [Reader.MaxLineBytes].
	ErrLineTooLarge = errors.New("sse: line exceeds MaxLineBytes")
)

// Reader parses an SSE event stream and tracks its reconnection state.
//
// A Reader is not safe for concurrent use.
type Reader struct {
	// MaxLineBytes caps the size in bytes of a single line (one field), excluding
	// its CR/LF terminator. A value of zero or less uses the 64 KiB default. A
	// change between events takes effect on the next line. Raise it when a single
	// data field may exceed 64 KiB (e.g. a large JSON payload).
	MaxLineBytes int

	// MaxEventBytes caps the byte length of ReceivedMessage.Data after UTF-8
	// decoding and joining data lines with LF. A value of zero or less means
	// unlimited.
	MaxEventBytes int

	// MaxBlockBytes caps the wire bytes from the first field through the
	// terminating blank line, including comments, unknown fields and line
	// endings. The initial BOM and an optional LF after a terminating CR are
	// excluded. A value of zero or less means unlimited.
	MaxBlockBytes int

	lines             lineReader
	err               error // terminal result, including io.EOF
	lastEventID       string
	retryMilliseconds []byte
	data              bytes.Buffer
}

// NewReader returns a Reader that parses r when iteration begins. It panics if
// r is nil.
func NewReader(r io.Reader) *Reader {
	reader := new(Reader)
	reader.Reconnect(r)
	return reader
}

// Reconnect switches to a new stream, retaining the last committed event ID,
// retry delay and limits. It discards unfinished input and any terminal error.
// The caller owns both streams and decides when to reconnect.
func (r *Reader) Reconnect(src io.Reader) {
	if src == nil {
		panic("sse: reader cannot be nil")
	}
	r.lines = newLineReader(src)
	r.err = nil
	r.data = bytes.Buffer{}
}

// LastEventID reports the ID committed at the most recent blank line,
// including an ID received in a standalone control frame.
func (r *Reader) LastEventID() string {
	return r.lastEventID
}

func (r *Reader) read() (ReceivedMessage, error) {
	msg := ReceivedMessage{ID: r.lastEventID}
	for r.err == nil {
		line, err := r.lines.readLine(r.MaxLineBytes, r.MaxBlockBytes)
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
		msg.IDSet = false
	}
	r.data = bytes.Buffer{}
	return ReceivedMessage{}, r.err
}

// Messages yields complete events in order. Breaking the loop leaves the next
// event available to a later iteration. Closing the underlying stream can
// interrupt a blocked read.
//
// Clean EOF ends iteration. On failure, the iterator yields a zero
// ReceivedMessage and the error, then stops. Later iterations report the same
// error.
func (r *Reader) Messages() iter.Seq2[ReceivedMessage, error] {
	return func(yield func(ReceivedMessage, error) bool) {
		for {
			msg, err := r.read()
			// Only io.EOF itself is a clean end. An error wrapping it is a failure.
			if err == io.EOF {
				return
			}
			if !yield(msg, err) || err != nil {
				return
			}
		}
	}
}

func (r *Reader) applyField(msg *ReceivedMessage, line []byte) error {
	field, value, _ := bytes.Cut(line, []byte{colon})
	value = bytes.TrimPrefix(value, []byte{space})
	switch string(field) {
	case fieldID:
		if bytes.IndexByte(value, nul) < 0 {
			msg.ID = string(decodeUTF8(value))
			msg.IDSet = true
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
		if validRetryMilliseconds(value) {
			r.retryMilliseconds = append(r.retryMilliseconds[:0], value...)
		}
	}
	return nil
}
