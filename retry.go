package sse

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"
)

const maxRetryMS = uint64(math.MaxInt64 / int64(time.Millisecond))

func validRetryMilliseconds(value []byte) bool {
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return len(value) != 0
}

// RetryMilliseconds returns the ASCII digits from the last valid retry field.
// An empty string means no delay has been received. A complete retry line
// takes effect even when no event follows.
func (r *Reader) RetryMilliseconds() string {
	return string(r.retryMilliseconds)
}

// Retry reports the reconnection delay as a Go duration, saturating at its
// maximum. [Reader.RetryMilliseconds] retains the exact wire value.
func (r *Reader) Retry() (time.Duration, bool) {
	digits := r.RetryMilliseconds()
	if digits == "" {
		return 0, false
	}
	ms, err := strconv.ParseUint(digits, 10, 64)
	if err != nil || ms > maxRetryMS {
		return time.Duration(math.MaxInt64), true
	}
	return time.Duration(ms) * time.Millisecond, true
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
		f.control(fieldRetry, strconv.AppendInt(nil, ms, 10))
		return nil
	})
}

// RetryMilliseconds writes an exact reconnection delay without dispatching
// an event. The value must consist of one or more ASCII digits.
func (w *Writer) RetryMilliseconds(milliseconds string) error {
	return w.writeFrame(func(f *frame) error {
		value := []byte(milliseconds)
		if !validRetryMilliseconds(value) {
			return errors.New("sse: retry milliseconds must be one or more ASCII digits")
		}
		f.control(fieldRetry, value)
		return nil
	})
}
