package sse

import "unicode/utf8"

// decodeUTF8 replaces each malformed prefix with one U+FFFD, as the Encoding
// Standard requires. DecodeRune reports one byte on error, while FullRune
// distinguishes an incomplete, valid prefix from the byte that must be
// processed again.
func decodeUTF8(p []byte) []byte {
	if utf8.Valid(p) {
		return p
	}
	out := make([]byte, 0, len(p))
	for len(p) > 0 {
		r, size := utf8.DecodeRune(p)
		if r == utf8.RuneError && size == 1 {
			for size < len(p) && !utf8.FullRune(p[:size+1]) {
				size++
			}
		}
		out = utf8.AppendRune(out, r)
		p = p[size:]
	}
	return out
}
