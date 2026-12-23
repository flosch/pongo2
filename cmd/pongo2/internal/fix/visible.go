package fix

import (
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Visible replaces control characters in s, which can hide or fake text on a
// terminal, with visible symbols of the same width.
func Visible(s string) string {
	if !strings.ContainsFunc(s, isHidden) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i, r := range s {
		switch {
		case !isHidden(r), r == '\r' && strings.HasPrefix(s[i+1:], "\n"):
			b.WriteRune(r)
		case r < ' ':
			b.WriteRune('␀' + r)
		case r == '\x7f':
			b.WriteRune('␡')
		default:
			b.WriteRune(utf8.RuneError)
		}
	}
	return b.String()
}

// isHidden reports whether r is a control character other than tab and line
// feed, changes the direction of text, or stands for invalid UTF-8.
func isHidden(r rune) bool {
	return unicode.IsControl(r) && r != '\t' && r != '\n' || unicode.Is(unicode.Bidi_Control, r) || r == utf8.RuneError
}

// VisibleWriter returns a writer that passes text through [Visible] to w.
func VisibleWriter(w io.Writer) io.Writer {
	return visibleWriter{w}
}

// visibleWriter is the writer returned by [VisibleWriter].
type visibleWriter struct {
	w io.Writer
}

// Write writes the visible form of p.
func (v visibleWriter) Write(p []byte) (int, error) {
	if _, err := io.WriteString(v.w, Visible(string(p))); err != nil {
		return 0, err //nolint:wrapcheck // The writer is transparent to its callers.
	}
	return len(p), nil
}
