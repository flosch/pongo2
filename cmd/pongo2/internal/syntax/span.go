package syntax

import (
	"bytes"
	"fmt"
	"sort"
	"unicode/utf8"
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// Span is a half-open UTF-8 byte interval [Start, End) into Document.Source.
// Start and End satisfy 0 <= Start <= End <= len(Document.Source) for every
// span produced by Lex and Parse.
type Span struct {
	// Start is the inclusive starting byte offset in Document.Source.
	Start int
	// End is the exclusive ending byte offset in Document.Source.
	End int
}

// Len returns the byte length of the span (End - Start).
func (s Span) Len() int {
	return s.End - s.Start
}

// IsEmpty reports whether the span has zero byte length.
func (s Span) IsEmpty() bool {
	return s.Start == s.End
}

// Slice returns the subslice src[s.Start:s.End] without copying.
func (s Span) Slice(src []byte) []byte {
	return src[s.Start:s.End]
}

// Contains reports whether s completely encloses o (inclusive of equal bounds).
func (s Span) Contains(o Span) bool {
	return s.Start <= o.Start && o.End <= s.End
}

// Overlaps reports whether s and o share at least one byte.
// Empty spans never overlap any span.
func (s Span) Overlaps(o Span) bool {
	return !s.IsEmpty() && !o.IsEmpty() && s.Start < o.End && o.Start < s.End
}

// Pos is a 1-based line number and 1-based UTF-8 rune column within a template.
type Pos struct {
	// Line is the 1-based line number.
	Line int
	// Col is the 1-based UTF-8 rune column on Line (ignoring any leading UTF-8 BOM on line 1).
	Col int
}

// String formats the position as "line:col".
func (p Pos) String() string {
	return fmt.Sprintf("%d:%d", p.Line, p.Col)
}

// LineIndex maps byte offsets in a template source buffer to 1-based line and
// UTF-8 rune column positions in O(log L) time without copying the source.
type LineIndex struct {
	src        []byte
	lineStarts []int
	runes      []runeMark // one mark per runeMarkBytes
	hasBOM     bool
	lineEnding string
}

// runeMarkBytes is the distance of the marks that count runes on long lines.
const runeMarkBytes = 1024

// runeMark is the number of runes in front of an offset.
type runeMark struct {
	offset, count int
}

// NewLineIndex builds a LineIndex in a single linear pass over src.
// It detects UTF-8 BOM presence and the file's primary line ending ("\r\n" or "\n").
func NewLineIndex(src []byte) *LineIndex {
	idx := &LineIndex{
		src:        src,
		lineStarts: []int{0},
		hasBOM:     bytes.HasPrefix(src, utf8BOM),
		lineEnding: "\n",
	}

	seenNewline := false
	for i, count := 0, 0; i < len(src); count++ {
		if i >= len(idx.runes)*runeMarkBytes {
			idx.runes = append(idx.runes, runeMark{offset: i, count: count})
		}
		b, start := src[i], i
		if b < utf8.RuneSelf {
			i++
		} else {
			_, size := utf8.DecodeRune(src[i:])
			i += size
		}
		if b != '\n' {
			continue
		}
		if !seenNewline {
			seenNewline = true
			if start > 0 && src[start-1] == '\r' {
				idx.lineEnding = "\r\n"
			}
		}
		idx.lineStarts = append(idx.lineStarts, i)
	}

	return idx
}

// Pos converts a byte offset in Document.Source to its 1-based line and UTF-8
// rune column. Out-of-range offsets are clamped to [0, len(src)]. On line 1,
// a leading UTF-8 BOM is excluded from column counting so column 1 aligns with
// the first visible rune of the line.
func (li *LineIndex) Pos(offset int) Pos {
	if offset < 0 {
		offset = 0
	}
	if offset > len(li.src) {
		offset = len(li.src)
	}

	// Find the first line start strictly greater than offset; the line containing
	// offset is immediately before it.
	next := sort.Search(len(li.lineStarts), func(i int) bool {
		return li.lineStarts[i] > offset
	})
	lineIdx := next - 1
	if lineIdx < 0 {
		lineIdx = 0
	}

	lineStart := li.lineStarts[lineIdx]
	if lineIdx == 0 && li.hasBOM {
		if offset <= len(utf8BOM) {
			return Pos{Line: 1, Col: 1}
		}
		lineStart = len(utf8BOM)
	}

	col := li.runesBefore(offset) - li.runesBefore(lineStart) + 1
	return Pos{Line: lineIdx + 1, Col: col}
}

// runesBefore returns the number of runes in front of offset.
func (li *LineIndex) runesBefore(offset int) int {
	i := min(offset/runeMarkBytes, len(li.runes)-1)
	if i > 0 && li.runes[i].offset > offset {
		i--
	}
	if i < 0 {
		return 0
	}
	return li.runes[i].count + utf8.RuneCount(li.src[li.runes[i].offset:offset])
}

// LineCount returns the number of lines in the source.
// An empty source has 0 lines; a trailing newline terminates the last line
// rather than creating an extra empty line.
func (li *LineIndex) LineCount() int {
	if len(li.src) == 0 {
		return 0
	}
	count := len(li.lineStarts)
	if li.src[len(li.src)-1] == '\n' {
		count--
	}
	return count
}

// LineSlice returns the raw bytes of 1-based line with any trailing "\r\n" or
// "\n" removed, and any leading UTF-8 BOM stripped from line 1 for display
// alignment. It returns nil if line is outside [1, LineCount()].
func (li *LineIndex) LineSlice(line int) []byte {
	if line < 1 || line > li.LineCount() {
		return nil
	}

	start := li.lineStarts[line-1]
	if line == 1 && li.hasBOM {
		start = len(utf8BOM)
	}

	var end int
	if line < len(li.lineStarts) {
		end = li.lineStarts[line]
	} else {
		end = len(li.src)
	}

	if end > start && li.src[end-1] == '\n' {
		end--
		if end > start && li.src[end-1] == '\r' {
			end--
		}
	}

	return li.src[start:end]
}

// LineEnding returns "\r\n" if the first newline in the source is CRLF, or
// "\n" otherwise (including for single-line and empty inputs).
func (li *LineIndex) LineEnding() string {
	return li.lineEnding
}
