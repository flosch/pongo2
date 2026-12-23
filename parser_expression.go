package pongo2

import (
	"cmp"
	"fmt"
	"math"
	"math/big"
	"reflect"
)

type logicOp uint8

const (
	opLogicNone logicOp = iota
	opLogicAnd
	opLogicOr
)

type relOp uint8

const (
	opRelNone relOp = iota
	opRelEq
	opRelNe
	opRelLe
	opRelGe
	opRelLt
	opRelGt
	opRelIn
	opRelNotIn
)

type addOp uint8

const (
	opAddNone addOp = iota
	opAddPlus
	opAddMinus
)

type mulOp uint8

const (
	opMulNone mulOp = iota
	opMulStar
	opMulDiv
	opMulMod
)

// Expression is a parsed logical expression combining up to two operands with and/or.
type Expression struct {
	// TODO: Add location token?
	expr1   IEvaluator
	expr2   IEvaluator
	opToken *Token
	op      logicOp
}

type relLink struct {
	op      relOp
	opToken *Token
	rhs     IEvaluator
}

type relationalExpression struct {
	expr1 IEvaluator
	links []relLink
}

type notExpression struct {
	expr IEvaluator
}

type unaryExpression struct {
	opToken *Token
	negate  bool
	expr    IEvaluator
}

type simpleExpression struct {
	term1   IEvaluator
	term2   IEvaluator
	opToken *Token
	op      addOp
}

type term struct {
	// TODO: Add location token?
	factor1 IEvaluator
	factor2 IEvaluator
	opToken *Token
	op      mulOp
}

type power struct {
	// TODO: Add location token?
	power1 IEvaluator
	power2 IEvaluator
}

// FilterApplied reports whether the named filter is applied to every operand.
func (expr *Expression) FilterApplied(name string) bool {
	return expr.expr1.FilterApplied(name) && (expr.expr2 == nil ||
		(expr.expr2 != nil && expr.expr2.FilterApplied(name)))
}

func (expr *relationalExpression) FilterApplied(name string) bool {
	if !expr.expr1.FilterApplied(name) {
		return false
	}
	for _, link := range expr.links {
		if !link.rhs.FilterApplied(name) {
			return false
		}
	}
	return true
}

func (expr *notExpression) FilterApplied(name string) bool {
	return expr.expr.FilterApplied(name)
}

func (expr *unaryExpression) FilterApplied(name string) bool {
	return expr.expr.FilterApplied(name)
}

func (expr *simpleExpression) FilterApplied(name string) bool {
	return expr.term1.FilterApplied(name) && (expr.term2 == nil ||
		(expr.term2 != nil && expr.term2.FilterApplied(name)))
}

func (expr *term) FilterApplied(name string) bool {
	return expr.factor1.FilterApplied(name) && (expr.factor2 == nil ||
		(expr.factor2 != nil && expr.factor2.FilterApplied(name)))
}

func (expr *power) FilterApplied(name string) bool {
	return expr.power1.FilterApplied(name) && (expr.power2 == nil ||
		(expr.power2 != nil && expr.power2.FilterApplied(name)))
}

// GetPositionToken returns the token where the expression starts.
func (expr *Expression) GetPositionToken() *Token {
	return expr.expr1.GetPositionToken()
}

func (expr *relationalExpression) GetPositionToken() *Token {
	return expr.expr1.GetPositionToken()
}

func (expr *notExpression) GetPositionToken() *Token {
	return expr.expr.GetPositionToken()
}

func (expr *unaryExpression) GetPositionToken() *Token {
	return expr.opToken
}

func (expr *simpleExpression) GetPositionToken() *Token {
	return expr.term1.GetPositionToken()
}

func (expr *term) GetPositionToken() *Token {
	return expr.factor1.GetPositionToken()
}

func (expr *power) GetPositionToken() *Token {
	return expr.power1.GetPositionToken()
}

// Execute evaluates the expression and writes its result.
func (expr *Expression) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	return executeEvaluator(expr, ctx, writer)
}

func (expr *relationalExpression) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	return executeEvaluator(expr, ctx, writer)
}

func (expr *notExpression) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	return executeEvaluator(expr, ctx, writer)
}

func (expr *unaryExpression) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	return executeEvaluator(expr, ctx, writer)
}

func (expr *simpleExpression) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	return executeEvaluator(expr, ctx, writer)
}

func (expr *term) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	return executeEvaluator(expr, ctx, writer)
}

func (expr *power) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	return executeEvaluator(expr, ctx, writer)
}

// Evaluate returns the expression's value, short-circuiting and/or like Django.
func (expr *Expression) Evaluate(ctx *ExecutionContext) (*Value, error) {
	v, err := expr.evaluateVal(ctx)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (expr *Expression) evaluateVal(ctx *ExecutionContext) (Value, error) {
	v1, err := evalValue(expr.expr1, ctx)
	if err != nil {
		return Value{}, err
	}
	if expr.expr2 != nil {
		if err := ctx.countSteps(1); err != nil {
			return Value{}, err
		}
		switch expr.op {
		case opLogicAnd:
			if !v1.IsTrue() {
				return v1, nil
			}
			return evalValue(expr.expr2, ctx)
		case opLogicOr:
			if v1.IsTrue() {
				return v1, nil
			}
			return evalValue(expr.expr2, ctx)
		default:
			return Value{}, ctx.Error(fmt.Sprintf("unimplemented: %s", expr.opToken.Val), expr.opToken)
		}
	}
	return v1, nil
}

func (expr *relationalExpression) Evaluate(ctx *ExecutionContext) (*Value, error) {
	v, err := expr.evaluateVal(ctx)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (expr *relationalExpression) evaluateVal(ctx *ExecutionContext) (Value, error) {
	prev, err := evalValue(expr.expr1, ctx)
	if err != nil {
		return Value{}, err
	}
	if len(expr.links) == 0 {
		return prev, nil
	}
	for _, link := range expr.links {
		if err := ctx.countSteps(1); err != nil {
			return Value{}, err
		}
		next, err := evalValue(link.rhs, ctx)
		if err != nil {
			return Value{}, err
		}
		ok, err := evalRelOp(ctx, link.op, link.opToken, &prev, &next)
		if err != nil {
			return Value{}, err
		}
		if !ok {
			return *valueFalse, nil
		}
		prev = next
	}
	return *valueTrue, nil
}

func evalRelOp(ctx *ExecutionContext, op relOp, opToken *Token, v1, v2 *Value) (bool, error) {
	switch op {
	case opRelLe, opRelGe, opRelGt, opRelLt:
		return compareOrdered(op, v1, v2), nil
	case opRelEq:
		return v1.EqualValueTo(v2), nil
	case opRelNe:
		return !v1.EqualValueTo(v2), nil
	case opRelIn, opRelNotIn:
		if v2.IsSliceOrArray() {
			if err := ctx.countSteps(v2.Len()); err != nil {
				return false, err
			}
		}
		found := v2.Contains(v1)
		if op == opRelNotIn {
			return !found, nil
		}
		return found, nil
	default:
		return false, ctx.Error(fmt.Sprintf("unimplemented: %s", opToken.Val), opToken)
	}
}

// compareOrdered evaluates the ordering operator op (<, <=, > or >=) like
// Django: two strings compare lexically and a string never orders against a
// non-string; times compare chronologically and numbers compare by value.
// Non-orderable or mismatched types return false.
func compareOrdered(op relOp, v1, v2 *Value) bool {
	s1, s2 := v1.IsString(), v2.IsString()
	switch {
	case s1 && s2:
		return holds(op, v1.String(), v2.String())
	case s1 || s2:
		return false
	case v1.IsTime() && v2.IsTime():
		return holds(op, v1.Time().Compare(v2.Time()), 0)
	case v1.IsNumber() && v2.IsNumber():
		if v1.IsFloat() || v2.IsFloat() {
			return holds(op, v1.Float(), v2.Float())
		}
		return holds(op, compareIntegers(v1.getResolvedValue(), v2.getResolvedValue()), 0)
	default:
		return false
	}
}

// holds reports whether a op b holds for the ordering operator op; like Go's
// operators, it is false for NaN.
func holds[T cmp.Ordered](op relOp, a, b T) bool {
	switch op {
	case opRelLe:
		return a <= b
	case opRelGe:
		return a >= b
	case opRelGt:
		return a > b
	default: // opRelLt
		return a < b
	}
}

func (expr *notExpression) Evaluate(ctx *ExecutionContext) (*Value, error) {
	v, err := expr.evaluateVal(ctx)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (expr *notExpression) evaluateVal(ctx *ExecutionContext) (Value, error) {
	v, err := evalValue(expr.expr, ctx)
	if err != nil {
		return Value{}, err
	}
	return *v.Negate(), nil
}

func (expr *unaryExpression) Evaluate(ctx *ExecutionContext) (*Value, error) {
	v, err := expr.evaluateVal(ctx)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (expr *unaryExpression) evaluateVal(ctx *ExecutionContext) (Value, error) {
	result, err := evalValue(expr.expr, ctx)
	if err != nil {
		return Value{}, err
	}
	if !result.IsNumber() {
		if expr.negate {
			return Value{}, ctx.Error("Negative sign on a non-number expression", expr.GetPositionToken())
		}
		return Value{}, ctx.Error("Positive sign on a non-number expression", expr.GetPositionToken())
	}
	if !expr.negate {
		return result, nil
	}
	switch {
	case result.IsFloat():
		return Value{val: reflect.ValueOf(-result.Float())}, nil
	case result.IsInteger():
		return integerOp('-', asIntValue(0), &result), nil
	default:
		return Value{}, ctx.Error("Operation between a number and a non-(float/integer) is not possible", expr.GetPositionToken())
	}
}

func (expr *simpleExpression) Evaluate(ctx *ExecutionContext) (*Value, error) {
	v, err := expr.evaluateVal(ctx)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (expr *simpleExpression) evaluateVal(ctx *ExecutionContext) (Value, error) {
	result, err := evalValue(expr.term1, ctx)
	if err != nil {
		return Value{}, err
	}

	if expr.term2 != nil {
		if err := ctx.countSteps(1); err != nil {
			return Value{}, err
		}
		t2, err := evalValue(expr.term2, ctx)
		if err != nil {
			return Value{}, err
		}
		switch expr.op {
		case opAddPlus:
			if result.IsString() || t2.IsString() {
				// Result will be a string; like Django's SafeString it stays
				// safe only if both parts are safe
				s1, s2 := result.String(), t2.String()
				if err := ctx.checkValueBytes(saturatingAdd(len(s1), len(s2)), expr.opToken); err != nil {
					return Value{}, err
				}
				s := s1 + s2
				return Value{val: reflect.ValueOf(s), safe: result.isMarkedSafe() && t2.isMarkedSafe()}, nil
			}
			if result.IsFloat() || t2.IsFloat() {
				// Result will be a float
				return Value{val: reflect.ValueOf(result.Float() + t2.Float())}, nil
			}
			// Result will be an integer
			return integerOp('+', &result, &t2), nil
		case opAddMinus:
			if result.IsFloat() || t2.IsFloat() {
				// Result will be a float
				return Value{val: reflect.ValueOf(result.Float() - t2.Float())}, nil
			}
			// Result will be an integer
			return integerOp('-', &result, &t2), nil
		default:
			return Value{}, ctx.Error("Unimplemented", expr.GetPositionToken())
		}
	}

	return result, nil
}

// integerOp returns a op b for integers; only operands beyond the range of int
// are calculated exactly, others wrap around like in Go.
func integerOp(op byte, a, b *Value) Value {
	exact := false
	operand := func(v *Value) *big.Int {
		if rv := v.getResolvedValue(); isUnsignedKind(rv.Kind()) && rv.Uint() > math.MaxInt {
			exact = true
			return new(big.Int).SetUint64(rv.Uint())
		}
		return nil
	}
	x, y := operand(a), operand(b)
	if !exact {
		i, j := a.Integer(), b.Integer()
		switch op {
		case '+':
			i += j
		case '-':
			i -= j
		case '*':
			i *= j
		case '/':
			i /= j
		default:
			i %= j
		}
		return *asIntValue(i)
	}
	if x == nil {
		x = big.NewInt(int64(a.Integer()))
	}
	if y == nil {
		y = big.NewInt(int64(b.Integer()))
	}
	switch op {
	case '+':
		x.Add(x, y)
	case '-':
		x.Sub(x, y)
	case '*':
		x.Mul(x, y)
	case '/':
		x.Quo(x, y)
	default:
		x.Rem(x, y)
	}
	switch {
	case x.IsInt64() && int64(int(x.Int64())) == x.Int64():
		return *asIntValue(int(x.Int64()))
	case x.IsUint64():
		return Value{val: reflect.ValueOf(x.Uint64())}
	default:
		f, _ := new(big.Float).SetInt(x).Float64()
		return Value{val: reflect.ValueOf(f)}
	}
}

func (expr *term) Evaluate(ctx *ExecutionContext) (*Value, error) {
	v, err := expr.evaluateVal(ctx)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (expr *term) evaluateVal(ctx *ExecutionContext) (Value, error) {
	f1, err := evalValue(expr.factor1, ctx)
	if err != nil {
		return Value{}, err
	}
	if expr.factor2 != nil {
		if err := ctx.countSteps(1); err != nil {
			return Value{}, err
		}
		f2, err := evalValue(expr.factor2, ctx)
		if err != nil {
			return Value{}, err
		}
		switch expr.op {
		case opMulStar:
			if f1.IsFloat() || f2.IsFloat() {
				// Result will be float
				return Value{val: reflect.ValueOf(f1.Float() * f2.Float())}, nil
			}
			// Result will be int
			return integerOp('*', &f1, &f2), nil
		case opMulDiv:
			if f1.IsFloat() || f2.IsFloat() {
				// Result will be float
				divisor := f2.Float()
				if divisor == 0 {
					return Value{}, ctx.Error("float divide by zero", expr.factor2.GetPositionToken())
				}
				return Value{val: reflect.ValueOf(f1.Float() / divisor)}, nil
			}
			// Result will be int
			if f2.Integer() == 0 {
				return Value{}, ctx.Error("integer divide by zero", expr.factor2.GetPositionToken())
			}
			return integerOp('/', &f1, &f2), nil
		case opMulMod:
			if f1.IsFloat() || f2.IsFloat() {
				divisor := f2.Float()
				if divisor == 0 {
					return Value{}, ctx.Error("float divide by zero", expr.factor2.GetPositionToken())
				}
				return Value{val: reflect.ValueOf(math.Mod(f1.Float(), divisor))}, nil
			}
			// Result will be int
			if f2.Integer() == 0 {
				return Value{}, ctx.Error("integer divide by zero", expr.factor2.GetPositionToken())
			}
			return integerOp('%', &f1, &f2), nil
		default:
			return Value{}, ctx.Error("unimplemented", expr.opToken)
		}
	}
	return f1, nil
}

func (expr *power) Evaluate(ctx *ExecutionContext) (*Value, error) {
	v, err := expr.evaluateVal(ctx)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

func (expr *power) evaluateVal(ctx *ExecutionContext) (Value, error) {
	p1, err := evalValue(expr.power1, ctx)
	if err != nil {
		return Value{}, err
	}
	if expr.power2 != nil {
		if err := ctx.countSteps(1); err != nil {
			return Value{}, err
		}
		p2, err := evalValue(expr.power2, ctx)
		if err != nil {
			return Value{}, err
		}
		return Value{val: reflect.ValueOf(math.Pow(p1.Float(), p2.Float()))}, nil
	}
	return p1, nil
}

// parseFactor parses a parenthesized expression or a variable or literal, each with optional filters.
func (p *Parser) parseFactor() (IEvaluator, error) {
	if start := p.Match(TokenSymbol, "("); start != nil {
		expr, err := p.ParseExpression()
		if err != nil {
			return nil, err
		}
		if p.Match(TokenSymbol, ")") == nil {
			return nil, p.Error("Closing bracket expected after expression", nil)
		}
		return p.parseFilterChain(start, expr)
	}

	return p.parseVariableOrLiteralWithFilter()
}

// peekNumberFollowedByPower reports whether the current token is a numeric
// literal (int or float) immediately followed by the '^' power operator.
func (p *Parser) peekNumberFollowedByPower() bool {
	if p.PeekTypeN(0, TokenNumber) == nil {
		return false
	}
	offset := 1
	if p.PeekN(1, TokenSymbol, ".") != nil && p.PeekTypeN(2, TokenNumber) != nil {
		offset = 3
	}
	return p.PeekN(offset, TokenSymbol, "^") != nil
}

// parseUnary parses unary '+' / '-' expressions. A signed number literal not
// directly serving as the base of '^' is folded into the literal so filters
// such as -5|add:10 and +1.5|floatformat:1 receive the signed number, while
// -2 ^ 2 parses as -(2 ^ 2).
func (p *Parser) parseUnary() (IEvaluator, error) {
	defer p.restoreNesting(p.depth)

	if sign := p.MatchOne(TokenSymbol, "+", "-"); sign != nil {
		if err := p.enterNesting(); err != nil {
			return nil, err
		}
		if p.PeekTypeN(0, TokenNumber) != nil && !p.peekNumberFollowedByPower() {
			numTok := p.Current()
			p.Consume()
			signFactor := 1
			if sign.Val == "-" {
				signFactor = -1
			}
			lit, err := p.parseNumberLiteral(signFactor, numTok, sign)
			if err != nil {
				return nil, err
			}
			base, err := p.parseFilterChain(sign, lit)
			if err != nil {
				return nil, err
			}
			if p.Match(TokenSymbol, "^") == nil {
				return base, nil
			}
			exp, err := p.parseUnary()
			if err != nil {
				return nil, err
			}
			return &power{power1: base, power2: exp}, nil
		}
		operand, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &unaryExpression{
			opToken: sign,
			negate:  sign.Val == "-",
			expr:    operand,
		}, nil
	}

	return p.parsePower()
}

func (p *Parser) parsePower() (IEvaluator, error) {
	defer p.restoreNesting(p.depth)

	power1, err := p.parseFactor()
	if err != nil {
		return nil, err
	}

	if p.Match(TokenSymbol, "^") == nil {
		return power1, nil
	}

	if err := p.enterNesting(); err != nil {
		return nil, err
	}
	power2, err := p.parseUnary()
	if err != nil {
		return nil, err
	}

	return &power{
		power1: power1,
		power2: power2,
	}, nil
}

func (p *Parser) parseTerm() (IEvaluator, error) {
	defer p.restoreNesting(p.depth)

	cur, err := p.parseUnary()
	if err != nil {
		return nil, err
	}

	for p.PeekOne(TokenSymbol, "*", "/", "%") != nil {
		if err := p.enterNesting(); err != nil {
			return nil, err
		}

		op := p.Current()
		p.Consume()

		factor2, err := p.parseUnary()
		if err != nil {
			return nil, err
		}

		var mop mulOp
		switch op.Val {
		case "*":
			mop = opMulStar
		case "/":
			mop = opMulDiv
		case "%":
			mop = opMulMod
		default:
		}
		cur = &term{
			factor1: cur,
			factor2: factor2,
			opToken: op,
			op:      mop,
		}
	}

	return cur, nil
}

func (p *Parser) parseSimpleExpression() (IEvaluator, error) {
	defer p.restoreNesting(p.depth)

	cur, err := p.parseTerm()
	if err != nil {
		return nil, err
	}

	for p.PeekOne(TokenSymbol, "+", "-") != nil {
		if err := p.enterNesting(); err != nil {
			return nil, err
		}

		op := p.Current()
		p.Consume()

		term2, err := p.parseTerm()
		if err != nil {
			return nil, err
		}

		var aop addOp
		switch op.Val {
		case "+":
			aop = opAddPlus
		case "-":
			aop = opAddMinus
		default:
		}
		cur = &simpleExpression{
			term1:   cur,
			term2:   term2,
			opToken: op,
			op:      aop,
		}
	}

	return cur, nil
}

// matchRelationalOp consumes the next relational operator (==, !=, <>, <, <=,
// >, >=, in, or not in) and returns its relOp and token, or opRelNone if none.
func (p *Parser) matchRelationalOp() (relOp, *Token) {
	if t := p.MatchOne(TokenSymbol, "==", "<=", ">=", "!=", "<>", ">", "<"); t != nil {
		switch t.Val {
		case "==":
			return opRelEq, t
		case "<=":
			return opRelLe, t
		case ">=":
			return opRelGe, t
		case "!=", "<>":
			return opRelNe, t
		case ">":
			return opRelGt, t
		case "<":
			return opRelLt, t
		}
	}
	if t := p.MatchOne(TokenKeyword, "in"); t != nil {
		return opRelIn, t
	}
	if p.Peek(TokenKeyword, "not") != nil && p.PeekN(1, TokenKeyword, "in") != nil {
		t := p.Current()
		p.ConsumeN(2)
		return opRelNotIn, t
	}
	return opRelNone, nil
}

func (p *Parser) parseRelationalExpression() (IEvaluator, error) {
	defer p.restoreNesting(p.depth)
	expr1, err := p.parseSimpleExpression()
	if err != nil {
		return nil, err
	}

	var links []relLink
	for {
		rop, opTok := p.matchRelationalOp()
		if rop == opRelNone {
			break
		}
		if err := p.enterNesting(); err != nil {
			return nil, err
		}
		rhs, err := p.parseSimpleExpression()
		if err != nil {
			return nil, err
		}
		links = append(links, relLink{
			op:      rop,
			opToken: opTok,
			rhs:     rhs,
		})
	}
	if len(links) == 0 {
		return expr1, nil
	}
	return &relationalExpression{
		expr1: expr1,
		links: links,
	}, nil
}

func (p *Parser) parseNotExpression() (IEvaluator, error) {
	if p.Match(TokenSymbol, "!") == nil && p.Match(TokenKeyword, "not") == nil {
		return p.parseRelationalExpression()
	}

	defer p.restoreNesting(p.depth)
	if err := p.enterNesting(); err != nil {
		return nil, err
	}

	var expr notExpression
	// Support chained not: "not not x"
	innerExpr, err := p.parseNotExpression()
	if err != nil {
		return nil, err
	}
	expr.expr = innerExpr

	return &expr, nil
}

// parseAndExpression handles "and" / "&&" (higher precedence than or).
func (p *Parser) parseAndExpression() (IEvaluator, error) {
	defer p.restoreNesting(p.depth)
	cur, err := p.parseNotExpression()
	if err != nil {
		return nil, err
	}

	for p.PeekOne(TokenSymbol, "&&") != nil || p.PeekOne(TokenKeyword, "and") != nil {
		if err := p.enterNesting(); err != nil {
			return nil, err
		}

		op := p.Current()
		p.Consume()

		expr2, err := p.parseNotExpression()
		if err != nil {
			return nil, err
		}
		cur = &Expression{
			expr1:   cur,
			expr2:   expr2,
			opToken: op,
			op:      opLogicAnd,
		}
	}

	return cur, nil
}

// ParseExpression handles "or" / "||" (lowest precedence among logical operators).
// Precedence: or < and < not < relational < additive < multiplicative < power < factor
func (p *Parser) ParseExpression() (IEvaluator, error) {
	defer p.restoreNesting(p.depth)
	if err := p.enterNesting(); err != nil {
		return nil, err
	}
	cur, err := p.parseAndExpression()
	if err != nil {
		return nil, err
	}

	for p.PeekOne(TokenSymbol, "||") != nil || p.PeekOne(TokenKeyword, "or") != nil {
		if err := p.enterNesting(); err != nil {
			return nil, err
		}

		op := p.Current()
		p.Consume()

		expr2, err := p.parseAndExpression()
		if err != nil {
			return nil, err
		}
		cur = &Expression{
			expr1:   cur,
			expr2:   expr2,
			opToken: op,
			op:      opLogicOr,
		}
	}

	return cur, nil
}
