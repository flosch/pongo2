package syntax

// TokenKind classifies a lossless lexical token produced by [Lex].
type TokenKind uint8

const (
	// TokEOF marks the end of the token stream at byte offset len(Source).
	TokEOF TokenKind = iota + 1
	// TokText is raw HTML or text outside template delimiters, never trimmed or mutated.
	TokText
	// TokComment is a complete single-line {# ... #} comment with marker metadata.
	TokComment
	// TokVerbatim is a complete {% verbatim %}...{% endverbatim %} block with an opaque body.
	TokVerbatim
	// TokVarOpen is an opening variable delimiter ("{{" or "{{-").
	TokVarOpen
	// TokVarClose is a closing variable delimiter ("}}" or "-}}").
	TokVarClose
	// TokTagOpen is an opening tag delimiter ("{%", "{%-", or "{%+").
	TokTagOpen
	// TokTagClose is a closing tag delimiter ("%}", "-%}", or "+%}").
	TokTagClose
	// TokIdent is an identifier, including digit-prefixed identifiers such as "123abc".
	TokIdent
	// TokKeyword is a reserved template keyword (in, and, or, not, true, false, as, export).
	TokKeyword
	// TokNumber is an unsigned decimal integer token; floats are joined contextually in the parser.
	TokNumber
	// TokString is a single- or double-quoted string literal including its surrounding quotes.
	TokString
	// TokSymbol is an operator or punctuation token (==, !=, <>, <=, >=, &&, ||, +, -, etc.).
	TokSymbol
)

// String returns a concise human-readable name for the token kind.
func (k TokenKind) String() string {
	switch k {
	case TokEOF:
		return "EOF"
	case TokText:
		return "Text"
	case TokComment:
		return "Comment"
	case TokVerbatim:
		return "Verbatim"
	case TokVarOpen:
		return "VarOpen"
	case TokVarClose:
		return "VarClose"
	case TokTagOpen:
		return "TagOpen"
	case TokTagClose:
		return "TagClose"
	case TokIdent:
		return "Ident"
	case TokKeyword:
		return "Keyword"
	case TokNumber:
		return "Number"
	case TokString:
		return "String"
	case TokSymbol:
		return "Symbol"
	default:
		return "Invalid"
	}
}

// StringEscape records the exact source span and escaped character for one
// backslash escape sequence inside a [TokString] token.
type StringEscape struct {
	// Span is the exact 2-byte interval of the escape sequence (e.g. `\"`) in Document.Source.
	Span Span
	// Char is the byte immediately following the backslash (one of \, ", ', n, t, r).
	Char byte
}

// Token is a lossless lexical element carrying exact byte spans and variant metadata.
// For every non-EOF token, Val equals string(Span.Slice(src)).
type Token struct {
	// Kind identifies the lexical category of this token.
	Kind TokenKind
	// Span is the exact half-open byte range [Start, End) of the token in Document.Source.
	Span Span
	// Val is the unmodified source text of the token (empty for TokEOF).
	Val string

	// Marker is '-', '+', or 0 for delimiter tokens (TokVarOpen, TokVarClose, TokTagOpen, TokTagClose).
	Marker byte

	// BodySpan is the inner content range: bytes strictly between "{#" and "#}" for TokComment,
	// or opaque bytes between the opening and closing verbatim tags for TokVerbatim.
	BodySpan Span

	// LeftMarker is '-', '+', or 0 if a TokComment opens directly with "{#-" or "{#+".
	LeftMarker byte
	// RightMarker is '-', '+', or 0 if a TokComment closes directly with "-#}" or "+#}"
	// (distinct from LeftMarker on 1-byte bodies such as "{#-#}", matching pongo2's lexer).
	RightMarker byte

	// OpenSpan is the byte span of the opening {% ... verbatim ... %} tag for TokVerbatim.
	OpenSpan Span
	// CloseSpan is the byte span of the closing {% ... endverbatim ... %} tag for TokVerbatim.
	CloseSpan Span
	// OpenLeftMarker is '-', '+', or 0 on the opening "{%" of a TokVerbatim block.
	OpenLeftMarker byte
	// OpenRightMarker is '-', '+', or 0 on the opening "%}" of a TokVerbatim block.
	OpenRightMarker byte
	// CloseLeftMarker is '-', '+', or 0 on the closing "{%" of a TokVerbatim block.
	CloseLeftMarker byte
	// CloseRightMarker is '-', '+', or 0 on the closing "%}" of a TokVerbatim block.
	CloseRightMarker byte
	// VerbatimName is the optional block name in "{% verbatim name %}...{% endverbatim name %}".
	VerbatimName string

	// Quote is '"' or '\'' for TokString tokens.
	Quote byte
	// InnerSpan is the raw byte range strictly inside the opening and closing quotes for TokString.
	InnerSpan Span
	// Decoded is the unescaped string content for TokString tokens.
	Decoded string
	// Escapes lists every backslash escape sequence inside a TokString token in source order.
	Escapes []StringEscape
}
