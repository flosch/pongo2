package fix

import (
	"slices"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

// rawJoin describes a |join whose value was used unescaped in pongo2 v6.
type rawJoin struct {
	idx      int  // index of |join in the filter chain
	rendered bool // whether the value can be rendered, where v6 escaped it
	noSafe   bool // whether |safe had no effect in v6
}

// findRawJoin returns the first |join in expr whose items and separator v8
// escapes although pongo2 v6 processed, compared or rendered them as they are.
func findRawJoin(wctx syntax.WalkContext, role exprRole, expr *syntax.Expr) (rawJoin, bool) {
	root := expr
	if len(wctx.ParentExprs) > 0 {
		root = wctx.ParentExprs[0]
	}
	if (role == roleOutput || role == roleOperand) && containsSafe(root) {
		return rawJoin{}, false // Everything was raw in v6.
	}
	for i, fc := range expr.Filters {
		if fc.Name != "join" || fc.Arg == nil || (i > 0 && expr.Filters[i-1].Name == "safeseq") {
			continue
		}
		join := rawJoin{idx: i, rendered: role != roleRaw, noSafe: role == roleBound}
		found := false
		switch role {
		case roleRaw, roleOperand:
			found = true
		case roleOutput, roleBound:
			found = seesEscapedText(expr.Filters[i+1:]) || slices.ContainsFunc(wctx.ParentExprs, isBinary)
		case roleOther:
			found, join.rendered = inspectsJoin(wctx)
		}
		if found {
			return join, true
		}
	}
	return rawJoin{}, false
}

// isBinary reports whether e is an arithmetic operation.
func isBinary(e *syntax.Expr) bool {
	return e.Kind == syntax.ExprBinary
}

// seesEscapedText reports whether one of the filters returns something else for
// escaped text than the escaped result for the text itself.
func seesEscapedText(filters []syntax.FilterCall) bool {
	return slices.ContainsFunc(filters, func(fc syntax.FilterCall) bool {
		switch fc.Name {
		case "safe", "default", "default_if_none", "lower":
			return false
		default:
			return true
		}
	})
}

// inspectsJoin reports whether the text of the visited expression, which isn't
// rendered directly, matters and whether it can still be rendered.
func inspectsJoin(wctx syntax.WalkContext) (matters, rendered bool) {
	if wctx.InFilterArg {
		return false, false
	}
	for _, parent := range slices.Backward(wctx.ParentExprs) {
		switch parent.Kind {
		case syntax.ExprParen, syntax.ExprBinary:
			continue
		case syntax.ExprRelChain, syntax.ExprVar:
			return true, false
		case syntax.ExprFiltered:
			return true, true // v6 had no filters here, but other rules add them.
		case syntax.ExprLogicChain, syntax.ExprNot, syntax.ExprUnary, syntax.ExprString, syntax.ExprInt,
			syntax.ExprFloat, syntax.ExprBool, syntax.ExprList:
			return false, false
		default:
			return false, false
		}
	}
	return wctx.InTag == syntax.TagIfEqual || wctx.InTag == syntax.TagIfNotEqual || wctx.InTag == syntax.TagFor, false
}

// sepNames finds unused names for variables that hold the separator of a |join.
type sepNames struct {
	doc         *syntax.Document
	usedPerNode map[*syntax.Node]map[string]bool
	docIdents   map[string]bool
}

// inVariable returns a name for a variable that only exists around the variable
// node.
func (n *sepNames) inVariable(node *syntax.Node, bound map[string]bool) string {
	return allocTempSepName(node, bound, nil, n.usedPerNode)
}

// beforeTag returns a name for a variable that is set before the tag node.
func (n *sepNames) beforeTag(node *syntax.Node, bound map[string]bool) string {
	if n.docIdents == nil {
		n.docIdents = collectDocIdents(n.doc)
	}
	return allocTempSepName(node, bound, n.docIdents, n.usedPerNode)
}

// bindSep returns the edits that bind the separator of the |join at idx to a
// safe variable, or false if the position doesn't allow that.
func (n *sepNames) bindSep(wctx syntax.WalkContext, node *syntax.Node, expr *syntax.Expr, idx int) ([]Edit, bool) {
	joinFC := expr.Filters[idx]
	rawArg := string(joinFC.Arg.Span.Slice(n.doc.Source))
	var edits []Edit
	var name string
	switch {
	case node == nil || (node.Tag != nil && node.Tag.Kind == syntax.TagMacro):
		return nil, false
	case node.Kind == syntax.NodeVariable:
		name = n.inVariable(node, wctx.BoundVars)
		edits = wrapNodeEdits(node, "with "+name+"="+rawArg+"|safe", "endwith", syntax.Span{})
	default:
		name = n.beforeTag(node, wctx.BoundVars)
		edits = prependTagEdits(node, "set "+name+" = "+rawArg+"|safe")
		edits = append(edits, guardSepEdits(wctx, expr, idx)...)
	}
	return append(edits, Edit{
		Span:    joinFC.Arg.Span,
		NewText: name,
		Scope:   joinFC.Span,
		Side:    SideReplace,
		Layer:   LayerExpr,
	}), true
}

// buildRawJoinFinding builds the finding for join in expr, which belongs to node.
func buildRawJoinFinding(wctx syntax.WalkContext, node *syntax.Node, expr *syntax.Expr, join rawJoin, names *sepNames) Finding {
	joinFC := expr.Filters[join.idx]
	finding := Finding{
		RuleID:   "join-autoescape",
		Category: escapeCategory,
		Severity: SeverityPrompt,
		Span:     expr.Span,
		Summary:  "|join now HTML-escapes its separator and items itself, so its value differs from v6 where it is processed, compared or rendered raw.",
		LongHelp: "In pongo2 v6, |join returned the raw text: later filters, comparisons and {% cycle %} used it as it was, and the output escaped it once. In v8, |join escapes the separator and all items that aren't marked safe, so that later filters see the escaped text and, if they return an unsafe string like |upper, the output escapes it again.",
	}

	var edits []Edit
	if exprMayContainHTML(joinFC.Arg) && !isKnownSafeSepVar(names.doc, wctx.ParentNodes, node, joinFC.Arg) {
		var ok bool
		if edits, ok = names.bindSep(wctx, node, expr, join.idx); !ok {
			finding.Severity = SeverityWarn
			finding.Summary += " This position can't be rewritten automatically."
			return finding
		}
	}
	edits = append(edits, Edit{
		Span:    syntax.Span{Start: joinFC.PipeSpan.Start, End: joinFC.PipeSpan.Start},
		NewText: "|safeseq",
		Scope:   syntax.Span{Start: expr.Span.Start, End: joinFC.PipeSpan.Start},
		Side:    SideClose,
		Layer:   LayerExpr,
		// The rules for the other filters have to see the new value.
		GuardSpan: expr.Span,
	})
	if join.rendered && !dropsSafe(expr.Filters[join.idx+1:]) {
		edits = append(edits, Edit{
			Span:      syntax.Span{Start: joinFC.Span.End, End: joinFC.Span.End},
			NewText:   `|stringformat:"` + dropSafeFormat + `"`,
			Scope:     syntax.Span{Start: expr.Span.Start, End: joinFC.Span.End},
			Side:      SideClose,
			Layer:     LayerExpr,
			GuardSpan: expr.Span,
		})
	}
	if join.noSafe {
		edits = append(edits, removeSafeEdits(expr, 0)...)
	} else if i, safeIdx, betweenDropsSafe, ok := findJoinFollowedBySafe(expr.Filters); ok && i == join.idx && !betweenDropsSafe {
		edits = append(edits, removeFilterEdit(expr, expr.Filters[safeIdx]))
	}

	label := "Join the raw items as in v6 (escaped once at the output)"
	if !join.rendered {
		label = "Join the raw items as in v6 (not escaped; only if they are trusted)"
	}
	finding.Choices = []Choice{
		{
			Key:         ChoiceCompat,
			Label:       label,
			Description: "Marks the items and the separator safe before they are joined, which keeps |join from escaping them.",
			Edits:       edits,
		},
		{
			Key:         ChoiceV8,
			Label:       "Keep as-is (|join escapes the separator and the items)",
			Description: "Leaves the template unchanged, which is safe for untrusted items.",
		},
	}
	return finding
}

// dropsSafe reports whether the first of filters besides |safe always returns an
// unsafe value.
func dropsSafe(filters []syntax.FilterCall) bool {
	for _, fc := range filters {
		if fc.Name != "safe" {
			kind := classifyFilterSafety(fc.Name)
			return kind == filterDropsSafe || kind == filterConditionalUpper
		}
	}
	return false
}

// guardSepEdits returns the parentheses that keep the variable for the separator
// of the |join at idx from being parsed as a call if the next argument of the
// same tag starts with a parenthesis.
func guardSepEdits(wctx syntax.WalkContext, expr *syntax.Expr, idx int) []Edit {
	args := multiArgTagExprs(wctx.ParentNodes[len(wctx.ParentNodes)-1].Tag)
	i := slices.IndexFunc(args, func(arg *syntax.Expr) bool { return arg != nil && arg.Span.End == expr.Span.End })
	if i < 0 || i == len(args)-1 || slices.ContainsFunc(expr.Filters[idx+1:], func(fc syntax.FilterCall) bool { return fc.Name != "safe" }) {
		return nil
	}
	arg := args[i].Span
	return append(guardPrevTagArgEditsFromCtx(wctx, arg.Start),
		Edit{Span: syntax.Span{Start: arg.Start, End: arg.Start}, NewText: "(", Scope: arg, Side: SideOpen, Layer: LayerTag},
		Edit{Span: syntax.Span{Start: arg.End, End: arg.End}, NewText: ")", Scope: arg, Side: SideClose, Layer: LayerTag},
	)
}

// addFirstofJoinEdits adds the edits to choices that a |join followed by |safe
// needs as an argument of {% firstof %}.
func addFirstofJoinEdits(wctx syntax.WalkContext, expr *syntax.Expr, joinIdx, safeIdx int, betweenDropsSafe bool, choices []Choice) {
	guard := guardSepEdits(wctx, expr, joinIdx)
	for i := range choices {
		if choices[i].Key == ChoiceV8 || choices[i].Key == ChoiceCompat {
			choices[i].Edits = append(choices[i].Edits, guard...)
		}
		if choices[i].Key == ChoiceCompat && !betweenDropsSafe && !evalSubChainSafety(expr.Filters[safeIdx+1:]) {
			choices[i].Edits = append(choices[i].Edits, Edit{
				Span:    syntax.Span{Start: expr.Span.End, End: expr.Span.End},
				NewText: "|safe",
				Scope:   expr.Span,
				Side:    SideClose,
				Layer:   LayerExpr,
			})
		}
	}
}
