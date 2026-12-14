package pongo2

import (
	"fmt"
	"math"
	"reflect"
	"strings"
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

type relationalExpression struct {
	// TODO: Add location token?
	expr1   IEvaluator
	expr2   IEvaluator
	opToken *Token
	op      relOp
}

type notExpression struct {
	expr IEvaluator
}

type simpleExpression struct {
	negativeSign bool
	term1        IEvaluator
	term2        IEvaluator
	opToken      *Token
	op           addOp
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
	return expr.expr1.FilterApplied(name) && (expr.expr2 == nil ||
		(expr.expr2 != nil && expr.expr2.FilterApplied(name)))
}

func (expr *notExpression) FilterApplied(name string) bool {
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
	v1, err := evalValue(expr.expr1, ctx)
	if err != nil {
		return Value{}, err
	}
	if expr.expr2 != nil {
		v2, err := evalValue(expr.expr2, ctx)
		if err != nil {
			return Value{}, err
		}
		if expr.op.isOrdering() {
			if res, ok := orderStrings(expr.op, &v1, &v2); ok {
				return *asBoolValue(res), nil
			}
		}
		switch expr.op {
		case opRelLe:
			if v1.IsFloat() || v2.IsFloat() {
				return *asBoolValue(v1.Float() <= v2.Float()), nil
			}
			if v1.IsTime() && v2.IsTime() {
				tm1, tm2 := v1.Time(), v2.Time()
				return *asBoolValue(tm1.Before(tm2) || tm1.Equal(tm2)), nil
			}
			return *asBoolValue(v1.Integer() <= v2.Integer()), nil
		case opRelGe:
			if v1.IsFloat() || v2.IsFloat() {
				return *asBoolValue(v1.Float() >= v2.Float()), nil
			}
			if v1.IsTime() && v2.IsTime() {
				tm1, tm2 := v1.Time(), v2.Time()
				return *asBoolValue(tm1.After(tm2) || tm1.Equal(tm2)), nil
			}
			return *asBoolValue(v1.Integer() >= v2.Integer()), nil
		case opRelEq:
			return *asBoolValue(v1.EqualValueTo(&v2)), nil
		case opRelGt:
			if v1.IsFloat() || v2.IsFloat() {
				return *asBoolValue(v1.Float() > v2.Float()), nil
			}
			if v1.IsTime() && v2.IsTime() {
				return *asBoolValue(v1.Time().After(v2.Time())), nil
			}
			return *asBoolValue(v1.Integer() > v2.Integer()), nil
		case opRelLt:
			if v1.IsFloat() || v2.IsFloat() {
				return *asBoolValue(v1.Float() < v2.Float()), nil
			}
			if v1.IsTime() && v2.IsTime() {
				return *asBoolValue(v1.Time().Before(v2.Time())), nil
			}
			return *asBoolValue(v1.Integer() < v2.Integer()), nil
		case opRelNe:
			return *asBoolValue(!v1.EqualValueTo(&v2)), nil
		case opRelIn:
			return *asBoolValue(v2.Contains(&v1)), nil
		default:
			return Value{}, ctx.Error(fmt.Sprintf("unimplemented: %s", expr.opToken.Val), expr.opToken)
		}
	}
	return v1, nil
}

// isOrdering reports whether op is one of <, <=, > and >=.
func (op relOp) isOrdering() bool {
	return op == opRelLe || op == opRelGe || op == opRelGt || op == opRelLt
}

// orderStrings evaluates the ordering operator op if v1 or v2 is a string (ok is
// true then): like Django, strings compare lexically and never order against a
// non-string.
func orderStrings(op relOp, v1, v2 *Value) (result, ok bool) {
	s1, s2 := v1.IsString(), v2.IsString()
	if !s1 && !s2 {
		return false, false
	}
	if !s1 || !s2 {
		return false, true
	}
	c := strings.Compare(v1.String(), v2.String())
	switch op {
	case opRelLe:
		return c <= 0, true
	case opRelGe:
		return c >= 0, true
	case opRelGt:
		return c > 0, true
	default: // opRelLt
		return c < 0, true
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

	if expr.negativeSign {
		if result.IsNumber() {
			switch {
			case result.IsFloat():
				result = Value{val: reflect.ValueOf(-1 * result.Float())}
			case result.IsInteger():
				result = *asIntValue(-1 * result.Integer())
			default:
				return Value{}, ctx.Error("Operation between a number and a non-(float/integer) is not possible", nil)
			}
		} else {
			return Value{}, ctx.Error("Negative sign on a non-number expression", expr.GetPositionToken())
		}
	}

	if expr.term2 != nil {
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
				if err := ctx.checkValueBytes(len(s1)+len(s2), expr.opToken); err != nil {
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
			return *asIntValue(result.Integer() + t2.Integer()), nil
		case opAddMinus:
			if result.IsFloat() || t2.IsFloat() {
				// Result will be a float
				return Value{val: reflect.ValueOf(result.Float() - t2.Float())}, nil
			}
			// Result will be an integer
			return *asIntValue(result.Integer() - t2.Integer()), nil
		default:
			return Value{}, ctx.Error("Unimplemented", expr.GetPositionToken())
		}
	}

	return result, nil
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
			return *asIntValue(f1.Integer() * f2.Integer()), nil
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
			divisor := f2.Integer()
			if divisor == 0 {
				return Value{}, ctx.Error("integer divide by zero", expr.factor2.GetPositionToken())
			}
			return *asIntValue(f1.Integer() / divisor), nil
		case opMulMod:
			// Result will be int
			divisor := f2.Integer()
			if divisor == 0 {
				return Value{}, ctx.Error("integer divide by zero", expr.factor2.GetPositionToken())
			}
			return *asIntValue(f1.Integer() % divisor), nil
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
	power2, err := p.parsePower()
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

	cur, err := p.parsePower()
	if err != nil {
		return nil, err
	}

	for p.PeekOne(TokenSymbol, "*", "/", "%") != nil {
		if err := p.enterNesting(); err != nil {
			return nil, err
		}

		op := p.Current()
		p.Consume()

		factor2, err := p.parsePower()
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

	var negativeSign bool
	if sign := p.MatchOne(TokenSymbol, "+", "-"); sign != nil {
		if sign.Val == "-" {
			negativeSign = true
		}
	}

	term1, err := p.parseTerm()
	if err != nil {
		return nil, err
	}

	cur := term1
	var firstSE *simpleExpression
	if negativeSign {
		firstSE = &simpleExpression{
			negativeSign: true,
			term1:        term1,
		}
		cur = firstSE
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
		if firstSE != nil && firstSE.opToken == nil {
			firstSE.term2 = term2
			firstSE.opToken = op
			firstSE.op = aop
		} else {
			cur = &simpleExpression{
				term1:   cur,
				term2:   term2,
				opToken: op,
				op:      aop,
			}
		}
	}

	return cur, nil
}

func (p *Parser) parseRelationalExpression() (IEvaluator, error) {
	defer p.restoreNesting(p.depth)
	expr1, err := p.parseSimpleExpression()
	if err != nil {
		return nil, err
	}

	if t := p.MatchOne(TokenSymbol, "==", "<=", ">=", "!=", "<>", ">", "<"); t != nil {
		if err := p.enterNesting(); err != nil {
			return nil, err
		}
		expr2, err := p.parseRelationalExpression()
		if err != nil {
			return nil, err
		}
		var rop relOp
		switch t.Val {
		case "==":
			rop = opRelEq
		case "<=":
			rop = opRelLe
		case ">=":
			rop = opRelGe
		case "!=", "<>":
			rop = opRelNe
		case ">":
			rop = opRelGt
		case "<":
			rop = opRelLt
		default:
		}
		return &relationalExpression{
			expr1:   expr1,
			expr2:   expr2,
			opToken: t,
			op:      rop,
		}, nil
	}
	if t := p.MatchOne(TokenKeyword, "in"); t != nil {
		expr2, err := p.parseSimpleExpression()
		if err != nil {
			return nil, err
		}
		return &relationalExpression{
			expr1:   expr1,
			expr2:   expr2,
			opToken: t,
			op:      opRelIn,
		}, nil
	}

	return expr1, nil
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
