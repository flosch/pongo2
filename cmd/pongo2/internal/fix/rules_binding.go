package fix

import (
	"slices"
	"strings"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

// exprRole describes what happens to the value of an expression.
type exprRole uint8

const (
	// roleOther is a value that is only inspected, e.g. in a condition.
	roleOther exprRole = iota
	// roleOutput is a value that is rendered as it is.
	roleOutput
	// roleRaw is a value that pongo2 v6 rendered without escaping it (in cycle).
	roleRaw
	// roleOperand is an operand of an expression that is rendered.
	roleOperand
	// roleBound is a value (or an operand of one) that is stored in a variable
	// or passed to a macro, where pongo2 v6 ignored |safe.
	roleBound
)

// roleOf returns the role of the visited expression expr.
func roleOf(wctx syntax.WalkContext, expr *syntax.Expr) exprRole {
	if wctx.InFilterArg {
		return roleOther
	}
	operand := false
	child := expr
	for i := len(wctx.ParentExprs) - 1; i >= 0; i-- {
		parent := wctx.ParentExprs[i]
		switch parent.Kind {
		case syntax.ExprParen:
		case syntax.ExprBinary, syntax.ExprLogicChain:
			operand = true
		case syntax.ExprVar:
			if isCallArg(parent, child) {
				return roleBound
			}
			return roleOther
		case syntax.ExprNot, syntax.ExprRelChain, syntax.ExprUnary, syntax.ExprFiltered,
			syntax.ExprString, syntax.ExprInt, syntax.ExprFloat, syntax.ExprBool, syntax.ExprList:
			return roleOther
		default:
			return roleOther
		}
		child = parent
	}
	switch {
	case wctx.InTag == syntax.TagSet, wctx.InTag == syntax.TagWith,
		wctx.InTag == syntax.TagInclude, wctx.InTag == syntax.TagMacro:
		return roleBound
	case !wctx.InVariable && wctx.InTag != syntax.TagFirstof && wctx.InTag != syntax.TagCycle:
		return roleOther
	case operand:
		return roleOperand
	case wctx.InTag == syntax.TagCycle:
		return roleRaw
	default:
		return roleOutput
	}
}

// isMacroArg reports whether the visited expression expr is an argument of a
// call or an operand of one.
func isMacroArg(wctx syntax.WalkContext, expr *syntax.Expr) bool {
	child := expr
	for _, parent := range slices.Backward(wctx.ParentExprs) {
		if parent.Kind == syntax.ExprVar {
			return isCallArg(parent, child)
		}
		child = parent
	}
	return false
}

// isCallArg reports whether arg is an argument of a call in the variable v.
func isCallArg(v, arg *syntax.Expr) bool {
	for i := range v.Parts {
		for _, a := range v.Parts[i].Args {
			if a == arg {
				return true
			}
		}
		for _, a := range v.Parts[i].NamedArgs {
			if a.Value == arg {
				return true
			}
		}
	}
	return false
}

// v6RenderedRaw reports whether pongo2 v6 rendered the value of expr with the
// given filters without escaping it, although it lacks a |safe at the output.
func v6RenderedRaw(wctx syntax.WalkContext, expr *syntax.Expr, filters []syntax.FilterCall) bool {
	if wctx.InTag == syntax.TagFirstof || isMacroArg(wctx, expr) || roleOf(wctx, expr) == roleOperand {
		return false // v6 ignored or lost the safe flag of the value.
	}
	return v6ResultSafe(filters)
}

// v6ResultSafe reports whether pongo2 v6 marked the value of the filter chain
// itself safe, which only the HTML truncating filters did.
func v6ResultSafe(filters []syntax.FilterCall) bool {
	safe := false
	for _, fc := range filters {
		switch fc.Name {
		case "truncatechars_html", "truncatewords_html":
			safe = true
		case "safe", "default", "default_if_none":
		default:
			safe = false
		}
	}
	return safe
}

// safeMaySurvive reports whether a value can still be safe in v8 because of a
// |safe followed by filters.
func safeMaySurvive(filters []syntax.FilterCall) bool {
	for _, fc := range filters {
		if fc.Name == "join" {
			continue // The items of a safe value stay safe.
		}
		switch classifyFilterSafety(fc.Name) {
		case filterPreservesSafe, filterConditionalSlice, filterConditionalDefault, filterDropsSafeContainer:
		case filterConditionalAdd:
			if fc.Arg == nil || syntax.UnwrapParens(fc.Arg).Kind != syntax.ExprVar {
				return false
			}
		case filterConditionalCut:
			if lit, ok := syntax.IsStringLiteral(fc.Arg); ok && strings.Contains(lit, ";") {
				return false
			}
		case filterSetsSafeOnString:
			if fc.Name != "safe" {
				return false
			}
		case filterDropsSafe, filterConditionalUpper:
			if neverReturnsSafe(fc.Name) {
				return false
			}
		case filterAlwaysSafe:
			return false
		default:
			return false
		}
	}
	return true
}

// inputNeedsNoSafe reports whether the input of the filter at idx is already
// safe or a literal that |safe has no effect on.
func inputNeedsNoSafe(expr *syntax.Expr, idx int) bool {
	if evalFilterChainSafety(expr.Base, expr.Filters[:idx]).safe {
		return true
	}
	onlySafe := !slices.ContainsFunc(expr.Filters[:idx], func(fc syntax.FilterCall) bool { return fc.Name != "safe" })
	return onlySafe && isNonStringLiteral(expr.Base)
}

// dropSafeFormat is the |stringformat argument that only drops the safe flag.
const dropSafeFormat = "%s"

// escapeResultEdits returns the edits that make v8 escape the result of the
// HTML-generating filter at idx, or of a later one, as v6 did. Every choice that
// marks the input of the filter safe needs them, whatever other rules do.
func escapeResultEdits(expr *syntax.Expr, idx int, isOutput bool) []Edit {
	last := idx
	for i := idx + 1; i < len(expr.Filters); i++ {
		if isHTMLGenerator(expr.Filters[i].Name) {
			last = i
		}
	}
	end, filter := expr.Filters[last].Span.End, `|stringformat:"`+dropSafeFormat+`"`
	if last+1 == len(expr.Filters) {
		if isOutput {
			filter = "|escape"
		}
	} else if next := expr.Filters[last+1].Name; next == "escape" || next == "e" || marksOnlyInputSafe(expr.Filters[last:]) {
		return nil
	}
	return []Edit{{
		Span:    syntax.Span{Start: end, End: end},
		NewText: filter,
		Scope:   expr.Span,
		Side:    SideClose,
		Layer:   LayerExpr,
		// The rules for the other filters must not add another one.
		GuardSpan: expr.Span,
	}}
}

// isHTMLGenerator reports whether the filter name adds markup to its input.
func isHTMLGenerator(name string) bool {
	switch name {
	case "linebreaks", "linebreaksbr", "urlize", "urlizetrunc":
		return true
	default:
		return false
	}
}

// marksValueSafe reports whether filters have a |safe that isn't only for the
// input of an HTML-generating filter.
func marksValueSafe(filters []syntax.FilterCall) bool {
	for i, fc := range filters {
		if fc.Name == "safe" && !marksOnlyInputSafe(filters[i+1:]) {
			return true
		}
	}
	return false
}

// marksOnlyInputSafe reports whether filters, which can follow a |safe, have an
// HTML-generating filter with the one that escapeResultEdits adds.
func marksOnlyInputSafe(filters []syntax.FilterCall) bool {
	for i := range filters[:max(len(filters)-1, 0)] {
		if hasEscapingFilter(filters[i:i+1]) && filters[i+1].Name == "stringformat" {
			if format, ok := syntax.IsStringLiteral(filters[i+1].Arg); ok && format == dropSafeFormat {
				return true
			}
		}
	}
	return false
}

// containsSafe reports whether e applies |safe, also inside of parentheses and
// operands.
func containsSafe(e *syntax.Expr) bool {
	if e == nil {
		return false
	}
	switch e.Kind {
	case syntax.ExprParen:
		return containsSafe(e.Inner)
	case syntax.ExprBinary:
		return containsSafe(e.Left) || containsSafe(e.Right)
	case syntax.ExprFiltered:
		return marksValueSafe(e.Filters) || containsSafe(e.Base)
	case syntax.ExprLogicChain, syntax.ExprNot, syntax.ExprRelChain, syntax.ExprUnary,
		syntax.ExprVar, syntax.ExprString, syntax.ExprInt, syntax.ExprFloat, syntax.ExprBool, syntax.ExprList:
		return false
	default:
		return false
	}
}

// removeFilterEdit returns the edit that removes the filter fc from expr.
func removeFilterEdit(expr *syntax.Expr, fc syntax.FilterCall) Edit {
	return Edit{
		Span:    fc.Span,
		NewText: "",
		Scope:   expr.Span,
		Side:    SideReplace,
		Layer:   LayerExpr,
	}
}

// removeSafeEdits returns the edits that remove every |safe from filter index
// from on.
func removeSafeEdits(expr *syntax.Expr, from int) []Edit {
	var edits []Edit
	for _, fc := range expr.Filters[from:] {
		if fc.Name == "safe" {
			edits = append(edits, removeFilterEdit(expr, fc))
		}
	}
	return edits
}

// flattenFilters returns the innermost value of expr and all filters applied to
// it, including those inside of parentheses.
func flattenFilters(expr *syntax.Expr) (*syntax.Expr, []syntax.FilterCall) {
	base := syntax.UnwrapParens(expr.Base)
	if base == nil || base.Kind != syntax.ExprFiltered {
		return base, expr.Filters
	}
	inner, filters := flattenFilters(base)
	return inner, append(slices.Clone(filters), expr.Filters...)
}

// checkSafeBinding finds |safe on values that are stored in a variable or
// passed to a macro.
func checkSafeBinding(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil,
		func(wctx syntax.WalkContext, expr *syntax.Expr) {
			if !wctx.Autoescape || expr.Kind != syntax.ExprFiltered || roleOf(wctx, expr) != roleBound {
				return
			}
			base, filters := flattenFilters(expr)
			if isNonStringLiteral(base) || v6RenderedRaw(wctx, expr, filters) || bindsTempSep(wctx, expr) {
				return
			}
			if _, _, _, ok := findJoinFollowedBySafe(expr.Filters); ok {
				return // reported by join-autoescape
			}
			survives := false
			var edits []Edit
			for i, fc := range filters {
				if fc.Name == "safe" {
					survives = survives || safeMaySurvive(filters[i+1:])
					edits = append(edits, removeFilterEdit(expr, fc))
				}
			}
			if !survives {
				return
			}
			findings = append(findings, Finding{
				RuleID:   "safe-binding",
				Category: escapeCategory,
				Severity: SeverityPrompt,
				Span:     expr.Span,
				Summary:  "|safe on a value stored in a variable or passed to a macro now also applies when the value is rendered.",
				LongHelp: "In pongo2 v6, |safe only had an effect directly inside {{ ... }} and {% firstof %}: after {% set x = html|safe %}, {{ x }} was still HTML-escaped. In v8, the value itself is marked safe, so {{ x }} renders raw HTML. Keep |safe only if the value is trusted HTML.",
				Choices: []Choice{
					{
						Key:         ChoiceCompat,
						Label:       "Remove |safe, which had no effect here in v6 (keep the output HTML-escaped)",
						Description: "Renders the variable HTML-escaped as in v6; safer against XSS.",
						Edits:       edits,
					},
					{
						Key:         ChoiceV8,
						Label:       "Keep |safe (render the variable as raw HTML in v8)",
						Description: "Leaves the template unchanged; only use when the value is trusted HTML.",
					},
				},
			})
		},
	)
	return findings
}

// bindsTempSep reports whether expr is the safe separator that the join rule
// binds to a variable of its own.
func bindsTempSep(wctx syntax.WalkContext, expr *syntax.Expr) bool {
	if len(wctx.ParentNodes) == 0 {
		return false
	}
	tag := wctx.ParentNodes[len(wctx.ParentNodes)-1].Tag
	if tag == nil {
		return false
	}
	switch {
	case tag.Kind == syntax.TagSet && tag.Set != nil:
		return tag.Set.Value == expr && isTempSepName(tag.Set.VarTok.Val)
	case tag.Kind == syntax.TagWith && tag.With != nil:
		for i := range tag.With.Pairs {
			if tag.With.Pairs[i].Value == expr {
				return isTempSepName(tag.With.Pairs[i].NameTok.Val)
			}
		}
	}
	return false
}

// isTempSepName reports whether allocTempSepName creates the name.
func isTempSepName(name string) bool {
	return name == "_sep" || strings.HasPrefix(name, "_pongo2_sep")
}

// buildHTMLFilterValuePrompt builds the finding for an HTML-generating filter
// (linebreaks, urlize, ...) whose value is not rendered directly.
func buildHTMLFilterValuePrompt(ruleID string, role exprRole, expr *syntax.Expr, idx int, tagsDesc, longHelp string) (Finding, bool) {
	fc := expr.Filters[idx]
	if idx+1 < len(expr.Filters) && (expr.Filters[idx+1].Name == "escape" || expr.Filters[idx+1].Name == "e") {
		return Finding{}, false
	}
	safeBefore := inputNeedsNoSafe(expr, idx)
	if safeBefore && (marksValueSafe(expr.Filters[:idx]) || role == roleRaw) && (role == roleRaw || !evalFilterChainSafety(expr.Base, expr.Filters).safe) {
		return Finding{}, false
	}

	removeSafe := removeSafeEdits(expr, idx+1)
	compatEdits := removeSafe
	if !safeBefore {
		compatEdits = append([]Edit{{
			Span:    syntax.Span{Start: fc.PipeSpan.Start, End: fc.PipeSpan.Start},
			NewText: "|safe",
			Scope:   syntax.Span{Start: expr.Span.Start, End: fc.PipeSpan.Start},
			Side:    SideClose,
			Layer:   LayerExpr,
			// The rules for the other filters have to see this |safe.
			GuardSpan: expr.Span,
		}}, compatEdits...)
	}
	if role != roleRaw {
		compatEdits = append(compatEdits, escapeResultEdits(expr, idx, false)...)
	}
	if len(compatEdits) == 0 {
		return Finding{}, false
	}

	v8Label := "Keep as-is"
	if len(removeSafe) > 0 {
		v8Label = "Remove redundant trailing |safe"
	}
	return Finding{
		RuleID:   ruleID,
		Category: escapeCategory,
		Severity: SeverityPrompt,
		Span:     expr.Span,
		Summary:  "|" + fc.Name + " now escapes its input and returns safe HTML in v8, so the value renders its " + tagsDesc + " tags without a |safe at the output.",
		LongHelp: longHelp + " In v6, a variable holding the result was HTML-escaped at the output unless |safe was applied there.",
		Choices: []Choice{
			{
				Key:         ChoiceV8,
				Label:       v8Label + " (escapes the input text and renders " + tagsDesc + " as HTML)",
				Description: "Adopts v8 behavior, which is safe for untrusted input.",
				Edits:       removeSafe,
			},
			{
				Key:         ChoiceCompat,
				Label:       "Keep the v6 value (unescaped input text)",
				Description: `Marks the input safe; |stringformat:"%s" drops the safe flag of a stored result, so that it is escaped at the output as in v6.`,
				Edits:       compatEdits,
			},
		},
	}, true
}
