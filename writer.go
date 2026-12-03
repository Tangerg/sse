package sse

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"
	"unicode/utf8"
)

// Writer encodes SSE frames. A write or flush failure is terminal because the
// peer may already have received part of a frame. All later operations return
// that error. Invalid input leaves the stream available for another frame.
//
// A Writer is not safe for concurrent use.
type Writer struct {
	dst   io.Writer
	frame frame
	flush func() error
	err   error
}

// NewWriter returns a Writer that encodes SSE events to dst. It panics if dst is nil.
func NewWriter(dst io.Writer) *Writer {
	if dst == nil {
		panic("sse: writer cannot be nil")
	}
	return &Writer{dst: dst}
}

// Write emits one dispatchable event with msg's effective ID, type and data.
// An empty ID clears the receiver's last event ID. An empty Data still emits
// one data field. A valid frame is sent in one underlying write. Invalid
// fields are rejected before writing to the stream.
func (w *Writer) Write(msg Message) error {
	return w.writeFrame(func(f *frame) error {
		if err := msg.validate(); err != nil {
			return err
		}
		f.field(fieldID, []byte(msg.ID))
		if msg.Event != "" {
			f.field(fieldEvent, []byte(msg.Event))
		}
		f.lines(fieldData, msg.Data)
		f.WriteByte(lf)
		return nil
	})
}

// Retry sets the reconnection delay without dispatching an event. It rounds
// fractional milliseconds up and returns an error for a negative delay.
func (w *Writer) Retry(delay time.Duration) error {
	return w.writeFrame(func(f *frame) error {
		if delay < 0 {
			return fmt.Errorf("sse: retry delay must not be negative: %v", delay)
		}
		ms := delay.Milliseconds()
		if delay%time.Millisecond != 0 {
			ms++
		}
		f.field(fieldRetry, []byte(strconv.FormatInt(ms, 10)))
		f.WriteByte(lf)
		return nil
	})
}

// ResetID clears the receiver's last event ID without dispatching an event.
func (w *Writer) ResetID() error {
	return w.writeFrame(func(f *frame) error {
		f.field(fieldID, nil)
		f.WriteByte(lf)
		return nil
	})
}

// Comment emits one comment per line. An empty comment is a bare heartbeat.
func (w *Writer) Comment(comment string) error {
	return w.writeFrame(func(f *frame) error {
		if !utf8.ValidString(comment) {
			return errors.New("sse: comment is not valid UTF-8")
		}
		f.lines(commentField, []byte(comment))
		return nil
	})
}

// Encoders validate before appending. WriteTo drains the frame in one write
// and detects short writes, so only a complete write triggers a flush.
func (w *Writer) writeFrame(encode func(*frame) error) error {
	if w.err != nil {
		return w.err
	}
	if err := encode(&w.frame); err != nil {
		return err
	}
	_, w.err = w.frame.WriteTo(w.dst)
	if w.err == nil && w.flush != nil {
		if err := w.flush(); err != nil {
			w.err = fmt.Errorf("sse: flush: %w", err)
		}
	}
	return w.err
}

type frame struct{ bytes.Buffer }

func (f *frame) field(name string, value []byte) {
	f.WriteString(name)
	f.WriteByte(colon)
	if len(value) > 0 {
		f.WriteByte(space)
		f.Write(value)
	}
	f.WriteByte(lf)
}

func (f *frame) lines(name string, value []byte) {
	for {
		i := bytes.IndexAny(value, lineEndings)
		if i < 0 {
			f.field(name, value)
			return
		}
		f.field(name, value[:i])
		ending := value[i]
		value = value[i+1:]
		if ending == cr {
			value = bytes.TrimPrefix(value, []byte{lf})
		}
	}
}
