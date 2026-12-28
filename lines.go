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
	// A CR ends the current line immediately. Its optional LF belongs to the
	// next read, just as an optional BOM belongs to the first read.
	skipLeading rune
}

func newLineReader(src io.Reader) lineReader {
	return lineReader{input: bufio.NewReader(src), skipLeading: byteOrderMark}
}

// A returned line excludes its terminator and is valid until the next read.
// EOF discards any fragment still waiting for a terminator.
func (r *lineReader) readLine(limit, maxBlock int) ([]byte, error) {
	if r.skipLeading != 0 {
		ch, _, err := r.input.ReadRune()
		if err != nil {
			return nil, err
		}
		if ch != r.skipLeading {
			_ = r.input.UnreadRune()
		} else if ch == lf && r.blockBytes > 0 {
			// A CR dispatches immediately. Charge its LF only within an open block.
			if r.blockBytes == maxBlock {
				return nil, ErrBlockTooLarge
			}
			r.blockBytes++
		}
		r.skipLeading = 0
	}
	if limit <= 0 {
		limit = defaultMaxLineBytes
	}
	var line []byte
	for {
		if _, err := r.input.Peek(1); err != nil {
			return nil, err
		}
		chunk, _ := r.input.Peek(r.input.Buffered())
		end := bytes.IndexAny(chunk, lineEndings)
		if end < 0 {
			end = len(chunk)
		}
		size := end
		if end < len(chunk) {
			size++
		}
		if maxBlock > 0 {
			if size > maxBlock-r.blockBytes {
				return nil, ErrBlockTooLarge
			}
			r.blockBytes += size
		}
		if end > limit-len(line) {
			return nil, ErrLineTooLarge
		}
		if end < len(chunk) {
			ending := chunk[end]
			if ending == cr {
				r.skipLeading = lf
			}
			if end == 0 && len(line) == 0 {
				r.blockBytes = 0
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
