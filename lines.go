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
	input *bufio.Reader
	// A CR ends the current line immediately. Its optional LF belongs to the
	// next read, just as an optional BOM belongs to the first read.
	skipLeading rune
}

func newLineReader(src io.Reader) lineReader {
	return lineReader{input: bufio.NewReader(src), skipLeading: byteOrderMark}
}

// A returned line is valid until the next read. Clean EOF can finish a final
// field. A transport failure discards the unterminated fragment.
func (r *lineReader) readLine(limit int) ([]byte, error) {
	if r.skipLeading != 0 {
		ch, _, err := r.input.ReadRune()
		if err != nil {
			return nil, err
		}
		if ch != r.skipLeading {
			_ = r.input.UnreadRune()
		}
		r.skipLeading = 0
	}
	if limit <= 0 {
		limit = defaultMaxLineBytes
	}
	var line []byte
	for {
		if _, err := r.input.Peek(1); err != nil {
			if err == io.EOF {
				return line, err
			}
			return nil, err
		}
		chunk, _ := r.input.Peek(r.input.Buffered())
		end := bytes.IndexAny(chunk, lineEndings)
		if end < 0 {
			end = len(chunk)
		}
		if end > limit-len(line) {
			return nil, ErrLineTooLong
		}
		if end < len(chunk) {
			ending := chunk[end]
			if ending == cr {
				r.skipLeading = lf
			}
			fragment, _ := r.input.ReadSlice(ending)
			if line == nil {
				return fragment[:end], nil
			}
			return append(line, fragment[:end]...), nil
		}
		line = append(line, chunk...)
		_, _ = r.input.Discard(len(chunk))
	}
}
