package fix

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

const categoryExpr = "expr"

var stringReturningFilters = map[string]bool{
	"floatformat":  true,
	"stringformat": true,
	"slice":        true,
	"slugify":      true,
	"cut":          true,
	"lower":        true,
	"upper":        true,
	"title":        true,
	"date":         true,
	"time":         true,
}

func exprRules() []Rule {
	return []Rule{
		{
			ID:       "rhs-not-parens",
			Category: categoryExpr,
			Severity: SeverityAuto,
			Summary:  "Parenthesize 'not'/'!' on the right-hand side of relational or arithmetic operators",
			Check:    checkRHSNotParens,
		},
		{
			ID:       "and-or-precedence",
			Category: categoryExpr,
			Severity: SeverityPrompt,
			Summary:  "Disambiguate mixed 'and'/'or' chains where v8 binds 'and' tighter than 'or'",
			Check:    checkAndOrPrecedence,
		},
		{
			ID:       "not-precedence",
			Category: categoryExpr,
			Severity: SeverityPrompt,
			Summary:  "Disambiguate unparenthesized 'not'/'!' before relational or additive operators",
			Check:    checkNotPrecedence,
		},
		{
			ID:       "chained-comparison",
			Category: categoryExpr,
			Severity: SeverityPrompt,
			Summary:  "Disambiguate chained comparisons (a < b < c) that changed from right-associative to Python chaining",
			Check:    checkChainedComparison,
		},
		{
			ID:       "and-or-return-value",
			Category: categoryExpr,
			Severity: SeverityPrompt,
			Summary:  "Preserve boolean output where 'and'/'or' in value positions now return an operand value",
			Check:    checkAndOrReturnValue,
		},
		{
			ID:       "unary-minus-filter",
			Category: categoryExpr,
			Severity: SeverityPrompt,
			Summary:  "Disambiguate negative numeric literals with filters (-5|add:10) where v8 folds '-' before filtering",
			Check:    checkUnaryMinusFilter,
		},
		{
			ID:       "unary-plus",
			Category: categoryExpr,
			Severity: SeverityAuto,
			Summary:  "Remove invalid unary '+' on non-numeric literals and +num|filter, and warn on +var",
			Check:    checkUnaryPlus,
		},
		{
			ID:       "ordered-string-comparison",
			Category: categoryExpr,
			Severity: SeverityPrompt,
			Summary:  "Handle <, <=, >, >= comparisons involving strings or dynamic values whose ordering changed in v8",
			Check:    checkOrderedStringComparison,
		},
		{
			ID:       "div-mod-zero-float",
			Category: categoryExpr,
			Severity: SeverityPrompt,
			Summary:  "Warn on literal division/modulo by zero and disambiguate float modulo (%) semantics",
			Check:    checkDivModZeroFloat,
		},
		{
			ID:       "float-int-equality",
			Category: categoryExpr,
			Severity: SeverityWarn,
			Summary:  "Warn on comparing floats with ==, != or 'in' where v8 no longer distinguishes 1.0 from 1",
			Check:    checkFloatIntEquality,
		},
		{
			ID:       "unary-minus-product",
			Category: categoryExpr,
			Severity: SeverityWarn,
			Summary:  "Warn on -a * b where v8 fails if 'a' isn't a number because it negates 'a' instead of the product",
			Check:    checkUnaryMinusProduct,
		},
		{
			ID:       "range-var-shadow",
			Category: categoryExpr,
			Severity: SeverityWarn,
			Summary:  "Warn on unbound 'range' variable shadowed by v8's built-in range() function",
			Check:    checkRangeVarShadow,
		},
		{
			ID:       "string-index-ascii",
			Category: categoryExpr,
			Severity: SeverityWarn,
			Summary:  "Warn on indexed accesses compared to integer literals where v8 returns a 1-rune string instead of a byte",
			Check:    checkStringIndexASCII,
		},
		{
			ID:       "pongo2-meta-update",
			Category: categoryExpr,
			Severity: SeverityWarn,
			Summary:  "Warn on pongo2.Update(...) calls blocked in post-v8.0.1 releases",
			Check:    checkPongo2MetaUpdate,
		},
	}
}

func checkRHSNotParens(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil, func(_ syntax.WalkContext, expr *syntax.Expr) {
		if expr.Kind != syntax.ExprNot || !expr.InRHS {
			return
		}
		findings = append(findings, Finding{
			RuleID:   "rhs-not-parens",
			Category: categoryExpr,
			Severity: SeverityAuto,
			Span:     expr.Span,
			Summary:  "Unparenthesized 'not'/'!' on the right-hand side of an operator is a parse error in v8.",
			LongHelp: "In v6, 'not' and '!' were allowed directly on the RHS of relational and arithmetic operators (such as a == not b). In v8, the operand must be parenthesized: a == (not b).",
			AutoEdits: []Edit{
				{
					Span:    syntax.Span{Start: expr.Span.Start, End: expr.Span.Start},
					NewText: "(",
					Scope:   expr.Span,
					Side:    SideOpen,
					Layer:   LayerExpr,
				},
				{
					Span:    syntax.Span{Start: expr.Span.End, End: expr.Span.End},
					NewText: ")",
					Scope:   expr.Span,
					Side:    SideClose,
					Layer:   LayerExpr,
				},
			},
		})
	})
	return findings
}

func checkAndOrPrecedence(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil, func(wctx syntax.WalkContext, expr *syntax.Expr) {
		if expr.Kind != syntax.ExprLogicChain || !hasAndLeftOfOr(expr.Ops) {
			return
		}

		compatEdits := buildAndOrCompatEdits(expr)
		v8Edits := buildAndOrV8Edits(wctx, expr)

		findings = append(findings, Finding{
			RuleID:   "and-or-precedence",
			Category: categoryExpr,
			Severity: SeverityPrompt,
			Span:     expr.Span,
			Summary:  "In v6, 'and' and 'or' had equal right-associative precedence; in v8, 'and' binds tighter than 'or'.",
			LongHelp: "In v6, 'a and b or c' evaluated as 'a and (b or c)'. In v8 (matching Python/Django), it evaluates as '(a and b) or c'. Parenthesize explicitly to preserve v6 grouping or make v8 grouping clear.",
			Choices: []Choice{
				{
					Key:         ChoiceCompat,
					Label:       "Preserve v6 right-associative grouping (e.g. a and (b or c))",
					Description: "Inserts minimal parentheses so v8 evaluates identically to v6.",
					Edits:       compatEdits,
				},
				{
					Key:         ChoiceV8,
					Label:       "Adopt v8/Django precedence explicitly (e.g. (a and b) or c)",
					Description: "Parenthesizes each 'and' run explicitly to match standard boolean precedence.",
					Edits:       v8Edits,
				},
			},
		})
	})
	return findings
}

func isAndOp(tok syntax.Token) bool {
	return tok.Val == "and" || tok.Val == "&&"
}

func isOrOp(tok syntax.Token) bool {
	return tok.Val == "or" || tok.Val == "||"
}

func hasAndLeftOfOr(ops []syntax.Token) bool {
	seenAnd := false
	for _, op := range ops {
		if isAndOp(op) {
			seenAnd = true
		} else if isOrOp(op) && seenAnd {
			return true
		}
	}
	return false
}

// buildAndOrCompatEdits computes the minimal right-to-left parentheses needed
// to preserve v6's equal-precedence right-associative grouping in v8.
func buildAndOrCompatEdits(chain *syntax.Expr) []Edit {
	var edits []Edit
	chainEnd := chain.Span.End
	hasOrToRight := false

	for i := len(chain.Ops) - 1; i >= 0; i-- {
		if isOrOp(chain.Ops[i]) {
			hasOrToRight = true
			continue
		}
		if hasOrToRight {
			scope := syntax.Span{Start: chain.Terms[i+1].Span.Start, End: chainEnd}
			edits = append(edits,
				Edit{
					Span:    syntax.Span{Start: scope.Start, End: scope.Start},
					NewText: "(",
					Scope:   scope,
					Side:    SideOpen,
					Layer:   LayerExpr,
				},
				Edit{
					Span:    syntax.Span{Start: scope.End, End: scope.End},
					NewText: ")",
					Scope:   scope,
					Side:    SideClose,
					Layer:   LayerExpr,
				},
			)
			hasOrToRight = false
		}
	}
	return edits
}

// buildAndOrV8Edits parenthesizes each maximal run of consecutive 'and'/'&&'
// operations in chain so the resulting v8 precedence is explicit and idempotent.
func buildAndOrV8Edits(wctx syntax.WalkContext, chain *syntax.Expr) []Edit {
	var edits []Edit
	i := 0
	for i < len(chain.Ops) {
		if !isAndOp(chain.Ops[i]) {
			i++
			continue
		}
		startTerm := i
		for i < len(chain.Ops) && isAndOp(chain.Ops[i]) {
			i++
		}
		endTerm := i
		scope := syntax.Span{
			Start: chain.Terms[startTerm].Span.Start,
			End:   chain.Terms[endTerm].Span.End,
		}
		if startTerm == 0 {
			edits = append(edits, guardPrevTagArgEditsFromCtx(wctx, scope.Start)...)
		}
		edits = append(edits,
			Edit{
				Span:    syntax.Span{Start: scope.Start, End: scope.Start},
				NewText: "(",
				Scope:   scope,
				Side:    SideOpen,
				Layer:   LayerExpr,
			},
			Edit{
				Span:    syntax.Span{Start: scope.End, End: scope.End},
				NewText: ")",
				Scope:   scope,
				Side:    SideClose,
				Layer:   LayerExpr,
			},
		)
	}
	return edits
}

func checkNotPrecedence(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil, func(wctx syntax.WalkContext, expr *syntax.Expr) {
		if expr.Kind != syntax.ExprNot || expr.InRHS || expr.Inner == nil {
			return
		}
		if !isLoweredNotTarget(expr.Inner) {
			return
		}

		first := leftmostNotOperand(expr.Inner)
		compatScope := syntax.Span{Start: expr.Span.Start, End: first.Span.End}
		compatEdits := make([]Edit, 0, 4)
		compatEdits = append(compatEdits, guardPrevTagArgEditsFromCtx(wctx, compatScope.Start)...)
		compatEdits = append(compatEdits,
			Edit{
				Span:      syntax.Span{Start: compatScope.Start, End: compatScope.Start},
				NewText:   "(",
				Scope:     compatScope,
				Side:      SideOpen,
				Layer:     LayerExpr,
				GuardSpan: first.Span,
			},
			Edit{
				Span:      syntax.Span{Start: compatScope.End, End: compatScope.End},
				NewText:   ")",
				Scope:     compatScope,
				Side:      SideClose,
				Layer:     LayerExpr,
				GuardSpan: first.Span,
			},
		)

		v8Label, v8Edits := buildNotV8Choice(expr)

		findings = append(findings, Finding{
			RuleID:   "not-precedence",
			Category: categoryExpr,
			Severity: SeverityPrompt,
			Span:     expr.Span,
			Summary:  "In v6, 'not'/'!' bound tighter than relational and '+'/'-' operators; in v8, it wraps the full comparison or sum.",
			LongHelp: "In v6, 'not x in y', 'not a == b', and 'not a + b' evaluated as '(not x) in y', '(not a) == b', and '(not a) + b'. In v8, they evaluate as 'not (x in y)', 'not (a == b)', and 'not (a + b)'.",
			Choices: []Choice{
				{
					Key:         ChoiceCompat,
					Label:       "Preserve v6 precedence (e.g. (not x) in y / (not a) == b)",
					Description: "Parenthesizes 'not' with its first operand to keep exact v6 behavior.",
					Edits:       compatEdits,
				},
				{
					Key:         ChoiceV8,
					Label:       v8Label,
					Description: "Makes v8/Django negation semantics explicit.",
					Edits:       v8Edits,
				},
			},
		})
	})
	return findings
}

func isLoweredNotTarget(inner *syntax.Expr) bool {
	if inner.Kind == syntax.ExprRelChain {
		return true
	}
	return inner.Kind == syntax.ExprBinary && (inner.OpTok.Val == "+" || inner.OpTok.Val == "-")
}

func leftmostNotOperand(e *syntax.Expr) *syntax.Expr {
	cur := e
	for cur != nil {
		if cur.Kind == syntax.ExprRelChain && cur.Left != nil {
			cur = cur.Left
			continue
		}
		if cur.Kind == syntax.ExprBinary && (cur.OpTok.Val == "+" || cur.OpTok.Val == "-") && cur.Left != nil {
			cur = cur.Left
			continue
		}
		break
	}
	return cur
}

func buildNotV8Choice(expr *syntax.Expr) (string, []Edit) {
	inner := expr.Inner
	if expr.OpTok.Val == "not" &&
		inner.Kind == syntax.ExprRelChain &&
		len(inner.Links) == 1 &&
		inner.Links[0].NotTok == nil &&
		inner.Links[0].OpTok.Val == "in" {
		inTok := inner.Links[0].OpTok
		return "Rewrite using v8 'not in' operator (e.g. x not in y)", []Edit{
			{
				Span:    syntax.Span{Start: expr.OpTok.Span.Start, End: inner.Span.Start},
				NewText: "",
				Scope:   expr.Span,
				Side:    SideReplace,
				Layer:   LayerExpr,
			},
			{
				Span:    syntax.Span{Start: inTok.Span.Start, End: inTok.Span.Start},
				NewText: "not ",
				Scope:   inner.Span,
				Side:    SideOpen,
				Layer:   LayerExpr,
			},
		}
	}

	return "Adopt v8/Django precedence explicitly (e.g. not (a == b))", []Edit{
		{
			Span:    syntax.Span{Start: inner.Span.Start, End: inner.Span.Start},
			NewText: "(",
			Scope:   inner.Span,
			Side:    SideOpen,
			Layer:   LayerExpr,
		},
		{
			Span:    syntax.Span{Start: inner.Span.End, End: inner.Span.End},
			NewText: ")",
			Scope:   inner.Span,
			Side:    SideClose,
			Layer:   LayerExpr,
		},
	}
}

func checkChainedComparison(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil, func(_ syntax.WalkContext, expr *syntax.Expr) {
		if expr.Kind != syntax.ExprRelChain || len(expr.Links) < 2 {
			return
		}

		compatEdits := make([]Edit, 0, (len(expr.Links)-1)*2)
		for k := range len(expr.Links) - 1 {
			sub := syntax.Span{
				Start: expr.Links[k].Right.Span.Start,
				End:   expr.Span.End,
			}
			closing := ")"
			if isOrderedOp(expr.Links[k].OpTok.Val) {
				closing = ")|integer" // v6 compared booleans as 0, v8 never does.
			}
			compatEdits = append(compatEdits,
				Edit{
					Span:      syntax.Span{Start: sub.Start, End: sub.Start},
					NewText:   "(",
					Scope:     sub,
					Side:      SideOpen,
					Layer:     LayerExpr,
					GuardSpan: expr.Span,
				},
				Edit{
					Span:      syntax.Span{Start: sub.End, End: sub.End},
					NewText:   closing,
					Scope:     sub,
					Side:      SideClose,
					Layer:     LayerExpr,
					GuardSpan: expr.Span,
				},
			)
		}

		findings = append(findings, Finding{
			RuleID:   "chained-comparison",
			Category: categoryExpr,
			Severity: SeverityPrompt,
			Span:     expr.Span,
			Summary:  "Chained comparisons changed from right-associative (a op (b op c)) in v6 to Python-style chaining in v8.",
			LongHelp: "In v6, 'a < b < c' and 'a == b in c' parsed right-associatively as 'a < (b < c)' and 'a == (b in c)'. In v8, they evaluate as '(a < b) and (b < c)' and '(a == b) and (b in c)'. As v6 counted booleans as 0 in ordered comparisons, 'a < (b < c)' has to become 'a < (b < c)|integer'.",
			Choices: []Choice{
				{
					Key:         ChoiceCompat,
					Label:       "Preserve v6 right-associative grouping (e.g. a op1 (b op2 c))",
					Description: "Parenthesizes chained comparisons right-associatively to match v6.",
					Edits:       compatEdits,
				},
				{
					Key:         ChoiceV8,
					Label:       "Keep v8 Python-style chained comparison (leave unchanged)",
					Description: "Evaluates each adjacent pair with logical 'and'.",
				},
			},
		})
	})
	return findings
}

func checkAndOrReturnValue(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil, func(wctx syntax.WalkContext, expr *syntax.Expr) {
		if expr.Kind != syntax.ExprLogicChain {
			return
		}
		if wctx.InCondition {
			return
		}
		if hasEnclosingLogicChain(wctx.ParentExprs) {
			return
		}
		if isWrappedInBoolYesno(wctx.ParentExprs, expr) {
			return
		}
		if syntax.IsProvablyBool(expr) {
			return
		}

		compatLabel, compatEdits := buildLogicReturnCompatChoice(wctx, expr)
		findings = append(findings, Finding{
			RuleID:   "and-or-return-value",
			Category: categoryExpr,
			Severity: SeverityPrompt,
			Span:     expr.Span,
			Summary:  "In v8, 'and'/'or' return an operand value instead of a boolean 'True'/'False'.",
			LongHelp: "In v6, 'a or b' and 'a and b' always returned a Go bool (rendering 'True'/'False'). In v8, they short-circuit and return the winning operand value (matching Python/Django).",
			Choices: []Choice{
				{
					Key:         ChoiceCompat,
					Label:       compatLabel,
					Description: "Coerces the logical expression result back to v6 boolean output for all value types.",
					Edits:       compatEdits,
				},
				{
					Key:         ChoiceV8,
					Label:       "Adopt v8 operand-returning semantics (leave unchanged)",
					Description: "Returns the actual operand value instead of coercing to bool.",
				},
			},
		})
	})
	return findings
}

func hasEnclosingLogicChain(parents []*syntax.Expr) bool {
	for i := len(parents) - 1; i >= 0; i-- {
		switch parents[i].Kind {
		case syntax.ExprParen, syntax.ExprNot:
			continue
		case syntax.ExprLogicChain:
			return true
		case syntax.ExprRelChain, syntax.ExprBinary, syntax.ExprUnary, syntax.ExprFiltered,
			syntax.ExprVar, syntax.ExprString, syntax.ExprInt, syntax.ExprFloat,
			syntax.ExprBool, syntax.ExprList:
			return false
		default:
			return false
		}
	}
	return false
}

// isWrappedInBoolYesno reports whether expr is the direct base (modulo
// parentheses) of a 3-argument |yesno:"t,f,m" filter where the false and nil
// labels are identical (for example "True,False,False" or "1,,"), which
// observes only truthiness identically in v6 and v8 and keeps Compat rewrites
// idempotent without triggering yesno-two-args.
func isWrappedInBoolYesno(parents []*syntax.Expr, expr *syntax.Expr) bool {
	for i := len(parents) - 1; i >= 0; i-- {
		p := parents[i]
		if p.Kind == syntax.ExprParen {
			continue
		}
		if p.Kind != syntax.ExprFiltered || len(p.Filters) == 0 {
			return false
		}
		if syntax.UnwrapParens(p.Base) != expr {
			return false
		}
		first := p.Filters[0]
		if first.Name != "yesno" {
			return false
		}
		argStr, ok := syntax.IsStringLiteral(first.Arg)
		if !ok {
			return false
		}
		parts := strings.Split(argStr, ",")
		return len(parts) == 3 && parts[1] == parts[2]
	}
	return false
}

func isDirectVariableExpr(wctx syntax.WalkContext) bool {
	if !wctx.InVariable {
		return false
	}
	for _, p := range wctx.ParentExprs {
		if p.Kind != syntax.ExprParen {
			return false
		}
	}
	return true
}

func buildLogicReturnCompatChoice(wctx syntax.WalkContext, expr *syntax.Expr) (string, []Edit) {
	if isDirectVariableExpr(wctx) {
		if len(wctx.ParentExprs) > 0 {
			outerParen := wctx.ParentExprs[0]
			return `Preserve v6 boolean rendering via |yesno:"True,False,False"`, []Edit{{
				Span:      syntax.Span{Start: outerParen.Span.End, End: outerParen.Span.End},
				NewText:   `|yesno:"True,False,False"`,
				Scope:     outerParen.Span,
				Side:      SideClose,
				Layer:     LayerExpr,
				GuardSpan: outerParen.Span,
			}}
		}
		return `Preserve v6 boolean rendering via (expr)|yesno:"True,False,False"`, []Edit{
			{
				Span:      syntax.Span{Start: expr.Span.Start, End: expr.Span.Start},
				NewText:   "(",
				Scope:     expr.Span,
				Side:      SideOpen,
				Layer:     LayerExpr,
				GuardSpan: expr.Span,
			},
			{
				Span:      syntax.Span{Start: expr.Span.End, End: expr.Span.End},
				NewText:   `)|yesno:"True,False,False"`,
				Scope:     expr.Span,
				Side:      SideClose,
				Layer:     LayerExpr,
				GuardSpan: expr.Span,
			},
		}
	}

	if n := len(wctx.ParentExprs); n > 0 && wctx.ParentExprs[n-1].Kind == syntax.ExprParen {
		paren := wctx.ParentExprs[n-1]
		edits := make([]Edit, 0, 4)
		edits = append(edits, guardPrevTagArgEditsFromCtx(wctx, paren.Span.Start)...)
		edits = append(edits,
			Edit{
				Span:      syntax.Span{Start: paren.Span.Start, End: paren.Span.Start},
				NewText:   "(",
				Scope:     paren.Span,
				Side:      SideOpen,
				Layer:     LayerExpr,
				GuardSpan: paren.Span,
			},
			Edit{
				Span:      syntax.Span{Start: paren.Span.End, End: paren.Span.End},
				NewText:   `|yesno:"1,," == "1")`,
				Scope:     paren.Span,
				Side:      SideClose,
				Layer:     LayerExpr,
				GuardSpan: paren.Span,
			},
		)
		return `Preserve v6 bool value via ((expr)|yesno:"1,," == "1")`, edits
	}

	edits := make([]Edit, 0, 4)
	edits = append(edits, guardPrevTagArgEditsFromCtx(wctx, expr.Span.Start)...)
	edits = append(edits,
		Edit{
			Span:      syntax.Span{Start: expr.Span.Start, End: expr.Span.Start},
			NewText:   "((",
			Scope:     expr.Span,
			Side:      SideOpen,
			Layer:     LayerExpr,
			GuardSpan: expr.Span,
		},
		Edit{
			Span:      syntax.Span{Start: expr.Span.End, End: expr.Span.End},
			NewText:   `)|yesno:"1,," == "1")`,
			Scope:     expr.Span,
			Side:      SideClose,
			Layer:     LayerExpr,
			GuardSpan: expr.Span,
		},
	)
	return `Preserve v6 bool value via ((expr)|yesno:"1,," == "1")`, edits
}

func checkUnaryMinusFilter(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil, func(_ syntax.WalkContext, expr *syntax.Expr) {
		if expr.Kind != syntax.ExprFiltered || expr.Base == nil {
			return
		}
		if expr.Base.Kind != syntax.ExprInt && expr.Base.Kind != syntax.ExprFloat {
			return
		}
		if expr.Base.SignTok == nil || expr.Base.SignTok.Val != "-" {
			return
		}

		signSpan := expr.Base.SignTok.Span
		findings = append(findings, Finding{
			RuleID:   "unary-minus-filter",
			Category: categoryExpr,
			Severity: SeverityPrompt,
			Span:     expr.Span,
			Summary:  "In v6, unary '-' applied after filters (-(5|add:10)); in v8, '-' folds into the numeric literal first ((-5)|add:10).",
			LongHelp: "In v6, '-5|add:10' evaluated as '-(5|add:10)' (-15). In v8, unary '-' binds directly to the literal number before filtering, evaluating as '(-5)|add:10' (5).",
			Choices: []Choice{
				{
					Key:         ChoiceCompat,
					Label:       "Preserve v6 post-filter negation (e.g. -(5|add:10))",
					Description: "Wraps the filtered expression in parentheses so unary '-' negates the filter result.",
					Edits: []Edit{
						{
							Span:      signSpan,
							NewText:   "-(",
							Scope:     expr.Span,
							Side:      SideReplace,
							Layer:     LayerExpr,
							GuardSpan: expr.Span,
						},
						{
							Span:      syntax.Span{Start: expr.Span.End, End: expr.Span.End},
							NewText:   ")",
							Scope:     expr.Span,
							Side:      SideClose,
							Layer:     LayerExpr,
							GuardSpan: expr.Span,
						},
					},
				},
				{
					Key:         ChoiceV8,
					Label:       "Adopt v8 negative-literal folding (leave unchanged)",
					Description: "Applies the filter chain directly to the negative literal.",
				},
			},
		})
	})
	return findings
}

func checkUnaryPlus(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil, func(_ syntax.WalkContext, expr *syntax.Expr) {
		if expr.Kind == syntax.ExprFiltered && expr.Base != nil &&
			(expr.Base.Kind == syntax.ExprInt || expr.Base.Kind == syntax.ExprFloat) &&
			expr.Base.SignTok != nil && expr.Base.SignTok.Val == "+" {
			numStart := expr.Base.NumTok.Span.Start
			if expr.Base.Kind == syntax.ExprFloat {
				numStart = expr.Base.IntTok.Span.Start
			}
			findings = append(findings, Finding{
				RuleID:   "unary-plus",
				Category: categoryExpr,
				Severity: SeverityAuto,
				Span:     expr.Base.SignTok.Span,
				Summary:  "Leading '+' on a filtered numeric literal fails in pongo2 v8.0.1; remove '+'.",
				LongHelp: "In pongo2 v8.0.1, expressions such as '+1.5|floatformat:1' parse as unary '+' over the filter result and fail on non-numeric outputs. Dropping the redundant '+' works in both v8.0.1 and newer releases.",
				AutoEdits: []Edit{{
					Span:    syntax.Span{Start: expr.Base.SignTok.Span.Start, End: numStart},
					NewText: "",
					Scope:   expr.Span,
					Side:    SideReplace,
					Layer:   LayerExpr,
				}},
			})
			return
		}

		if expr.Kind != syntax.ExprUnary || expr.OpTok.Val != "+" || expr.Inner == nil {
			return
		}

		if expr.Inner.Kind == syntax.ExprString || expr.Inner.Kind == syntax.ExprBool {
			findings = append(findings, Finding{
				RuleID:   "unary-plus",
				Category: categoryExpr,
				Severity: SeverityAuto,
				Span:     expr.Span,
				Summary:  "Unary '+' on a non-numeric literal is a runtime error in v8; remove '+'.",
				LongHelp: "In v6, unary '+' was ignored on all values. In v8, unary '+' returns an execution error on non-numbers such as strings and booleans.",
				AutoEdits: []Edit{{
					Span:    syntax.Span{Start: expr.OpTok.Span.Start, End: expr.Inner.Span.Start},
					NewText: "",
					Scope:   expr.Span,
					Side:    SideReplace,
					Layer:   LayerExpr,
				}},
			})
			return
		}

		if isNumericForCoercion(expr.Inner) {
			return
		}

		findings = append(findings, Finding{
			RuleID:   "unary-plus",
			Category: categoryExpr,
			Severity: SeverityWarn,
			Span:     expr.Span,
			Summary:  "Unary '+' returns an execution error in v8 if the operand is not numeric.",
			LongHelp: "In v6, unary '+' was silently ignored even on strings, booleans, or nil. In v8, it raises 'Positive sign on a non-number expression' for non-numeric runtime values.",
		})
	})
	return findings
}

func checkOrderedStringComparison(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil, func(wctx syntax.WalkContext, expr *syntax.Expr) {
		if expr.Kind != syntax.ExprRelChain {
			return
		}

		var coerceTargets []*syntax.Expr
		seenTargets := make(map[*syntax.Expr]bool)
		promptLinks := make(map[int]bool)
		preferFloat := false

		for i := range expr.Links {
			if !isOrderedOp(expr.Links[i].OpTok.Val) {
				continue
			}
			left := relLinkLeft(expr, i)
			right := expr.Links[i].Right
			if isStringLikeExpr(left) || isStringLikeExpr(right) || syntax.IsProvablyBool(left) || syntax.IsProvablyBool(right) {
				promptLinks[i] = true
				if isFloatLiteralOrDecimalString(left) || isFloatLiteralOrDecimalString(right) {
					preferFloat = true
				}
				hasString := isStringLikeExpr(left) || isStringLikeExpr(right)
				for _, operand := range []*syntax.Expr{left, right} {
					// Next to a boolean, |integer would truncate floats.
					if seenTargets[operand] || isNumericForCoercion(operand) || (!hasString && !syntax.IsProvablyBool(operand)) {
						continue
					}
					seenTargets[operand] = true
					coerceTargets = append(coerceTargets, operand)
				}
			}
		}

		if len(coerceTargets) > 0 {
			var intEdits, floatEdits []Edit
			for _, target := range coerceTargets {
				intEdits = append(intEdits, appendFilterEdits(wctx, target, "|integer")...)
				floatEdits = append(floatEdits, appendFilterEdits(wctx, target, "|float")...)
			}
			var choices []Choice
			if preferFloat {
				choices = []Choice{
					{
						Key:         ChoiceCompatFloat,
						Label:       "Compare as floats via |float (preserve v6 decimal float comparison)",
						Description: "Coerces non-numeric operands with |float.",
						Edits:       floatEdits,
					},
					{
						Key:         ChoiceCompatInt,
						Label:       "Compare as integers via |integer (truncates decimals)",
						Description: "Coerces non-numeric operands with |integer.",
						Edits:       intEdits,
					},
					{
						Key:         ChoiceV8,
						Label:       "Keep v8 lexical/strict comparison (leave unchanged)",
						Description: "Strings compare lexically; mixed string-vs-number comparisons evaluate to false.",
					},
				}
			} else {
				choices = []Choice{
					{
						Key:         ChoiceCompat,
						Label:       "Compare as integers via |integer (preserve v6 numeric comparison)",
						Description: "Coerces non-numeric operands with |integer.",
						Edits:       intEdits,
					},
					{
						Key:         ChoiceCompatFloat,
						Label:       "Compare as floats via |float (preserve v6 float comparison)",
						Description: "Coerces non-numeric operands with |float.",
						Edits:       floatEdits,
					},
					{
						Key:         ChoiceV8,
						Label:       "Keep v8 lexical/strict comparison (leave unchanged)",
						Description: "Strings compare lexically; mixed string-vs-number comparisons evaluate to false.",
					},
				}
			}
			findings = append(findings, Finding{
				RuleID:   "ordered-string-comparison",
				Category: categoryExpr,
				Severity: SeverityPrompt,
				Span:     expr.Span,
				Summary:  "Ordered comparisons (<, <=, >, >=) compare strings lexically and return false for string-vs-number and booleans in v8.",
				LongHelp: "In v6, ordered comparisons coerced strings, booleans and nil to integers ('10' > '9' was true; '5' < 9 was true; both true and false counted as 0). In v8, comparisons with a boolean are always false, two strings compare lexically ('10' > '9' is false) and mixed string/number comparisons always return false.",
				Choices:  choices,
			})
		}

		for i := range expr.Links {
			if promptLinks[i] || !isOrderedOp(expr.Links[i].OpTok.Val) {
				continue
			}
			left := relLinkLeft(expr, i)
			right := expr.Links[i].Right
			leftLit := isNumericLiteralExpr(left)
			rightLit := isNumericLiteralExpr(right)
			if (leftLit && !isObviouslyNumeric(right)) || (rightLit && !isObviouslyNumeric(left)) {
				linkSpan := syntax.Span{Start: left.Span.Start, End: right.Span.End}
				findings = append(findings, Finding{
					RuleID:   "ordered-string-comparison",
					Category: categoryExpr,
					Severity: SeverityWarn,
					Span:     linkSpan,
					Summary:  "Ordered comparison against a numeric literal now returns false for numeric strings and nil instead of coercing to 0/int.",
					LongHelp: "In v6, undefined/nil values and numeric strings were converted to integers during <, <=, >, >= comparisons. In v8, comparing a string or nil to a number always evaluates to false; use |integer or |float if coercion is needed.",
				})
			}
		}
	})
	return findings
}

func isOrderedOp(op string) bool {
	return op == "<" || op == "<=" || op == ">" || op == ">="
}

func relLinkLeft(chain *syntax.Expr, idx int) *syntax.Expr {
	if idx == 0 {
		return chain.Left
	}
	return chain.Links[idx-1].Right
}

func isStringLikeExpr(e *syntax.Expr) bool {
	u := syntax.UnwrapParens(e)
	if u == nil {
		return false
	}
	if u.Kind == syntax.ExprString {
		return true
	}
	if u.Kind == syntax.ExprFiltered && len(u.Filters) > 0 {
		return stringReturningFilters[u.Filters[len(u.Filters)-1].Name]
	}
	return false
}

func isNumericLiteralExpr(e *syntax.Expr) bool {
	return syntax.IsNumericLiteral(syntax.UnwrapParens(e))
}

func isNumericForCoercion(e *syntax.Expr) bool {
	u := syntax.UnwrapParens(e)
	if u == nil {
		return false
	}
	if syntax.IsNumericLiteral(u) {
		return true
	}
	if u.Kind == syntax.ExprUnary && (u.OpTok.Val == "-" || u.OpTok.Val == "+") {
		return isNumericForCoercion(u.Inner)
	}
	if u.Kind == syntax.ExprBinary {
		if u.OpTok.Val != "+" {
			return true
		}
		return isNumericForCoercion(u.Left) && isNumericForCoercion(u.Right)
	}
	if u.Kind == syntax.ExprFiltered && len(u.Filters) > 0 {
		last := u.Filters[len(u.Filters)-1].Name
		return last == "integer" || last == "float" || last == "length"
	}
	return false
}

func isObviouslyNumeric(e *syntax.Expr) bool {
	u := syntax.UnwrapParens(e)
	if u == nil {
		return false
	}
	if syntax.IsNumericLiteral(u) {
		return true
	}
	if u.Kind == syntax.ExprVar && u.Ident.Val == "forloop" {
		return true
	}
	if u.Kind == syntax.ExprUnary && (u.OpTok.Val == "-" || u.OpTok.Val == "+") {
		return isObviouslyNumeric(u.Inner)
	}
	if u.Kind == syntax.ExprBinary {
		if u.OpTok.Val != "+" {
			return true
		}
		return isObviouslyNumeric(u.Left) && isObviouslyNumeric(u.Right)
	}
	if u.Kind == syntax.ExprFiltered && len(u.Filters) > 0 {
		switch u.Filters[len(u.Filters)-1].Name {
		case "length", "integer", "float", "wordcount", "add":
			return true
		default:
			return false
		}
	}
	return false
}

func needsParensForFilter(e *syntax.Expr) bool {
	if e == nil {
		return false
	}
	switch e.Kind {
	case syntax.ExprParen, syntax.ExprVar, syntax.ExprString,
		syntax.ExprInt, syntax.ExprFloat, syntax.ExprBool,
		syntax.ExprList, syntax.ExprFiltered:
		return false
	case syntax.ExprLogicChain, syntax.ExprNot, syntax.ExprRelChain,
		syntax.ExprBinary, syntax.ExprUnary:
		return true
	default:
		return true
	}
}

func isFloatLiteralOrDecimalString(e *syntax.Expr) bool {
	u := syntax.UnwrapParens(e)
	if u == nil {
		return false
	}
	if u.Kind == syntax.ExprFloat {
		return true
	}
	if u.Kind == syntax.ExprUnary && (u.OpTok.Val == "-" || u.OpTok.Val == "+") {
		return isFloatLiteralOrDecimalString(u.Inner)
	}
	if s, ok := syntax.IsStringLiteral(u); ok {
		trimmed := strings.TrimSpace(s)
		if strings.Contains(trimmed, ".") {
			_, err := strconv.ParseFloat(trimmed, 64)
			return err == nil
		}
	}
	return false
}

func appendFilterEdits(wctx syntax.WalkContext, e *syntax.Expr, filterSuffix string) []Edit {
	if needsParensForFilter(e) {
		edits := make([]Edit, 0, 4)
		edits = append(edits, guardPrevTagArgEditsFromCtx(wctx, e.Span.Start)...)
		edits = append(edits,
			Edit{
				Span:    syntax.Span{Start: e.Span.Start, End: e.Span.Start},
				NewText: "(",
				Scope:   e.Span,
				Side:    SideOpen,
				Layer:   LayerExpr,
			},
			Edit{
				Span:    syntax.Span{Start: e.Span.End, End: e.Span.End},
				NewText: ")" + filterSuffix,
				Scope:   e.Span,
				Side:    SideClose,
				Layer:   LayerExpr,
			},
		)
		return edits
	}
	return []Edit{{
		Span:    syntax.Span{Start: e.Span.End, End: e.Span.End},
		NewText: filterSuffix,
		Scope:   e.Span,
		Side:    SideClose,
		Layer:   LayerExpr,
	}}
}

func checkDivModZeroFloat(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil, func(wctx syntax.WalkContext, expr *syntax.Expr) {
		if expr.Kind != syntax.ExprBinary || (expr.OpTok.Val != "/" && expr.OpTok.Val != "%") {
			return
		}

		if isZeroNumericLiteral(expr.Right) {
			findings = append(findings, Finding{
				RuleID:   "div-mod-zero-float",
				Category: categoryExpr,
				Severity: SeverityWarn,
				Span:     expr.Span,
				Summary:  fmt.Sprintf("Division/modulo (%s) by literal zero returns an execution error in v8.", expr.OpTok.Val),
				LongHelp: "In v6, float division by zero yielded +Inf/-Inf/NaN and integer division/modulo by zero panicked. In v8, both return an execution error; guard the divisor or fix the expression.",
			})
			return
		}

		if expr.OpTok.Val != "%" {
			return
		}

		if !isProvablyFloat(expr.Left) && !isProvablyFloat(expr.Right) {
			return
		}

		var compatEdits []Edit
		for _, operand := range []*syntax.Expr{expr.Left, expr.Right} {
			switch {
			case isProvablyInt(operand):
			case needsParensForFilter(operand):
				compatEdits = append(compatEdits, appendFilterEdits(wctx, operand, "|integer")...)
			default:
				compatEdits = append(compatEdits, appendFloatModIntEdits(wctx, operand)...)
			}
		}

		findings = append(findings, Finding{
			RuleID:   "div-mod-zero-float",
			Category: categoryExpr,
			Severity: SeverityPrompt,
			Span:     expr.Span,
			Summary:  "Float modulo (%) now computes floating-point remainder via math.Mod instead of truncating operands to integers.",
			LongHelp: "In v6, '5.5 % 2' truncated operands via Integer() and returned 1. In v8, it computes math.Mod(5.5, 2) and returns 1.500000.",
			Choices: []Choice{
				{
					Key:         ChoiceCompat,
					Label:       "Truncate float operand(s) via |integer (preserve v6 integer modulo)",
					Description: "Appends |integer to the operand(s) of '%' that may be floats.",
					Edits:       compatEdits,
				},
				{
					Key:         ChoiceV8,
					Label:       "Keep v8 floating-point remainder (math.Mod)",
					Description: "Leaves the expression unchanged to use floating-point remainder.",
				},
			},
		})
	})
	return findings
}

func isZeroNumericLiteral(e *syntax.Expr) bool {
	u := syntax.UnwrapParens(e)
	if u == nil {
		return false
	}
	switch u.Kind {
	case syntax.ExprInt:
		return allZeroDigits(u.NumTok.Val)
	case syntax.ExprFloat:
		return allZeroDigits(u.IntTok.Val) && allZeroDigits(u.FracTok.Val)
	case syntax.ExprLogicChain, syntax.ExprNot, syntax.ExprRelChain, syntax.ExprBinary,
		syntax.ExprUnary, syntax.ExprFiltered, syntax.ExprParen, syntax.ExprVar,
		syntax.ExprString, syntax.ExprBool, syntax.ExprList:
		return false
	default:
		return false
	}
}

func allZeroDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] != '0' {
			return false
		}
	}
	return true
}

// isProvablyFloat reports whether e always evaluates to a float.
func isProvablyFloat(e *syntax.Expr) bool {
	u := syntax.UnwrapParens(e)
	if u == nil {
		return false
	}
	if u.Kind == syntax.ExprFiltered && len(u.Filters) > 0 {
		return u.Filters[len(u.Filters)-1].Name == "float"
	}
	switch u.Kind {
	case syntax.ExprFloat:
		return true
	case syntax.ExprUnary, syntax.ExprNot:
		return isProvablyFloat(u.Inner)
	case syntax.ExprBinary:
		return u.OpTok.Val != "%" && (isProvablyFloat(u.Left) && !isStringLikeExpr(u.Right) || isProvablyFloat(u.Right) && !isStringLikeExpr(u.Left))
	default:
		return false
	}
}

// isProvablyInt reports whether e always evaluates to an integer.
func isProvablyInt(e *syntax.Expr) bool {
	u := syntax.UnwrapParens(e)
	if u == nil {
		return false
	}
	if u.Kind == syntax.ExprFiltered && len(u.Filters) > 0 {
		last := u.Filters[len(u.Filters)-1].Name
		return last == "integer" || last == "length" || last == "wordcount"
	}
	switch u.Kind {
	case syntax.ExprInt:
		return true
	case syntax.ExprUnary:
		return isProvablyInt(u.Inner)
	case syntax.ExprBinary:
		return isProvablyInt(u.Left) && isProvablyInt(u.Right)
	default:
		return false
	}
}

// checkFloatIntEquality finds equality tests of a float with a value that may be
// an integer.
func checkFloatIntEquality(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	check := func(left, right *syntax.Expr, span syntax.Span) {
		if !mayEqualInt(left, right) && !mayEqualInt(right, left) {
			return
		}
		findings = append(findings, Finding{
			RuleID:   "float-int-equality",
			Category: categoryExpr,
			Severity: SeverityWarn,
			Span:     span,
			Summary:  "A float now equals an integer with the same value, e.g. 1.0 == 1.",
			LongHelp: "In pongo2 v6, values of different number types were never equal, so 1.0 == 1 was false and 1.0 != 1 was true. In v8, numbers are compared by value.",
		})
	}
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape},
		func(_ syntax.WalkContext, node *syntax.Node) {
			if node.Kind == syntax.NodeTag && node.Tag != nil && node.Tag.IfEqual != nil {
				check(node.Tag.IfEqual.Left, node.Tag.IfEqual.Right, node.Tag.OpenTag.Span)
			}
		},
		func(_ syntax.WalkContext, expr *syntax.Expr) {
			if expr.Kind != syntax.ExprRelChain {
				return
			}
			for i, link := range expr.Links {
				if !isOrderedOp(link.OpTok.Val) {
					left := relLinkLeft(expr, i)
					check(left, link.Right, syntax.Span{Start: left.Span.Start, End: link.Right.Span.End})
				}
			}
		})
	return findings
}

// mayEqualInt reports whether e is a float that can be a whole number and other
// can be an integer.
func mayEqualInt(e, other *syntax.Expr) bool {
	u := syntax.UnwrapParens(e)
	if !isProvablyFloat(u) || (u.Kind == syntax.ExprFloat && !allZeroDigits(u.FracTok.Val)) {
		return false
	}
	return !isProvablyFloat(other) && !isStringLikeExpr(other) && !syntax.IsProvablyBool(other)
}

// checkUnaryMinusProduct finds products whose first factor has a sign and may
// not be a number.
func checkUnaryMinusProduct(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil, func(_ syntax.WalkContext, expr *syntax.Expr) {
		if expr.Kind != syntax.ExprBinary || !isProductOp(expr.OpTok.Val) {
			return
		}
		first := expr.Left // in a * b * c, only a * b has the sign on its left
		if first.Kind != syntax.ExprUnary || first.OpTok.Val != "-" || isObviouslyNumeric(first.Inner) {
			return
		}
		findings = append(findings, Finding{
			RuleID:   "unary-minus-product",
			Category: categoryExpr,
			Severity: SeverityWarn,
			Span:     expr.Span,
			Summary:  "'-' in front of a product is an execution error in v8 if the first factor isn't a number, e.g. undefined.",
			LongHelp: "In pongo2 v6, -a * b was -(a * b), which is 0 if a is undefined or a string. In v8, '-' applies to a alone and fails with 'Negative sign on a non-number expression'. Write -(a * b) if a may be missing.",
		})
	})
	return findings
}

// isProductOp reports whether op is a multiplicative operator.
func isProductOp(op string) bool {
	return op == "*" || op == "/" || op == "%"
}

func appendFloatModIntEdits(wctx syntax.WalkContext, e *syntax.Expr) []Edit {
	if e.Kind == syntax.ExprParen {
		return []Edit{{
			Span:    syntax.Span{Start: e.Span.End, End: e.Span.End},
			NewText: "|integer",
			Scope:   e.Span,
			Side:    SideClose,
			Layer:   LayerExpr,
		}}
	}
	if e.SignTok != nil {
		edits := make([]Edit, 0, 4)
		edits = append(edits, guardPrevTagArgEditsFromCtx(wctx, e.Span.Start)...)
		edits = append(edits,
			Edit{
				Span:    syntax.Span{Start: e.Span.Start, End: e.Span.Start},
				NewText: "(",
				Scope:   e.Span,
				Side:    SideOpen,
				Layer:   LayerExpr,
			},
			Edit{
				Span:    syntax.Span{Start: e.Span.End, End: e.Span.End},
				NewText: ")|integer",
				Scope:   e.Span,
				Side:    SideClose,
				Layer:   LayerExpr,
			},
		)
		return edits
	}
	return []Edit{{
		Span:    syntax.Span{Start: e.Span.End, End: e.Span.End},
		NewText: "|integer",
		Scope:   e.Span,
		Side:    SideClose,
		Layer:   LayerExpr,
	}}
}

func checkRangeVarShadow(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil, func(wctx syntax.WalkContext, expr *syntax.Expr) {
		if expr.Kind != syntax.ExprVar || expr.Ident.Val != "range" {
			return
		}
		if len(expr.Parts) > 0 && expr.Parts[0].Kind == syntax.VarPartCall {
			return
		}
		if wctx.IsBound("range") {
			return
		}
		findings = append(findings, Finding{
			RuleID:   "range-var-shadow",
			Category: categoryExpr,
			Severity: SeverityWarn,
			Span:     expr.Ident.Span,
			Summary:  "Unbound variable 'range' is shadowed by the built-in range() function in v8 and errors if absent from Context.",
			LongHelp: "In v8, when 'range' is not present in Context, evaluating 'range' auto-invokes the built-in range() function with 0 arguments and fails with 'range expects 1 to 3 arguments, got 0'. Populate 'range' in Context (even as nil) or rename the variable.",
		})
	})
	return findings
}

func checkStringIndexASCII(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	setStringVars := make(map[string]bool)
	warnedExprs := make(map[*syntax.Expr]bool)

	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape},
		func(wctx syntax.WalkContext, node *syntax.Node) {
			if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagSet || node.Tag.Set == nil {
				return
			}
			// Only track {% set %} in the template's top-level private context so
			// bindings inside child-scoped blocks (with/for/macro) do not leak out.
			if inIsolatedVarScope(wctx.ParentNodes) {
				return
			}
			if _, isStr := syntax.IsStringLiteral(syntax.UnwrapParens(node.Tag.Set.Value)); isStr {
				setStringVars[node.Tag.Set.VarTok.Val] = true
			} else {
				delete(setStringVars, node.Tag.Set.VarTok.Val)
			}
		},
		func(wctx syntax.WalkContext, expr *syntax.Expr) {
			if expr.Kind == syntax.ExprRelChain {
				for i := range expr.Links {
					op := expr.Links[i].OpTok.Val
					if !isIndexCompareOp(op) {
						continue
					}
					left := relLinkLeft(expr, i)
					right := expr.Links[i].Right
					if (isIndexedVarExpr(left) && isIntLiteralExpr(right)) ||
						(isIndexedVarExpr(right) && isIntLiteralExpr(left)) {
						warnedExprs[syntax.UnwrapParens(left)] = true
						warnedExprs[syntax.UnwrapParens(right)] = true
						findings = append(findings, Finding{
							RuleID:   "string-index-ascii",
							Category: categoryExpr,
							Severity: SeverityWarn,
							Span:     syntax.Span{Start: left.Span.Start, End: right.Span.End},
							Summary:  "Indexing a string (.N or [N]) returns a single-rune string in v8 instead of an integer byte value.",
							LongHelp: "In v6, word.0 and word[0] on a string returned a uint8 byte code (e.g. 104 for 'h'). In v8, they return a 1-rune string ('h'). If this variable is a string, compare against a string literal instead of an ASCII code.",
						})
					}
				}
				return
			}

			if expr.Kind == syntax.ExprVar && isIndexedVarExpr(expr) &&
				!warnedExprs[expr] && !isComparedToString(wctx.ParentExprs, expr) &&
				isBoundToStringLiteral(wctx, expr.Ident.Val, setStringVars) {
				findings = append(findings, Finding{
					RuleID:   "string-index-ascii",
					Category: categoryExpr,
					Severity: SeverityWarn,
					Span:     expr.Span,
					Summary:  "Indexing a string (.N or [N]) returns a single-rune string in v8 instead of an integer byte value.",
					LongHelp: "In v6, indexing a string returned a uint8 byte code (e.g. 104 for 'h'). In v8, it returns a 1-rune string ('h').",
				})
			}
		},
	)
	return findings
}

func inIsolatedVarScope(parents []*syntax.Node) bool {
	for _, n := range parents {
		if n.Kind != syntax.NodeTag || n.Tag == nil {
			continue
		}
		switch n.Tag.Kind {
		case syntax.TagWith, syntax.TagFor, syntax.TagMacro:
			return true
		case syntax.TagIf, syntax.TagFilter, syntax.TagAutoescape, syntax.TagSpaceless,
			syntax.TagBlock, syntax.TagIfEqual, syntax.TagIfNotEqual, syntax.TagIfChanged,
			syntax.TagImport, syntax.TagInclude, syntax.TagExtends, syntax.TagFirstof,
			syntax.TagCycle, syntax.TagSet, syntax.TagWidthRatio, syntax.TagSSI,
			syntax.TagLorem, syntax.TagNow, syntax.TagTemplateTag, syntax.TagUnknown:
		default:
		}
	}
	return false
}

func isBoundToStringLiteral(wctx syntax.WalkContext, ident string, setStringVars map[string]bool) bool {
	parents := wctx.ParentNodes
	for i := len(parents) - 1; i >= 0; i-- {
		n := parents[i]
		if n.Kind != syntax.NodeTag || n.Tag == nil {
			continue
		}
		if i == len(parents)-1 && wctx.InTag == n.Tag.Kind {
			continue
		}
		switch n.Tag.Kind {
		case syntax.TagWith:
			if n.Tag.With == nil {
				continue
			}
			for j := len(n.Tag.With.Pairs) - 1; j >= 0; j-- {
				pair := &n.Tag.With.Pairs[j]
				if pair.NameTok.Val == ident {
					_, isStr := syntax.IsStringLiteral(syntax.UnwrapParens(pair.Value))
					return isStr
				}
			}
		case syntax.TagFor:
			if n.Tag.For != nil {
				if n.Tag.For.KeyTok.Val == ident || (n.Tag.For.ValTok != nil && n.Tag.For.ValTok.Val == ident) {
					return false
				}
			}
		case syntax.TagMacro:
			return false
		case syntax.TagIf, syntax.TagFilter, syntax.TagAutoescape, syntax.TagSpaceless,
			syntax.TagBlock, syntax.TagIfEqual, syntax.TagIfNotEqual, syntax.TagIfChanged,
			syntax.TagImport, syntax.TagInclude, syntax.TagExtends, syntax.TagFirstof,
			syntax.TagCycle, syntax.TagSet, syntax.TagWidthRatio, syntax.TagSSI,
			syntax.TagLorem, syntax.TagNow, syntax.TagTemplateTag, syntax.TagUnknown:
		default:
		}
	}
	return setStringVars[ident]
}

func isIndexCompareOp(op string) bool {
	switch op {
	case "==", "!=", "<>", "<", "<=", ">", ">=":
		return true
	default:
		return false
	}
}

func isIntLiteralExpr(e *syntax.Expr) bool {
	u := syntax.UnwrapParens(e)
	return u != nil && u.Kind == syntax.ExprInt
}

func isIndexedVarExpr(e *syntax.Expr) bool {
	u := syntax.UnwrapParens(e)
	if u == nil || u.Kind != syntax.ExprVar || len(u.Parts) == 0 {
		return false
	}
	last := u.Parts[len(u.Parts)-1]
	if last.Kind == syntax.VarPartIndex {
		return true
	}
	return last.Kind == syntax.VarPartSubscript && isIntLiteralExpr(last.Subscript)
}

func isComparedToString(parents []*syntax.Expr, expr *syntax.Expr) bool {
	for i := len(parents) - 1; i >= 0; i-- {
		p := parents[i]
		if p.Kind == syntax.ExprParen {
			continue
		}
		if p.Kind != syntax.ExprRelChain {
			return false
		}
		for j := range p.Links {
			left := syntax.UnwrapParens(relLinkLeft(p, j))
			right := syntax.UnwrapParens(p.Links[j].Right)
			if left == expr && right != nil && right.Kind == syntax.ExprString {
				return true
			}
			if right == expr && left != nil && left.Kind == syntax.ExprString {
				return true
			}
		}
		return false
	}
	return false
}

func checkPongo2MetaUpdate(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil, func(_ syntax.WalkContext, expr *syntax.Expr) {
		if expr.Kind != syntax.ExprVar || expr.Ident.Val != "pongo2" {
			return
		}
		if len(expr.Parts) < 2 {
			return
		}
		if expr.Parts[0].Kind != syntax.VarPartField || expr.Parts[0].IdentTok.Val != "Update" {
			return
		}
		if expr.Parts[1].Kind != syntax.VarPartCall {
			return
		}
		findings = append(findings, Finding{
			RuleID:   "pongo2-meta-update",
			Category: categoryExpr,
			Severity: SeverityWarn,
			Span:     expr.Span,
			Summary:  "pongo2.Update(...) is blocked in post-v8.0.1 releases.",
			LongHelp: "In post-v8.0.1 releases, pongo2 metadata is an unexported methodless map and Context.Update(...) calls are blocked from templates for security. Pass values from Go Context or use {% set %}/{% with %} instead.",
		})
	})
	return findings
}
