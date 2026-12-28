package sse

import (
	"bufio"
	"bytes"
	"io"
)

const (
	defaultMaxLineBytes = 64 * 1024
	cr                  = '\r'
	lf                  = '\n'
	lineEndings         = string(cr) + string(lf)
	byteOrderMark       = '\uFEFF'
)

type lineReader struct {
	input      *bufio.Reader
	blockBytes int
	started    bool
	// A CR ends its line without waiting for more input. The LF of a CRLF pair
	// is therefore still unread when the next call begins.
	afterCR bool
}

func newLineReader(src io.Reader) lineReader {
	return lineReader{input: bufio.NewReader(src)}
}

// readLine returns the next line without its terminator, valid until the next
// call. EOF discards any fragment still waiting for a terminator.
func (r *lineReader) readLine(maxLineBytes, maxBlockBytes int) ([]byte, error) {
	if err := r.skipLeading(maxBlockBytes); err != nil {
		return nil, err
	}
	if maxLineBytes <= 0 {
		maxLineBytes = defaultMaxLineBytes
	}
	var line []byte
	for {
		if _, err := r.input.Peek(1); err != nil {
			return nil, err
		}
		// Peek and Discard cannot fail within the buffered bytes, and the chunk
		// stays valid until the next read.
		chunk, _ := r.input.Peek(r.input.Buffered())
		fragment, size := chunk, len(chunk)
		end := bytes.IndexAny(chunk, lineEndings)
		if end >= 0 {
			fragment, size = chunk[:end], end+1
		}
		if err := r.chargeBlock(size, maxBlockBytes); err != nil {
			return nil, err
		}
		if len(fragment) > maxLineBytes-len(line) {
			return nil, ErrLineTooLarge
		}
		_, _ = r.input.Discard(size)
		if end < 0 {
			line = append(line, fragment...)
			continue
		}
		r.afterCR = chunk[end] == cr
		if line != nil {
			return append(line, fragment...), nil
		}
		if len(fragment) == 0 {
			r.blockBytes = 0
		}
		return fragment, nil
	}
}

// skipLeading consumes an optional BOM at the start of the stream and the
// optional LF after a line that ended in CR.
func (r *lineReader) skipLeading(maxBlockBytes int) error {
	if !r.started {
		if _, err := r.skip(byteOrderMark); err != nil {
			return err
		}
		r.started = true
	}
	if !r.afterCR {
		return nil
	}
	skipped, err := r.skip(lf)
	if err != nil {
		return err
	}
	r.afterCR = false
	// The CR of a blank line already ended its block, so only an open block
	// pays for the LF.
	if !skipped || r.blockBytes == 0 {
		return nil
	}
	return r.chargeBlock(1, maxBlockBytes)
}

func (r *lineReader) skip(want rune) (bool, error) {
	got, _, err := r.input.ReadRune()
	if err != nil {
		return false, err
	}
	if got != want {
		return false, r.input.UnreadRune()
	}
	return true, nil
}

func (r *lineReader) chargeBlock(size, maxBlockBytes int) error {
	if maxBlockBytes <= 0 {
		return nil
	}
	if size > maxBlockBytes-r.blockBytes {
		return ErrBlockTooLarge
	}
	r.blockBytes += size
	return nil
}
