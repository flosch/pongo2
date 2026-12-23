package fix

import (
	"strings"
	"testing"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

// TestVisible verifies that control characters are shown and other text isn't
// changed.
func TestVisible(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ in, want string }{
		{"", ""},
		{"tab\t, café 🎉\r\nnext\n", "tab\t, café 🎉\r\nnext\n"},
		{"\x1b]0;title\x07", "␛]0;title␇"},
		{"hidden\x1b[2K\rfake", "hidden␛[2K␍fake"},
		{"\x00\x7f\u009b1m", "␀␡\uFFFD1m"},
		{"\u202Ereversed\u2066 \x9b2J", "\uFFFDreversed\uFFFD \uFFFD2J"},
	} {
		if got := Visible(tt.in); got != tt.want {
			t.Errorf("Visible(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestPromptShowsControlCharacters verifies that a template can't hide what a
// prompt is about.
func TestPromptShowsControlCharacters(t *testing.T) {
	t.Parallel()
	doc, err := syntax.Parse("t.html", []byte("\x1b[2K\r{{ x }}"))
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	p := NewTerminalPrompter(strings.NewReader("s\n"), VisibleWriter(&out))
	if _, err := p.Prompt("\x1b[1m.html", doc, Finding{RuleID: "r", Span: syntax.Span{Start: 5, End: 12}}); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); strings.ContainsAny(got, "\x1b\r") || !strings.Contains(got, "␛[2K␍{{ x }}") || !strings.Contains(got, "␛[1m.html:1:") {
		t.Errorf("prompt = %q, want visible control characters", got)
	}
}
