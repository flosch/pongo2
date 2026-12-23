package fix

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

const escapeCategory = "escape"

// escapeRules returns all autoescape and XSS migration rules for pongo2 v6 to v8.
// HTML-generating and specialized filter rules (linebreaks, urlize, truncate-html,
// join, escape-double-escape, safe-container-traversal) are ordered before
// safe-not-last so they take priority on overlapping filter chains.
func escapeRules() []Rule {
	return []Rule{
		{
			ID:       "safe-container-traversal",
			Category: escapeCategory,
			Severity: SeverityPrompt,
			Summary:  "|safe no longer applies to non-string literals in v8",
			Check:    checkSafeContainerTraversal,
		},
		{
			ID:       "join-autoescape",
			Category: escapeCategory,
			Severity: SeverityPrompt,
			Summary:  "|join now autoescapes its separator and unsafe items even when followed by |safe",
			Check:    checkJoinAutoescape,
		},
		{
			ID:       "linebreaks-autoescape",
			Category: escapeCategory,
			Severity: SeverityPrompt,
			Summary:  "|linebreaks and |linebreaksbr now escape untrusted input and return safe HTML",
			Check:    checkLinebreaksAutoescape,
		},
		{
			ID:       "urlize-autoescape",
			Category: escapeCategory,
			Severity: SeverityPrompt,
			Summary:  "|urlize and |urlizetrunc now escape non-URL text, return safe HTML, and default to https://",
			Check:    checkURLizeAutoescape,
		},
		{
			ID:       "truncate-html-autoescape",
			Category: escapeCategory,
			Severity: SeverityPrompt,
			Summary:  "|truncatechars_html and |truncatewords_html no longer mark untrusted input safe",
			Check:    checkTruncateHTMLAutoescape,
		},
		{
			ID:       "escape-double-escape",
			Category: escapeCategory,
			Severity: SeverityPrompt,
			Summary:  "|escape and |e now return safe values and no longer double-escape under autoescape",
			Check:    checkEscapeDoubleEscape,
		},
		{
			ID:       "safe-binding",
			Category: escapeCategory,
			Severity: SeverityPrompt,
			Summary:  "|safe on set, with, include and macro argument values now applies when they are rendered",
			Check:    checkSafeBinding,
		},
		{
			ID:       "safe-not-last",
			Category: escapeCategory,
			Severity: SeverityPrompt,
			Summary:  "|safe before a filter that drops safety no longer disables HTML autoescaping in v8",
			Check:    checkSafeNotLast,
		},
		{
			ID:       "cycle-autoescape",
			Category: escapeCategory,
			Severity: SeverityPrompt,
			Summary:  "{% cycle %} output is now HTML-autoescaped in v8",
			Check:    checkCycleAutoescape,
		},
		{
			ID:       "filter-tag-autoescape",
			Category: escapeCategory,
			Severity: SeverityPrompt,
			Summary:  "{% filter %} output is now HTML-autoescaped when the final filter drops safety",
			Check:    checkFilterTagAutoescape,
		},
		{
			ID:       "autoescape-propagation",
			Category: escapeCategory,
			Severity: SeverityPrompt,
			Summary:  "{% autoescape on|off %} now propagates into include, parsed ssi, macros, and block.Super",
			Check:    checkAutoescapePropagation,
		},
	}
}

// filterSafetyKind classifies how a built-in pongo2 v8 filter affects the
// HTML-safe flag under autoescape ON (Appendix A of the v6-to-v8 audit).
type filterSafetyKind uint8

const (
	filterDropsSafe filterSafetyKind = iota + 1
	filterAlwaysSafe
	filterSetsSafeOnString
	filterPreservesSafe
	filterConditionalCut
	filterConditionalSlice
	filterConditionalAdd
	filterConditionalDefault
	filterConditionalUpper
	filterDropsSafeContainer
)

// filterSafetyState tracks the statically known safety and container status of
// a value flowing through a filter chain under autoescape ON.
type filterSafetyState struct {
	safe             bool
	isContainer      bool
	droppedByDefault bool
}

func classifyFilterSafety(name string) filterSafetyKind {
	switch name {
	case "escape", "e", "escapejs", "json_script", "join", "unordered_list",
		"linebreaks", "linebreaksbr", "urlize", "urlizetrunc":
		return filterAlwaysSafe
	case "safe", "floatformat":
		return filterSetsSafeOnString
	case "addslashes", "capfirst", "center", "filesizeformat", "iriencode",
		"linenumbers", "ljust", "lower", "phone2numeric", "removetags",
		"rjust", "slugify", "striptags", "title", "truncatechars",
		"truncatechars_html", "truncatewords", "truncatewords_html", "wordwrap":
		return filterPreservesSafe
	case "cut":
		return filterConditionalCut
	case "slice":
		return filterConditionalSlice
	case "add":
		return filterConditionalAdd
	case "default", "default_if_none":
		return filterConditionalDefault
	case "upper":
		return filterConditionalUpper
	case "make_list", "split", "dictsort", "dictsortreversed", "safeseq", "escapeseq":
		return filterDropsSafeContainer
	default:
		// Built-ins that drop safe (stringformat, date, time, urlencode, yesno,
		// pluralize, first, last, random, timesince, timeuntil, length,
		// length_is, divisibleby, wordcount, get_digit, float, integer) and
		// every custom/unknown filter.
		return filterDropsSafe
	}
}

// neverReturnsSafe reports whether name is a built-in filter that returns an
// unsafe value for every input; other filters may return a safe input as it is.
func neverReturnsSafe(name string) bool {
	switch name {
	case "date", "divisibleby", "float", "integer", "length", "length_is", "pluralize",
		"stringformat", "time", "timesince", "timeuntil", "upper", "urlencode", "wordcount", "yesno":
		return true
	default:
		return false
	}
}

func stepFilterSafety(cur filterSafetyState, fc syntax.FilterCall, inFilterTag bool) filterSafetyState {
	switch classifyFilterSafety(fc.Name) {
	case filterAlwaysSafe:
		return filterSafetyState{safe: true}
	case filterSetsSafeOnString:
		if fc.Name == "safe" && cur.isContainer {
			return filterSafetyState{safe: false, isContainer: true}
		}
		return filterSafetyState{safe: true}
	case filterPreservesSafe:
		return filterSafetyState{
			safe:             cur.safe,
			droppedByDefault: cur.droppedByDefault,
		}
	case filterConditionalUpper:
		if inFilterTag {
			return filterSafetyState{
				safe:             cur.safe,
				droppedByDefault: cur.droppedByDefault,
			}
		}
		return filterSafetyState{safe: false}
	case filterConditionalCut:
		if cutArgPreservesSafe(fc.Arg) {
			return filterSafetyState{
				safe:             cur.safe,
				droppedByDefault: cur.droppedByDefault,
			}
		}
		return filterSafetyState{safe: false}
	case filterConditionalSlice:
		if cur.isContainer {
			return filterSafetyState{safe: false, isContainer: true}
		}
		return filterSafetyState{
			safe:             cur.safe,
			droppedByDefault: cur.droppedByDefault,
		}
	case filterConditionalAdd:
		// Static filter arguments cannot carry |safe in v8, so |add drops safety.
		return filterSafetyState{safe: false}
	case filterConditionalDefault:
		if !cur.safe {
			return cur
		}
		if exprMayContainHTML(fc.Arg) {
			return filterSafetyState{safe: false, droppedByDefault: true}
		}
		return filterSafetyState{safe: true}
	case filterDropsSafeContainer:
		return filterSafetyState{safe: false, isContainer: true}
	case filterDropsSafe:
		return filterSafetyState{safe: false}
	default:
		return filterSafetyState{safe: false}
	}
}

func initialExprSafety(base *syntax.Expr) filterSafetyState {
	b := syntax.UnwrapParens(base)
	if b != nil && b.Kind == syntax.ExprList {
		return filterSafetyState{isContainer: true}
	}
	return filterSafetyState{}
}

func evalFilterChainSafety(base *syntax.Expr, filters []syntax.FilterCall) filterSafetyState {
	state := initialExprSafety(base)
	for _, fc := range filters {
		state = stepFilterSafety(state, fc, false)
	}
	return state
}

func evalFilterTagSafety(filters []syntax.FilterCall) filterSafetyState {
	state := filterSafetyState{safe: true}
	for _, fc := range filters {
		state = stepFilterSafety(state, fc, true)
	}
	return state
}

func cutArgPreservesSafe(arg *syntax.Expr) bool {
	if arg == nil {
		return false
	}
	if lit, ok := syntax.IsStringLiteral(arg); ok {
		return !strings.Contains(lit, ";")
	}
	return syntax.IsNumericLiteral(arg) || arg.Kind == syntax.ExprBool
}

func hasHTMLMetachars(s string) bool {
	return strings.ContainsAny(s, "<>&\"'")
}

func exprMayContainHTML(e *syntax.Expr) bool {
	e = syntax.UnwrapParens(e)
	if e == nil {
		return false
	}
	switch e.Kind {
	case syntax.ExprString:
		return hasHTMLMetachars(e.StringTok.Decoded)
	case syntax.ExprInt, syntax.ExprFloat, syntax.ExprBool:
		return false
	case syntax.ExprLogicChain, syntax.ExprNot, syntax.ExprRelChain,
		syntax.ExprBinary, syntax.ExprUnary, syntax.ExprFiltered,
		syntax.ExprParen, syntax.ExprVar, syntax.ExprList:
		return true
	default:
		return true
	}
}

func isNonStringLiteral(e *syntax.Expr) bool {
	e = syntax.UnwrapParens(e)
	if e == nil {
		return false
	}
	switch e.Kind {
	case syntax.ExprInt, syntax.ExprFloat, syntax.ExprBool, syntax.ExprList:
		return true
	case syntax.ExprLogicChain, syntax.ExprNot, syntax.ExprRelChain,
		syntax.ExprBinary, syntax.ExprUnary, syntax.ExprFiltered,
		syntax.ExprParen, syntax.ExprVar, syntax.ExprString:
		return false
	default:
		return false
	}
}

func exprHasFilterNamed(e *syntax.Expr, name string) bool {
	e = syntax.UnwrapParens(e)
	if e == nil || e.Kind != syntax.ExprFiltered {
		return false
	}
	for i := range e.Filters {
		if e.Filters[i].Name == name {
			return true
		}
	}
	return false
}

func isHTMLAwareFilter(name string) bool {
	switch name {
	case "linebreaks", "linebreaksbr", "urlize", "urlizetrunc",
		"truncatechars_html", "truncatewords_html":
		return true
	default:
		return false
	}
}

func isExprEffectivelySafe(e *syntax.Expr) bool {
	e = syntax.UnwrapParens(e)
	if e == nil || e.Kind != syntax.ExprFiltered {
		return false
	}
	return evalFilterChainSafety(e.Base, e.Filters).safe
}

// ---------------------------------------------------------------------------
// Rule 1: safe-not-last (FILT-01)
// ---------------------------------------------------------------------------

func checkSafeNotLast(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil,
		func(wctx syntax.WalkContext, expr *syntax.Expr) {
			if !wctx.Autoescape || expr.Kind != syntax.ExprFiltered || len(expr.Filters) < 2 {
				return
			}
			// Elsewhere |safe had no effect in v6; see checkSafeBinding.
			if role := roleOf(wctx, expr); role != roleOutput && role != roleRaw && role != roleOperand {
				return
			}
			// If the chain already ends with |safe, nothing to move.
			if expr.Filters[len(expr.Filters)-1].Name == "safe" {
				return
			}

			lastSafeIdx := -1
			for i := len(expr.Filters) - 2; i >= 0; i-- {
				if expr.Filters[i].Name == "safe" {
					lastSafeIdx = i
					break
				}
			}
			if lastSafeIdx < 0 {
				return
			}

			// Non-string literal directly followed by |safe (e.g. [..]|safe|first)
			// is handled by safe-container-traversal.
			if lastSafeIdx == 0 && isNonStringLiteral(expr.Base) {
				return
			}

			if marksOnlyInputSafe(expr.Filters[lastSafeIdx+1:]) {
				return
			}

			finalState := evalFilterChainSafety(expr.Base, expr.Filters)
			if finalState.safe && !joinsUnsafeItems(expr.Filters[lastSafeIdx+1:]) {
				return
			}

			endPos := syntax.Span{Start: expr.Span.End, End: expr.Span.End}
			keepAnyInner := false
			var compatEdits []Edit
			var removeAllSafeEdits []Edit
			for i := range len(expr.Filters) - 1 {
				if expr.Filters[i].Name != "safe" {
					continue
				}
				removeAllSafeEdits = append(removeAllSafeEdits, Edit{
					Span:    expr.Filters[i].Span,
					NewText: "",
					Scope:   expr.Span,
					Side:    SideReplace,
					Layer:   LayerExpr,
				})
				if hasHTMLAwareFilterAfter(expr.Filters, i) {
					keepAnyInner = true
					continue
				}
				compatEdits = append(compatEdits, Edit{
					Span:    expr.Filters[i].Span,
					NewText: "",
					Scope:   expr.Span,
					Side:    SideReplace,
					Layer:   LayerExpr,
				})
			}
			compatEdits = append(compatEdits, Edit{
				Span:    endPos,
				NewText: "|safe",
				Scope:   expr.Span,
				Side:    SideClose,
				Layer:   LayerExpr,
			})

			compatLabel := "Move |safe to end of filter chain (keep v6 unescaped HTML)"
			if keepAnyInner {
				compatLabel = "Keep inner |safe for HTML-aware filter and append |safe at end (keep v6 unescaped HTML)"
			}

			var choices []Choice
			if finalState.droppedByDefault {
				choices = []Choice{
					{
						Key:         ChoiceCompat,
						Label:       "Move |safe to end (keep both value and fallback unescaped as in v6)",
						Description: "Marks the final output safe regardless of whether the primary value or default fallback is used.",
						Edits:       compatEdits,
					},
					{
						Key:         ChoiceV8,
						Label:       "Keep |safe before |default (value stays safe, fallback is HTML-escaped in v8)",
						Description: "Leaves the expression unchanged so trusted primary values remain safe while the fallback is escaped.",
					},
					{
						Key:         ChoiceEscapeAll,
						Label:       "Remove |safe (HTML-escape both value and fallback)",
						Description: "Drops |safe completely so neither the primary value nor the fallback bypasses autoescaping.",
						Edits:       removeAllSafeEdits,
					},
				}
			} else {
				choices = []Choice{
					{
						Key:         ChoiceCompat,
						Label:       compatLabel,
						Description: "Preserves v6 unescaped output; ensure all filter arguments are trusted to avoid XSS.",
						Edits:       compatEdits,
					},
					{
						Key:         ChoiceV8,
						Label:       "Remove ineffective |safe (adopt v8 HTML escaping, safer against XSS)",
						Description: "Drops |safe so the filtered result is HTML-escaped in v8.",
						Edits:       removeAllSafeEdits,
					},
				}
			}

			droppingFilter := firstSafeDroppingFilter(expr.Filters, lastSafeIdx)
			summary := fmt.Sprintf("|safe is followed by |%s, which clears the safe flag in v8 so the output will be HTML-escaped.", droppingFilter)
			if finalState.droppedByDefault {
				summary = fmt.Sprintf("|safe precedes |%s; in v8 the fallback branch is no longer marked safe and will be HTML-escaped.", droppingFilter)
			}

			findings = append(findings, Finding{
				RuleID:   "safe-not-last",
				Category: escapeCategory,
				Severity: SeverityPrompt,
				Span:     expr.Span,
				Summary:  summary,
				LongHelp: "In pongo2 v6, |safe disabled HTML autoescaping anywhere in a filter chain. In v8, escaping depends solely on whether the final value is marked safe. Filters such as upper, add, stringformat, cut (with ';'), date, time, yesno, pluralize, urlencode, default fallback, and custom filters do not preserve safety.",
				Choices:  choices,
			})
		},
	)
	return findings
}

func hasHTMLAwareFilterAfter(filters []syntax.FilterCall, safeIdx int) bool {
	state := filterSafetyState{safe: true}
	for j := safeIdx + 1; j < len(filters); j++ {
		if isHTMLAwareFilter(filters[j].Name) && state.safe {
			return true
		}
		state = stepFilterSafety(state, filters[j], false)
		if !state.safe {
			return false
		}
	}
	return false
}

func firstSafeDroppingFilter(filters []syntax.FilterCall, safeIdx int) string {
	state := filterSafetyState{safe: true}
	for i := safeIdx + 1; i < len(filters); i++ {
		next := stepFilterSafety(state, filters[i], false)
		if !next.safe {
			return filters[i].Name
		}
		state = next
	}
	return filters[len(filters)-1].Name
}

// ---------------------------------------------------------------------------
// Rule 2: safe-container-traversal (VAR-04)
// ---------------------------------------------------------------------------

func checkSafeContainerTraversal(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding

	// |safe applied directly to a non-string literal (1|safe, 3.5|safe, true|safe, [...]|safe).
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil,
		func(wctx syntax.WalkContext, expr *syntax.Expr) {
			if !wctx.Autoescape || expr.Kind != syntax.ExprFiltered || len(expr.Filters) == 0 {
				return
			}
			if expr.Filters[0].Name != "safe" {
				return
			}
			base := syntax.UnwrapParens(expr.Base)
			if !isNonStringLiteral(base) {
				return
			}
			findings = append(findings, buildNonStringLiteralSafeFinding(expr, base, expr.Filters[0]))
		},
	)

	return findings
}

func buildNonStringLiteralSafeFinding(expr *syntax.Expr, base *syntax.Expr, safeFC syntax.FilterCall) Finding {
	removeSafe := Edit{
		Span:    safeFC.Span,
		NewText: "",
		Scope:   expr.Span,
		Side:    SideReplace,
		Layer:   LayerExpr,
	}

	var choices []Choice
	if base.Kind == syntax.ExprList {
		var stringElems []*syntax.Expr
		for _, elem := range base.Elems {
			if elem != nil && elem.Kind == syntax.ExprString {
				stringElems = append(stringElems, elem)
			}
		}
		if len(stringElems) > 0 {
			compatEdits := make([]Edit, 0, 1+len(stringElems))
			for _, elem := range stringElems {
				compatEdits = append(compatEdits, Edit{
					Span:    syntax.Span{Start: elem.Span.End, End: elem.Span.End},
					NewText: "|safe",
					Scope:   elem.Span,
					Side:    SideClose,
					Layer:   LayerExpr,
				})
			}
			compatEdits = append(compatEdits, removeSafe)
			choices = append(choices, Choice{
				Key:         ChoiceCompat,
				Label:       "Mark string elements |safe individually and remove |safe from list literal",
				Description: "Preserves safe status on trusted string elements while removing the ineffective list-level |safe.",
				Edits:       compatEdits,
			})
		}
	}

	choices = append(choices, Choice{
		Key:         ChoiceV8,
		Label:       "Remove ineffective |safe from non-string literal",
		Description: "Drops |safe because v8 only marks strings and fmt.Stringer values safe.",
		Edits:       []Edit{removeSafe},
	})

	return Finding{
		RuleID:   "safe-container-traversal",
		Category: escapeCategory,
		Severity: SeverityPrompt,
		Span:     expr.Span,
		Summary:  "|safe on a non-string literal has no effect in v8 (only strings and fmt.Stringer values are marked safe).",
		LongHelp: "In pongo2 v8, |safe ignores numbers, booleans, slices, maps, and structs. For list literals containing trusted HTML strings, mark individual string elements with |safe instead.",
		Choices:  choices,
	}
}

func tagChildNodeLists(tag *syntax.TagNode) [][]*syntax.Node {
	switch tag.Kind {
	case syntax.TagWith:
		if tag.With != nil {
			return [][]*syntax.Node{tag.With.Body}
		}
	case syntax.TagIf:
		if tag.If != nil {
			lists := make([][]*syntax.Node, 0, len(tag.If.Branches))
			for i := range tag.If.Branches {
				lists = append(lists, tag.If.Branches[i].Body)
			}
			return lists
		}
	case syntax.TagFor:
		if tag.For != nil {
			return [][]*syntax.Node{tag.For.Body, tag.For.EmptyBody}
		}
	case syntax.TagFilter:
		if tag.Filter != nil {
			return [][]*syntax.Node{tag.Filter.Body}
		}
	case syntax.TagSpaceless:
		if tag.Spaceless != nil {
			return [][]*syntax.Node{tag.Spaceless.Body}
		}
	case syntax.TagBlock:
		if tag.Block != nil {
			return [][]*syntax.Node{tag.Block.Body}
		}
	case syntax.TagMacro:
		if tag.Macro != nil {
			return [][]*syntax.Node{tag.Macro.Body}
		}
	case syntax.TagIfEqual, syntax.TagIfNotEqual:
		if tag.IfEqual != nil {
			return [][]*syntax.Node{tag.IfEqual.Body, tag.IfEqual.ElseBody}
		}
	case syntax.TagIfChanged:
		if tag.IfChanged != nil {
			return [][]*syntax.Node{tag.IfChanged.Body, tag.IfChanged.ElseBody}
		}
	case syntax.TagAutoescape, syntax.TagSet, syntax.TagImport, syntax.TagInclude,
		syntax.TagExtends, syntax.TagFirstof, syntax.TagCycle, syntax.TagWidthRatio,
		syntax.TagSSI, syntax.TagLorem, syntax.TagNow, syntax.TagTemplateTag, syntax.TagUnknown:
	default:
	}
	return nil
}

// scanTagForTraversedUses scans tag expressions and bodies, returning true if
// varName was reassigned in the current sibling scope (via {% set %}).
// ---------------------------------------------------------------------------
// Rule 3: join-autoescape (FILT-02)
// ---------------------------------------------------------------------------

// checkJoinAutoescape finds |join filters whose value v8 escapes differently.
func checkJoinAutoescape(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	names := sepNames{doc: doc, usedPerNode: make(map[*syntax.Node]map[string]bool)}

	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil,
		func(wctx syntax.WalkContext, expr *syntax.Expr) {
			if !wctx.Autoescape || expr.Kind != syntax.ExprFiltered || len(expr.Filters) == 0 {
				return
			}
			var enclosing *syntax.Node
			if len(wctx.ParentNodes) > 0 {
				enclosing = wctx.ParentNodes[len(wctx.ParentNodes)-1]
			}

			role := roleOf(wctx, expr)
			if join, ok := findRawJoin(wctx, role, expr); ok {
				findings = append(findings, buildRawJoinFinding(wctx, enclosing, expr, join, &names))
				return
			}

			joinIdx, safeIdx, betweenDropsSafe, ok := findJoinFollowedBySafe(expr.Filters)
			if !ok {
				return
			}
			bound := role == roleBound
			if bound && v6RenderedRaw(wctx, expr, expr.Filters) {
				return // The |safe keeps the output raw as in v6.
			}
			if bound && (wctx.InTag != syntax.TagSet || !exprMayContainHTML(expr.Filters[joinIdx].Arg)) {
				findings = append(findings, buildJoinBoundFinding(expr))
				return
			}
			joinFC := expr.Filters[joinIdx]
			safeFC := expr.Filters[safeIdx]
			if joinFC.Arg == nil {
				return
			}
			hasSafeseq := joinIdx > 0 && expr.Filters[joinIdx-1].Name == "safeseq"

			// Subcase B: literal separator without HTML metacharacters (e.g. |join:", "|safe).
			if !exprMayContainHTML(joinFC.Arg) {
				if betweenDropsSafe && hasSafeseq {
					// Already migrated with |safeseq; trailing |safe is required after safe-dropping filter.
					return
				}
				findings = append(findings, buildJoinPlainSepFinding(expr, joinIdx, joinFC, safeFC, betweenDropsSafe))
				return
			}

			// Subcase A: separator is a literal with HTML metacharacters or a dynamic expression.
			if betweenDropsSafe && isKnownSafeSepVar(doc, wctx.ParentNodes, enclosing, joinFC.Arg) {
				// Separator is already bound to a safe value and trailing |safe is needed after a safe-dropping filter.
				return
			}

			rawArg := string(joinFC.Arg.Span.Slice(doc.Source))

			switch {
			case enclosing != nil && enclosing.Kind == syntax.NodeVariable:
				sepVar := names.inVariable(enclosing, wctx.BoundVars)
				findings = append(findings, buildJoinVarNodeFinding(enclosing, expr, joinFC, safeFC, rawArg, sepVar, hasSafeseq, betweenDropsSafe))
			case enclosing != nil && enclosing.Kind == syntax.NodeTag && enclosing.Tag != nil &&
				(enclosing.Tag.Kind == syntax.TagSet || enclosing.Tag.Kind == syntax.TagFirstof):
				sepVar := names.beforeTag(enclosing, wctx.BoundVars)
				f := buildJoinSetNodeFinding(enclosing, expr, joinFC, safeFC, rawArg, sepVar, hasSafeseq, betweenDropsSafe)
				if bound {
					// Raw output would not be compatible: v6 escaped the variable.
					f.Choices[1] = buildJoinBoundFinding(expr).Choices[0]
				} else {
					addFirstofJoinEdits(wctx, expr, joinIdx, safeIdx, betweenDropsSafe, f.Choices)
				}
				findings = append(findings, f)
			default:
				findings = append(findings, Finding{
					RuleID:   "join-autoescape",
					Category: escapeCategory,
					Severity: SeverityWarn,
					Span:     expr.Span,
					Summary:  fmt.Sprintf("|join:%s|safe still HTML-escapes the separator and items in v8, and this position cannot be automatically wrapped with {%% with %%}.", rawArg),
					LongHelp: fmt.Sprintf("In pongo2 v8, |join:(%s|safe) is a parse error because filter arguments cannot be parenthesized expressions. Bind a safe separator variable in an outer scope (for example {%% with _sep=%s|safe %%}...{{ items|join:_sep }}...{%% endwith %%}) or use |safeseq if items are trusted HTML.", rawArg, rawArg),
				})
			}
		},
	)
	return findings
}

// buildJoinBoundFinding builds the finding for a |join whose value is stored
// in a variable or passed to a macro, where |safe had no effect in v6.
func buildJoinBoundFinding(expr *syntax.Expr) Finding {
	return Finding{
		RuleID:   "join-autoescape",
		Category: escapeCategory,
		Severity: SeverityPrompt,
		Span:     expr.Span,
		Summary:  "|join now HTML-escapes its separator and items, and |safe on the stored value applies when it is rendered.",
		LongHelp: "In pongo2 v6, |safe on a value stored in a variable had no effect: the joined string was HTML-escaped when it was rendered. In v8, |join escapes the separator and the items itself and returns a safe string, so the output stays the same without |safe. To render the separator as HTML, bind it to a safe variable, e.g. {% set sep = \"<br>\"|safe %}, and join with it.",
		Choices: []Choice{{
			Key:         ChoiceCompat,
			Label:       "Remove |safe, which had no effect here in v6 (keep the output HTML-escaped)",
			Description: "Renders separator and items HTML-escaped as in v6.",
			Edits:       removeSafeEdits(expr, 0),
		}, {
			Key:         ChoiceV8,
			Label:       "Remove |safe (|join escapes and returns safe HTML in v8)",
			Description: "Has the same effect in v8.",
			Edits:       removeSafeEdits(expr, 0),
		}},
	}
}

func findJoinFollowedBySafe(filters []syntax.FilterCall) (joinIdx, safeIdx int, betweenDropsSafe, ok bool) {
	for i := range len(filters) - 1 {
		if filters[i].Name != "join" {
			continue
		}
		state := filterSafetyState{safe: true}
		for j := i + 1; j < len(filters); j++ {
			if filters[j].Name == "join" {
				break
			}
			if filters[j].Name == "safe" {
				return i, j, !state.safe, true
			}
			state = stepFilterSafety(state, filters[j], false)
		}
	}
	return -1, -1, false, false
}

func buildJoinPlainSepFinding(expr *syntax.Expr, joinIdx int, joinFC, safeFC syntax.FilterCall, betweenDropsSafe bool) Finding {
	removeSafe := Edit{
		Span:    safeFC.Span,
		NewText: "",
		Scope:   expr.Span,
		Side:    SideReplace,
		Layer:   LayerExpr,
	}

	var v8Edits []Edit
	v8Label := "Remove redundant |safe (HTML-escape untrusted items in v8, safer against XSS)"
	v8Desc := "Drops |safe so untrusted sequence items are escaped while the plain separator stays unchanged."
	if betweenDropsSafe {
		v8Label = "Keep as-is (escape untrusted items in v8 while keeping trailing |safe for downstream filter)"
		v8Desc = "Leaves trailing |safe because an intervening filter clears safety."
	} else {
		v8Edits = []Edit{removeSafe}
	}

	var compatEdits []Edit
	if joinIdx == 0 || expr.Filters[joinIdx-1].Name != "safeseq" {
		preScope := syntax.Span{Start: expr.Span.Start, End: joinFC.PipeSpan.Start}
		compatEdits = append(compatEdits, Edit{
			Span:    syntax.Span{Start: joinFC.PipeSpan.Start, End: joinFC.PipeSpan.Start},
			NewText: "|safeseq",
			Scope:   preScope,
			Side:    SideClose,
			Layer:   LayerExpr,
		})
	}
	compatLabel := "Insert |safeseq before |join and remove trailing |safe (keep v6 raw HTML in string items)"
	if betweenDropsSafe {
		compatLabel = "Insert |safeseq before |join (keep v6 raw HTML in string items)"
	} else {
		compatEdits = append(compatEdits, removeSafe)
	}

	return Finding{
		RuleID:   "join-autoescape",
		Category: escapeCategory,
		Severity: SeverityPrompt,
		Span:     expr.Span,
		Summary:  "|join now HTML-escapes untrusted sequence items in v8 even when followed by |safe.",
		LongHelp: "In pongo2 v6, |join:...|safe left both the joined items and separator unescaped. In v8, |join escapes every item not individually marked safe and returns a safe string. Insert |safeseq before |join if items are trusted HTML strings, or drop |safe to keep v8 autoescaping.",
		Choices: []Choice{
			{
				Key:         ChoiceV8,
				Label:       v8Label,
				Description: v8Desc,
				Edits:       v8Edits,
			},
			{
				Key:         ChoiceCompat,
				Label:       compatLabel,
				Description: "Marks string sequence elements safe before joining so trusted HTML items render unescaped.",
				Edits:       compatEdits,
			},
		},
	}
}

func buildJoinVarNodeFinding(
	varNode *syntax.Node,
	expr *syntax.Expr,
	joinFC, safeFC syntax.FilterCall,
	rawArg, sepVar string,
	hasSafeseq, betweenDropsSafe bool,
) Finding {
	removeSafe := Edit{
		Span:    safeFC.Span,
		NewText: "",
		Scope:   expr.Span,
		Side:    SideReplace,
		Layer:   LayerExpr,
	}
	replaceArg := Edit{
		Span:    joinFC.Arg.Span,
		NewText: sepVar,
		Scope:   joinFC.Span,
		Side:    SideReplace,
		Layer:   LayerExpr,
	}
	withWrap := wrapNodeEdits(varNode, fmt.Sprintf("with %s=%s|safe", sepVar, rawArg), "endwith", syntax.Span{})

	v8Edits := make([]Edit, 0, len(withWrap)+2)
	v8Edits = append(v8Edits, withWrap...)
	v8Edits = append(v8Edits, replaceArg)
	if !betweenDropsSafe {
		v8Edits = append(v8Edits, removeSafe)
	}

	isWholeVarExpr := varNode.Variable != nil && syntax.UnwrapParens(varNode.Variable.Expr) == expr
	var compatEdits []Edit
	var compatLabel, compatDesc string
	if isWholeVarExpr {
		autoWrap := wrapNodeEdits(varNode, "autoescape off", "endautoescape", syntax.Span{})
		compatEdits = make([]Edit, 0, len(autoWrap)+1)
		compatEdits = append(compatEdits, autoWrap...)
		compatEdits = append(compatEdits, removeSafe)
		compatLabel = "Wrap with {% autoescape off %} and drop |safe (exact v6 raw output for items and separator)"
		compatDesc = "Leaves both items and separator unescaped; only use when items are trusted HTML."
	} else {
		compatEdits = make([]Edit, 0, len(withWrap)+3)
		compatEdits = append(compatEdits, withWrap...)
		if !hasSafeseq {
			preScope := syntax.Span{Start: expr.Span.Start, End: joinFC.PipeSpan.Start}
			compatEdits = append(compatEdits, Edit{
				Span:    syntax.Span{Start: joinFC.PipeSpan.Start, End: joinFC.PipeSpan.Start},
				NewText: "|safeseq",
				Scope:   preScope,
				Side:    SideClose,
				Layer:   LayerExpr,
			})
		}
		compatEdits = append(compatEdits, replaceArg)
		if !betweenDropsSafe {
			compatEdits = append(compatEdits, removeSafe)
		}
		compatLabel = fmt.Sprintf("Wrap with {%% with %s=%s|safe %%} and add |safeseq (keeps sibling expressions escaped)", sepVar, rawArg)
		compatDesc = "Marks string items and separator safe without disabling autoescaping for sibling expressions."
	}

	return Finding{
		RuleID:   "join-autoescape",
		Category: escapeCategory,
		Severity: SeverityPrompt,
		Span:     expr.Span,
		Summary:  fmt.Sprintf("|join:%s|safe now HTML-escapes the separator and untrusted items in v8.", rawArg),
		LongHelp: fmt.Sprintf("In pongo2 v8, |join escapes its separator unless the separator value is marked safe, and |join:(%s|safe) is a syntax error. Use {%% with %s=%s|safe %%} to keep the separator raw while safely escaping items, or mark trusted items safe via |safeseq / {%% autoescape off %%}.", rawArg, sepVar, rawArg),
		Choices: []Choice{
			{
				Key:         ChoiceV8,
				Label:       fmt.Sprintf("Wrap with {%% with %s=%s|safe %%} and escape items (recommended, XSS-safe)", sepVar, rawArg),
				Description: "Keeps the separator unescaped while HTML-escaping untrusted sequence items.",
				Edits:       v8Edits,
			},
			{
				Key:         ChoiceCompat,
				Label:       compatLabel,
				Description: compatDesc,
				Edits:       compatEdits,
			},
			{
				Key:         ChoiceEscapeAll,
				Label:       "Remove |safe (HTML-escape both items and separator)",
				Description: "Drops |safe so both sequence items and the separator are HTML-escaped.",
				Edits:       []Edit{removeSafe},
			},
		},
	}
}

func buildJoinSetNodeFinding(
	setNode *syntax.Node,
	expr *syntax.Expr,
	joinFC, safeFC syntax.FilterCall,
	rawArg, sepVar string,
	hasSafeseq, betweenDropsSafe bool,
) Finding {
	removeSafe := Edit{
		Span:    safeFC.Span,
		NewText: "",
		Scope:   expr.Span,
		Side:    SideReplace,
		Layer:   LayerExpr,
	}
	setSepEdits := prependTagEdits(setNode, fmt.Sprintf("set %s = %s|safe", sepVar, rawArg))
	replaceArgEdit := Edit{
		Span:    joinFC.Arg.Span,
		NewText: sepVar,
		Scope:   joinFC.Span,
		Side:    SideReplace,
		Layer:   LayerExpr,
	}

	v8Edits := make([]Edit, 0, len(setSepEdits)+2)
	v8Edits = append(v8Edits, setSepEdits...)
	v8Edits = append(v8Edits, replaceArgEdit)
	if !betweenDropsSafe {
		v8Edits = append(v8Edits, removeSafe)
	}

	compatEdits := make([]Edit, 0, len(setSepEdits)+3)
	compatEdits = append(compatEdits, setSepEdits...)
	if !hasSafeseq {
		preScope := syntax.Span{Start: expr.Span.Start, End: joinFC.PipeSpan.Start}
		compatEdits = append(compatEdits, Edit{
			Span:    syntax.Span{Start: joinFC.PipeSpan.Start, End: joinFC.PipeSpan.Start},
			NewText: "|safeseq",
			Scope:   preScope,
			Side:    SideClose,
			Layer:   LayerExpr,
		})
	}
	compatEdits = append(compatEdits, replaceArgEdit)
	if !betweenDropsSafe {
		compatEdits = append(compatEdits, removeSafe)
	}

	return Finding{
		RuleID:   "join-autoescape",
		Category: escapeCategory,
		Severity: SeverityPrompt,
		Span:     expr.Span,
		Summary:  fmt.Sprintf("|join:%s|safe now HTML-escapes the separator and untrusted items in v8.", rawArg),
		LongHelp: fmt.Sprintf("Because {%% with %%} scopes {%% set %%} inside a child context, this rewrite binds {%% set %s = %s|safe %%} immediately before the tag so the joined string stays marked safe.", sepVar, rawArg),
		Choices: []Choice{
			{
				Key:         ChoiceV8,
				Label:       fmt.Sprintf("Bind {%% set %s = %s|safe %%} before the tag and escape items (recommended, XSS-safe)", sepVar, rawArg),
				Description: "Keeps the separator unescaped while HTML-escaping untrusted items and returning a safe string.",
				Edits:       v8Edits,
			},
			{
				Key:         ChoiceCompat,
				Label:       fmt.Sprintf("Bind {%% set %s = %s|safe %%} and add |safeseq (keep raw items and separator safe for later output)", sepVar, rawArg),
				Description: "Marks string items and separator safe so the value stays unescaped when rendered.",
				Edits:       compatEdits,
			},
			{
				Key:         ChoiceEscapeAll,
				Label:       "Remove |safe (HTML-escape both items and separator)",
				Description: "Drops |safe so both items and separator are HTML-escaped.",
				Edits:       []Edit{removeSafe},
			},
		},
	}
}

func isKnownSafeSepVar(doc *syntax.Document, parentNodes []*syntax.Node, enclosing *syntax.Node, arg *syntax.Expr) bool {
	u := syntax.UnwrapParens(arg)
	if u == nil || u.Kind != syntax.ExprVar || len(u.Parts) != 0 {
		return false
	}
	name := u.Ident.Val

	// Check enclosing sibling {% set name = ... %} before enclosing, plus outer with/for/macro scopes.
	cur := enclosing
	for i := len(parentNodes) - 1; i >= 0; i-- {
		p := parentNodes[i]
		if p == nil || p.Kind != syntax.NodeTag || p.Tag == nil {
			continue
		}
		if p == cur {
			continue
		}
		if safe, found := findPrecedingSetSafety(p.Tag, cur, name); found {
			return safe
		}
		switch p.Tag.Kind {
		case syntax.TagWith:
			if p.Tag.With != nil {
				for j := len(p.Tag.With.Pairs) - 1; j >= 0; j-- {
					if p.Tag.With.Pairs[j].NameTok.Val == name {
						return isExprEffectivelySafe(p.Tag.With.Pairs[j].Value)
					}
				}
			}
		case syntax.TagFor:
			if p.Tag.For != nil && (p.Tag.For.KeyTok.Val == name || (p.Tag.For.ValTok != nil && p.Tag.For.ValTok.Val == name)) {
				return false
			}
		case syntax.TagMacro:
			return false
		default:
		}
		cur = p
	}
	if safe, found := findPrecedingSetSafetyInList(doc.Nodes, cur, name); found {
		return safe
	}
	return false
}

func findPrecedingSetSafety(tag *syntax.TagNode, target *syntax.Node, name string) (bool, bool) {
	if target == nil {
		return false, false
	}
	var lists [][]*syntax.Node
	if tag.Kind == syntax.TagAutoescape && tag.Autoescape != nil {
		lists = [][]*syntax.Node{tag.Autoescape.Body}
	} else {
		lists = tagChildNodeLists(tag)
	}
	for _, list := range lists {
		if safe, found := findPrecedingSetSafetyInList(list, target, name); found {
			return safe, true
		}
	}
	return false, false
}

func findPrecedingSetSafetyInList(nodes []*syntax.Node, target *syntax.Node, name string) (bool, bool) {
	targetIdx := -1
	for i, n := range nodes {
		if n == target {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		return false, false
	}
	for i := targetIdx - 1; i >= 0; i-- {
		n := nodes[i]
		if n != nil && n.Kind == syntax.NodeTag && n.Tag != nil && n.Tag.Kind == syntax.TagSet && n.Tag.Set != nil && n.Tag.Set.VarTok.Val == name {
			return isExprEffectivelySafe(n.Tag.Set.Value), true
		}
	}
	return false, false
}

func allocTempSepName(
	enclosing *syntax.Node,
	bound map[string]bool,
	docIdents map[string]bool,
	usedPerNode map[*syntax.Node]map[string]bool,
) string {
	used := usedPerNode[enclosing]
	if used == nil {
		used = make(map[string]bool)
		collectNodeIdents(enclosing, used)
		usedPerNode[enclosing] = used
	}
	name := "_sep"
	for n := 1; bound[name] || docIdents[name] || used[name]; n++ {
		name = "_pongo2_sep"
		if n > 1 {
			name += strconv.Itoa(n)
		}
	}
	used[name] = true
	return name
}

func collectDocIdents(doc *syntax.Document) map[string]bool {
	out := make(map[string]bool)
	syntax.Walk(doc, syntax.WalkOptions{},
		func(_ syntax.WalkContext, node *syntax.Node) {
			if node.Kind != syntax.NodeTag || node.Tag == nil {
				return
			}
			collectTagBoundIdents(node.Tag, out)
		},
		func(_ syntax.WalkContext, expr *syntax.Expr) {
			if expr.Kind == syntax.ExprVar && expr.Ident.Val != "" {
				out[expr.Ident.Val] = true
			}
		},
	)
	return out
}

func collectTagBoundIdents(tag *syntax.TagNode, out map[string]bool) {
	switch tag.Kind {
	case syntax.TagSet:
		if tag.Set != nil {
			out[tag.Set.VarTok.Val] = true
		}
	case syntax.TagWith:
		if tag.With != nil {
			for i := range tag.With.Pairs {
				out[tag.With.Pairs[i].NameTok.Val] = true
			}
		}
	case syntax.TagFor:
		if tag.For != nil {
			out[tag.For.KeyTok.Val] = true
			if tag.For.ValTok != nil {
				out[tag.For.ValTok.Val] = true
			}
		}
	case syntax.TagCycle:
		if tag.Cycle != nil && tag.Cycle.AsNameTok != nil {
			out[tag.Cycle.AsNameTok.Val] = true
		}
	case syntax.TagWidthRatio:
		if tag.WidthRatio != nil && tag.WidthRatio.AsNameTok != nil {
			out[tag.WidthRatio.AsNameTok.Val] = true
		}
	case syntax.TagMacro:
		if tag.Macro != nil {
			out[tag.Macro.NameTok.Val] = true
			for i := range tag.Macro.Params {
				out[tag.Macro.Params[i].NameTok.Val] = true
			}
		}
	case syntax.TagImport:
		if tag.Import != nil {
			for i := range tag.Import.Specs {
				if tag.Import.Specs[i].AliasTok != nil {
					out[tag.Import.Specs[i].AliasTok.Val] = true
				} else {
					out[tag.Import.Specs[i].NameTok.Val] = true
				}
			}
		}
	case syntax.TagIf, syntax.TagFilter, syntax.TagAutoescape, syntax.TagSpaceless,
		syntax.TagBlock, syntax.TagIfEqual, syntax.TagIfNotEqual, syntax.TagIfChanged,
		syntax.TagInclude, syntax.TagExtends, syntax.TagFirstof, syntax.TagSSI,
		syntax.TagLorem, syntax.TagNow, syntax.TagTemplateTag, syntax.TagUnknown:
	default:
	}
}

func collectNodeIdents(node *syntax.Node, out map[string]bool) {
	if node == nil {
		return
	}
	switch node.Kind {
	case syntax.NodeVariable:
		if node.Variable != nil {
			collectExprIdents(node.Variable.Expr, out)
		}
	case syntax.NodeTag:
		if node.Tag != nil && node.Tag.Kind == syntax.TagSet && node.Tag.Set != nil {
			out[node.Tag.Set.VarTok.Val] = true
			collectExprIdents(node.Tag.Set.Value, out)
		}
	case syntax.NodeText, syntax.NodeComment, syntax.NodeVerbatim, syntax.NodeCommentBlock:
	default:
	}
}

func collectExprIdents(expr *syntax.Expr, out map[string]bool) {
	if expr == nil {
		return
	}
	switch expr.Kind {
	case syntax.ExprVar:
		out[expr.Ident.Val] = true
		for i := range expr.Parts {
			part := &expr.Parts[i]
			switch part.Kind {
			case syntax.VarPartSubscript:
				collectExprIdents(part.Subscript, out)
			case syntax.VarPartCall:
				for _, arg := range part.Args {
					collectExprIdents(arg, out)
				}
				for j := range part.NamedArgs {
					collectExprIdents(part.NamedArgs[j].Value, out)
				}
			case syntax.VarPartField, syntax.VarPartIndex:
			default:
			}
		}
	case syntax.ExprFiltered:
		collectExprIdents(expr.Base, out)
		for i := range expr.Filters {
			if expr.Filters[i].Arg != nil {
				collectExprIdents(expr.Filters[i].Arg, out)
			}
		}
	case syntax.ExprLogicChain:
		for _, t := range expr.Terms {
			collectExprIdents(t, out)
		}
	case syntax.ExprNot:
		collectExprIdents(expr.Inner, out)
	case syntax.ExprParen:
		collectExprIdents(expr.Inner, out)
	case syntax.ExprRelChain:
		collectExprIdents(expr.Left, out)
		for i := range expr.Links {
			collectExprIdents(expr.Links[i].Right, out)
		}
	case syntax.ExprBinary:
		collectExprIdents(expr.Left, out)
		collectExprIdents(expr.Right, out)
	case syntax.ExprUnary:
		collectExprIdents(expr.Inner, out)
	case syntax.ExprList:
		for _, elem := range expr.Elems {
			collectExprIdents(elem, out)
		}
	case syntax.ExprString, syntax.ExprInt, syntax.ExprFloat, syntax.ExprBool:
	default:
	}
}

// ---------------------------------------------------------------------------
// Rule 4: linebreaks-autoescape (FILT-04)
// ---------------------------------------------------------------------------

func checkLinebreaksAutoescape(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape},
		func(_ syntax.WalkContext, node *syntax.Node) {
			if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagFilter || node.Tag.Filter == nil {
				return
			}
			for i := range node.Tag.Filter.Filters {
				fc := node.Tag.Filter.Filters[i]
				if fc.Name == "linebreaks" {
					findings = append(findings, linebreaksBehaviorWarning(fc.Span))
				}
			}
		},
		func(wctx syntax.WalkContext, expr *syntax.Expr) {
			if expr.Kind != syntax.ExprFiltered {
				return
			}
			role := roleOf(wctx, expr)
			for i := range expr.Filters {
				fc := expr.Filters[i]
				if fc.Name != "linebreaks" && fc.Name != "linebreaksbr" {
					continue
				}
				if fc.Name == "linebreaks" {
					findings = append(findings, linebreaksBehaviorWarning(fc.Span))
				}
				if !wctx.Autoescape {
					continue
				}
				if f, ok := buildHTMLGeneratingFilterPrompt(
					"linebreaks-autoescape",
					role,
					expr,
					i,
					"<p>/<br />",
					"In pongo2 v6, |linebreaks and |linebreaksbr did not escape their input and returned an unsafe string (so templates commonly wrote |linebreaks|safe). In v8, they HTML-escape untrusted input and mark the generated <p>/<br /> tags safe automatically.",
				); ok {
					findings = append(findings, f)
				}
			}
		},
	)
	return findings
}

func linebreaksBehaviorWarning(span syntax.Span) Finding {
	return Finding{
		RuleID:   "linebreaks-autoescape",
		Category: escapeCategory,
		Severity: SeverityWarn,
		Span:     span,
		Summary:  "|linebreaks now renders empty input \"\" as \"<p></p>\" and separates multiple paragraphs with \"\\n\\n\" instead of no separator.",
		LongHelp: "In pongo2 v6, \"\"|linebreaks returned \"\" and multi-paragraph output concatenated </p><p> directly. In v8, \"\"|linebreaks renders \"<p></p>\" (guard with {% if x %}{{ x|linebreaks }}{% endif %} if empty text must stay empty) and separates paragraphs with \"\\n\\n\".",
	}
}

// ---------------------------------------------------------------------------
// Rule 5: urlize-autoescape (FILT-05)
// ---------------------------------------------------------------------------

func checkURLizeAutoescape(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape},
		func(_ syntax.WalkContext, node *syntax.Node) {
			if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagFilter || node.Tag.Filter == nil {
				return
			}
			for i := range node.Tag.Filter.Filters {
				fc := node.Tag.Filter.Filters[i]
				if fc.Name == "urlize" || fc.Name == "urlizetrunc" {
					findings = append(findings, urlizeBehaviorWarning(fc))
				}
			}
		},
		func(wctx syntax.WalkContext, expr *syntax.Expr) {
			if expr.Kind != syntax.ExprFiltered {
				return
			}
			role := roleOf(wctx, expr)
			for i := range expr.Filters {
				fc := expr.Filters[i]
				if fc.Name != "urlize" && fc.Name != "urlizetrunc" {
					continue
				}
				findings = append(findings, urlizeBehaviorWarning(fc))
				if !wctx.Autoescape {
					continue
				}
				if f, ok := buildHTMLGeneratingFilterPrompt(
					"urlize-autoescape",
					role,
					expr,
					i,
					"<a>",
					"In pongo2 v6, |urlize and |urlizetrunc did not escape non-URL text and returned an unsafe string (so templates commonly wrote |urlize|safe). In v8, they HTML-escape non-URL text unless the input is already |safe and return safe HTML.",
				); ok {
					findings = append(findings, f)
				}
			}
		},
	)
	return findings
}

func urlizeBehaviorWarning(fc syntax.FilterCall) Finding {
	extra := ""
	if fc.Name == "urlize" && fc.Arg != nil && fc.Arg.Kind == syntax.ExprBool && !fc.Arg.BoolVal {
		extra = " Passing :false is blocked at runtime under sandbox modes that ban the safe filter or autoescape tag."
	}
	return Finding{
		RuleID:   "urlize-autoescape",
		Category: escapeCategory,
		Severity: SeverityWarn,
		Span:     fc.Span,
		Summary:  fmt.Sprintf("|%s now prefixes bare URLs with https:// (since v8.0.1), uses Unicode '…' truncation in urlizetrunc, and restricts |urlize:false under sandboxed sets.%s", fc.Name, extra),
		LongHelp: "In pongo2 v8.0.1+, scheme-less URLs such as www.example.com link to https:// instead of http://, |urlizetrunc truncates by runes with '…' instead of '...', and |urlize:false fails at runtime when the safe filter or autoescape tag is banned.",
	}
}

// hasEscapingFilter reports whether a filter escapes its input or, like
// |linebreaks and |urlize, adds markup.
func hasEscapingFilter(filters []syntax.FilterCall) bool {
	for _, fc := range filters {
		switch fc.Name {
		case "escape", "e", "linebreaks", "linebreaksbr", "urlize", "urlizetrunc":
			return true
		}
	}
	return false
}

// joinsUnsafeItems reports whether |join escapes the items of a list, which
// |safe doesn't mark safe in v8.
func joinsUnsafeItems(filters []syntax.FilterCall) bool {
	for i, fc := range filters {
		if fc.Name == "join" {
			return i == 0 || filters[i-1].Name != "safeseq"
		}
	}
	return false
}

// escapesLast reports whether |escape or |e is the last filter besides |safe.
func escapesLast(filters []syntax.FilterCall) bool {
	for i := len(filters) - 1; i >= 0; i-- {
		if name := filters[i].Name; name != "safe" {
			return name == "escape" || name == "e"
		}
	}
	return false
}

// buildHTMLGeneratingFilterPrompt builds the shared Prompt finding for
// linebreaks/linebreaksbr and urlize/urlizetrunc filter calls under autoescape ON.
func buildHTMLGeneratingFilterPrompt(
	ruleID string,
	role exprRole,
	expr *syntax.Expr,
	idx int,
	tagsDesc string,
	longHelp string,
) (Finding, bool) {
	if marksOnlyInputSafe(expr.Filters[idx:]) {
		return Finding{}, false // already done
	}
	if role != roleOutput {
		return buildHTMLFilterValuePrompt(ruleID, role, expr, idx, tagsDesc, longHelp)
	}
	fc := expr.Filters[idx]
	safeBefore := inputNeedsNoSafe(expr, idx)

	safeIdx := -1
	for j := idx + 1; j < len(expr.Filters); j++ {
		if expr.Filters[j].Name == "safe" {
			safeIdx = j
			break
		}
	}

	if safeIdx >= 0 {
		return buildHTMLFilterWithSafePrompt(ruleID, expr, idx, safeIdx, safeBefore, tagsDesc, longHelp)
	}

	// Bare |linebreaks / |urlize: v6 escaped the result once at the output.
	if marksValueSafe(expr.Filters) || containsSafe(expr.Base) {
		return Finding{}, false
	}
	if idx+1 < len(expr.Filters) {
		next := expr.Filters[idx+1].Name
		if next == "escape" || next == "e" {
			return Finding{}, false
		}
	}
	var compatEdits []Edit
	if !safeBefore {
		compatEdits = append(compatEdits, Edit{
			Span:    syntax.Span{Start: fc.PipeSpan.Start, End: fc.PipeSpan.Start},
			NewText: "|safe",
			Scope:   syntax.Span{Start: expr.Span.Start, End: fc.PipeSpan.Start},
			Side:    SideClose,
			Layer:   LayerExpr,
			// The rules for the other filters have to see this |safe.
			GuardSpan: expr.Span,
		})
	}
	compatEdits = append(compatEdits, escapeResultEdits(expr, idx, true)...)
	if len(compatEdits) == 0 {
		return Finding{}, false
	}

	return Finding{
		RuleID:   ruleID,
		Category: escapeCategory,
		Severity: SeverityPrompt,
		Span:     expr.Span,
		Summary:  fmt.Sprintf("|%s now returns safe HTML in v8, rendering generated %s tags instead of escaping them as in v6.", fc.Name, tagsDesc),
		LongHelp: longHelp,
		Choices: []Choice{
			{
				Key:         ChoiceV8,
				Label:       fmt.Sprintf("Keep as-is (renders %s as HTML while escaping input text)", tagsDesc),
				Description: "Adopts Django/v8 behavior where generated markup renders as HTML and untrusted input is escaped.",
			},
			{
				Key:         ChoiceCompat,
				Label:       fmt.Sprintf("Escape the result of |%s instead of its input (reproduces v6 escaped markup output)", fc.Name),
				Description: fmt.Sprintf("Keeps the input of |%s as it is and HTML-escapes the result, including the generated %s tags, once as in v6.", fc.Name, tagsDesc),
				Edits:       compatEdits,
			},
		},
	}, true
}

func buildHTMLFilterWithSafePrompt(
	ruleID string,
	expr *syntax.Expr,
	idx, safeIdx int,
	safeBefore bool,
	tagsDesc, longHelp string,
) (Finding, bool) {
	fc := expr.Filters[idx]
	safeFC := expr.Filters[safeIdx]

	betweenDropsSafe := !evalSubChainSafety(expr.Filters[idx+1 : safeIdx])
	afterDropsSafe := !evalSubChainSafety(expr.Filters[safeIdx+1:])

	// Input is already safe before fc and |safe at safeIdx is required after a
	// safe-dropping filter (e.g. x|safe|urlize|upper|safe): nothing to change here.
	if safeBefore && betweenDropsSafe {
		return Finding{}, false
	}

	removeSafe := Edit{
		Span:    safeFC.Span,
		NewText: "",
		Scope:   expr.Span,
		Side:    SideReplace,
		Layer:   LayerExpr,
	}
	appendEndSafe := Edit{
		Span:    syntax.Span{Start: expr.Span.End, End: expr.Span.End},
		NewText: "|safe",
		Scope:   expr.Span,
		Side:    SideClose,
		Layer:   LayerExpr,
	}

	var compatEdits []Edit
	compatLabel := fmt.Sprintf("Move |safe before |%s (trusted HTML input — exact v6 escaping)", fc.Name)
	if !safeBefore {
		preScope := syntax.Span{Start: expr.Span.Start, End: fc.PipeSpan.Start}
		compatEdits = append(compatEdits, Edit{
			Span:    syntax.Span{Start: fc.PipeSpan.Start, End: fc.PipeSpan.Start},
			NewText: "|safe",
			Scope:   preScope,
			Side:    SideClose,
			Layer:   LayerExpr,
		})
	} else {
		compatLabel = fmt.Sprintf("Remove redundant trailing |safe after |%s (input is already marked safe)", fc.Name)
	}
	if !betweenDropsSafe || afterDropsSafe {
		compatEdits = append(compatEdits, removeSafe)
	}
	if afterDropsSafe {
		compatEdits = append(compatEdits, appendEndSafe)
	}

	var v8Edits []Edit
	v8Label := fmt.Sprintf("Remove redundant trailing |safe (recommended for untrusted text; escapes input and renders %s)", tagsDesc)
	v8Desc := fmt.Sprintf("Drops trailing |safe; |%s already returns safe HTML in v8.", fc.Name)
	if !betweenDropsSafe || afterDropsSafe {
		v8Edits = []Edit{removeSafe}
	} else {
		v8Label = fmt.Sprintf("Keep as-is (escapes input before |%s while keeping trailing |safe after downstream filter)", fc.Name)
		v8Desc = "Leaves trailing |safe intact because an intervening filter clears safety."
	}

	return Finding{
		RuleID:   ruleID,
		Category: escapeCategory,
		Severity: SeverityPrompt,
		Span:     expr.Span,
		Summary:  fmt.Sprintf("|%s|safe now HTML-escapes its input in v8 (while rendering generated %s tags as HTML).", fc.Name, tagsDesc),
		LongHelp: longHelp,
		Choices: []Choice{
			{
				Key:         ChoiceV8,
				Label:       v8Label,
				Description: v8Desc,
				Edits:       v8Edits,
			},
			{
				Key:         ChoiceCompat,
				Label:       compatLabel,
				Description: fmt.Sprintf("Places |safe before |%s so trusted HTML in the input stays unescaped as in v6.", fc.Name),
				Edits:       compatEdits,
			},
		},
	}, true
}

func evalSubChainSafety(filters []syntax.FilterCall) bool {
	state := filterSafetyState{safe: true}
	for _, f := range filters {
		state = stepFilterSafety(state, f, false)
	}
	return state.safe
}

// ---------------------------------------------------------------------------
// Rule 6: truncate-html-autoescape (FILT-06)
// ---------------------------------------------------------------------------

func checkTruncateHTMLAutoescape(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape},
		func(_ syntax.WalkContext, node *syntax.Node) {
			if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagFilter || node.Tag.Filter == nil {
				return
			}
			for i := range node.Tag.Filter.Filters {
				fc := node.Tag.Filter.Filters[i]
				if fc.Name == "truncatechars_html" || fc.Name == "truncatewords_html" {
					findings = append(findings, truncateHTMLBehaviorWarning(fc))
				}
			}
		},
		func(wctx syntax.WalkContext, expr *syntax.Expr) {
			if expr.Kind != syntax.ExprFiltered {
				return
			}
			for i := range expr.Filters {
				fc := expr.Filters[i]
				if fc.Name != "truncatechars_html" && fc.Name != "truncatewords_html" {
					continue
				}
				findings = append(findings, truncateHTMLBehaviorWarning(fc))
				if !wctx.Autoescape {
					continue
				}
				if inputNeedsNoSafe(expr, i) {
					continue
				}
				if hasSafeFilterAfter(expr.Filters, i) {
					continue
				}

				if !v6RenderedRaw(wctx, expr, expr.Filters) {
					continue // v6 escaped the result as well
				}

				preScope := syntax.Span{Start: expr.Span.Start, End: fc.PipeSpan.Start}
				afterDropsSafe := !evalSubChainSafety(expr.Filters[i+1:])
				compatEdits := []Edit{
					{
						Span:    syntax.Span{Start: fc.PipeSpan.Start, End: fc.PipeSpan.Start},
						NewText: "|safe",
						Scope:   preScope,
						Side:    SideClose,
						Layer:   LayerExpr,
					},
				}
				compatLabel := fmt.Sprintf("Insert |safe before |%s (preserves v6 raw HTML output for trusted HTML)", fc.Name)
				if afterDropsSafe {
					compatEdits[0].GuardSpan = expr.Span
					compatEdits = append(compatEdits, Edit{
						Span:      syntax.Span{Start: expr.Span.End, End: expr.Span.End},
						NewText:   "|safe",
						Scope:     expr.Span,
						Side:      SideClose,
						Layer:     LayerExpr,
						GuardSpan: expr.Span,
					})
					compatLabel = fmt.Sprintf("Insert |safe before |%s and append trailing |safe (preserves v6 raw HTML output)", fc.Name)
				}
				findings = append(findings, Finding{
					RuleID:   "truncate-html-autoescape",
					Category: escapeCategory,
					Severity: SeverityPrompt,
					Span:     expr.Span,
					Summary:  fmt.Sprintf("|%s no longer marks untrusted input safe in v8, so HTML tags will be escaped unless |safe precedes it.", fc.Name),
					LongHelp: fmt.Sprintf("In pongo2 v6, |%s always returned a safe value even for untrusted input. In v8, it only preserves safety when the input is already marked safe. Insert |safe before |%s only if the input is trusted/sanitized HTML.", fc.Name, fc.Name),
					Choices: []Choice{
						{
							Key:         ChoiceCompat,
							Label:       compatLabel,
							Description: fmt.Sprintf("Marks the input safe right before |%s; only use when the HTML input is trusted.", fc.Name),
							Edits:       compatEdits,
						},
						{
							Key:         ChoiceV8,
							Label:       "Keep as-is (HTML-escape untrusted input in v8, safer against XSS)",
							Description: "Leaves the expression unchanged so untrusted input is HTML-escaped.",
						},
					},
				})
			}
		},
	)
	return findings
}

func hasSafeFilterAfter(filters []syntax.FilterCall, idx int) bool {
	for j := idx + 1; j < len(filters); j++ {
		if filters[j].Name == "safe" {
			return true
		}
	}
	return false
}

func truncateHTMLBehaviorWarning(fc syntax.FilterCall) Finding {
	return Finding{
		RuleID:   "truncate-html-autoescape",
		Category: escapeCategory,
		Severity: SeverityWarn,
		Span:     fc.Span,
		Summary:  fmt.Sprintf("|%s now uses Unicode ellipsis '…' instead of '...' and follows Django HTML tag closing rules.", fc.Name),
		LongHelp: "In pongo2 v8, truncatechars_html and truncatewords_html replace '...' with the single rune '…' (U+2026), count visible text runes, avoid closing HTML void elements, and match Django word splitting.",
	}
}

// ---------------------------------------------------------------------------
// Rule 7: escape-double-escape (FILT-12)
// ---------------------------------------------------------------------------

func checkEscapeDoubleEscape(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil,
		func(wctx syntax.WalkContext, expr *syntax.Expr) {
			if !wctx.Autoescape || expr.Kind != syntax.ExprFiltered || len(expr.Filters) == 0 {
				return
			}

			role := roleOf(wctx, expr)
			if role == roleBound {
				if evalFilterChainSafety(expr.Base, expr.Filters).safe && escapesLast(expr.Filters) {
					findings = append(findings, Finding{
						RuleID:   "escape-double-escape",
						Category: escapeCategory,
						Severity: SeverityWarn,
						Span:     expr.Span,
						Summary:  "A variable holding an escaped value is no longer escaped again in v8 when it is rendered.",
						LongHelp: "In pongo2 v6, {% set x = y|escape %}{{ x }} escaped y twice unless the output used {{ x|safe }}. In v8, |escape marks its result safe, so both render y escaped once.",
					})
				}
				return
			}
			if role != roleOutput {
				return
			}

			// Case A: |escape|safe or |e|safe (redundant trailing |safe).
			for i := range len(expr.Filters) - 1 {
				fc := expr.Filters[i]
				if fc.Name != "escape" && fc.Name != "e" {
					continue
				}
				next := expr.Filters[i+1]
				if next.Name != "safe" {
					continue
				}
				findings = append(findings, Finding{
					RuleID:   "escape-double-escape",
					Category: escapeCategory,
					Severity: SeverityPrompt,
					Span:     expr.Span,
					Summary:  fmt.Sprintf("|%s now marks its output safe in v8, making the following |safe redundant.", fc.Name),
					LongHelp: "In pongo2 v6, |escape and |e returned an unsafe string, so templates wrote |escape|safe to prevent double-escaping under autoescape. In v8, |escape and |e mark their output safe directly.",
					Choices: []Choice{
						{
							Key:         ChoiceV8,
							Label:       fmt.Sprintf("Remove redundant |safe after |%s", fc.Name),
							Description: fmt.Sprintf("Simplifies |%s|safe to |%s with identical single-escaped output.", fc.Name, fc.Name),
							Edits: []Edit{
								{
									Span:    next.Span,
									NewText: "",
									Scope:   expr.Span,
									Side:    SideReplace,
									Layer:   LayerExpr,
								},
							},
						},
						{
							Key:         ChoiceCompat,
							Label:       "Leave unchanged (identical runtime output in v8)",
							Description: "Keeps |safe in place without modifying the template.",
						},
					},
				})
				return
			}

			// Case B: |escape or |e whose result may still be safe at the output
			// (v6 escaped it again unless |safe appeared anywhere).
			if containsSafe(expr) {
				return
			}
			escIdx := -1
			for i := len(expr.Filters) - 1; i >= 0; i-- {
				if expr.Filters[i].Name == "escape" || expr.Filters[i].Name == "e" {
					escIdx = i
					break
				}
			}
			if escIdx < 0 || !safeMaySurvive(expr.Filters[escIdx+1:]) {
				return
			}
			escFC := expr.Filters[escIdx]
			pos, filter := doubleEscapeEdit(expr, escIdx)
			// Idempotency guard: never re-trigger on a trailing |escape that
			// compat rewrites append.
			if escIdx == len(expr.Filters)-1 && hasEscapingFilter(expr.Filters[:escIdx]) {
				return
			}

			findings = append(findings, Finding{
				RuleID:   "escape-double-escape",
				Category: escapeCategory,
				Severity: SeverityPrompt,
				Span:     expr.Span,
				Summary:  fmt.Sprintf("|%s now marks its output safe in v8 and escapes once instead of double-escaping as in v6.", escFC.Name),
				LongHelp: "In pongo2 v6, {{ x|escape }} under autoescape ON escaped twice (once in |escape and once at output). In v8, |escape marks the result safe so it escapes once. Leave unchanged unless double-escaping was intentionally relied upon.",
				Choices: []Choice{
					{
						Key:         ChoiceV8,
						Label:       "Keep single-escaping in v8 (recommended; fixes v6 double-escaping bug)",
						Description: "Leaves the expression unchanged so HTML characters are escaped once.",
					},
					{
						Key:         ChoiceCompat,
						Label:       "Add " + filter + " (reproduces v6 double-escaping)",
						Description: "Escapes the value a second time to reproduce v6 double-escaped output.",
						Edits: []Edit{
							{
								Span:    syntax.Span{Start: pos, End: pos},
								NewText: filter,
								Scope:   syntax.Span{Start: expr.Span.Start, End: pos},
								Side:    SideClose,
								Layer:   LayerExpr,
							},
						},
					},
				},
			})
		},
	)
	return findings
}

// doubleEscapeEdit returns where to insert which filter so that the output of
// expr is escaped (again) after the filter at escIdx, whose result is safe.
func doubleEscapeEdit(expr *syntax.Expr, escIdx int) (pos int, filter string) {
	for _, fc := range expr.Filters[escIdx+1:] {
		if fc.Name == "add" {
			// Escaping the sum would escape the other operand twice as well.
			return expr.Filters[escIdx].Span.End, `|stringformat:"%s"`
		}
	}
	return expr.Span.End, "|escape"
}

// ---------------------------------------------------------------------------
// Rule 8: cycle-autoescape (TAG-09)
// ---------------------------------------------------------------------------

func checkCycleAutoescape(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	namedCycles := make(map[string]bool)

	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape},
		func(wctx syntax.WalkContext, node *syntax.Node) {
			if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagCycle || node.Tag.Cycle == nil {
				return
			}
			cyc := node.Tag.Cycle
			if len(cyc.Args) == 0 {
				return
			}

			// Single-arg named cycle reference (e.g. {% cycle mycycle %}) advances
			// an earlier {% cycle ... as mycycle %}; never append |safe to it.
			if len(cyc.Args) == 1 && cyc.AsNameTok == nil {
				arg := syntax.UnwrapParens(cyc.Args[0])
				if arg != nil && arg.Kind == syntax.ExprVar && len(arg.Parts) == 0 && namedCycles[arg.Ident.Val] {
					return
				}
			}

			if cyc.AsNameTok != nil {
				namedCycles[cyc.AsNameTok.Val] = true
			}

			if !wctx.Autoescape {
				return
			}

			willAppendSafe := make([]bool, len(cyc.Args))
			for i, arg := range cyc.Args {
				willAppendSafe[i] = cycleArgNeedsSafePrompt(arg)
			}

			var edits []Edit
			hasLogicArg := false
			for i, arg := range cyc.Args {
				if !willAppendSafe[i] {
					continue
				}
				var guard syntax.Span
				if u := syntax.UnwrapParens(arg); u != nil && u.Kind == syntax.ExprLogicChain {
					guard = arg.Span
					hasLogicArg = true
				}
				if needsParensForFilter(arg) {
					if i > 0 && !willAppendSafe[i-1] {
						edits = append(edits, guardPrevTagArgEdits(node.Tag, arg.Span.Start)...)
					}
					edits = append(edits,
						Edit{
							Span:      syntax.Span{Start: arg.Span.Start, End: arg.Span.Start},
							NewText:   "(",
							Scope:     arg.Span,
							Side:      SideOpen,
							Layer:     LayerExpr,
							GuardSpan: guard,
						},
						Edit{
							Span:      syntax.Span{Start: arg.Span.End, End: arg.Span.End},
							NewText:   ")|safe",
							Scope:     arg.Span,
							Side:      SideClose,
							Layer:     LayerExpr,
							GuardSpan: guard,
						},
					)
				} else {
					edits = append(edits, Edit{
						Span:      syntax.Span{Start: arg.Span.End, End: arg.Span.End},
						NewText:   "|safe",
						Scope:     arg.Span,
						Side:      SideClose,
						Layer:     LayerExpr,
						GuardSpan: guard,
					})
				}
			}
			if len(edits) == 0 {
				return
			}

			findings = append(findings, Finding{
				RuleID:       "cycle-autoescape",
				Category:     escapeCategory,
				Severity:     SeverityPrompt,
				Span:         node.Span,
				deferToInner: hasLogicArg,
				Summary:      "{% cycle %} output (and cycle variables bound with 'as') is now HTML-autoescaped in v8.",
				LongHelp:     "In pongo2 v6, {% cycle %} wrote values directly without HTML escaping. In v8, cycle output and 'as' variables are autoescaped unless each trusted HTML item is marked |safe.",
				Choices: []Choice{
					{
						Key:         ChoiceCompat,
						Label:       "Append |safe to affected cycle arguments (keep v6 raw HTML output — only if trusted)",
						Description: "Marks affected cycle arguments with |safe so HTML markup renders unescaped.",
						Edits:       edits,
					},
					{
						Key:         ChoiceV8,
						Label:       "Keep v8 HTML autoescaping (recommended for untrusted values)",
						Description: "Leaves {% cycle %} unchanged so output is autoescaped against XSS.",
					},
				},
			})
		},
		nil,
	)
	return findings
}

func cycleArgNeedsSafePrompt(arg *syntax.Expr) bool {
	if arg == nil {
		return false
	}
	if syntax.IsProvablyBool(arg) {
		return false
	}
	if !exprMayContainHTML(arg) {
		return false
	}
	if isExprEffectivelySafe(arg) || exprHasFilterNamed(arg, "safe") {
		return false
	}
	return true
}

// ---------------------------------------------------------------------------
// Rule 9: filter-tag-autoescape (TAG-10)
// ---------------------------------------------------------------------------

func checkFilterTagAutoescape(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape},
		func(wctx syntax.WalkContext, node *syntax.Node) {
			if !wctx.Autoescape || node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagFilter {
				return
			}
			ft := node.Tag.Filter
			if ft == nil || len(ft.Filters) == 0 {
				return
			}
			last := ft.Filters[len(ft.Filters)-1]
			if last.Name == "safe" {
				return
			}
			if evalFilterTagSafety(ft.Filters).safe {
				return
			}

			filtersSpan := syntax.Span{Start: ft.Filters[0].Span.Start, End: last.Span.End}
			dropping := firstFilterTagDropper(ft.Filters)
			hasDynArg := filterTagHasDynamicArg(ft.Filters)

			longHelp := "In pongo2 v6, {% filter %} wrote the filtered result without an extra HTML escape pass. In v8, the rendered body starts marked safe (and upper/lower/title/linebreaks/escape preserve it), but filters that drop safety cause the entire block output to be HTML-escaped."
			if hasDynArg {
				longHelp += " Caution: one or more filters take a dynamic variable argument; appending |safe will also leave any HTML inside that argument unescaped."
			}

			findings = append(findings, Finding{
				RuleID:   "filter-tag-autoescape",
				Category: escapeCategory,
				Severity: SeverityPrompt,
				Span:     node.Tag.OpenTag.Span,
				Summary:  fmt.Sprintf("{%% filter %%} ends in a chain whose safety is dropped by |%s, so v8 will HTML-escape the entire filtered block.", dropping),
				LongHelp: longHelp,
				Choices: []Choice{
					{
						Key:         ChoiceCompat,
						Label:       "Append |safe to {% filter %} chain (keep v6 unescaped block output)",
						Description: "Appends |safe after the last filter so rendered HTML inside the block is not escaped again.",
						Edits: []Edit{
							{
								Span:    syntax.Span{Start: last.Span.End, End: last.Span.End},
								NewText: "|safe",
								Scope:   filtersSpan,
								Side:    SideClose,
								Layer:   LayerExpr,
							},
						},
					},
					{
						Key:         ChoiceV8,
						Label:       "Keep v8 escaping of filtered block output",
						Description: "Leaves {% filter %} unchanged so v8 HTML-escapes the filtered result.",
					},
				},
			})
		},
		nil,
	)
	return findings
}

func firstFilterTagDropper(filters []syntax.FilterCall) string {
	state := filterSafetyState{safe: true}
	for _, fc := range filters {
		next := stepFilterSafety(state, fc, true)
		if !next.safe {
			return fc.Name
		}
		state = next
	}
	return filters[len(filters)-1].Name
}

func filterTagHasDynamicArg(filters []syntax.FilterCall) bool {
	for i := range filters {
		arg := syntax.UnwrapParens(filters[i].Arg)
		if arg == nil {
			continue
		}
		switch arg.Kind {
		case syntax.ExprString, syntax.ExprInt, syntax.ExprFloat, syntax.ExprBool:
		case syntax.ExprVar, syntax.ExprList, syntax.ExprLogicChain, syntax.ExprNot,
			syntax.ExprRelChain, syntax.ExprBinary, syntax.ExprUnary, syntax.ExprFiltered, syntax.ExprParen:
			return true
		default:
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Rule 10: autoescape-propagation (TAG-11)
// ---------------------------------------------------------------------------

func checkAutoescapePropagation(doc *syntax.Document, opts Options) []Finding {
	scopes := collectMacroScopes(doc)
	var findings []Finding

	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape},
		func(wctx syntax.WalkContext, node *syntax.Node) {
			// Only calls that ran with another mode in v6 are affected.
			targets := func(name string) bool {
				mode := opts.Autoescape
				switch scope, isMacro := scopes[name]; {
				case name == "block":
					mode = v6Autoescape(wctx.ParentNodes, blockScope(wctx.ParentNodes), mode)
				case isMacro:
					mode = v6Autoescape(wctx.ParentNodes, scope, mode)
				case name != includeTarget:
					return false
				}
				return mode != wctx.Autoescape
			}
			desc, canWrap, ok := autoescapePropagationTarget(node, targets)
			if !ok {
				return
			}
			enclosingMode, restoreMode, effectVerb := "off", "on", "disabling"
			if wctx.Autoescape {
				enclosingMode, restoreMode, effectVerb = "on", "off", "enabling"
			}

			summary := fmt.Sprintf("{%% autoescape %s %%} now propagates into %s in v8, %s HTML escaping inside it.", enclosingMode, desc, effectVerb)
			longHelp := fmt.Sprintf("In pongo2 v6, {%% include %%} and {%% ssi ... parsed %%} ignored an enclosing {%% autoescape %s %%} block, and so did macro calls and {{ block.Super }} if a {%% for %%}, {%% with %%} or macro lay between their definition and that block. In v8, {%% autoescape %s %%} always propagates into them.", enclosingMode, enclosingMode)

			if !canWrap {
				findings = append(findings, Finding{
					RuleID:   "autoescape-propagation",
					Category: escapeCategory,
					Severity: SeverityWarn,
					Span:     node.Span,
					Summary:  summary + " Manual adjustment needed because wrapping the entire tag/expression would also alter sibling expressions or filters.",
					LongHelp: longHelp + " Extract the call into a separate {% set %} wrapped in {% autoescape " + restoreMode + " %}...{% endautoescape %} if v6 isolation is required.",
				})
				return
			}

			findings = append(findings, Finding{
				RuleID:   "autoescape-propagation",
				Category: escapeCategory,
				Severity: SeverityPrompt,
				Span:     node.Span,
				Summary:  summary,
				LongHelp: longHelp + fmt.Sprintf(" Wrap with {%% autoescape %s %%}...{%% endautoescape %%} to restore v6 isolation, or leave unchanged to adopt v8 propagation.", restoreMode),
				Choices: []Choice{
					{
						Key:         ChoiceCompat,
						Label:       fmt.Sprintf("Wrap %s in {%% autoescape %s %%}...{%% endautoescape %%} (restore v6 isolation)", desc, restoreMode),
						Description: fmt.Sprintf("Restores HTML autoescape %s for this call/include so it behaves identically to v6.", restoreMode),
						Edits:       wrapNodeEdits(node, "autoescape "+restoreMode, "endautoescape", syntax.Span{}),
					},
					{
						Key:         ChoiceV8,
						Label:       fmt.Sprintf("Adopt v8 propagation (allow {%% autoescape %s %%} inside %s)", enclosingMode, desc),
						Description: "Leaves the template unchanged to adopt v8 autoescape propagation.",
					},
				},
			})
		},
		nil,
	)

	return findings
}

// propagationTargets reports whether the include tags, the macro or the
// block.Super of the given name ran with another autoescape mode in v6.
type propagationTargets func(name string) bool

// includeTarget is the name for include and ssi tags among the propagation
// targets, next to the names of macros and "block" for block.Super.
const includeTarget = "include tag"

// collectMacroScopes returns the scopes that the macros of doc are defined or
// imported in: the innermost node with a context of its own, or nil.
func collectMacroScopes(doc *syntax.Document) map[string]*syntax.Node {
	scopes := make(map[string]*syntax.Node)
	syntax.Walk(doc, syntax.WalkOptions{},
		func(wctx syntax.WalkContext, node *syntax.Node) {
			if node.Kind != syntax.NodeTag || node.Tag == nil {
				return
			}
			switch {
			case node.Tag.Kind == syntax.TagMacro && node.Tag.Macro != nil:
				scopes[node.Tag.Macro.NameTok.Val] = innermostScope(wctx.ParentNodes)
			case node.Tag.Kind == syntax.TagImport && node.Tag.Import != nil:
				for i := range node.Tag.Import.Specs {
					spec := &node.Tag.Import.Specs[i]
					name := spec.NameTok.Val
					if spec.AliasTok != nil {
						name = spec.AliasTok.Val
					}
					scopes[name] = innermostScope(wctx.ParentNodes)
				}
			}
		},
		nil,
	)
	delete(scopes, "")
	return scopes
}

// hasOwnScope reports whether pongo2 v6 ran the body of node in a context of
// its own.
func hasOwnScope(node *syntax.Node) bool {
	if node == nil || node.Tag == nil {
		return false
	}
	kind := node.Tag.Kind
	return kind == syntax.TagFor || kind == syntax.TagWith || kind == syntax.TagMacro
}

// innermostScope returns the last of the nested nodes with a scope of its own,
// or nil.
func innermostScope(parents []*syntax.Node) *syntax.Node {
	for i := len(parents) - 1; i >= 0; i-- {
		if hasOwnScope(parents[i]) {
			return parents[i]
		}
	}
	return nil
}

// blockScope returns the scope that the innermost block among parents runs in.
func blockScope(parents []*syntax.Node) *syntax.Node {
	for i := len(parents) - 1; i >= 0; i-- {
		if parents[i] != nil && parents[i].Tag != nil && parents[i].Tag.Kind == syntax.TagBlock {
			return innermostScope(parents[:i])
		}
	}
	return nil
}

// v6Autoescape returns the autoescape mode that a macro defined in scope ran
// with in pongo2 v6 when it was called below parents: that of the scope, as an
// {% autoescape %} tag in a deeper scope did not change it.
func v6Autoescape(parents []*syntax.Node, scope *syntax.Node, mode bool) bool {
	reached := scope == nil
	for _, node := range parents {
		if node == nil || node.Tag == nil {
			continue
		}
		if hasOwnScope(node) {
			if reached {
				return mode
			}
			reached = node == scope
		}
		if node.Tag.Kind == syntax.TagAutoescape && node.Tag.Autoescape != nil {
			mode = node.Tag.Autoescape.Mode == "on"
		}
	}
	return mode
}

func autoescapePropagationTarget(node *syntax.Node, targets propagationTargets) (desc string, canWrap, ok bool) {
	switch node.Kind {
	case syntax.NodeTag:
		return tagAutoescapePropagationTarget(node.Tag, targets)
	case syntax.NodeVariable:
		if node.Variable != nil {
			if desc, direct := directPropagationTarget(node.Variable.Expr, targets); direct {
				return desc, true, true
			}
			if desc, found := exprHasPropagationTarget(node.Variable.Expr, targets); found {
				return desc, false, true
			}
		}
	case syntax.NodeText, syntax.NodeComment, syntax.NodeVerbatim, syntax.NodeCommentBlock:
	default:
	}
	return "", false, false
}

func tagAutoescapePropagationTarget(tag *syntax.TagNode, targets propagationTargets) (desc string, canWrap, ok bool) {
	if tag == nil {
		return "", false, false
	}
	switch tag.Kind {
	case syntax.TagInclude:
		return "{% include %}", true, targets(includeTarget)
	case syntax.TagSSI:
		if tag.SSI != nil && tag.SSI.ParsedTok != nil {
			return "{% ssi ... parsed %}", true, targets(includeTarget)
		}
	case syntax.TagSet:
		if tag.Set != nil {
			if desc, direct := directPropagationTarget(tag.Set.Value, targets); direct {
				return desc, true, true
			}
			if desc, found := exprHasPropagationTarget(tag.Set.Value, targets); found {
				return desc, false, true
			}
		}
	case syntax.TagWith:
		if tag.With != nil {
			for i := range tag.With.Pairs {
				if desc, found := exprHasPropagationTarget(tag.With.Pairs[i].Value, targets); found {
					return desc, false, true
				}
			}
		}
	case syntax.TagFirstof:
		if tag.Firstof != nil {
			if desc, found := exprSliceHasPropagationTarget(tag.Firstof.Args, targets); found {
				return desc, false, true
			}
		}
	case syntax.TagCycle:
		if tag.Cycle != nil {
			if desc, found := exprSliceHasPropagationTarget(tag.Cycle.Args, targets); found {
				return desc, false, true
			}
		}
	case syntax.TagIf:
		if tag.If != nil {
			for i := range tag.If.Branches {
				if desc, found := exprHasPropagationTarget(tag.If.Branches[i].Cond, targets); found {
					return desc, false, true
				}
			}
		}
	case syntax.TagFor, syntax.TagFilter, syntax.TagAutoescape,
		syntax.TagSpaceless, syntax.TagBlock, syntax.TagMacro,
		syntax.TagIfEqual, syntax.TagIfNotEqual, syntax.TagIfChanged,
		syntax.TagImport, syntax.TagExtends, syntax.TagWidthRatio,
		syntax.TagLorem, syntax.TagNow, syntax.TagTemplateTag, syntax.TagUnknown:
	default:
	}
	return "", false, false
}

func directPropagationTarget(expr *syntax.Expr, targets propagationTargets) (string, bool) {
	u := syntax.UnwrapParens(expr)
	if u == nil || u.Kind != syntax.ExprVar || len(u.Parts) != 1 {
		return "", false
	}
	if targets("block") && u.Ident.Val == "block" && u.Parts[0].Kind == syntax.VarPartField && u.Parts[0].IdentTok.Val == "Super" {
		return "block.Super", true
	}
	if u.Ident.Val != "block" && targets(u.Ident.Val) && u.Parts[0].Kind == syntax.VarPartCall {
		return fmt.Sprintf("macro %s()", u.Ident.Val), true
	}
	return "", false
}

func exprHasPropagationTarget(expr *syntax.Expr, targets propagationTargets) (string, bool) {
	if expr == nil {
		return "", false
	}
	switch expr.Kind {
	case syntax.ExprVar:
		return varExprHasPropagationTarget(expr, targets)
	case syntax.ExprFiltered:
		if desc, ok := exprHasPropagationTarget(expr.Base, targets); ok {
			return desc, true
		}
		for i := range expr.Filters {
			if desc, ok := exprHasPropagationTarget(expr.Filters[i].Arg, targets); ok {
				return desc, true
			}
		}
	case syntax.ExprLogicChain:
		return exprSliceHasPropagationTarget(expr.Terms, targets)
	case syntax.ExprNot, syntax.ExprParen, syntax.ExprUnary:
		return exprHasPropagationTarget(expr.Inner, targets)
	case syntax.ExprRelChain:
		return relChainHasPropagationTarget(expr, targets)
	case syntax.ExprBinary:
		if desc, ok := exprHasPropagationTarget(expr.Left, targets); ok {
			return desc, true
		}
		return exprHasPropagationTarget(expr.Right, targets)
	case syntax.ExprList:
		return exprSliceHasPropagationTarget(expr.Elems, targets)
	case syntax.ExprString, syntax.ExprInt, syntax.ExprFloat, syntax.ExprBool:
	default:
	}
	return "", false
}

func varExprHasPropagationTarget(expr *syntax.Expr, targets propagationTargets) (string, bool) {
	if targets("block") && expr.Ident.Val == "block" && len(expr.Parts) > 0 &&
		expr.Parts[0].Kind == syntax.VarPartField && expr.Parts[0].IdentTok.Val == "Super" {
		return "block.Super", true
	}
	if expr.Ident.Val != "block" && targets(expr.Ident.Val) && len(expr.Parts) > 0 && expr.Parts[0].Kind == syntax.VarPartCall {
		return fmt.Sprintf("macro %s()", expr.Ident.Val), true
	}
	return varPartsHavePropagationTarget(expr.Parts, targets)
}

func varPartsHavePropagationTarget(parts []syntax.VarPart, targets propagationTargets) (string, bool) {
	for i := range parts {
		part := &parts[i]
		switch part.Kind {
		case syntax.VarPartSubscript:
			if desc, ok := exprHasPropagationTarget(part.Subscript, targets); ok {
				return desc, true
			}
		case syntax.VarPartCall:
			if desc, ok := exprSliceHasPropagationTarget(part.Args, targets); ok {
				return desc, true
			}
			for j := range part.NamedArgs {
				if desc, ok := exprHasPropagationTarget(part.NamedArgs[j].Value, targets); ok {
					return desc, true
				}
			}
		case syntax.VarPartField, syntax.VarPartIndex:
		default:
		}
	}
	return "", false
}

func relChainHasPropagationTarget(expr *syntax.Expr, targets propagationTargets) (string, bool) {
	if desc, ok := exprHasPropagationTarget(expr.Left, targets); ok {
		return desc, true
	}
	for i := range expr.Links {
		if desc, ok := exprHasPropagationTarget(expr.Links[i].Right, targets); ok {
			return desc, true
		}
	}
	return "", false
}

func exprSliceHasPropagationTarget(exprs []*syntax.Expr, targets propagationTargets) (string, bool) {
	for _, e := range exprs {
		if desc, ok := exprHasPropagationTarget(e, targets); ok {
			return desc, true
		}
	}
	return "", false
}
