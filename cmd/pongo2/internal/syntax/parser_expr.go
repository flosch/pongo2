package syntax

import "fmt"

// parseExpression parses a full expression, preserving logical chains flat so
// downstream rules can compare v6 right-associative grouping with v8 and-over-or
// precedence.
func (p *parser) parseExpression() (*Expr, error) {
	defer p.restoreNesting(p.depth)
	if err := p.enterNesting(); err != nil {
		return nil, err
	}

	first, err := p.parseNotExpr()
	if err != nil {
		return nil, err
	}

	var terms []*Expr
	var ops []Token

	for {
		opTok, ok := p.matchLogicOp()
		if !ok {
			break
		}
		if err := p.enterNesting(); err != nil {
			return nil, err
		}
		if len(terms) == 0 {
			terms = append(terms, first)
		}
		next, err := p.parseNotExpr()
		if err != nil {
			return nil, err
		}
		ops = append(ops, opTok)
		terms = append(terms, next)
	}

	if len(ops) == 0 {
		return first, nil
	}

	return &Expr{
		Kind:  ExprLogicChain,
		Span:  Span{Start: first.Span.Start, End: terms[len(terms)-1].Span.End},
		Terms: terms,
		Ops:   ops,
	}, nil
}

func (p *parser) matchLogicOp() (Token, bool) {
	tok := p.cur()
	if tok.Kind == TokKeyword && (tok.Val == "and" || tok.Val == "or") {
		return p.advance(), true
	}
	if tok.Kind == TokSymbol && (tok.Val == "&&" || tok.Val == "||") {
		return p.advance(), true
	}
	return Token{}, false
}

func (p *parser) matchNotOp() (Token, bool) {
	tok := p.cur()
	if tok.Kind == TokSymbol && tok.Val == "!" {
		return p.advance(), true
	}
	if tok.Kind == TokKeyword && tok.Val == "not" {
		return p.advance(), true
	}
	return Token{}, false
}

func (p *parser) parseNotExpr() (*Expr, error) {
	opTok, ok := p.matchNotOp()
	if !ok {
		return p.parseRelationalExpr()
	}

	defer p.restoreNesting(p.depth)
	if err := p.enterNesting(); err != nil {
		return nil, err
	}

	inner, err := p.parseNotExpr()
	if err != nil {
		return nil, err
	}

	return &Expr{
		Kind:  ExprNot,
		Span:  Span{Start: opTok.Span.Start, End: inner.Span.End},
		OpTok: opTok,
		Inner: inner,
	}, nil
}

func (p *parser) matchRelationalOp() (*Token, Token, bool) {
	if tok, ok := p.matchOneSymbol("==", "<=", ">=", "!=", "<>", ">", "<"); ok {
		return nil, tok, true
	}
	if tok, ok := p.matchKeyword("in"); ok {
		return nil, tok, true
	}
	if p.cur().Kind == TokKeyword && p.cur().Val == "not" &&
		p.peek(1).Kind == TokKeyword && p.peek(1).Val == "in" {
		notTok := p.advance()
		inTok := p.advance()
		return &notTok, inTok, true
	}
	return nil, Token{}, false
}

func (p *parser) parseRelationalExpr() (*Expr, error) {
	defer p.restoreNesting(p.depth)

	left, err := p.parseAdditiveExpr(false)
	if err != nil {
		return nil, err
	}

	var links []RelLink
	for {
		notTok, opTok, ok := p.matchRelationalOp()
		if !ok {
			break
		}
		if err := p.enterNesting(); err != nil {
			return nil, err
		}
		rhs, err := p.parseAdditiveExpr(true)
		if err != nil {
			return nil, err
		}
		links = append(links, RelLink{
			NotTok: notTok,
			OpTok:  opTok,
			Right:  rhs,
		})
	}

	if len(links) == 0 {
		return left, nil
	}

	return &Expr{
		Kind:  ExprRelChain,
		Span:  Span{Start: left.Span.Start, End: links[len(links)-1].Right.Span.End},
		Left:  left,
		Links: links,
	}, nil
}

func (p *parser) parseAdditiveExpr(allowRHSNot bool) (*Expr, error) {
	defer p.restoreNesting(p.depth)

	cur, err := p.parseTermExpr(allowRHSNot, true)
	if err != nil {
		return nil, err
	}

	for {
		opTok, ok := p.matchOneSymbol("+", "-")
		if !ok {
			break
		}
		if err := p.enterNesting(); err != nil {
			return nil, err
		}
		right, err := p.parseTermExpr(true, true)
		if err != nil {
			return nil, err
		}
		cur = &Expr{
			Kind:  ExprBinary,
			Span:  Span{Start: cur.Span.Start, End: right.Span.End},
			Left:  cur,
			OpTok: opTok,
			Right: right,
		}
	}

	return cur, nil
}

// parseTermExpr parses multiplicative terms. When allowRHSNot is true in
// permissive mode, a leading "not"/"!" on the RHS of a relational or additive
// operator binds to the multiplicative term (matching v6 precedence so
// "a == not b + c" parses as "a == ((not b) + c)" with InRHS marked).
func (p *parser) parseTermExpr(allowRHSNot bool, markInRHS bool) (*Expr, error) {
	defer p.restoreNesting(p.depth)

	if allowRHSNot && !p.strictV8 {
		if opTok, ok := p.matchNotOp(); ok {
			if err := p.enterNesting(); err != nil {
				return nil, err
			}
			inner, err := p.parseTermExpr(true, false)
			if err != nil {
				return nil, err
			}
			return &Expr{
				Kind:  ExprNot,
				InRHS: markInRHS,
				Span:  Span{Start: opTok.Span.Start, End: inner.Span.End},
				OpTok: opTok,
				Inner: inner,
			}, nil
		}
	}

	cur, err := p.parseUnaryExpr(allowRHSNot, markInRHS)
	if err != nil {
		return nil, err
	}

	for {
		opTok, ok := p.matchOneSymbol("*", "/", "%")
		if !ok {
			break
		}
		if err := p.enterNesting(); err != nil {
			return nil, err
		}
		right, err := p.parseUnaryExpr(true, true)
		if err != nil {
			return nil, err
		}
		cur = &Expr{
			Kind:  ExprBinary,
			Span:  Span{Start: cur.Span.Start, End: right.Span.End},
			Left:  cur,
			OpTok: opTok,
			Right: right,
		}
	}

	return cur, nil
}

func (p *parser) peekNumberFollowedByPower() bool {
	if p.cur().Kind != TokNumber {
		return false
	}
	offset := 1
	if p.peek(1).Kind == TokSymbol && p.peek(1).Val == "." && p.peek(2).Kind == TokNumber {
		offset = 3
	}
	tok := p.peek(offset)
	return tok.Kind == TokSymbol && tok.Val == "^"
}

// parseUnaryExpr parses unary "+" and "-". Matching pongo2 v8, a leading sign
// before a numeric literal not directly serving as the base of "^" folds into
// ExprInt or ExprFloat so trailing filters (such as -5|add:10 and
// +1.5|floatformat:1) bind to the signed literal while retaining SignTok.
func (p *parser) parseUnaryExpr(allowRHSNot bool, markInRHS bool) (*Expr, error) {
	defer p.restoreNesting(p.depth)

	if allowRHSNot && !p.strictV8 {
		if opTok, ok := p.matchNotOp(); ok {
			if err := p.enterNesting(); err != nil {
				return nil, err
			}
			inner, err := p.parseUnaryExpr(true, false)
			if err != nil {
				return nil, err
			}
			return &Expr{
				Kind:  ExprNot,
				InRHS: markInRHS,
				Span:  Span{Start: opTok.Span.Start, End: inner.Span.End},
				OpTok: opTok,
				Inner: inner,
			}, nil
		}
	}

	if signTok, ok := p.matchOneSymbol("+", "-"); ok {
		if err := p.enterNesting(); err != nil {
			return nil, err
		}
		if p.cur().Kind == TokNumber && !p.peekNumberFollowedByPower() {
			numTok := p.advance()
			lit, err := p.parseNumberLiteral(&signTok, numTok)
			if err != nil {
				return nil, err
			}
			base, err := p.parseFilterChain(lit)
			if err != nil {
				return nil, err
			}
			caretTok, ok := p.matchSymbol("^")
			if !ok {
				return base, nil
			}
			exp, err := p.parseUnaryExpr(true, true)
			if err != nil {
				return nil, err
			}
			return &Expr{
				Kind:  ExprBinary,
				Span:  Span{Start: base.Span.Start, End: exp.Span.End},
				Left:  base,
				OpTok: caretTok,
				Right: exp,
			}, nil
		}

		operand, err := p.parseUnaryExpr(true, true)
		if err != nil {
			return nil, err
		}
		return &Expr{
			Kind:  ExprUnary,
			Span:  Span{Start: signTok.Span.Start, End: operand.Span.End},
			OpTok: signTok,
			Inner: operand,
		}, nil
	}

	return p.parsePowerExpr()
}

func (p *parser) parsePowerExpr() (*Expr, error) {
	defer p.restoreNesting(p.depth)

	base, err := p.parseFactorExpr()
	if err != nil {
		return nil, err
	}

	caretTok, ok := p.matchSymbol("^")
	if !ok {
		return base, nil
	}

	if err := p.enterNesting(); err != nil {
		return nil, err
	}
	exp, err := p.parseUnaryExpr(true, true)
	if err != nil {
		return nil, err
	}

	return &Expr{
		Kind:  ExprBinary,
		Span:  Span{Start: base.Span.Start, End: exp.Span.End},
		Left:  base,
		OpTok: caretTok,
		Right: exp,
	}, nil
}

func (p *parser) parseFactorExpr() (*Expr, error) {
	if openTok, ok := p.matchSymbol("("); ok {
		inner, err := p.parseExpression()
		if err != nil {
			return nil, err
		}
		closeTok, ok := p.matchSymbol(")")
		if !ok {
			return nil, p.errorHere("closing ')' expected after expression")
		}
		paren := &Expr{
			Kind:     ExprParen,
			Span:     Span{Start: openTok.Span.Start, End: closeTok.Span.End},
			OpenTok:  openTok,
			Inner:    inner,
			CloseTok: closeTok,
		}
		return p.parseFilterChain(paren)
	}

	base, err := p.parseVariableOrLiteral(false)
	if err != nil {
		return nil, err
	}
	return p.parseFilterChain(base)
}

func (p *parser) parseFilterChain(base *Expr) (*Expr, error) {
	var filters []FilterCall
	for {
		pipeTok, ok := p.matchSymbol("|")
		if !ok {
			break
		}
		fc, err := p.parseSingleFilterCall(pipeTok, true)
		if err != nil {
			return nil, err
		}
		filters = append(filters, fc)
	}

	if len(filters) == 0 {
		return base, nil
	}

	return &Expr{
		Kind:    ExprFiltered,
		Span:    Span{Start: base.Span.Start, End: filters[len(filters)-1].Span.End},
		Base:    base,
		Filters: filters,
	}, nil
}

func (p *parser) parseSingleFilterCall(pipeTok Token, hasPipe bool) (FilterCall, error) {
	nameTok, ok := p.matchKind(TokIdent)
	if !ok {
		return FilterCall{}, p.errorHere("filter name must be an identifier")
	}

	start := nameTok.Span.Start
	var pipeSpan Span
	if hasPipe {
		start = pipeTok.Span.Start
		pipeSpan = pipeTok.Span
	}

	fc := FilterCall{
		Span:     Span{Start: start, End: nameTok.Span.End},
		PipeSpan: pipeSpan,
		Name:     nameTok.Val,
		NameSpan: nameTok.Span,
	}

	if colonTok, ok := p.matchSymbol(":"); ok {
		fc.ColonSpan = colonTok.Span
		if p.atEOF() || p.cur().Kind == TokVarClose || p.cur().Kind == TokTagClose {
			return FilterCall{}, p.errorAt(colonTok.Span, "filter parameter required after ':'")
		}
		// Match pongo2 v8 filters.go: filter arguments use parseVariableOrLiteral,
		// not ParseExpression, so parenthesized expressions such as |join:("x"|safe)
		// are rejected as syntax errors.
		arg, err := p.parseVariableOrLiteral(true)
		if err != nil {
			return FilterCall{}, err
		}
		fc.Arg = arg
		fc.Span.End = arg.Span.End
	}

	return fc, nil
}

func (p *parser) parseNumberLiteral(signTok *Token, numTok Token) (*Expr, error) {
	start := numTok.Span.Start
	if signTok != nil {
		start = signTok.Span.Start
	}

	if dotTok, ok := p.matchSymbol("."); ok {
		fracTok, ok := p.matchKind(TokNumber)
		if !ok {
			return nil, p.errorAt(dotTok.Span, "expected a number after '.'")
		}
		return &Expr{
			Kind:    ExprFloat,
			Span:    Span{Start: start, End: fracTok.Span.End},
			SignTok: signTok,
			IntTok:  numTok,
			DotTok:  dotTok,
			FracTok: fracTok,
		}, nil
	}

	return &Expr{
		Kind:    ExprInt,
		Span:    Span{Start: start, End: numTok.Span.End},
		SignTok: signTok,
		NumTok:  numTok,
	}, nil
}

// parseVariableOrLiteral parses literals, list literals, and variable access
// paths. When allowSignedNumber is true (filter argument position), a leading
// "+" or "-" followed by digits parses as a signed numeric literal.
func (p *parser) parseVariableOrLiteral(allowSignedNumber bool) (*Expr, error) {
	if p.atEOF() {
		return nil, p.errorHere("unexpected EOF, expected number, string, keyword, or identifier")
	}

	tok := p.cur()
	switch tok.Kind {
	case TokNumber:
		p.advance()
		return p.parseNumberLiteral(nil, tok)
	case TokString:
		p.advance()
		return &Expr{
			Kind:      ExprString,
			Span:      tok.Span,
			StringTok: tok,
		}, nil
	case TokKeyword:
		p.advance()
		switch tok.Val {
		case "true":
			return &Expr{Kind: ExprBool, Span: tok.Span, BoolTok: tok, BoolVal: true}, nil
		case "false":
			return &Expr{Kind: ExprBool, Span: tok.Span, BoolTok: tok, BoolVal: false}, nil
		default:
			return nil, p.errorAt(tok.Span, fmt.Sprintf("keyword %q is not allowed here", tok.Val))
		}
	case TokSymbol:
		if tok.Val == "[" {
			return p.parseListLiteral()
		}
		if allowSignedNumber && (tok.Val == "-" || tok.Val == "+") {
			signTok := p.advance()
			numTok, ok := p.matchKind(TokNumber)
			if !ok {
				return nil, p.errorAt(signTok.Span, fmt.Sprintf("expected a number after %q", signTok.Val))
			}
			return p.parseNumberLiteral(&signTok, numTok)
		}
		return nil, p.errorAt(tok.Span, "expected a number, string, keyword, or identifier")
	case TokIdent:
		return p.parseVarPath()
	case TokEOF, TokText, TokComment, TokVerbatim, TokVarOpen, TokVarClose, TokTagOpen, TokTagClose:
		return nil, p.errorAt(tok.Span, "expected a number, string, keyword, or identifier")
	default:
		return nil, p.errorAt(tok.Span, "expected a number, string, keyword, or identifier")
	}
}

func (p *parser) parseListLiteral() (*Expr, error) {
	defer p.restoreNesting(p.depth)
	if err := p.enterNesting(); err != nil {
		return nil, err
	}

	openTok := p.advance() // '['
	if closeTok, ok := p.matchSymbol("]"); ok {
		return &Expr{
			Kind:     ExprList,
			Span:     Span{Start: openTok.Span.Start, End: closeTok.Span.End},
			OpenTok:  openTok,
			CloseTok: closeTok,
		}, nil
	}

	var elems []*Expr
	for {
		if p.atEOF() {
			return nil, p.errorAt(openTok.Span, "unexpected EOF, unclosed list literal")
		}
		elem, err := p.parseExpression()
		if err != nil {
			return nil, err
		}
		elems = append(elems, elem)

		if closeTok, ok := p.matchSymbol("]"); ok {
			return &Expr{
				Kind:     ExprList,
				Span:     Span{Start: openTok.Span.Start, End: closeTok.Span.End},
				OpenTok:  openTok,
				Elems:    elems,
				CloseTok: closeTok,
			}, nil
		}
		if _, ok := p.matchSymbol(","); !ok {
			return nil, p.errorHere("missing ',' or ']' after list element")
		}
	}
}

func (p *parser) parseVarPath() (*Expr, error) {
	identTok := p.advance()
	end := identTok.Span.End
	var parts []VarPart

	for !p.atEOF() {
		if dotTok, ok := p.matchSymbol("."); ok {
			part, err := p.parseDotPart(dotTok)
			if err != nil {
				return nil, err
			}
			end = part.Span.End
			parts = append(parts, part)
			continue
		}
		if openTok, ok := p.matchSymbol("["); ok {
			part, err := p.parseSubscriptPart(openTok)
			if err != nil {
				return nil, err
			}
			end = part.Span.End
			parts = append(parts, part)
			continue
		}
		if openTok, ok := p.matchSymbol("("); ok {
			part, err := p.parseCallPart(openTok)
			if err != nil {
				return nil, err
			}
			end = part.Span.End
			parts = append(parts, part)
			continue
		}
		break
	}

	return &Expr{
		Kind:  ExprVar,
		Span:  Span{Start: identTok.Span.Start, End: end},
		Ident: identTok,
		Parts: parts,
	}, nil
}

func (p *parser) parseDotPart(dotTok Token) (VarPart, error) {
	if p.atEOF() {
		return VarPart{}, p.errorAt(dotTok.Span, "unexpected EOF, expected identifier or number after '.'")
	}
	next := p.cur()
	switch next.Kind {
	case TokIdent:
		p.advance()
		return VarPart{
			Kind:     VarPartField,
			Span:     Span{Start: dotTok.Span.Start, End: next.Span.End},
			OpenTok:  dotTok,
			IdentTok: next,
		}, nil
	case TokNumber:
		p.advance()
		return VarPart{
			Kind:     VarPartIndex,
			Span:     Span{Start: dotTok.Span.Start, End: next.Span.End},
			OpenTok:  dotTok,
			IdentTok: next,
		}, nil
	case TokEOF, TokText, TokComment, TokVerbatim, TokVarOpen, TokVarClose, TokTagOpen, TokTagClose, TokKeyword, TokString, TokSymbol:
		return VarPart{}, p.errorAt(next.Span, "expected identifier or number after '.'")
	default:
		return VarPart{}, p.errorAt(next.Span, "expected identifier or number after '.'")
	}
}

func (p *parser) parseSubscriptPart(openTok Token) (VarPart, error) {
	defer p.restoreNesting(p.depth)
	if err := p.enterNesting(); err != nil {
		return VarPart{}, err
	}

	if p.atEOF() {
		return VarPart{}, p.errorAt(openTok.Span, "unexpected EOF, expected subscript expression")
	}
	subExpr, err := p.parseExpression()
	if err != nil {
		return VarPart{}, err
	}
	closeTok, ok := p.matchSymbol("]")
	if !ok {
		return VarPart{}, p.errorHere("missing closing ']' after subscript expression")
	}
	return VarPart{
		Kind:      VarPartSubscript,
		Span:      Span{Start: openTok.Span.Start, End: closeTok.Span.End},
		OpenTok:   openTok,
		CloseTok:  closeTok,
		Subscript: subExpr,
	}, nil
}

func (p *parser) parseCallPart(openTok Token) (VarPart, error) {
	defer p.restoreNesting(p.depth)
	if err := p.enterNesting(); err != nil {
		return VarPart{}, err
	}

	part := VarPart{
		Kind:    VarPartCall,
		OpenTok: openTok,
	}

	seenNamed := make(map[string]bool)
	for {
		if closeTok, ok := p.matchSymbol(")"); ok {
			part.CloseTok = closeTok
			part.Span = Span{Start: openTok.Span.Start, End: closeTok.Span.End}
			return part, nil
		}
		if p.atEOF() {
			return VarPart{}, p.errorAt(openTok.Span, "unexpected EOF, expected function call argument list")
		}
		if err := p.parseCallArg(&part, seenNamed); err != nil {
			return VarPart{}, err
		}
		if closeTok, ok := p.matchSymbol(")"); ok {
			part.CloseTok = closeTok
			part.Span = Span{Start: openTok.Span.Start, End: closeTok.Span.End}
			return part, nil
		}
		if _, ok := p.matchSymbol(","); !ok {
			return VarPart{}, p.errorHere("missing ',' or ')' after call argument")
		}
	}
}

func (p *parser) parseCallArg(part *VarPart, seenNamed map[string]bool) error {
	if p.cur().Kind == TokIdent && p.peek(1).Kind == TokSymbol && p.peek(1).Val == "=" {
		nameTok := p.advance()
		eqTok := p.advance()
		if seenNamed[nameTok.Val] {
			return p.errorAt(nameTok.Span, fmt.Sprintf("named argument %q given more than once", nameTok.Val))
		}
		seenNamed[nameTok.Val] = true
		valExpr, err := p.parseExpression()
		if err != nil {
			return err
		}
		part.NamedArgs = append(part.NamedArgs, CallNamedArg{
			Span:    Span{Start: nameTok.Span.Start, End: valExpr.Span.End},
			NameTok: nameTok,
			EqTok:   eqTok,
			Value:   valExpr,
		})
		return nil
	}

	if len(part.NamedArgs) > 0 {
		return p.errorHere("positional argument after named argument")
	}
	expr, err := p.parseExpression()
	if err != nil {
		return err
	}
	part.Args = append(part.Args, expr)
	return nil
}
