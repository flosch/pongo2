package syntax

import (
	"bytes"
	"testing"
	"unicode/utf8"
)

// TestLineIndexPosOnLongLines verifies columns far into lines of mixed and
// invalid UTF-8 against a count from the start of the line.
func TestLineIndexPosOnLongLines(t *testing.T) {
	t.Parallel()
	src := []byte("\xEF\xBB\xBF")
	for range 3 {
		src = append(src, bytes.Repeat([]byte("aé🎉\xff\xe2\x82"), 700)...)
		src = append(src, "\r\n"...)
	}
	li := NewLineIndex(src)
	line, lineStart := 1, 3
	for offset := 3; offset <= len(src); offset++ {
		if src[offset-1] == '\n' {
			line, lineStart = line+1, offset
		}
		want := Pos{Line: line, Col: utf8.RuneCount(src[lineStart:offset]) + 1}
		if got := li.Pos(offset); got != want {
			t.Fatalf("Pos(%d) = %+v, want %+v", offset, got, want)
		}
	}
}
