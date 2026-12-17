package syntax

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// LexError reports a lexical failure along with its exact source span and
// 1-based line/column position.
type LexError struct {
	// Filename is the template path or label supplied to Lex or Parse.
	Filename string
	// Pos is the 1-based line and UTF-8 rune column of the offending input.
	Pos Pos
	// Span is the byte range in Document.Source covering the offending input.
	Span Span
	// Message describes the lexical failure without location prefix.
	Message string
	// UnexpectedChar is non-zero when an unrecognized rune appeared inside {{ }} or {% %}.
	UnexpectedChar rune
}

// Error formats the lexical error with file and 1-based line:col context.
func (e *LexError) Error() string {
	if e.Filename != "" {
		return fmt.Sprintf("%s:%d:%d: %s", e.Filename, e.Pos.Line, e.Pos.Col, e.Message)
	}
	return fmt.Sprintf("%d:%d: %s", e.Pos.Line, e.Pos.Col, e.Message)
}

type symbolSpec struct {
	text       string
	kind       TokenKind
	marker     byte
	closesCode bool
}

// symbolTable is ordered longest-first to guarantee greedy matching identical
// to pongo2's lexer (for example "{{-" before "{{" and "+%}" before "+").
var symbolTable = []symbolSpec{
	// 3-char delimiter symbols.
	{text: "{{-", kind: TokVarOpen, marker: '-'},
	{text: "-}}", kind: TokVarClose, marker: '-', closesCode: true},
	{text: "{%-", kind: TokTagOpen, marker: '-'},
	{text: "-%}", kind: TokTagClose, marker: '-', closesCode: true},
	{text: "{%+", kind: TokTagOpen, marker: '+'},
	{text: "+%}", kind: TokTagClose, marker: '+', closesCode: true},

	// 2-char symbols and delimiters.
	{text: "==", kind: TokSymbol},
	{text: ">=", kind: TokSymbol},
	{text: "<=", kind: TokSymbol},
	{text: "&&", kind: TokSymbol},
	{text: "||", kind: TokSymbol},
	{text: "{{", kind: TokVarOpen},
	{text: "}}", kind: TokVarClose, closesCode: true},
	{text: "{%", kind: TokTagOpen},
	{text: "%}", kind: TokTagClose, closesCode: true},
	{text: "!=", kind: TokSymbol},
	{text: "<>", kind: TokSymbol},

	// 1-char symbols.
	{text: "(", kind: TokSymbol},
	{text: ")", kind: TokSymbol},
	{text: "+", kind: TokSymbol},
	{text: "-", kind: TokSymbol},
	{text: "*", kind: TokSymbol},
	{text: "<", kind: TokSymbol},
	{text: ">", kind: TokSymbol},
	{text: "/", kind: TokSymbol},
	{text: "^", kind: TokSymbol},
	{text: ",", kind: TokSymbol},
	{text: ".", kind: TokSymbol},
	{text: "!", kind: TokSymbol},
	{text: "|", kind: TokSymbol},
	{text: ":", kind: TokSymbol},
	{text: "=", kind: TokSymbol},
	{text: "%", kind: TokSymbol},
	{text: "[", kind: TokSymbol},
	{text: "]", kind: TokSymbol},
}

var keywordSet = map[string]struct{}{
	"in":     {},
	"and":    {},
	"or":     {},
	"not":    {},
	"true":   {},
	"false":  {},
	"as":     {},
	"export": {},
}

// Lex tokenizes src without mutating it, returning the complete lossless token
// stream terminated by a single [TokEOF] token.
func Lex(filename string, src []byte) ([]Token, error) {
	return lexWithLines(filename, src, NewLineIndex(src))
}

func lexWithLines(filename string, src []byte, lines *LineIndex) ([]Token, error) {
	l := &lexer{
		filename: filename,
		src:      src,
		lines:    lines,
		tokens:   make([]Token, 0, 64),
	}
	if err := l.run(); err != nil {
		return nil, err
	}
	return l.tokens, nil
}

type lexer struct {
	filename string
	src      []byte
	lines    *LineIndex
	pos      int
	tokens   []Token
}

func (l *lexer) errorAt(span Span, msg string, unexpected rune) *LexError {
	return &LexError{
		Filename:       l.filename,
		Pos:            l.lines.Pos(span.Start),
		Span:           span,
		Message:        msg,
		UnexpectedChar: unexpected,
	}
}

func (l *lexer) emitText(start, end int) {
	if end <= start {
		return
	}
	l.tokens = append(l.tokens, Token{
		Kind: TokText,
		Span: Span{Start: start, End: end},
		Val:  string(l.src[start:end]),
	})
}

func (l *lexer) run() error {
	textStart := 0
	n := len(l.src)

	for l.pos < n {
		if l.src[l.pos] != '{' || l.pos+1 >= n {
			l.pos++
			continue
		}

		next := l.src[l.pos+1]
		switch next {
		case '#':
			l.emitText(textStart, l.pos)
			if err := l.lexComment(); err != nil {
				return err
			}
			textStart = l.pos
		case '%':
			if openEnd, openLeft, openRight, vname, ok := matchVerbatimOpen(l.src, l.pos); ok {
				l.emitText(textStart, l.pos)
				if err := l.lexVerbatim(l.pos, openEnd, openLeft, openRight, vname); err != nil {
					return err
				}
				textStart = l.pos
				continue
			}
			l.emitText(textStart, l.pos)
			if err := l.lexCode(); err != nil {
				return err
			}
			textStart = l.pos
		case '{':
			l.emitText(textStart, l.pos)
			if err := l.lexCode(); err != nil {
				return err
			}
			textStart = l.pos
		default:
			l.pos++
		}
	}

	l.emitText(textStart, l.pos)
	l.tokens = append(l.tokens, Token{
		Kind: TokEOF,
		Span: Span{Start: n, End: n},
	})
	return nil
}

func (l *lexer) lexComment() error {
	start := l.pos
	bodyStart := start + 2
	n := len(l.src)

	for p := bodyStart; p < n; p++ {
		if l.src[p] == '\n' {
			return l.errorAt(Span{Start: p, End: p + 1}, "newline not permitted in single-line comment", 0)
		}
		if l.src[p] == '#' && p+1 < n && l.src[p+1] == '}' {
			bodyEnd := p
			end := p + 2

			var leftMarker, rightMarker byte
			rawBody := l.src[bodyStart:bodyEnd]
			afterLeft := rawBody
			if len(rawBody) > 0 && (rawBody[0] == '-' || rawBody[0] == '+') {
				leftMarker = rawBody[0]
				afterLeft = rawBody[1:]
			}
			if len(afterLeft) > 0 {
				last := afterLeft[len(afterLeft)-1]
				if last == '-' || last == '+' {
					rightMarker = last
				}
			}

			l.tokens = append(l.tokens, Token{
				Kind:        TokComment,
				Span:        Span{Start: start, End: end},
				Val:         string(l.src[start:end]),
				BodySpan:    Span{Start: bodyStart, End: bodyEnd},
				LeftMarker:  leftMarker,
				RightMarker: rightMarker,
			})
			l.pos = end
			return nil
		}
	}

	return l.errorAt(Span{Start: start, End: start + 2}, "single-line comment not closed", 0)
}

func (l *lexer) lexVerbatim(openStart, openEnd int, openLeft, openRight byte, name string) error {
	n := len(l.src)
	for p := openEnd; p < n; p++ {
		if l.src[p] != '{' || p+1 >= n || l.src[p+1] != '%' {
			continue
		}
		closeEnd, closeLeft, closeRight, ok := matchVerbatimClose(l.src, p, name)
		if !ok {
			continue
		}
		l.tokens = append(l.tokens, Token{
			Kind:             TokVerbatim,
			Span:             Span{Start: openStart, End: closeEnd},
			Val:              string(l.src[openStart:closeEnd]),
			OpenSpan:         Span{Start: openStart, End: openEnd},
			BodySpan:         Span{Start: openEnd, End: p},
			CloseSpan:        Span{Start: p, End: closeEnd},
			OpenLeftMarker:   openLeft,
			OpenRightMarker:  openRight,
			CloseLeftMarker:  closeLeft,
			CloseRightMarker: closeRight,
			VerbatimName:     name,
		})
		l.pos = closeEnd
		return nil
	}

	return l.errorAt(Span{Start: openStart, End: openEnd}, "verbatim tag not closed before EOF", 0)
}

func (l *lexer) lexCode() error {
	n := len(l.src)
	for l.pos < n {
		b := l.src[l.pos]
		switch {
		case b == '\n':
			return l.errorAt(Span{Start: l.pos, End: l.pos + 1}, "newline not allowed within tag or variable", 0)
		case b == ' ' || b == '\t' || b == '\r':
			l.pos++
			continue
		case isIdentStart(b):
			l.lexIdentifier()
			continue
		case isDigit(b):
			l.lexNumberOrDigitIdent()
			continue
		case b == '"' || b == '\'':
			if err := l.lexString(); err != nil {
				return err
			}
			continue
		}

		if tok, closesCode, ok := l.matchSymbol(); ok {
			l.tokens = append(l.tokens, tok)
			if closesCode {
				return nil
			}
			continue
		}

		r, w := utf8.DecodeRune(l.src[l.pos:])
		return l.errorAt(
			Span{Start: l.pos, End: l.pos + w},
			fmt.Sprintf("unexpected character %q within tag or variable (v6 emitted remainder as raw text; v8 rejects it)", r),
			r,
		)
	}
	return nil
}

func (l *lexer) lexIdentifier() {
	start := l.pos
	l.pos++
	for l.pos < len(l.src) && isIdentCont(l.src[l.pos]) {
		l.pos++
	}
	val := string(l.src[start:l.pos])
	kind := TokIdent
	if _, ok := keywordSet[val]; ok {
		kind = TokKeyword
	}
	l.tokens = append(l.tokens, Token{
		Kind: kind,
		Span: Span{Start: start, End: l.pos},
		Val:  val,
	})
}

func (l *lexer) lexNumberOrDigitIdent() {
	start := l.pos
	for l.pos < len(l.src) && isDigit(l.src[l.pos]) {
		l.pos++
	}
	// Match pongo2 issue #151: digits immediately followed by identifier chars
	// form an identifier (for example "123abc").
	if l.pos < len(l.src) && isIdentStart(l.src[l.pos]) {
		for l.pos < len(l.src) && isIdentCont(l.src[l.pos]) {
			l.pos++
		}
		l.tokens = append(l.tokens, Token{
			Kind: TokIdent,
			Span: Span{Start: start, End: l.pos},
			Val:  string(l.src[start:l.pos]),
		})
		return
	}
	l.tokens = append(l.tokens, Token{
		Kind: TokNumber,
		Span: Span{Start: start, End: l.pos},
		Val:  string(l.src[start:l.pos]),
	})
}

func (l *lexer) lexString() error {
	openIdx := l.pos
	quote := l.src[openIdx]
	l.pos++

	var decoded strings.Builder
	var escapes []StringEscape
	n := len(l.src)

	for l.pos < n {
		b := l.src[l.pos]
		if b == quote {
			closeIdx := l.pos
			l.pos++
			l.tokens = append(l.tokens, Token{
				Kind:      TokString,
				Span:      Span{Start: openIdx, End: closeIdx + 1},
				Val:       string(l.src[openIdx : closeIdx+1]),
				Quote:     quote,
				InnerSpan: Span{Start: openIdx + 1, End: closeIdx},
				Decoded:   decoded.String(),
				Escapes:   escapes,
			})
			return nil
		}
		if b == '\n' {
			return l.errorAt(Span{Start: l.pos, End: l.pos + 1}, "newline not allowed in string literal", 0)
		}
		if b == '\\' {
			escStart := l.pos
			if escStart+1 >= n {
				return l.errorAt(Span{Start: openIdx, End: n}, "unterminated string literal", 0)
			}
			escChar := l.src[escStart+1]
			un, ok := unescapeChar(escChar)
			if !ok {
				r, w := utf8.DecodeRune(l.src[escStart+1:])
				return l.errorAt(
					Span{Start: escStart, End: escStart + 1 + w},
					fmt.Sprintf("unknown escape sequence \\%c", r),
					0,
				)
			}
			escapes = append(escapes, StringEscape{
				Span: Span{Start: escStart, End: escStart + 2},
				Char: escChar,
			})
			decoded.WriteByte(un)
			l.pos += 2
			continue
		}

		if b < utf8.RuneSelf {
			decoded.WriteByte(b)
			l.pos++
			continue
		}
		_, w := utf8.DecodeRune(l.src[l.pos:])
		decoded.Write(l.src[l.pos : l.pos+w])
		l.pos += w
	}

	return l.errorAt(Span{Start: openIdx, End: n}, "unterminated string literal", 0)
}

func (l *lexer) matchSymbol() (Token, bool, bool) {
	rest := l.src[l.pos:]
	for _, spec := range symbolTable {
		if !hasPrefixString(rest, spec.text) {
			continue
		}
		start := l.pos
		l.pos += len(spec.text)
		return Token{
			Kind:   spec.kind,
			Span:   Span{Start: start, End: l.pos},
			Val:    spec.text,
			Marker: spec.marker,
		}, spec.closesCode, true
	}
	return Token{}, false, false
}

func hasPrefixString(b []byte, prefix string) bool {
	if len(b) < len(prefix) {
		return false
	}
	for i := range len(prefix) {
		if b[i] != prefix[i] {
			return false
		}
	}
	return true
}

func unescapeChar(b byte) (byte, bool) {
	switch b {
	case '\\':
		return '\\', true
	case '"':
		return '"', true
	case '\'':
		return '\'', true
	case 'n':
		return '\n', true
	case 't':
		return '\t', true
	case 'r':
		return '\r', true
	default:
		return 0, false
	}
}

func matchVerbatimOpen(src []byte, pos int) (endPos int, left, right byte, name string, ok bool) {
	n := len(src)
	if pos+2 > n || src[pos] != '{' || src[pos+1] != '%' {
		return 0, 0, 0, "", false
	}
	i := pos + 2
	if i < n && (src[i] == '-' || src[i] == '+') {
		left = src[i]
		i++
	}
	for i < n && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	const kw = "verbatim"
	if !hasPrefixString(src[i:], kw) {
		return 0, 0, 0, "", false
	}
	i += len(kw)
	if i < n && isIdentCont(src[i]) {
		return 0, 0, 0, "", false
	}

	wsStart := i
	for i < n && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if i > wsStart && i < n && isIdentStart(src[i]) {
		nameStart := i
		for i < n && isIdentCont(src[i]) {
			i++
		}
		name = string(src[nameStart:i])
		for i < n && (src[i] == ' ' || src[i] == '\t') {
			i++
		}
	}

	if i < n && (src[i] == '-' || src[i] == '+') {
		right = src[i]
		i++
	}
	if i+2 > n || src[i] != '%' || src[i+1] != '}' {
		return 0, 0, 0, "", false
	}
	return i + 2, left, right, name, true
}

func matchVerbatimClose(src []byte, pos int, wantName string) (endPos int, left, right byte, ok bool) {
	n := len(src)
	if pos+2 > n || src[pos] != '{' || src[pos+1] != '%' {
		return 0, 0, 0, false
	}
	i := pos + 2
	if i < n && (src[i] == '-' || src[i] == '+') {
		left = src[i]
		i++
	}
	for i < n && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	const kw = "endverbatim"
	if !hasPrefixString(src[i:], kw) {
		return 0, 0, 0, false
	}
	i += len(kw)
	if i < n && isIdentCont(src[i]) {
		return 0, 0, 0, false
	}

	if wantName != "" {
		wsStart := i
		for i < n && (src[i] == ' ' || src[i] == '\t') {
			i++
		}
		if i == wsStart || !hasPrefixString(src[i:], wantName) {
			return 0, 0, 0, false
		}
		i += len(wantName)
		if i < n && isIdentCont(src[i]) {
			return 0, 0, 0, false
		}
	}

	for i < n && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	if i < n && (src[i] == '-' || src[i] == '+') {
		right = src[i]
		i++
	}
	if i+2 > n || src[i] != '%' || src[i+1] != '}' {
		return 0, 0, 0, false
	}
	return i + 2, left, right, true
}

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isIdentCont(b byte) bool {
	return isIdentStart(b) || isDigit(b)
}
