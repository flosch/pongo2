package pongo2

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestLexerCommentsAndVerbatim(t *testing.T) {
	tests := []struct {
		name     string
		template string
		expected string
	}{
		{
			name:     "adjacent single-line comments do not leak",
			template: `{# secret1 #}{# secret2 #}`,
			expected: ``,
		},
		{
			name:     "three adjacent comments",
			template: `a{# c1 #}{# c2 #}{# c3 #}b`,
			expected: `ab`,
		},
		{
			name:     "empty verbatim block",
			template: `{% verbatim %}{% endverbatim %}`,
			expected: ``,
		},
		{
			name:     "adjacent verbatim blocks",
			template: `{% verbatim %}a{% endverbatim %}{% verbatim %}b{% endverbatim %}`,
			expected: `ab`,
		},
		{
			name:     "comment immediately before verbatim",
			template: `{# c #}{% verbatim %}{{ a }}{% endverbatim %}`,
			expected: `{{ a }}`,
		},
		{
			name:     "whitespace trimming does not strip inside verbatim",
			template: `{{- "a" -}}{% verbatim %}   hello   {% endverbatim %}{{- "b" -}}`,
			expected: `a   hello   b`,
		},
		{
			name:     "whitespace trimming spans across comment",
			template: `hello   {# comment #}   {{- "world" }}`,
			expected: `helloworld`,
		},
		{
			name:     "verbatim flexible spacing and trim delimiters",
			template: `x   {%- verbatim  %} {{ y }} {%  endverbatim -%}   z`,
			expected: `x {{ y }} z`,
		},
		{
			name:     "verbatim without inner spaces",
			template: `{%verbatim%}{{ y }}{%endverbatim%}`,
			expected: `{{ y }}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("FromString(%q): %v", tt.template, err)
			}
			out, err := tpl.Execute(nil)
			if err != nil {
				t.Fatalf("Execute(%q): %v", tt.template, err)
			}
			if out != tt.expected {
				t.Errorf("got %q, want %q", out, tt.expected)
			}
		})
	}
}

func TestLexerErrorsAndTokenString(t *testing.T) {
	t.Run("unrecognized character in template code returns lex error", func(t *testing.T) {
		_, err := lex("<string>", "{{ a $ b }}")
		if err == nil {
			t.Fatal("expected lex error for '$' inside {{ ... }}")
		}
	})

	t.Run("trailing backslash at EOF reports unclosed string", func(t *testing.T) {
		_, err := lex("<string>", `{{ "abc\`)
		if err == nil || !strings.Contains(err.Error(), "string not closed") {
			t.Errorf("got %v, want unclosed string error", err)
		}
	})

	t.Run("Token.String preserves valid UTF-8 when truncating long multibyte strings", func(t *testing.T) {
		tok := &Token{
			Typ: TokenHTML,
			Val: strings.Repeat("日", 500),
		}
		got := tok.String()
		if !utf8.ValidString(got) {
			t.Errorf("Token.String() produced invalid UTF-8: %q", got)
		}
	})
}

// TestLexerMergesSplitHTML ensures text split by comments and empty verbatim
// blocks is merged into one token in linear time, also with whitespace trimming.
func TestLexerMergesSplitHTML(t *testing.T) {
	for _, tt := range []struct{ name, unit, want string }{
		{"comments", "a{##}", "a"},
		{"empty verbatim blocks", "a{% verbatim %}{% endverbatim %}", "a"},
		{"trimmed verbatim blocks", "a {%- verbatim %}{% endverbatim -%} ", "a"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			const n = 100000
			input := strings.Repeat(tt.unit, n)
			start := time.Now()
			tokens, err := lex("<string>", input)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("lex: %v", err)
			}
			if len(tokens) != 1 || tokens[0].Val != strings.Repeat(tt.want, n) {
				t.Errorf("got %d tokens, want the merged text in one", len(tokens))
			}
			if elapsed > 250*time.Millisecond {
				t.Errorf("lexing took %v (> 250ms); quadratic merge", elapsed)
			}
		})
	}
}
