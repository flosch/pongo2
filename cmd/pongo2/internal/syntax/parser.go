package syntax

import (
	"fmt"
	"slices"
	"strings"
)

// maxParseDepth matches pongo2 v8's nesting limit to prevent stack overflow
// on adversarial or deeply nested templates and expressions.
const maxParseDepth = 1000

// ParseError reports a template syntax error along with its exact source span
// and 1-based line/column position.
type ParseError struct {
	// Filename is the template path or label supplied to Parse or ParseStrictV8.
	Filename string
	// Pos is the 1-based line and UTF-8 rune column of the offending token or EOF.
	Pos Pos
	// Span is the byte range in Document.Source associated with the error.
	Span Span
	// Message describes the syntax error without location prefix.
	Message string
}

// Error formats the syntax error with file and 1-based line:col context.
func (e *ParseError) Error() string {
	if e.Filename != "" {
		return fmt.Sprintf("%s:%d:%d: %s", e.Filename, e.Pos.Line, e.Pos.Col, e.Message)
	}
	return fmt.Sprintf("%d:%d: %s", e.Pos.Line, e.Pos.Col, e.Message)
}

// Parse lexes and parses src in permissive v6+v8 superset mode, returning a
// lossless [Document] whose source bytes are never modified. Legacy v6
// constructs that became syntax errors in v8 (such as empty filter/firstof/cycle
// tags, elif after else, extra endtag arguments, duplicate macro parameters,
// trailing import commas, empty include with, and unparenthesized RHS not) are
// preserved in the AST for downstream migration rules. Unrecognized custom tags
// are preserved as [TagUnknown].
func Parse(filename string, src []byte) (*Document, error) {
	return parseDocument(filename, src, false)
}

// ParseStrictV8 lexes and parses src using strict pongo2 v8 syntax rules,
// rejecting all v8 parse-breaking legacy constructs while still preserving
// user-registered custom tags as [TagUnknown].
func ParseStrictV8(filename string, src []byte) (*Document, error) {
	return parseDocument(filename, src, true)
}

func parseDocument(filename string, src []byte, strictV8 bool) (*Document, error) {
	lines := NewLineIndex(src)
	tokens, err := lexWithLines(filename, src, lines)
	if err != nil {
		return nil, err
	}

	p := &parser{
		filename:     filename,
		lines:        lines,
		tokens:       tokens,
		strictV8:     strictV8,
		fallbackSpan: Span{Start: len(src), End: len(src)},
	}

	var nodes []*Node
	for !p.atEOF() {
		node, err := p.parseDocElement()
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, node)
	}

	return &Document{
		Filename: filename,
		Source:   src,
		Lines:    lines,
		Nodes:    nodes,
	}, nil
}

type parser struct {
	filename     string
	lines        *LineIndex
	tokens       []Token
	idx          int
	depth        int
	strictV8     bool
	fallbackSpan Span
}

func (p *parser) subParser(tokens []Token, fallback Span) *parser {
	return &parser{
		filename:     p.filename,
		lines:        p.lines,
		tokens:       tokens,
		depth:        p.depth,
		strictV8:     p.strictV8,
		fallbackSpan: fallback,
	}
}

func (p *parser) enterNesting() error {
	p.depth++
	if p.depth > maxParseDepth {
		return p.errorHere(fmt.Sprintf("template nests too deeply (max is %d levels)", maxParseDepth))
	}
	return nil
}

func (p *parser) restoreNesting(depth int) {
	p.depth = depth
}

func (p *parser) atEOF() bool {
	return p.idx >= len(p.tokens) || p.tokens[p.idx].Kind == TokEOF
}

func (p *parser) cur() Token {
	if p.idx < len(p.tokens) {
		return p.tokens[p.idx]
	}
	return Token{Kind: TokEOF, Span: p.fallbackSpan}
}

func (p *parser) peek(offset int) Token {
	pos := p.idx + offset
	if pos >= 0 && pos < len(p.tokens) {
		return p.tokens[pos]
	}
	return Token{Kind: TokEOF, Span: p.fallbackSpan}
}

func (p *parser) remaining() int {
	if p.atEOF() {
		return 0
	}
	n := len(p.tokens) - p.idx
	if len(p.tokens) > 0 && p.tokens[len(p.tokens)-1].Kind == TokEOF {
		n--
	}
	return n
}

func (p *parser) advance() Token {
	tok := p.cur()
	if p.idx < len(p.tokens) {
		p.idx++
	}
	return tok
}

func (p *parser) matchKind(kind TokenKind) (Token, bool) {
	if p.cur().Kind == kind {
		return p.advance(), true
	}
	return Token{}, false
}

func (p *parser) matchSymbol(val string) (Token, bool) {
	tok := p.cur()
	if tok.Kind == TokSymbol && tok.Val == val {
		return p.advance(), true
	}
	return Token{}, false
}

func (p *parser) matchOneSymbol(vals ...string) (Token, bool) {
	tok := p.cur()
	if tok.Kind != TokSymbol {
		return Token{}, false
	}
	if slices.Contains(vals, tok.Val) {
		return p.advance(), true
	}
	return Token{}, false
}

func (p *parser) matchKeyword(val string) (Token, bool) {
	tok := p.cur()
	if tok.Kind == TokKeyword && tok.Val == val {
		return p.advance(), true
	}
	return Token{}, false
}

func (p *parser) matchIdent(val string) (Token, bool) {
	tok := p.cur()
	if tok.Kind == TokIdent && tok.Val == val {
		return p.advance(), true
	}
	return Token{}, false
}

func (p *parser) errorAt(span Span, msg string) *ParseError {
	return &ParseError{
		Filename: p.filename,
		Pos:      p.lines.Pos(span.Start),
		Span:     span,
		Message:  msg,
	}
}

func (p *parser) errorHere(msg string) *ParseError {
	span := p.fallbackSpan
	if !p.atEOF() {
		span = p.cur().Span
	}
	return p.errorAt(span, msg)
}

func (p *parser) parseDocElement() (*Node, error) {
	tok := p.cur()
	switch tok.Kind {
	case TokText:
		p.advance()
		return &Node{
			Kind: NodeText,
			Span: tok.Span,
			Text: &TextNode{Token: tok},
		}, nil
	case TokComment:
		p.advance()
		return &Node{
			Kind:    NodeComment,
			Span:    tok.Span,
			Comment: &CommentNode{Token: tok},
		}, nil
	case TokVerbatim:
		if p.strictV8 && tok.VerbatimName != "" {
			return nil, p.errorAt(tok.OpenSpan, fmt.Sprintf("named verbatim block %q is not supported in pongo2 v8", tok.VerbatimName))
		}
		p.advance()
		return &Node{
			Kind:     NodeVerbatim,
			Span:     tok.Span,
			Verbatim: &VerbatimNode{Token: tok},
		}, nil
	case TokVarOpen:
		return p.parseVariableNode()
	case TokTagOpen:
		return p.parseTagNode()
	case TokEOF, TokVarClose, TokTagClose, TokIdent, TokKeyword, TokNumber, TokString, TokSymbol:
		return nil, p.errorAt(tok.Span, fmt.Sprintf("unexpected token %q outside tag or variable", tok.Val))
	default:
		return nil, p.errorAt(tok.Span, "unexpected token")
	}
}

func (p *parser) parseVariableNode() (*Node, error) {
	openTok := p.advance()
	expr, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	closeTok, ok := p.matchKind(TokVarClose)
	if !ok {
		return nil, p.errorHere("expected '}}' to close variable")
	}
	span := Span{Start: openTok.Span.Start, End: closeTok.Span.End}
	return &Node{
		Kind: NodeVariable,
		Span: span,
		Variable: &VariableNode{
			OpenTok:  openTok,
			Expr:     expr,
			CloseTok: closeTok,
		},
	}, nil
}

func (p *parser) parseTagHeader() (TagHeader, []Token, error) {
	openTok := p.advance()
	nameTok, ok := p.matchKind(TokIdent)
	if !ok {
		return TagHeader{}, nil, p.errorHere("tag name must be an identifier")
	}

	var args []Token
	for !p.atEOF() {
		tok := p.cur()
		if tok.Kind == TokTagClose {
			closeTok := p.advance()
			hdr := TagHeader{
				Span:     Span{Start: openTok.Span.Start, End: closeTok.Span.End},
				OpenTok:  openTok,
				NameTok:  nameTok,
				CloseTok: closeTok,
			}
			return hdr, args, nil
		}
		if tok.Kind == TokVarClose || tok.Kind == TokText || tok.Kind == TokComment || tok.Kind == TokVerbatim {
			return TagHeader{}, nil, p.errorAt(tok.Span, "expected '%}' to close tag")
		}
		args = append(args, p.advance())
	}

	return TagHeader{}, nil, p.errorAt(openTok.Span, "unexpected EOF, expected '%}' to close tag")
}

func (p *parser) wrapUntilTag(openSpan Span, stopNames ...string) ([]*Node, TagHeader, []Token, error) {
	defer p.restoreNesting(p.depth)
	if err := p.enterNesting(); err != nil {
		return nil, TagHeader{}, nil, err
	}

	var body []*Node
	for !p.atEOF() {
		if p.cur().Kind == TokTagOpen && p.peek(1).Kind == TokIdent && slices.Contains(stopNames, p.peek(1).Val) {
			hdr, args, err := p.parseTagHeader()
			if err != nil {
				return nil, TagHeader{}, nil, err
			}
			return body, hdr, args, nil
		}
		node, err := p.parseDocElement()
		if err != nil {
			return nil, TagHeader{}, nil, err
		}
		body = append(body, node)
	}

	return nil, TagHeader{}, nil, p.errorAt(openSpan, fmt.Sprintf("unexpected EOF, expected tag %s", strings.Join(stopNames, " or ")))
}

func toEndTag(hdr TagHeader, args []Token) EndTag {
	return EndTag{
		Span:     hdr.Span,
		OpenTok:  hdr.OpenTok,
		NameTok:  hdr.NameTok,
		Args:     args,
		CloseTok: hdr.CloseTok,
	}
}

var reservedBranchOrEndTags = map[string]struct{}{
	"elif":          {},
	"else":          {},
	"endif":         {},
	"empty":         {},
	"endfor":        {},
	"endfilter":     {},
	"endautoescape": {},
	"endspaceless":  {},
	"endwith":       {},
	"endblock":      {},
	"endmacro":      {},
	"endifequal":    {},
	"endifnotequal": {},
	"endifchanged":  {},
	"endcomment":    {},
}

type tagParseFunc func(p *parser, hdr TagHeader, argP *parser, rawArgs []Token) (*Node, error)

func lookupTagParser(name string) tagParseFunc {
	if fn := lookupBlockTagParser(name); fn != nil {
		return fn
	}
	return lookupStandaloneTagParser(name)
}

func lookupBlockTagParser(name string) tagParseFunc {
	switch name {
	case "comment":
		return (*parser).parseCommentBlockTag
	case "if":
		return (*parser).parseIfTag
	case "for":
		return (*parser).parseForTag
	case "filter":
		return (*parser).parseFilterTag
	case "autoescape":
		return (*parser).parseAutoescapeTag
	case "spaceless":
		return (*parser).parseSpacelessTag
	case "with":
		return (*parser).parseWithTag
	case "block":
		return (*parser).parseBlockTag
	case "macro":
		return (*parser).parseMacroTag
	case "ifequal":
		return (*parser).parseIfEqualTag
	case "ifnotequal":
		return (*parser).parseIfNotEqualTag
	case "ifchanged":
		return (*parser).parseIfChangedTag
	default:
		return nil
	}
}

func lookupStandaloneTagParser(name string) tagParseFunc {
	switch name {
	case "import":
		return (*parser).parseImportTag
	case "include":
		return (*parser).parseIncludeTag
	case "extends":
		return (*parser).parseExtendsTag
	case "firstof":
		return (*parser).parseFirstofTag
	case "cycle":
		return (*parser).parseCycleTag
	case "set":
		return (*parser).parseSetTag
	case "widthratio":
		return (*parser).parseWidthRatioTag
	case "ssi":
		return (*parser).parseSSITag
	case "lorem":
		return (*parser).parseLoremTag
	case "now":
		return (*parser).parseNowTag
	case "templatetag":
		return (*parser).parseTemplateTag
	default:
		return nil
	}
}

func (p *parser) parseTagNode() (*Node, error) {
	hdr, rawArgs, err := p.parseTagHeader()
	if err != nil {
		return nil, err
	}

	if fn := lookupTagParser(hdr.NameTok.Val); fn != nil {
		argP := p.subParser(rawArgs, hdr.CloseTok.Span)
		return fn(p, hdr, argP, rawArgs)
	}

	if _, isReserved := reservedBranchOrEndTags[hdr.NameTok.Val]; isReserved {
		return nil, p.errorAt(hdr.NameTok.Span, fmt.Sprintf("unexpected '%s' tag without matching opening tag", hdr.NameTok.Val))
	}

	hdr.Args = rawArgs
	return &Node{
		Kind: NodeTag,
		Span: hdr.Span,
		Tag: &TagNode{
			Kind:    TagUnknown,
			Span:    hdr.Span,
			OpenTag: hdr,
			Unknown: &UnknownTag{
				NameTok: hdr.NameTok,
				Args:    rawArgs,
			},
		},
	}, nil
}

func wrapTagNode(tag *TagNode) *Node {
	return &Node{
		Kind: NodeTag,
		Span: tag.Span,
		Tag:  tag,
	}
}

func (p *parser) parseCommentBlockTag(hdr TagHeader, _ *parser, rawArgs []Token) (*Node, error) {
	if len(rawArgs) > 0 {
		return nil, p.errorAt(rawArgs[0].Span, "tag 'comment' does not take any arguments")
	}
	hdr.Args = rawArgs

	for !p.atEOF() {
		if p.cur().Kind == TokTagOpen && p.peek(1).Kind == TokIdent && p.peek(1).Val == "endcomment" {
			closeHdr, closeArgs, err := p.parseTagHeader()
			if err != nil {
				return nil, err
			}
			closeTag := toEndTag(closeHdr, closeArgs)
			span := Span{Start: hdr.Span.Start, End: closeTag.Span.End}
			return &Node{
				Kind: NodeCommentBlock,
				Span: span,
				CommentBlock: &CommentBlockNode{
					OpenTag:  hdr,
					BodySpan: Span{Start: hdr.Span.End, End: closeTag.Span.Start},
					CloseTag: closeTag,
				},
			}, nil
		}
		p.advance()
	}

	return nil, p.errorAt(hdr.Span, "unexpected EOF, expected tag endcomment")
}

func (p *parser) parseIfTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	cond, err := argP.parseExpression()
	if err != nil {
		return nil, err
	}
	if !argP.atEOF() {
		return nil, argP.errorHere("if condition is malformed")
	}

	ifTag := &IfTag{
		Branches: []IfBranch{{
			Tag:     hdr,
			Keyword: "if",
			Cond:    cond,
		}},
	}

	seenElse := false
	for {
		body, stopHdr, stopArgs, err := p.wrapUntilTag(hdr.Span, "elif", "else", "endif")
		if err != nil {
			return nil, err
		}
		ifTag.Branches[len(ifTag.Branches)-1].Body = body

		switch stopHdr.NameTok.Val {
		case "elif":
			if seenElse && p.strictV8 {
				return nil, p.errorAt(stopHdr.NameTok.Span, "unexpected 'elif' tag after 'else'")
			}
			branchP := p.subParser(stopArgs, stopHdr.CloseTok.Span)
			elifCond, err := branchP.parseExpression()
			if err != nil {
				return nil, err
			}
			if !branchP.atEOF() {
				return nil, branchP.errorHere("elif condition is malformed")
			}
			ifTag.Branches = append(ifTag.Branches, IfBranch{
				Tag:     stopHdr,
				Keyword: "elif",
				Cond:    elifCond,
			})
		case "else":
			if seenElse && p.strictV8 {
				return nil, p.errorAt(stopHdr.NameTok.Span, "duplicate 'else' tag in 'if' block")
			}
			seenElse = true
			if len(stopArgs) > 0 {
				return nil, p.errorAt(stopArgs[0].Span, "arguments not allowed on 'else'")
			}
			stopHdr.Args = stopArgs
			ifTag.Branches = append(ifTag.Branches, IfBranch{
				Tag:       stopHdr,
				Keyword:   "else",
				ExtraArgs: stopArgs,
			})
		case "endif":
			if len(stopArgs) > 0 {
				return nil, p.errorAt(stopArgs[0].Span, "arguments not allowed on 'endif'")
			}
			ifTag.EndTag = toEndTag(stopHdr, stopArgs)
			span := Span{Start: hdr.Span.Start, End: ifTag.EndTag.Span.End}
			return wrapTagNode(&TagNode{
				Kind:    TagIf,
				Span:    span,
				OpenTag: hdr,
				If:      ifTag,
			}), nil
		}
	}
}

func (p *parser) parseForTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	keyTok, ok := argP.matchKind(TokIdent)
	if !ok {
		return nil, argP.errorHere("expected key identifier as first argument for 'for' tag")
	}

	var valTok *Token
	if _, hasComma := argP.matchSymbol(","); hasComma {
		vt, ok := argP.matchKind(TokIdent)
		if !ok {
			return nil, argP.errorHere("value name must be an identifier")
		}
		valTok = &vt
	}

	inTok, ok := argP.matchKeyword("in")
	if !ok {
		return nil, argP.errorHere("expected keyword 'in'")
	}

	iterExpr, err := argP.parseExpression()
	if err != nil {
		return nil, err
	}

	forTag := &ForTag{
		KeyTok: keyTok,
		ValTok: valTok,
		InTok:  inTok,
		Iter:   iterExpr,
	}

	for {
		if !forTag.Reversed {
			if tok, ok := argP.matchIdent("reversed"); ok {
				forTag.Reversed = true
				forTag.ReversedTok = &tok
				continue
			}
		}
		if !forTag.Sorted {
			if tok, ok := argP.matchIdent("sorted"); ok {
				forTag.Sorted = true
				forTag.SortedTok = &tok
				continue
			}
		}
		break
	}

	if !argP.atEOF() {
		return nil, argP.errorHere("malformed 'for' loop arguments")
	}

	body, stopHdr, stopArgs, err := p.wrapUntilTag(hdr.Span, "empty", "endfor")
	if err != nil {
		return nil, err
	}
	if len(stopArgs) > 0 {
		return nil, p.errorAt(stopArgs[0].Span, fmt.Sprintf("arguments not allowed on '%s'", stopHdr.NameTok.Val))
	}
	forTag.Body = body

	if stopHdr.NameTok.Val == "empty" {
		emptyHdr := stopHdr
		forTag.EmptyTag = &emptyHdr
		emptyBody, endHdr, endArgs, err := p.wrapUntilTag(hdr.Span, "endfor")
		if err != nil {
			return nil, err
		}
		if len(endArgs) > 0 {
			return nil, p.errorAt(endArgs[0].Span, "arguments not allowed on 'endfor'")
		}
		forTag.EmptyBody = emptyBody
		forTag.EndTag = toEndTag(endHdr, endArgs)
	} else {
		forTag.EndTag = toEndTag(stopHdr, stopArgs)
	}

	span := Span{Start: hdr.Span.Start, End: forTag.EndTag.Span.End}
	return wrapTagNode(&TagNode{
		Kind:    TagFor,
		Span:    span,
		OpenTag: hdr,
		For:     forTag,
	}), nil
}

func (p *parser) parseFilterTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	filterTag := &FilterTag{}

	if argP.atEOF() {
		if p.strictV8 {
			return nil, argP.errorHere("tag 'filter' requires at least one filter")
		}
	} else {
		var prevPipe Token
		hasPrevPipe := false
		for !argP.atEOF() {
			fc, err := argP.parseSingleFilterCall(prevPipe, hasPrevPipe)
			if err != nil {
				return nil, err
			}
			filterTag.Filters = append(filterTag.Filters, fc)

			pipeTok, ok := argP.matchSymbol("|")
			if !ok {
				break
			}
			if argP.atEOF() {
				if p.strictV8 {
					return nil, argP.errorAt(pipeTok.Span, "expected filter name after '|'")
				}
				filterTag.TrailingPipe = &pipeTok
				break
			}
			prevPipe = pipeTok
			hasPrevPipe = true
		}

		if !argP.atEOF() {
			return nil, argP.errorHere("malformed 'filter' tag arguments")
		}
	}

	body, endHdr, endArgs, err := p.wrapUntilTag(hdr.Span, "endfilter")
	if err != nil {
		return nil, err
	}
	if len(endArgs) > 0 && p.strictV8 {
		return nil, p.errorAt(endArgs[0].Span, "arguments not allowed on 'endfilter'")
	}

	filterTag.Body = body
	filterTag.EndTag = toEndTag(endHdr, endArgs)
	span := Span{Start: hdr.Span.Start, End: filterTag.EndTag.Span.End}
	return wrapTagNode(&TagNode{
		Kind:    TagFilter,
		Span:    span,
		OpenTag: hdr,
		Filter:  filterTag,
	}), nil
}

func (p *parser) parseAutoescapeTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	modeTok, ok := argP.matchKind(TokIdent)
	if !ok {
		return nil, argP.errorHere("a mode ('on' or 'off') is required for 'autoescape' tag")
	}
	if modeTok.Val != "on" && modeTok.Val != "off" {
		return nil, argP.errorAt(modeTok.Span, "only 'on' or 'off' is valid as an autoescape mode")
	}
	if !argP.atEOF() {
		return nil, argP.errorHere("malformed 'autoescape' tag arguments")
	}

	body, endHdr, endArgs, err := p.wrapUntilTag(hdr.Span, "endautoescape")
	if err != nil {
		return nil, err
	}
	if len(endArgs) > 0 && p.strictV8 {
		return nil, p.errorAt(endArgs[0].Span, "arguments not allowed on 'endautoescape'")
	}

	endTag := toEndTag(endHdr, endArgs)
	span := Span{Start: hdr.Span.Start, End: endTag.Span.End}
	return wrapTagNode(&TagNode{
		Kind:    TagAutoescape,
		Span:    span,
		OpenTag: hdr,
		Autoescape: &AutoescapeTag{
			Mode:     modeTok.Val,
			ModeSpan: modeTok.Span,
			Body:     body,
			EndTag:   endTag,
		},
	}), nil
}

func (p *parser) parseSpacelessTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	if !argP.atEOF() {
		return nil, argP.errorHere("malformed 'spaceless' tag arguments")
	}

	body, endHdr, endArgs, err := p.wrapUntilTag(hdr.Span, "endspaceless")
	if err != nil {
		return nil, err
	}
	if len(endArgs) > 0 && p.strictV8 {
		return nil, p.errorAt(endArgs[0].Span, "arguments not allowed on 'endspaceless'")
	}

	endTag := toEndTag(endHdr, endArgs)
	span := Span{Start: hdr.Span.Start, End: endTag.Span.End}
	return wrapTagNode(&TagNode{
		Kind:    TagSpaceless,
		Span:    span,
		OpenTag: hdr,
		Spaceless: &SpacelessTag{
			Body:   body,
			EndTag: endTag,
		},
	}), nil
}

func (p *parser) parseWithTag(hdr TagHeader, argP *parser, rawArgs []Token) (*Node, error) {
	if len(rawArgs) == 0 {
		return nil, argP.errorHere("tag 'with' requires at least one argument")
	}

	oldStyle := false
	for _, tok := range rawArgs {
		if tok.Kind == TokKeyword && tok.Val == "as" {
			oldStyle = true
			break
		}
	}

	var pairs []NamedExpr
	for !argP.atEOF() {
		if oldStyle {
			valExpr, err := argP.parseExpression()
			if err != nil {
				return nil, err
			}
			asTok, ok := argP.matchKeyword("as")
			if !ok {
				return nil, argP.errorHere("expected 'as' keyword")
			}
			nameTok, ok := argP.matchKind(TokIdent)
			if !ok {
				return nil, argP.errorHere("expected identifier after 'as'")
			}
			pairs = append(pairs, NamedExpr{
				Span:    Span{Start: valExpr.Span.Start, End: nameTok.Span.End},
				NameTok: nameTok,
				OpTok:   asTok,
				Value:   valExpr,
			})
			continue
		}

		nameTok, ok := argP.matchKind(TokIdent)
		if !ok {
			return nil, argP.errorHere("expected identifier in 'with' tag")
		}
		eqTok, ok := argP.matchSymbol("=")
		if !ok {
			return nil, argP.errorHere("expected '=' in 'with' tag")
		}
		valExpr, err := argP.parseExpression()
		if err != nil {
			return nil, err
		}
		pairs = append(pairs, NamedExpr{
			Span:    Span{Start: nameTok.Span.Start, End: valExpr.Span.End},
			NameTok: nameTok,
			OpTok:   eqTok,
			Value:   valExpr,
		})
	}

	body, endHdr, endArgs, err := p.wrapUntilTag(hdr.Span, "endwith")
	if err != nil {
		return nil, err
	}
	if len(endArgs) > 0 {
		return nil, p.errorAt(endArgs[0].Span, "arguments not allowed on 'endwith'")
	}

	endTag := toEndTag(endHdr, endArgs)
	span := Span{Start: hdr.Span.Start, End: endTag.Span.End}
	return wrapTagNode(&TagNode{
		Kind:    TagWith,
		Span:    span,
		OpenTag: hdr,
		With: &WithTag{
			OldStyle: oldStyle,
			Pairs:    pairs,
			Body:     body,
			EndTag:   endTag,
		},
	}), nil
}

func (p *parser) parseBlockTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	if argP.atEOF() {
		return nil, argP.errorHere("tag 'block' requires an identifier")
	}
	nameTok, ok := argP.matchKind(TokIdent)
	if !ok {
		return nil, argP.errorHere("first argument for tag 'block' must be an identifier")
	}
	if !argP.atEOF() {
		return nil, argP.errorHere("tag 'block' takes exactly 1 argument")
	}

	body, endHdr, endArgs, err := p.wrapUntilTag(hdr.Span, "endblock")
	if err != nil {
		return nil, err
	}
	if len(endArgs) > 0 {
		if len(endArgs) != 1 || endArgs[0].Kind != TokIdent {
			return nil, p.errorAt(endArgs[0].Span, "either no or only one identifier argument allowed for 'endblock'")
		}
		if endArgs[0].Val != nameTok.Val {
			return nil, p.errorAt(endArgs[0].Span, fmt.Sprintf("name for 'endblock' must match block name (%q != %q)", nameTok.Val, endArgs[0].Val))
		}
	}

	endTag := toEndTag(endHdr, endArgs)
	span := Span{Start: hdr.Span.Start, End: endTag.Span.End}
	return wrapTagNode(&TagNode{
		Kind:    TagBlock,
		Span:    span,
		OpenTag: hdr,
		Block: &BlockTag{
			NameTok: nameTok,
			Body:    body,
			EndTag:  endTag,
		},
	}), nil
}

func (p *parser) parseMacroTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	nameTok, ok := argP.matchKind(TokIdent)
	if !ok {
		return nil, argP.errorHere("tag 'macro' requires an identifier name")
	}
	openParen, ok := argP.matchSymbol("(")
	if !ok {
		return nil, argP.errorHere("expected '(' in 'macro' tag")
	}

	var params []MacroParam
	seen := make(map[string]bool)
	var closeParen Token

	for {
		if cp, ok := argP.matchSymbol(")"); ok {
			closeParen = cp
			break
		}
		paramName, ok := argP.matchKind(TokIdent)
		if !ok {
			return nil, argP.errorHere("expected argument name as identifier")
		}
		if seen[paramName.Val] && p.strictV8 {
			return nil, argP.errorAt(paramName.Span, fmt.Sprintf("duplicate argument name %q in macro %q", paramName.Val, nameTok.Val))
		}
		seen[paramName.Val] = true

		param := MacroParam{
			Span:    paramName.Span,
			NameTok: paramName,
		}
		if eqTok, ok := argP.matchSymbol("="); ok {
			defExpr, err := argP.parseExpression()
			if err != nil {
				return nil, err
			}
			param.EqTok = &eqTok
			param.Default = defExpr
			param.Span.End = defExpr.Span.End
		}
		params = append(params, param)

		if cp, ok := argP.matchSymbol(")"); ok {
			closeParen = cp
			break
		}
		if _, ok := argP.matchSymbol(","); !ok {
			return nil, argP.errorHere("expected ',' or ')' in macro parameter list")
		}
	}

	var exportTok *Token
	if et, ok := argP.matchKeyword("export"); ok {
		exportTok = &et
	}
	if !argP.atEOF() {
		return nil, argP.errorHere("malformed 'macro' tag")
	}

	body, endHdr, endArgs, err := p.wrapUntilTag(hdr.Span, "endmacro")
	if err != nil {
		return nil, err
	}
	if len(endArgs) > 0 {
		return nil, p.errorAt(endArgs[0].Span, "arguments not allowed on 'endmacro'")
	}

	endTag := toEndTag(endHdr, endArgs)
	span := Span{Start: hdr.Span.Start, End: endTag.Span.End}
	return wrapTagNode(&TagNode{
		Kind:    TagMacro,
		Span:    span,
		OpenTag: hdr,
		Macro: &MacroTag{
			NameTok:       nameTok,
			OpenParenTok:  openParen,
			Params:        params,
			CloseParenTok: closeParen,
			ExportTok:     exportTok,
			Body:          body,
			EndTag:        endTag,
		},
	}), nil
}

func (p *parser) parseIfEqualTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	return p.parseIfEqualVariant(hdr, argP, TagIfEqual, "endifequal")
}

func (p *parser) parseIfNotEqualTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	return p.parseIfEqualVariant(hdr, argP, TagIfNotEqual, "endifnotequal")
}

func (p *parser) parseIfEqualVariant(hdr TagHeader, argP *parser, kind TagKind, endName string) (*Node, error) {
	left, err := argP.parseExpression()
	if err != nil {
		return nil, err
	}
	right, err := argP.parseExpression()
	if err != nil {
		return nil, err
	}
	if !argP.atEOF() {
		return nil, argP.errorHere(fmt.Sprintf("%s only takes 2 arguments", hdr.NameTok.Val))
	}

	body, stopHdr, stopArgs, err := p.wrapUntilTag(hdr.Span, "else", endName)
	if err != nil {
		return nil, err
	}
	if len(stopArgs) > 0 {
		return nil, p.errorAt(stopArgs[0].Span, fmt.Sprintf("arguments not allowed on '%s'", stopHdr.NameTok.Val))
	}

	tag := &IfEqualTag{
		Left:  left,
		Right: right,
		Body:  body,
	}

	if stopHdr.NameTok.Val == "else" {
		elseHdr := stopHdr
		tag.ElseTag = &elseHdr
		elseBody, endHdr, endArgs, err := p.wrapUntilTag(hdr.Span, endName)
		if err != nil {
			return nil, err
		}
		if len(endArgs) > 0 {
			return nil, p.errorAt(endArgs[0].Span, fmt.Sprintf("arguments not allowed on '%s'", endName))
		}
		tag.ElseBody = elseBody
		tag.EndTag = toEndTag(endHdr, endArgs)
	} else {
		tag.EndTag = toEndTag(stopHdr, stopArgs)
	}

	span := Span{Start: hdr.Span.Start, End: tag.EndTag.Span.End}
	return wrapTagNode(&TagNode{
		Kind:    kind,
		Span:    span,
		OpenTag: hdr,
		IfEqual: tag,
	}), nil
}

func (p *parser) parseIfChangedTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	var watched []*Expr
	for !argP.atEOF() {
		expr, err := argP.parseExpression()
		if err != nil {
			return nil, err
		}
		watched = append(watched, expr)
	}

	body, stopHdr, stopArgs, err := p.wrapUntilTag(hdr.Span, "else", "endifchanged")
	if err != nil {
		return nil, err
	}
	if len(stopArgs) > 0 {
		return nil, p.errorAt(stopArgs[0].Span, fmt.Sprintf("arguments not allowed on '%s'", stopHdr.NameTok.Val))
	}

	tag := &IfChangedTag{
		Watched: watched,
		Body:    body,
	}

	if stopHdr.NameTok.Val == "else" {
		elseHdr := stopHdr
		tag.ElseTag = &elseHdr
		elseBody, endHdr, endArgs, err := p.wrapUntilTag(hdr.Span, "endifchanged")
		if err != nil {
			return nil, err
		}
		if len(endArgs) > 0 {
			return nil, p.errorAt(endArgs[0].Span, "arguments not allowed on 'endifchanged'")
		}
		tag.ElseBody = elseBody
		tag.EndTag = toEndTag(endHdr, endArgs)
	} else {
		tag.EndTag = toEndTag(stopHdr, stopArgs)
	}

	span := Span{Start: hdr.Span.Start, End: tag.EndTag.Span.End}
	return wrapTagNode(&TagNode{
		Kind:      TagIfChanged,
		Span:      span,
		OpenTag:   hdr,
		IfChanged: tag,
	}), nil
}

func (p *parser) parseImportTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	pathTok, ok := argP.matchKind(TokString)
	if !ok {
		return nil, argP.errorHere("import tag needs a filename string")
	}
	if argP.atEOF() {
		return nil, argP.errorHere("import tag requires at least one macro to import")
	}

	importTag := &ImportTag{
		PathTok: pathTok,
	}

	for !argP.atEOF() {
		nameTok, ok := argP.matchKind(TokIdent)
		if !ok {
			return nil, argP.errorHere("expected macro name (identifier)")
		}
		spec := ImportSpec{
			Span:    nameTok.Span,
			NameTok: nameTok,
		}
		if asTok, ok := argP.matchKeyword("as"); ok {
			aliasTok, ok := argP.matchKind(TokIdent)
			if !ok {
				return nil, argP.errorHere("expected macro alias name (identifier)")
			}
			spec.AsTok = &asTok
			spec.AliasTok = &aliasTok
			spec.Span.End = aliasTok.Span.End
		}
		importTag.Specs = append(importTag.Specs, spec)

		if argP.atEOF() {
			break
		}
		commaTok, ok := argP.matchSymbol(",")
		if !ok {
			return nil, argP.errorHere("expected ',' between imported macro names")
		}
		if argP.atEOF() {
			if p.strictV8 {
				return nil, argP.errorAt(commaTok.Span, "expected macro name (identifier) after ','")
			}
			importTag.TrailingComma = &commaTok
			break
		}
	}

	return wrapTagNode(&TagNode{
		Kind:    TagImport,
		Span:    hdr.Span,
		OpenTag: hdr,
		Import:  importTag,
	}), nil
}

func isStaticIncludeFilename(argP *parser) bool {
	if argP.cur().Kind != TokString {
		return false
	}
	if argP.remaining() == 1 {
		return true
	}
	next := argP.peek(1)
	return next.Kind == TokIdent && (next.Val == "if_exists" || next.Val == "with" || next.Val == "only")
}

func (p *parser) parseIncludeTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	inc := &IncludeTag{}

	if isStaticIncludeFilename(argP) {
		fileTok := argP.advance()
		if fileTok.Decoded == "" && p.strictV8 {
			return nil, argP.errorAt(fileTok.Span, "filename for 'include' tag cannot be empty")
		}
		inc.Filename = &Expr{
			Kind:      ExprString,
			Span:      fileTok.Span,
			StringTok: fileTok,
		}
		inc.IsStaticString = true
	} else {
		fileExpr, err := argP.parseExpression()
		if err != nil {
			return nil, err
		}
		inc.Filename = fileExpr
	}

	if tok, ok := argP.matchIdent("if_exists"); ok {
		inc.IfExists = true
		inc.IfExistsTok = &tok
	}

	if err := p.parseIncludeWithAndOnly(argP, inc); err != nil {
		return nil, err
	}

	if !argP.atEOF() {
		return nil, argP.errorHere("malformed 'include' tag arguments")
	}

	return wrapTagNode(&TagNode{
		Kind:    TagInclude,
		Span:    hdr.Span,
		OpenTag: hdr,
		Include: inc,
	}), nil
}

func (p *parser) parseIncludeWithAndOnly(argP *parser, inc *IncludeTag) error {
	if withTok, ok := argP.matchIdent("with"); ok {
		inc.WithTok = &withTok
		if argP.atEOF() {
			if p.strictV8 {
				return argP.errorAt(withTok.Span, "expected at least one key=value pair after 'with'")
			}
			inc.EmptyWith = true
			return nil
		}

		for !argP.atEOF() {
			next := argP.cur()
			if next.Kind == TokIdent && next.Val == "only" && (argP.peek(1).Kind != TokSymbol || argP.peek(1).Val != "=") {
				onlyTok := argP.advance()
				inc.Only = true
				inc.OnlyTok = &onlyTok
				if len(inc.WithPairs) == 0 {
					if p.strictV8 {
						return argP.errorAt(onlyTok.Span, "expected at least one key=value pair after 'with'")
					}
					inc.EmptyWith = true
				}
				break
			}

			keyTok, ok := argP.matchKind(TokIdent)
			if !ok {
				return argP.errorHere("expected identifier after 'with'")
			}
			eqTok, ok := argP.matchSymbol("=")
			if !ok {
				return argP.errorHere("expected '=' after key in 'include' tag")
			}
			valExpr, err := argP.parseExpression()
			if err != nil {
				return err
			}
			inc.WithPairs = append(inc.WithPairs, NamedExpr{
				Span:    Span{Start: keyTok.Span.Start, End: valExpr.Span.End},
				NameTok: keyTok,
				OpTok:   eqTok,
				Value:   valExpr,
			})
		}
	}

	if !inc.Only {
		if onlyTok, ok := argP.matchIdent("only"); ok {
			inc.Only = true
			inc.OnlyTok = &onlyTok
		}
	}

	return nil
}

func (p *parser) parseExtendsTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	pathTok, ok := argP.matchKind(TokString)
	if !ok {
		return nil, argP.errorHere("tag 'extends' requires a template filename string")
	}
	if !argP.atEOF() {
		return nil, argP.errorHere("tag 'extends' only takes 1 argument")
	}

	return wrapTagNode(&TagNode{
		Kind:    TagExtends,
		Span:    hdr.Span,
		OpenTag: hdr,
		Extends: &ExtendsTag{PathTok: pathTok},
	}), nil
}

func (p *parser) parseFirstofTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	if argP.atEOF() && p.strictV8 {
		return nil, argP.errorHere("tag 'firstof' requires at least one argument")
	}

	var args []*Expr
	for !argP.atEOF() {
		expr, err := argP.parseExpression()
		if err != nil {
			return nil, err
		}
		args = append(args, expr)
	}

	return wrapTagNode(&TagNode{
		Kind:    TagFirstof,
		Span:    hdr.Span,
		OpenTag: hdr,
		Firstof: &FirstofTag{Args: args},
	}), nil
}

func (p *parser) parseCycleTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	tag := &CycleTag{}
	for !argP.atEOF() {
		expr, err := argP.parseExpression()
		if err != nil {
			return nil, err
		}
		tag.Args = append(tag.Args, expr)

		if asTok, ok := argP.matchKeyword("as"); ok {
			tag.AsTok = &asTok
			nameTok, ok := argP.matchKind(TokIdent)
			if !ok {
				return nil, argP.errorHere("identifier expected after 'as'")
			}
			tag.AsNameTok = &nameTok
			if silentTok, ok := argP.matchIdent("silent"); ok {
				tag.SilentTok = &silentTok
			}
			break
		}
	}

	if !argP.atEOF() {
		return nil, argP.errorHere("malformed 'cycle' tag")
	}
	if len(tag.Args) == 0 && p.strictV8 {
		return nil, argP.errorHere("tag 'cycle' requires at least one argument")
	}

	return wrapTagNode(&TagNode{
		Kind:    TagCycle,
		Span:    hdr.Span,
		OpenTag: hdr,
		Cycle:   tag,
	}), nil
}

func (p *parser) parseSetTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	varTok, ok := argP.matchKind(TokIdent)
	if !ok {
		return nil, argP.errorHere("expected identifier in 'set' tag")
	}
	eqTok, ok := argP.matchSymbol("=")
	if !ok {
		return nil, argP.errorHere("expected '=' in 'set' tag")
	}
	valExpr, err := argP.parseExpression()
	if err != nil {
		return nil, err
	}
	if !argP.atEOF() {
		return nil, argP.errorHere("malformed 'set' tag arguments")
	}

	return wrapTagNode(&TagNode{
		Kind:    TagSet,
		Span:    hdr.Span,
		OpenTag: hdr,
		Set: &SetTag{
			VarTok: varTok,
			EqTok:  eqTok,
			Value:  valExpr,
		},
	}), nil
}

func (p *parser) parseWidthRatioTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	curExpr, err := argP.parseExpression()
	if err != nil {
		return nil, err
	}
	maxExpr, err := argP.parseExpression()
	if err != nil {
		return nil, err
	}
	widthExpr, err := argP.parseExpression()
	if err != nil {
		return nil, err
	}

	tag := &WidthRatioTag{
		Current: curExpr,
		Max:     maxExpr,
		Width:   widthExpr,
	}

	if asTok, ok := argP.matchKeyword("as"); ok {
		tag.AsTok = &asTok
		nameTok, ok := argP.matchKind(TokIdent)
		if !ok {
			return nil, argP.errorHere("expected identifier after 'as'")
		}
		tag.AsNameTok = &nameTok
	}

	if !argP.atEOF() {
		return nil, argP.errorHere("malformed 'widthratio' tag arguments")
	}

	return wrapTagNode(&TagNode{
		Kind:       TagWidthRatio,
		Span:       hdr.Span,
		OpenTag:    hdr,
		WidthRatio: tag,
	}), nil
}

func (p *parser) parseSSITag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	pathTok, ok := argP.matchKind(TokString)
	if !ok {
		return nil, argP.errorHere("first argument of 'ssi' tag must be a string")
	}

	var parsedTok *Token
	if pt, ok := argP.matchIdent("parsed"); ok {
		parsedTok = &pt
	}
	if !argP.atEOF() {
		return nil, argP.errorHere("malformed 'ssi' tag arguments")
	}

	return wrapTagNode(&TagNode{
		Kind:    TagSSI,
		Span:    hdr.Span,
		OpenTag: hdr,
		SSI: &SSITag{
			PathTok:   pathTok,
			ParsedTok: parsedTok,
		},
	}), nil
}

func (p *parser) parseLoremTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	tag := &LoremTag{}

	if ct, ok := argP.matchKind(TokNumber); ok {
		tag.CountTok = &ct
	}
	if argP.cur().Kind != TokIdent || argP.cur().Val != "random" {
		if mt, ok := argP.matchKind(TokIdent); ok {
			if mt.Val != "w" && mt.Val != "p" && mt.Val != "b" {
				return nil, argP.errorAt(mt.Span, "lorem method must be 'w', 'p', or 'b'")
			}
			tag.MethodTok = &mt
		}
	}
	if rt, ok := argP.matchIdent("random"); ok {
		tag.RandomTok = &rt
	}
	if !argP.atEOF() {
		return nil, argP.errorHere("malformed 'lorem' tag arguments")
	}

	return wrapTagNode(&TagNode{
		Kind:    TagLorem,
		Span:    hdr.Span,
		OpenTag: hdr,
		Lorem:   tag,
	}), nil
}

func (p *parser) parseNowTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	formatTok, ok := argP.matchKind(TokString)
	if !ok {
		return nil, argP.errorHere("expected format string in 'now' tag")
	}
	var fakeTok *Token
	if ft, ok := argP.matchIdent("fake"); ok {
		fakeTok = &ft
	}
	if !argP.atEOF() {
		return nil, argP.errorHere("malformed 'now' tag arguments")
	}

	return wrapTagNode(&TagNode{
		Kind:    TagNow,
		Span:    hdr.Span,
		OpenTag: hdr,
		Now: &NowTag{
			FormatTok: formatTok,
			FakeTok:   fakeTok,
		},
	}), nil
}

var validTemplateTagNames = map[string]struct{}{
	"openblock":     {},
	"closeblock":    {},
	"openvariable":  {},
	"closevariable": {},
	"openbrace":     {},
	"closebrace":    {},
	"opencomment":   {},
	"closecomment":  {},
}

func (p *parser) parseTemplateTag(hdr TagHeader, argP *parser, _ []Token) (*Node, error) {
	argTok, ok := argP.matchKind(TokIdent)
	if !ok {
		return nil, argP.errorHere("identifier expected in 'templatetag'")
	}
	if _, valid := validTemplateTagNames[argTok.Val]; !valid {
		return nil, argP.errorAt(argTok.Span, fmt.Sprintf("unknown templatetag argument %q", argTok.Val))
	}
	if !argP.atEOF() {
		return nil, argP.errorHere("malformed 'templatetag' argument")
	}

	return wrapTagNode(&TagNode{
		Kind:        TagTemplateTag,
		Span:        hdr.Span,
		OpenTag:     hdr,
		TemplateTag: &TemplateTagNode{ArgTok: argTok},
	}), nil
}
