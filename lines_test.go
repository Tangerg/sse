package sse

import (
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

func TestLineReader(t *testing.T) {
	for _, tc := range []struct {
		input string
		lines []string
	}{
		{"", nil},
		{"\uFEFF", nil},
		{"\n\r\r\n", []string{"", "", ""}},
		{"a\rb\nc\r\nd", []string{"a", "b", "c", "d"}},
		{"\uFEFFa\r", []string{"a"}},
		{"\uFEFF\uFEFFb", []string{"\uFEFFb"}},
		{"\xef\xbb", []string{"\xef\xbb"}},
	} {
		t.Run(tc.input, func(t *testing.T) {
			r := newLineReader(iotest.OneByteReader(strings.NewReader(tc.input)))
			var lines []string
			for {
				line, err := r.readLine(0)
				if line != nil {
					lines = append(lines, string(line))
				}
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			if !slices.Equal(lines, tc.lines) {
				t.Errorf("lines = %q, want %q", lines, tc.lines)
			}
		})
	}
}
