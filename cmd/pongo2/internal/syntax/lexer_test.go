package syntax_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

func TestSpan_Geometry(t *testing.T) {
	t.Parallel()

	src := []byte("hello world")
	s1 := syntax.Span{Start: 0, End: 5}
	s2 := syntax.Span{Start: 5, End: 11}
	sInner := syntax.Span{Start: 1, End: 4}
	sOverlap := syntax.Span{Start: 3, End: 7}
	sEmpty := syntax.Span{Start: 2, End: 2}

	if s1.Len() != 5 || s1.IsEmpty() {
		t.Fatalf("s1 = %+v: want Len=5, IsEmpty=false", s1)
	}
	if !sEmpty.IsEmpty() || sEmpty.Len() != 0 {
		t.Fatalf("sEmpty = %+v: want Len=0, IsEmpty=true", sEmpty)
	}
	if got := string(s1.Slice(src)); got != "hello" {
		t.Fatalf("s1.Slice = %q, want %q", got, "hello")
	}
	if !s1.Contains(sInner) || !s1.Contains(s1) || !s1.Contains(sEmpty) {
		t.Fatalf("expected s1 to contain inner, self, and interior empty span")
	}
	if s1.Contains(sOverlap) {
		t.Fatalf("s1 should not contain %+v", sOverlap)
	}
	if !s1.Overlaps(sOverlap) || !sOverlap.Overlaps(s1) {
		t.Fatalf("expected s1 and sOverlap to overlap")
	}
	if s1.Overlaps(s2) {
		t.Fatalf("adjacent half-open spans %+v and %+v must not overlap", s1, s2)
	}
	if s1.Overlaps(sEmpty) || sEmpty.Overlaps(s1) {
		t.Fatalf("empty span must not overlap non-empty span")
	}
}

func TestLineIndex_PositionsAndLineEndings(t *testing.T) {
	t.Parallel()

	t.Run("empty", func(t *testing.T) {
		t.Parallel()
		li := syntax.NewLineIndex(nil)
		if li.LineCount() != 0 {
			t.Fatalf("LineCount = %d, want 0", li.LineCount())
		}
		if li.LineEnding() != "\n" {
			t.Fatalf("LineEnding = %q, want %q", li.LineEnding(), "\n")
		}
		if got := li.Pos(0); got != (syntax.Pos{Line: 1, Col: 1}) {
			t.Fatalf("Pos(0) = %+v, want 1:1", got)
		}
		if li.LineSlice(1) != nil {
			t.Fatalf("LineSlice(1) = %q, want nil", li.LineSlice(1))
		}
	})

	t.Run("lf_and_utf8_runes", func(t *testing.T) {
		t.Parallel()
		// "αβγ\n{{ x }}\n" -> α(2B) β(2B) γ(2B) \n(1B) => line 2 starts at byte 7.
		src := []byte("αβγ\n{{ x }}\n")
		li := syntax.NewLineIndex(src)
		if li.LineCount() != 2 {
			t.Fatalf("LineCount = %d, want 2", li.LineCount())
		}
		if li.LineEnding() != "\n" {
			t.Fatalf("LineEnding = %q, want LF", li.LineEnding())
		}
		if got := li.Pos(4); got != (syntax.Pos{Line: 1, Col: 3}) {
			t.Fatalf("Pos(4) at γ = %+v, want 1:3", got)
		}
		if got := li.Pos(7); got != (syntax.Pos{Line: 2, Col: 1}) {
			t.Fatalf("Pos(7) = %+v, want 2:1", got)
		}
		if got := string(li.LineSlice(1)); got != "αβγ" {
			t.Fatalf("LineSlice(1) = %q, want %q", got, "αβγ")
		}
		if got := string(li.LineSlice(2)); got != "{{ x }}" {
			t.Fatalf("LineSlice(2) = %q, want %q", got, "{{ x }}")
		}
		if li.LineSlice(0) != nil || li.LineSlice(3) != nil {
			t.Fatalf("out-of-range LineSlice must return nil")
		}
		if got := li.Pos(-10); got != (syntax.Pos{Line: 1, Col: 1}) {
			t.Fatalf("clamped negative Pos = %+v, want 1:1", got)
		}
		if got := li.Pos(999); got != (syntax.Pos{Line: 3, Col: 1}) {
			t.Fatalf("clamped EOF Pos = %+v, want 3:1", got)
		}
	})

	t.Run("crlf_and_bom", func(t *testing.T) {
		t.Parallel()
		src := append([]byte{0xEF, 0xBB, 0xBF}, []byte("{{ a }}\r\nhello")...)
		li := syntax.NewLineIndex(src)
		if li.LineCount() != 2 {
			t.Fatalf("LineCount = %d, want 2", li.LineCount())
		}
		if li.LineEnding() != "\r\n" {
			t.Fatalf("LineEnding = %q, want CRLF", li.LineEnding())
		}
		// Offsets inside or directly after the 3-byte BOM map to 1:1 so carets
		// align with the BOM-stripped LineSlice(1).
		for _, off := range []int{0, 1, 2, 3} {
			if got := li.Pos(off); got != (syntax.Pos{Line: 1, Col: 1}) {
				t.Fatalf("Pos(%d) = %+v, want 1:1", off, got)
			}
		}
		if got := li.Pos(6); got != (syntax.Pos{Line: 1, Col: 4}) {
			t.Fatalf("Pos(6) at 'a' = %+v, want 1:4", got)
		}
		if got := string(li.LineSlice(1)); got != "{{ a }}" {
			t.Fatalf("LineSlice(1) = %q, want %q", got, "{{ a }}")
		}
		if got := string(li.LineSlice(2)); got != "hello" {
			t.Fatalf("LineSlice(2) = %q, want %q", got, "hello")
		}
	})
}

func TestLex_PartitionInvariant(t *testing.T) {
	t.Parallel()

	samples := []string{
		"",
		"plain html { single brace } text\n",
		"\xEF\xBB\xBF{{- a + b -}}\r\n{#--- banner ---#}\r\n{%+ if 123abc == \"hi\\n\\\"there\\\"\" +%}\r\n{%- verbatim -%}{{ raw }}{%- endverbatim -%}\r\n{% endif %}",
		"{% for k, v in items sorted reversed %}{{ k }}: {{ v|join:\"<br>\" }}{% endfor %}",
	}

	for _, sample := range samples {
		src := []byte(sample)
		tokens, err := syntax.Lex("test.html", src)
		if err != nil {
			t.Fatalf("Lex(%q) error = %v", sample, err)
		}
		if len(tokens) == 0 || tokens[len(tokens)-1].Kind != syntax.TokEOF {
			t.Fatalf("Lex(%q) must end with TokEOF", sample)
		}
		eof := tokens[len(tokens)-1]
		if eof.Span != (syntax.Span{Start: len(src), End: len(src)}) {
			t.Fatalf("EOF span = %+v, want [%d,%d)", eof.Span, len(src), len(src))
		}

		// Verify strict monotonicity, exact slicing, and that every gap is
		// strictly intra-tag whitespace inside {{ }} or {% %}.
		var rebuilt bytes.Buffer
		cursor := 0
		inCode := false
		for _, tok := range tokens[:len(tokens)-1] {
			if tok.Span.Start < cursor || tok.Span.End < tok.Span.Start || tok.Span.End > len(src) {
				t.Fatalf("invalid token span %+v after cursor %d", tok.Span, cursor)
			}
			if tok.Span.Start > cursor {
				if !inCode {
					t.Fatalf("gap [%d,%d) outside code delimiters in %q", cursor, tok.Span.Start, sample)
				}
				gap := src[cursor:tok.Span.Start]
				for _, b := range gap {
					if b != ' ' && b != '\t' && b != '\r' {
						t.Fatalf("non-whitespace byte %q in inter-token gap", b)
					}
				}
				rebuilt.Write(gap)
			}
			slice := tok.Span.Slice(src)
			if tok.Val != string(slice) {
				t.Fatalf("token %s Val = %q, want slice %q", tok.Kind, tok.Val, string(slice))
			}
			rebuilt.Write(slice)
			cursor = tok.Span.End

			switch tok.Kind {
			case syntax.TokVarOpen, syntax.TokTagOpen:
				inCode = true
			case syntax.TokVarClose, syntax.TokTagClose:
				inCode = false
			case syntax.TokEOF, syntax.TokText, syntax.TokComment, syntax.TokVerbatim,
				syntax.TokIdent, syntax.TokKeyword, syntax.TokNumber, syntax.TokString, syntax.TokSymbol:
			}
		}
		if cursor != len(src) {
			t.Fatalf("tokens ended at %d, want %d", cursor, len(src))
		}
		if !bytes.Equal(rebuilt.Bytes(), src) {
			t.Fatalf("rebuilt source mismatch:\ngot:  %q\nwant: %q", rebuilt.Bytes(), src)
		}
	}
}

func TestLex_DelimitersAndGreedyMatching(t *testing.T) {
	t.Parallel()

	type tokExpect struct {
		kind   syntax.TokenKind
		val    string
		marker byte
	}

	tests := []struct {
		name string
		give string
		want []tokExpect
	}{
		{
			name: "greedy_var_trim_before_number",
			give: "{{-1 }}",
			want: []tokExpect{
				{syntax.TokVarOpen, "{{-", '-'},
				{syntax.TokNumber, "1", 0},
				{syntax.TokVarClose, "}}", 0},
			},
		},
		{
			name: "plus_not_a_var_delimiter",
			give: "{{+1 }}",
			want: []tokExpect{
				{syntax.TokVarOpen, "{{", 0},
				{syntax.TokSymbol, "+", 0},
				{syntax.TokNumber, "1", 0},
				{syntax.TokVarClose, "}}", 0},
			},
		},
		{
			name: "greedy_var_close_trim",
			give: "{{ a-}}",
			want: []tokExpect{
				{syntax.TokVarOpen, "{{", 0},
				{syntax.TokIdent, "a", 0},
				{syntax.TokVarClose, "-}}", '-'},
			},
		},
		{
			name: "spaced_minus_not_close_trim",
			give: "{{ a - }}",
			want: []tokExpect{
				{syntax.TokVarOpen, "{{", 0},
				{syntax.TokIdent, "a", 0},
				{syntax.TokSymbol, "-", 0},
				{syntax.TokVarClose, "}}", 0},
			},
		},
		{
			name: "tag_keep_and_trim_markers",
			give: "{%+ if a != b && c <> d || e <= f -%}",
			want: []tokExpect{
				{syntax.TokTagOpen, "{%+", '+'},
				{syntax.TokIdent, "if", 0},
				{syntax.TokIdent, "a", 0},
				{syntax.TokSymbol, "!=", 0},
				{syntax.TokIdent, "b", 0},
				{syntax.TokSymbol, "&&", 0},
				{syntax.TokIdent, "c", 0},
				{syntax.TokSymbol, "<>", 0},
				{syntax.TokIdent, "d", 0},
				{syntax.TokSymbol, "||", 0},
				{syntax.TokIdent, "e", 0},
				{syntax.TokSymbol, "<=", 0},
				{syntax.TokIdent, "f", 0},
				{syntax.TokTagClose, "-%}", '-'},
			},
		},
		{
			name: "digit_prefixed_ident_and_keywords",
			give: "{{ 123abc in true and false or not as export }}",
			want: []tokExpect{
				{syntax.TokVarOpen, "{{", 0},
				{syntax.TokIdent, "123abc", 0},
				{syntax.TokKeyword, "in", 0},
				{syntax.TokKeyword, "true", 0},
				{syntax.TokKeyword, "and", 0},
				{syntax.TokKeyword, "false", 0},
				{syntax.TokKeyword, "or", 0},
				{syntax.TokKeyword, "not", 0},
				{syntax.TokKeyword, "as", 0},
				{syntax.TokKeyword, "export", 0},
				{syntax.TokVarClose, "}}", 0},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tokens, err := syntax.Lex("test.html", []byte(tt.give))
			if err != nil {
				t.Fatalf("Lex error = %v", err)
			}
			got := tokens[:len(tokens)-1] // strip TokEOF
			if len(got) != len(tt.want) {
				t.Fatalf("got %d tokens (%+v), want %d", len(got), got, len(tt.want))
			}
			for i, w := range tt.want {
				if got[i].Kind != w.kind || got[i].Val != w.val || got[i].Marker != w.marker {
					t.Fatalf("token[%d] = {%s %q marker=%q}, want {%s %q marker=%q}",
						i, got[i].Kind, got[i].Val, got[i].Marker, w.kind, w.val, w.marker)
				}
			}
		})
	}
}

func TestLex_Comments(t *testing.T) {
	t.Parallel()

	tests := []struct {
		give      string
		wantBody  string
		wantLeft  byte
		wantRight byte
	}{
		{give: "{##}", wantBody: "", wantLeft: 0, wantRight: 0},
		{give: "{# note #}", wantBody: " note ", wantLeft: 0, wantRight: 0},
		{give: "{#--- banner ---#}", wantBody: "--- banner ---", wantLeft: '-', wantRight: '-'},
		{give: "{#-note#}", wantBody: "-note", wantLeft: '-', wantRight: 0},
		{give: "{#note-#}", wantBody: "note-", wantLeft: 0, wantRight: '-'},
		{give: "{#+keep+#}", wantBody: "+keep+", wantLeft: '+', wantRight: '+'},
		// Match pongo2 lexer: single marker byte is consumed on the left only.
		{give: "{#-#}", wantBody: "-", wantLeft: '-', wantRight: 0},
		{give: "{#--#}", wantBody: "--", wantLeft: '-', wantRight: '-'},
		{give: "{#+#}", wantBody: "+", wantLeft: '+', wantRight: 0},
		{give: "{#++#}", wantBody: "++", wantLeft: '+', wantRight: '+'},
		{give: "{#-+#}", wantBody: "-+", wantLeft: '-', wantRight: '+'},
	}

	for _, tt := range tests {
		t.Run(tt.give, func(t *testing.T) {
			t.Parallel()
			src := []byte(tt.give)
			tokens, err := syntax.Lex("test.html", src)
			if err != nil {
				t.Fatalf("Lex(%q) error = %v", tt.give, err)
			}
			if len(tokens) != 2 || tokens[0].Kind != syntax.TokComment {
				t.Fatalf("got %+v, want 1 TokComment + TokEOF", tokens)
			}
			tok := tokens[0]
			if body := string(tok.BodySpan.Slice(src)); body != tt.wantBody {
				t.Fatalf("BodySpan = %q, want %q", body, tt.wantBody)
			}
			if tok.LeftMarker != tt.wantLeft || tok.RightMarker != tt.wantRight {
				t.Fatalf("markers = (%q, %q), want (%q, %q)",
					tok.LeftMarker, tok.RightMarker, tt.wantLeft, tt.wantRight)
			}
		})
	}
}

func TestLex_Verbatim(t *testing.T) {
	t.Parallel()

	t.Run("flexible_whitespace_and_markers", func(t *testing.T) {
		t.Parallel()
		src := []byte("pre{%- \tverbatim  -%}{{ not_code }}{# raw #}{%+  endverbatim\t+%}post")
		tokens, err := syntax.Lex("test.html", src)
		if err != nil {
			t.Fatalf("Lex error = %v", err)
		}
		if len(tokens) != 4 || tokens[1].Kind != syntax.TokVerbatim {
			t.Fatalf("tokens = %+v, want [Text, Verbatim, Text, EOF]", tokens)
		}
		v := tokens[1]
		if got := string(v.OpenSpan.Slice(src)); got != "{%- \tverbatim  -%}" {
			t.Fatalf("OpenSpan = %q", got)
		}
		if got := string(v.BodySpan.Slice(src)); got != "{{ not_code }}{# raw #}" {
			t.Fatalf("BodySpan = %q", got)
		}
		if got := string(v.CloseSpan.Slice(src)); got != "{%+  endverbatim\t+%}" {
			t.Fatalf("CloseSpan = %q", got)
		}
		if v.OpenLeftMarker != '-' || v.OpenRightMarker != '-' || v.CloseLeftMarker != '+' || v.CloseRightMarker != '+' {
			t.Fatalf("markers = (%q,%q,%q,%q), want (-,-,+,+)",
				v.OpenLeftMarker, v.OpenRightMarker, v.CloseLeftMarker, v.CloseRightMarker)
		}
	})

	t.Run("named_verbatim_ignores_unnamed_endverbatim", func(t *testing.T) {
		t.Parallel()
		src := []byte("{% verbatim myblock %}a {% endverbatim %} b{% endverbatim myblock %}")
		tokens, err := syntax.Lex("test.html", src)
		if err != nil {
			t.Fatalf("Lex error = %v", err)
		}
		if len(tokens) != 2 || tokens[0].Kind != syntax.TokVerbatim {
			t.Fatalf("tokens = %+v, want [Verbatim, EOF]", tokens)
		}
		v := tokens[0]
		if v.VerbatimName != "myblock" {
			t.Fatalf("VerbatimName = %q, want %q", v.VerbatimName, "myblock")
		}
		if got := string(v.BodySpan.Slice(src)); got != "a {% endverbatim %} b" {
			t.Fatalf("BodySpan = %q", got)
		}
	})

	t.Run("custom_tag_starting_with_verbatim_is_not_verbatim", func(t *testing.T) {
		t.Parallel()
		src := []byte("{% verbatim_custom %}")
		tokens, err := syntax.Lex("test.html", src)
		if err != nil {
			t.Fatalf("Lex error = %v", err)
		}
		if tokens[0].Kind != syntax.TokTagOpen || tokens[1].Val != "verbatim_custom" {
			t.Fatalf("got %+v, expected normal tag tokens", tokens)
		}
	})
}

func TestLex_StringsAndEscapes(t *testing.T) {
	t.Parallel()

	src := []byte(`{{ "a\\b\"c\'d\ne\tf\r" + 'héllo\'' }}`)
	tokens, err := syntax.Lex("test.html", src)
	if err != nil {
		t.Fatalf("Lex error = %v", err)
	}

	s1 := tokens[1]
	if s1.Kind != syntax.TokString || s1.Quote != '"' {
		t.Fatalf("s1 = %+v, want double-quoted TokString", s1)
	}
	wantDecoded := "a\\b\"c'd\ne\tf\r"
	if s1.Decoded != wantDecoded {
		t.Fatalf("s1.Decoded = %q, want %q", s1.Decoded, wantDecoded)
	}
	if got := string(s1.InnerSpan.Slice(src)); got != `a\\b\"c\'d\ne\tf\r` {
		t.Fatalf("s1.InnerSpan = %q", got)
	}
	wantEsc := []byte{'\\', '"', '\'', 'n', 't', 'r'}
	if len(s1.Escapes) != len(wantEsc) {
		t.Fatalf("len(Escapes) = %d, want %d", len(s1.Escapes), len(wantEsc))
	}
	for i, c := range wantEsc {
		esc := s1.Escapes[i]
		if esc.Char != c || string(esc.Span.Slice(src)) != "\\"+string(c) {
			t.Fatalf("escape[%d] = %+v (%q), want \\%c", i, esc, string(esc.Span.Slice(src)), c)
		}
	}

	s2 := tokens[3]
	if s2.Kind != syntax.TokString || s2.Quote != '\'' || s2.Decoded != "héllo'" {
		t.Fatalf("s2 = %+v, want single-quoted 'héllo\\''", s2)
	}
}

func TestLex_Errors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		give           string
		wantLine       int
		wantCol        int
		wantUnexpected rune
		wantSubstr     string
	}{
		{
			name:           "unexpected_char_in_variable_lex02",
			give:           "line1\n{{ a @ b }}",
			wantLine:       2,
			wantCol:        6,
			wantUnexpected: '@',
			wantSubstr:     "v6",
		},
		{
			name:           "unexpected_unicode_char_in_tag",
			give:           "{% if § %}",
			wantLine:       1,
			wantCol:        7,
			wantUnexpected: '§',
			wantSubstr:     "v8",
		},
		{
			name:       "unclosed_comment",
			give:       "{# hello",
			wantLine:   1,
			wantCol:    1,
			wantSubstr: "comment not closed",
		},
		{
			name:       "newline_in_comment",
			give:       "{# line1\nline2 #}",
			wantLine:   1,
			wantCol:    9,
			wantSubstr: "newline",
		},
		{
			name:       "unclosed_verbatim",
			give:       "{% verbatim %}hello",
			wantLine:   1,
			wantCol:    1,
			wantSubstr: "verbatim",
		},
		{
			name:       "newline_in_variable",
			give:       "{{ a\n }}",
			wantLine:   1,
			wantCol:    5,
			wantSubstr: "newline",
		},
		{
			name:       "unterminated_string_trailing_backslash",
			give:       `{{ "abc\`,
			wantLine:   1,
			wantCol:    4,
			wantSubstr: "unterminated string",
		},
		{
			name:       "newline_in_string",
			give:       "{{ \"a\nb\" }}",
			wantLine:   1,
			wantCol:    6,
			wantSubstr: "newline",
		},
		{
			name:       "unknown_escape",
			give:       `{{ "\q" }}`,
			wantLine:   1,
			wantCol:    5,
			wantSubstr: "unknown escape",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := syntax.Lex("bad.html", []byte(tt.give))
			if err == nil {
				t.Fatalf("Lex(%q) succeeded, want error", tt.give)
			}
			lexErr, ok := errors.AsType[*syntax.LexError](err)
			if !ok {
				t.Fatalf("error type = %T, want *syntax.LexError", err)
			}
			if lexErr.Pos.Line != tt.wantLine || lexErr.Pos.Col != tt.wantCol {
				t.Fatalf("Pos = %+v, want %d:%d (err=%v)", lexErr.Pos, tt.wantLine, tt.wantCol, err)
			}
			if lexErr.UnexpectedChar != tt.wantUnexpected {
				t.Fatalf("UnexpectedChar = %q, want %q", lexErr.UnexpectedChar, tt.wantUnexpected)
			}
			if !strings.Contains(lexErr.Message, tt.wantSubstr) {
				t.Fatalf("Message = %q, want substring %q", lexErr.Message, tt.wantSubstr)
			}
		})
	}
}
