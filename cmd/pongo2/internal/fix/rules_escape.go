package fix

import (
	"fmt"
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
			Summary:  "|safe no longer applies to non-strings or survives container attribute/index traversal in v8",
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

			finalState := evalFilterChainSafety(expr.Base, expr.Filters)
			if finalState.safe {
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

type containerUse struct {
	varExpr    *syntax.Expr
	parentFilt *syntax.Expr // enclosing ExprFiltered when varExpr == parentFilt.Base
	ownerTag   *syntax.TagNode
	writable   bool
	alreadyOk  bool
}

func checkSafeContainerTraversal(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding

	// Case A: {% set u = expr|safe %} or {% with u = expr|safe %} followed by u.field / u[key].
	collectContainerTraversalNodes(doc.Nodes, opts.Autoescape, &findings)

	// Case B: |safe applied directly to a non-string literal (1|safe, 3.5|safe, true|safe, [...]|safe).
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

func collectContainerTraversalNodes(nodes []*syntax.Node, autoescape bool, findings *[]Finding) {
	for i, node := range nodes {
		if node == nil || node.Kind != syntax.NodeTag || node.Tag == nil {
			continue
		}
		collectContainerTraversalTag(node, nodes[i+1:], autoescape, findings)
	}
}

func collectContainerTraversalTag(node *syntax.Node, siblings []*syntax.Node, autoescape bool, findings *[]Finding) {
	tag := node.Tag
	if autoescape {
		collectSafeBindingsOnTag(node, tag, siblings, findings)
	}
	if tag.Kind == syntax.TagAutoescape {
		if tag.Autoescape != nil {
			collectContainerTraversalNodes(tag.Autoescape.Body, tag.Autoescape.Mode == "on", findings)
		}
		return
	}
	for _, body := range tagChildNodeLists(tag) {
		collectContainerTraversalNodes(body, autoescape, findings)
	}
}

func collectSafeBindingsOnTag(node *syntax.Node, tag *syntax.TagNode, siblings []*syntax.Node, findings *[]Finding) {
	switch tag.Kind {
	case syntax.TagSet:
		if tag.Set == nil {
			return
		}
		if safeFCs, bindExpr, ok := findSafeFiltersInChain(tag.Set.Value); ok {
			uses := findTraversedUses(tag.Set.VarTok.Val, siblings, true)
			if f, ok := buildContainerTraversalFinding(tag.Set.VarTok.Val, node.Span, bindExpr, safeFCs, uses); ok {
				*findings = append(*findings, f)
			}
		}
	case syntax.TagWith:
		if tag.With == nil {
			return
		}
		for p := range tag.With.Pairs {
			pair := &tag.With.Pairs[p]
			if safeFCs, bindExpr, ok := findSafeFiltersInChain(pair.Value); ok {
				uses := findTraversedUses(pair.NameTok.Val, tag.With.Body, true)
				if f, ok := buildContainerTraversalFinding(pair.NameTok.Val, pair.Span, bindExpr, safeFCs, uses); ok {
					*findings = append(*findings, f)
				}
			}
		}
	default:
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

func findSafeFiltersInChain(e *syntax.Expr) ([]syntax.FilterCall, *syntax.Expr, bool) {
	e = syntax.UnwrapParens(e)
	if e == nil || e.Kind != syntax.ExprFiltered || len(e.Filters) == 0 {
		return nil, nil, false
	}
	var safeFCs []syntax.FilterCall
	for i := range e.Filters {
		if e.Filters[i].Name != "safe" {
			continue
		}
		// Non-string literals directly with |safe are handled by Case B.
		if i == 0 && isNonStringLiteral(e.Base) {
			return nil, nil, false
		}
		safeFCs = append(safeFCs, e.Filters[i])
	}
	if len(safeFCs) == 0 {
		return nil, nil, false
	}
	return safeFCs, e, true
}

func findTraversedUses(varName string, scopeNodes []*syntax.Node, autoescape bool) []containerUse {
	var uses []containerUse
	scanNodesForTraversedUses(varName, scopeNodes, autoescape, &uses)
	return uses
}

func scanNodesForTraversedUses(varName string, nodes []*syntax.Node, autoescape bool, uses *[]containerUse) {
	for _, node := range nodes {
		if node == nil {
			continue
		}
		switch node.Kind {
		case syntax.NodeText, syntax.NodeComment, syntax.NodeVerbatim, syntax.NodeCommentBlock:
		case syntax.NodeVariable:
			if node.Variable != nil && autoescape {
				scanExprForTraversedUses(varName, node.Variable.Expr, nil, nil, false, false, uses)
			}
		case syntax.NodeTag:
			if node.Tag == nil {
				continue
			}
			if scanTagForTraversedUses(varName, node.Tag, autoescape, uses) {
				// Reassigned via {% set varName = ... %}; stop scanning remaining siblings.
				return
			}
		default:
		}
	}
}

// scanTagForTraversedUses scans tag expressions and bodies, returning true if
// varName was reassigned in the current sibling scope (via {% set %}).
func scanTagForTraversedUses(varName string, tag *syntax.TagNode, autoescape bool, uses *[]containerUse) bool {
	if autoescape {
		scanTagHeaderForTraversedUses(varName, tag, uses)
	}
	if tag.Kind == syntax.TagSet {
		return tag.Set != nil && tag.Set.VarTok.Val == varName
	}
	scanTagBodiesForTraversedUses(varName, tag, autoescape, uses)
	return false
}

func scanTagHeaderForTraversedUses(varName string, tag *syntax.TagNode, uses *[]containerUse) {
	switch tag.Kind {
	case syntax.TagSet:
		if tag.Set != nil {
			scanExprForTraversedUses(varName, tag.Set.Value, nil, tag, false, false, uses)
		}
	case syntax.TagWith:
		if tag.With != nil {
			scanNamedExprsForTraversedUses(varName, tag.With.Pairs, tag, uses)
		}
	case syntax.TagIf:
		if tag.If != nil {
			for i := range tag.If.Branches {
				scanExprForTraversedUses(varName, tag.If.Branches[i].Cond, nil, tag, true, false, uses)
			}
		}
	case syntax.TagFor:
		if tag.For != nil {
			scanExprForTraversedUses(varName, tag.For.Iter, nil, tag, false, false, uses)
		}
	case syntax.TagFilter:
		if tag.Filter != nil {
			for i := range tag.Filter.Filters {
				scanExprForTraversedUses(varName, tag.Filter.Filters[i].Arg, nil, tag, false, true, uses)
			}
		}
	case syntax.TagIfEqual, syntax.TagIfNotEqual:
		if tag.IfEqual != nil {
			scanExprForTraversedUses(varName, tag.IfEqual.Left, nil, tag, false, false, uses)
			scanExprForTraversedUses(varName, tag.IfEqual.Right, nil, tag, false, false, uses)
		}
	case syntax.TagIfChanged:
		if tag.IfChanged != nil {
			scanExprSliceForTraversedUses(varName, tag.IfChanged.Watched, tag, uses)
		}
	case syntax.TagFirstof:
		if tag.Firstof != nil {
			scanExprSliceForTraversedUses(varName, tag.Firstof.Args, tag, uses)
		}
	case syntax.TagCycle:
		if tag.Cycle != nil {
			scanExprSliceForTraversedUses(varName, tag.Cycle.Args, tag, uses)
		}
	case syntax.TagInclude:
		if tag.Include != nil {
			scanExprForTraversedUses(varName, tag.Include.Filename, nil, tag, false, false, uses)
			scanNamedExprsForTraversedUses(varName, tag.Include.WithPairs, tag, uses)
		}
	case syntax.TagWidthRatio:
		if tag.WidthRatio != nil {
			scanExprForTraversedUses(varName, tag.WidthRatio.Current, nil, tag, false, false, uses)
			scanExprForTraversedUses(varName, tag.WidthRatio.Max, nil, tag, false, false, uses)
			scanExprForTraversedUses(varName, tag.WidthRatio.Width, nil, tag, false, false, uses)
		}
	case syntax.TagAutoescape, syntax.TagSpaceless, syntax.TagBlock, syntax.TagMacro,
		syntax.TagImport, syntax.TagExtends, syntax.TagSSI, syntax.TagLorem,
		syntax.TagNow, syntax.TagTemplateTag, syntax.TagUnknown:
	default:
	}
}

func scanNamedExprsForTraversedUses(varName string, pairs []syntax.NamedExpr, ownerTag *syntax.TagNode, uses *[]containerUse) {
	for i := range pairs {
		scanExprForTraversedUses(varName, pairs[i].Value, nil, ownerTag, false, false, uses)
	}
}

func scanExprSliceForTraversedUses(varName string, exprs []*syntax.Expr, ownerTag *syntax.TagNode, uses *[]containerUse) {
	for _, e := range exprs {
		scanExprForTraversedUses(varName, e, nil, ownerTag, false, false, uses)
	}
}

func scanTagBodiesForTraversedUses(varName string, tag *syntax.TagNode, autoescape bool, uses *[]containerUse) {
	switch tag.Kind {
	case syntax.TagWith:
		if tag.With != nil && !namedExprsBind(tag.With.Pairs, varName) {
			scanNodesForTraversedUses(varName, tag.With.Body, autoescape, uses)
		}
	case syntax.TagAutoescape:
		if tag.Autoescape != nil {
			scanNodesForTraversedUses(varName, tag.Autoescape.Body, tag.Autoescape.Mode == "on", uses)
		}
	case syntax.TagFor:
		if tag.For != nil {
			shadowed := tag.For.KeyTok.Val == varName || (tag.For.ValTok != nil && tag.For.ValTok.Val == varName)
			if !shadowed {
				scanNodesForTraversedUses(varName, tag.For.Body, autoescape, uses)
			}
			scanNodesForTraversedUses(varName, tag.For.EmptyBody, autoescape, uses)
		}
	case syntax.TagMacro:
		// Macro bodies execute in their own isolated parameter scope.
	case syntax.TagIf, syntax.TagFilter, syntax.TagSpaceless, syntax.TagBlock,
		syntax.TagIfEqual, syntax.TagIfNotEqual, syntax.TagIfChanged:
		for _, body := range tagChildNodeLists(tag) {
			scanNodesForTraversedUses(varName, body, autoescape, uses)
		}
	case syntax.TagSet, syntax.TagImport, syntax.TagInclude, syntax.TagExtends,
		syntax.TagFirstof, syntax.TagCycle, syntax.TagWidthRatio, syntax.TagSSI,
		syntax.TagLorem, syntax.TagNow, syntax.TagTemplateTag, syntax.TagUnknown:
	default:
	}
}

func namedExprsBind(pairs []syntax.NamedExpr, varName string) bool {
	for i := range pairs {
		if pairs[i].NameTok.Val == varName {
			return true
		}
	}
	return false
}

func scanExprForTraversedUses(
	varName string,
	expr *syntax.Expr,
	parentFilt *syntax.Expr,
	ownerTag *syntax.TagNode,
	inCondition bool,
	inFilterArg bool,
	uses *[]containerUse,
) {
	if expr == nil {
		return
	}
	switch expr.Kind {
	case syntax.ExprVar:
		if expr.Ident.Val == varName && hasContainerTraversalPart(expr.Parts) {
			alreadyOk := parentFilt != nil && isExprEffectivelySafe(parentFilt)
			*uses = append(*uses, containerUse{
				varExpr:    expr,
				parentFilt: parentFilt,
				ownerTag:   ownerTag,
				writable:   !inCondition && !inFilterArg,
				alreadyOk:  alreadyOk,
			})
		}
		for i := range expr.Parts {
			part := &expr.Parts[i]
			switch part.Kind {
			case syntax.VarPartSubscript:
				// Subscript indices are lookup keys, not rendered HTML outputs.
				scanExprForTraversedUses(varName, part.Subscript, nil, ownerTag, true, false, uses)
			case syntax.VarPartCall:
				for _, arg := range part.Args {
					scanExprForTraversedUses(varName, arg, nil, ownerTag, false, false, uses)
				}
				for j := range part.NamedArgs {
					scanExprForTraversedUses(varName, part.NamedArgs[j].Value, nil, ownerTag, false, false, uses)
				}
			case syntax.VarPartField, syntax.VarPartIndex:
			default:
			}
		}
	case syntax.ExprFiltered:
		scanExprForTraversedUses(varName, expr.Base, expr, ownerTag, false, inFilterArg, uses)
		for i := range expr.Filters {
			if expr.Filters[i].Arg != nil {
				scanExprForTraversedUses(varName, expr.Filters[i].Arg, nil, ownerTag, false, true, uses)
			}
		}
	case syntax.ExprLogicChain:
		for _, term := range expr.Terms {
			scanExprForTraversedUses(varName, term, nil, ownerTag, inCondition, inFilterArg, uses)
		}
	case syntax.ExprNot:
		scanExprForTraversedUses(varName, expr.Inner, nil, ownerTag, inCondition, inFilterArg, uses)
	case syntax.ExprParen:
		scanExprForTraversedUses(varName, expr.Inner, nil, ownerTag, inCondition, inFilterArg, uses)
	case syntax.ExprRelChain:
		scanExprForTraversedUses(varName, expr.Left, nil, ownerTag, false, inFilterArg, uses)
		for i := range expr.Links {
			scanExprForTraversedUses(varName, expr.Links[i].Right, nil, ownerTag, false, inFilterArg, uses)
		}
	case syntax.ExprBinary:
		scanExprForTraversedUses(varName, expr.Left, nil, ownerTag, false, inFilterArg, uses)
		scanExprForTraversedUses(varName, expr.Right, nil, ownerTag, false, inFilterArg, uses)
	case syntax.ExprUnary:
		scanExprForTraversedUses(varName, expr.Inner, nil, ownerTag, false, inFilterArg, uses)
	case syntax.ExprList:
		for _, elem := range expr.Elems {
			scanExprForTraversedUses(varName, elem, nil, ownerTag, false, inFilterArg, uses)
		}
	case syntax.ExprString, syntax.ExprInt, syntax.ExprFloat, syntax.ExprBool:
	default:
	}
}

func hasContainerTraversalPart(parts []syntax.VarPart) bool {
	for i := range parts {
		switch parts[i].Kind {
		case syntax.VarPartField, syntax.VarPartIndex, syntax.VarPartSubscript:
			return true
		case syntax.VarPartCall:
		default:
		}
	}
	return false
}

func buildContainerTraversalFinding(
	varName string,
	findingSpan syntax.Span,
	bindExpr *syntax.Expr,
	safeFCs []syntax.FilterCall,
	uses []containerUse,
) (Finding, bool) {
	if len(uses) == 0 {
		return Finding{}, false
	}

	removeSafeEdits := make([]Edit, 0, len(safeFCs))
	for _, safeFC := range safeFCs {
		removeSafeEdits = append(removeSafeEdits, Edit{
			Span:    safeFC.Span,
			NewText: "",
			Scope:   bindExpr.Span,
			Side:    SideReplace,
			Layer:   LayerExpr,
		})
	}

	hasWritable := false
	compatEdits := make([]Edit, 0, len(removeSafeEdits)+len(uses)*2)
	compatEdits = append(compatEdits, removeSafeEdits...)
	for _, u := range uses {
		if !u.writable {
			continue
		}
		hasWritable = true
		if u.alreadyOk {
			continue
		}
		compatEdits = append(compatEdits, leafSafeEdits(u)...)
	}

	if !hasWritable {
		return Finding{
			RuleID:   "safe-container-traversal",
			Category: escapeCategory,
			Severity: SeverityWarn,
			Span:     findingSpan,
			Summary:  fmt.Sprintf("|safe on container %q no longer propagates through field or subscript access in v8.", varName),
			LongHelp: "In pongo2 v8, |safe only marks strings and fmt.Stringer values safe, and field/index traversal resets safety. Remove |safe from the container binding and mark individual trusted leaf string outputs |safe where rendered.",
		}, true
	}

	return Finding{
		RuleID:   "safe-container-traversal",
		Category: escapeCategory,
		Severity: SeverityPrompt,
		Span:     findingSpan,
		Summary:  fmt.Sprintf("|safe on %q no longer survives attribute or subscript traversal in v8; leaf accesses will be HTML-escaped.", varName),
		LongHelp: "In pongo2 v6, marking a container with |safe propagated safety through .field and [key] accesses. In v8, |safe ignores structs, maps, and slices and traversal resets the safe flag. Move |safe to trusted leaf string outputs or drop it to adopt autoescaping.",
		Choices: []Choice{
			{
				Key:         ChoiceCompat,
				Label:       fmt.Sprintf("Move |safe from %q binding to traversed leaf accesses (keep v6 raw HTML)", varName),
				Description: "Removes |safe from the container binding and appends |safe to each rendered field/subscript access.",
				Edits:       compatEdits,
			},
			{
				Key:         ChoiceV8,
				Label:       fmt.Sprintf("Remove ineffective |safe from %q binding (HTML-escape leaf accesses in v8)", varName),
				Description: "Drops |safe from the binding so traversed leaf values are autoescaped.",
				Edits:       removeSafeEdits,
			},
		},
	}, true
}

func leafSafeEdits(u containerUse) []Edit {
	target := u.varExpr
	wrapAddParens := false
	if u.parentFilt != nil {
		// Check whether adding |safe directly after varExpr stays safe through parentFilt.Filters.
		state := filterSafetyState{safe: true}
		for _, fc := range u.parentFilt.Filters {
			state = stepFilterSafety(state, fc, false)
		}
		if !state.safe {
			target = u.parentFilt
			if len(u.parentFilt.Filters) > 0 && u.parentFilt.Filters[len(u.parentFilt.Filters)-1].Name == "add" {
				wrapAddParens = true
			}
		}
	}
	if wrapAddParens {
		edits := make([]Edit, 0, 4)
		edits = append(edits, guardPrevTagArgEdits(u.ownerTag, target.Span.Start)...)
		edits = append(edits,
			Edit{
				Span:    syntax.Span{Start: target.Span.Start, End: target.Span.Start},
				NewText: "(",
				Scope:   target.Span,
				Side:    SideOpen,
				Layer:   LayerExpr,
				Order:   1,
			},
			Edit{
				Span:    syntax.Span{Start: target.Span.End, End: target.Span.End},
				NewText: ")|safe",
				Scope:   target.Span,
				Side:    SideClose,
				Layer:   LayerExpr,
				Order:   1,
			},
		)
		return edits
	}
	return []Edit{{
		Span:    syntax.Span{Start: target.Span.End, End: target.Span.End},
		NewText: "|safe",
		Scope:   target.Span,
		Side:    SideClose,
		Layer:   LayerExpr,
	}}
}

// ---------------------------------------------------------------------------
// Rule 3: join-autoescape (FILT-02)
// ---------------------------------------------------------------------------

func checkJoinAutoescape(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	usedPerNode := make(map[*syntax.Node]map[string]bool)
	var docIdents map[string]bool

	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil,
		func(wctx syntax.WalkContext, expr *syntax.Expr) {
			if !wctx.Autoescape || expr.Kind != syntax.ExprFiltered || len(expr.Filters) < 2 {
				return
			}

			joinIdx, safeIdx, betweenDropsSafe, ok := findJoinFollowedBySafe(expr.Filters)
			if !ok {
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
			var enclosing *syntax.Node
			if len(wctx.ParentNodes) > 0 {
				enclosing = wctx.ParentNodes[len(wctx.ParentNodes)-1]
			}
			if betweenDropsSafe && isKnownSafeSepVar(doc, wctx.ParentNodes, enclosing, joinFC.Arg) {
				// Separator is already bound to a safe value and trailing |safe is needed after a safe-dropping filter.
				return
			}

			rawArg := string(joinFC.Arg.Span.Slice(doc.Source))

			switch {
			case enclosing != nil && enclosing.Kind == syntax.NodeVariable:
				sepVar := allocTempSepName(enclosing, wctx.BoundVars, nil, usedPerNode)
				findings = append(findings, buildJoinVarNodeFinding(enclosing, expr, joinFC, safeFC, rawArg, sepVar, hasSafeseq, betweenDropsSafe))
			case enclosing != nil && enclosing.Kind == syntax.NodeTag && enclosing.Tag != nil && enclosing.Tag.Kind == syntax.TagSet:
				if docIdents == nil {
					docIdents = collectDocIdents(doc)
				}
				sepVar := allocTempSepName(enclosing, wctx.BoundVars, docIdents, usedPerNode)
				findings = append(findings, buildJoinSetNodeFinding(enclosing, expr, joinFC, safeFC, rawArg, sepVar, hasSafeseq, betweenDropsSafe))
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
		Summary:  fmt.Sprintf("|join:%s|safe inside {%% set %%} now HTML-escapes the separator and untrusted items in v8.", rawArg),
		LongHelp: fmt.Sprintf("Because {%% with %%} scopes {%% set %%} inside a child context, this rewrite binds {%% set %s = %s|safe %%} immediately before the assignment so the joined string stays marked safe when rendered later.", sepVar, rawArg),
		Choices: []Choice{
			{
				Key:         ChoiceV8,
				Label:       fmt.Sprintf("Bind {%% set %s = %s|safe %%} before assignment and escape items (recommended, XSS-safe)", sepVar, rawArg),
				Description: "Keeps the separator unescaped while HTML-escaping untrusted items and returning a safe string.",
				Edits:       v8Edits,
			},
			{
				Key:         ChoiceCompat,
				Label:       fmt.Sprintf("Bind {%% set %s = %s|safe %%} and add |safeseq (keep raw items and separator safe for later output)", sepVar, rawArg),
				Description: "Marks string items and separator safe so the assigned value stays unescaped when rendered later.",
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
		for k := range bound {
			used[k] = true
		}
		for k := range docIdents {
			used[k] = true
		}
		collectNodeIdents(enclosing, used)
		usedPerNode[enclosing] = used
	}

	if !used["_sep"] {
		used["_sep"] = true
		return "_sep"
	}
	if !used["_pongo2_sep"] {
		used["_pongo2_sep"] = true
		return "_pongo2_sep"
	}
	for n := 2; ; n++ {
		cand := fmt.Sprintf("_pongo2_sep%d", n)
		if !used[cand] {
			used[cand] = true
			return cand
		}
	}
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

// buildHTMLGeneratingFilterPrompt builds the shared Prompt finding for
// linebreaks/linebreaksbr and urlize/urlizetrunc filter calls under autoescape ON.
func buildHTMLGeneratingFilterPrompt(
	ruleID string,
	expr *syntax.Expr,
	idx int,
	tagsDesc string,
	longHelp string,
) (Finding, bool) {
	fc := expr.Filters[idx]
	safeBefore := evalFilterChainSafety(expr.Base, expr.Filters[:idx]).safe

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

	// Bare |linebreaks / |urlize without |safe before or after and not followed by |escape / |e.
	if safeBefore {
		return Finding{}, false
	}
	if idx+1 < len(expr.Filters) {
		next := expr.Filters[idx+1].Name
		if next == "escape" || next == "e" {
			return Finding{}, false
		}
	}
	// If a downstream filter already drops safety (e.g. |linebreaks|upper),
	// the output is already escaped in v8; appending |escape would double-escape.
	if idx+1 < len(expr.Filters) && !evalFilterChainSafety(expr.Base, expr.Filters).safe {
		return Finding{}, false
	}

	afterScope := syntax.Span{Start: expr.Span.Start, End: fc.Span.End}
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
				Label:       fmt.Sprintf("Append |escape after |%s (reproduces v6 escaped markup output)", fc.Name),
				Description: fmt.Sprintf("Appends |escape right after |%s so generated %s tags are HTML-escaped as in v6.", fc.Name, tagsDesc),
				Edits: []Edit{
					{
						Span:    syntax.Span{Start: fc.Span.End, End: fc.Span.End},
						NewText: "|escape",
						Scope:   afterScope,
						Side:    SideClose,
						Layer:   LayerExpr,
					},
				},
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
				if evalFilterChainSafety(expr.Base, expr.Filters[:i]).safe {
					continue
				}
				if hasSafeFilterAfter(expr.Filters, i) {
					continue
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

			// Case B: |escape or |e followed only by safety-preserving filters
			// (v6 double-escaped under autoescape ON unless |safe appeared anywhere).
			if wctx.InCondition {
				return
			}
			for i := range expr.Filters {
				if expr.Filters[i].Name == "safe" {
					return
				}
			}
			escIdx := -1
			for i := len(expr.Filters) - 1; i >= 0; i-- {
				if expr.Filters[i].Name == "escape" || expr.Filters[i].Name == "e" {
					escIdx = i
					break
				}
			}
			if escIdx < 0 || !evalSubChainSafety(expr.Filters[escIdx+1:]) {
				return
			}
			escFC := expr.Filters[escIdx]
			// Idempotency guard: never re-trigger on |escape|escape, |e|escape,
			// or |linebreaks|escape / |urlize|escape produced by compat rewrites.
			if escIdx > 0 {
				prev := expr.Filters[escIdx-1].Name
				if prev == "escape" || prev == "e" || prev == "linebreaks" ||
					prev == "linebreaksbr" || prev == "urlize" || prev == "urlizetrunc" {
					return
				}
			}

			escScope := syntax.Span{Start: expr.Span.Start, End: escFC.Span.End}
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
						Label:       fmt.Sprintf("Append |escape after |%s (reproduces v6 double-escaping)", escFC.Name),
						Description: "Appends a second |escape filter to reproduce v6 double-escaped output.",
						Edits: []Edit{
							{
								Span:    syntax.Span{Start: escFC.Span.End, End: escFC.Span.End},
								NewText: "|escape",
								Scope:   escScope,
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
	macros := collectDeclaredAndImportedMacros(doc)
	var findings []Finding

	wantSrc := syntax.EscapeExplicitOff
	enclosingMode := "off"
	restoreMode := "on"
	effectVerb := "disabling"
	if !opts.Autoescape {
		wantSrc = syntax.EscapeExplicitOn
		enclosingMode = "on"
		restoreMode = "off"
		effectVerb = "enabling"
	}

	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape},
		func(wctx syntax.WalkContext, node *syntax.Node) {
			if wctx.AutoescapeSrc != wantSrc {
				return
			}
			desc, canWrap, ok := autoescapePropagationTarget(node, macros)
			if !ok {
				return
			}

			summary := fmt.Sprintf("{%% autoescape %s %%} now propagates into %s in v8, %s HTML escaping inside it.", enclosingMode, desc, effectVerb)
			longHelp := fmt.Sprintf("In pongo2 v6, {%% include %%}, {%% ssi ... parsed %%}, macro calls, and {{ block.Super }} ignored an enclosing {%% autoescape %s %%} block and ran with the TemplateSet default (autoescape %s). In v8, {%% autoescape %s %%} propagates into them.", enclosingMode, restoreMode, enclosingMode)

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

func collectDeclaredAndImportedMacros(doc *syntax.Document) map[string]bool {
	macros := make(map[string]bool)
	syntax.Walk(doc, syntax.WalkOptions{},
		func(_ syntax.WalkContext, node *syntax.Node) {
			if node.Kind != syntax.NodeTag || node.Tag == nil {
				return
			}
			switch node.Tag.Kind {
			case syntax.TagMacro:
				if node.Tag.Macro != nil && node.Tag.Macro.NameTok.Val != "" {
					macros[node.Tag.Macro.NameTok.Val] = true
				}
			case syntax.TagImport:
				if node.Tag.Import != nil {
					for i := range node.Tag.Import.Specs {
						spec := &node.Tag.Import.Specs[i]
						if spec.AliasTok != nil && spec.AliasTok.Val != "" {
							macros[spec.AliasTok.Val] = true
						} else if spec.NameTok.Val != "" {
							macros[spec.NameTok.Val] = true
						}
					}
				}
			case syntax.TagIf, syntax.TagFor, syntax.TagFilter, syntax.TagAutoescape,
				syntax.TagSpaceless, syntax.TagWith, syntax.TagBlock, syntax.TagIfEqual,
				syntax.TagIfNotEqual, syntax.TagIfChanged, syntax.TagInclude,
				syntax.TagExtends, syntax.TagFirstof, syntax.TagCycle, syntax.TagSet,
				syntax.TagWidthRatio, syntax.TagSSI, syntax.TagLorem, syntax.TagNow,
				syntax.TagTemplateTag, syntax.TagUnknown:
			default:
			}
		},
		nil,
	)
	return macros
}

func autoescapePropagationTarget(node *syntax.Node, macros map[string]bool) (desc string, canWrap, ok bool) {
	switch node.Kind {
	case syntax.NodeTag:
		return tagAutoescapePropagationTarget(node.Tag, macros)
	case syntax.NodeVariable:
		if node.Variable != nil {
			if desc, direct := directPropagationTarget(node.Variable.Expr, macros); direct {
				return desc, true, true
			}
			if desc, found := exprHasPropagationTarget(node.Variable.Expr, macros); found {
				return desc, false, true
			}
		}
	case syntax.NodeText, syntax.NodeComment, syntax.NodeVerbatim, syntax.NodeCommentBlock:
	default:
	}
	return "", false, false
}

func tagAutoescapePropagationTarget(tag *syntax.TagNode, macros map[string]bool) (desc string, canWrap, ok bool) {
	if tag == nil {
		return "", false, false
	}
	switch tag.Kind {
	case syntax.TagInclude:
		return "{% include %}", true, true
	case syntax.TagSSI:
		if tag.SSI != nil && tag.SSI.ParsedTok != nil {
			return "{% ssi ... parsed %}", true, true
		}
	case syntax.TagSet:
		if tag.Set != nil {
			if desc, direct := directPropagationTarget(tag.Set.Value, macros); direct {
				return desc, true, true
			}
			if desc, found := exprHasPropagationTarget(tag.Set.Value, macros); found {
				return desc, false, true
			}
		}
	case syntax.TagWith:
		if tag.With != nil {
			for i := range tag.With.Pairs {
				if desc, found := exprHasPropagationTarget(tag.With.Pairs[i].Value, macros); found {
					return desc, false, true
				}
			}
		}
	case syntax.TagFirstof:
		if tag.Firstof != nil {
			if desc, found := exprSliceHasPropagationTarget(tag.Firstof.Args, macros); found {
				return desc, false, true
			}
		}
	case syntax.TagCycle:
		if tag.Cycle != nil {
			if desc, found := exprSliceHasPropagationTarget(tag.Cycle.Args, macros); found {
				return desc, false, true
			}
		}
	case syntax.TagIf:
		if tag.If != nil {
			for i := range tag.If.Branches {
				if desc, found := exprHasPropagationTarget(tag.If.Branches[i].Cond, macros); found {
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

func directPropagationTarget(expr *syntax.Expr, macros map[string]bool) (string, bool) {
	u := syntax.UnwrapParens(expr)
	if u == nil || u.Kind != syntax.ExprVar || len(u.Parts) != 1 {
		return "", false
	}
	if u.Ident.Val == "block" && u.Parts[0].Kind == syntax.VarPartField && u.Parts[0].IdentTok.Val == "Super" {
		return "block.Super", true
	}
	if macros[u.Ident.Val] && u.Parts[0].Kind == syntax.VarPartCall {
		return fmt.Sprintf("macro %s()", u.Ident.Val), true
	}
	return "", false
}

func exprHasPropagationTarget(expr *syntax.Expr, macros map[string]bool) (string, bool) {
	if expr == nil {
		return "", false
	}
	switch expr.Kind {
	case syntax.ExprVar:
		return varExprHasPropagationTarget(expr, macros)
	case syntax.ExprFiltered:
		if desc, ok := exprHasPropagationTarget(expr.Base, macros); ok {
			return desc, true
		}
		for i := range expr.Filters {
			if desc, ok := exprHasPropagationTarget(expr.Filters[i].Arg, macros); ok {
				return desc, true
			}
		}
	case syntax.ExprLogicChain:
		return exprSliceHasPropagationTarget(expr.Terms, macros)
	case syntax.ExprNot, syntax.ExprParen, syntax.ExprUnary:
		return exprHasPropagationTarget(expr.Inner, macros)
	case syntax.ExprRelChain:
		return relChainHasPropagationTarget(expr, macros)
	case syntax.ExprBinary:
		if desc, ok := exprHasPropagationTarget(expr.Left, macros); ok {
			return desc, true
		}
		return exprHasPropagationTarget(expr.Right, macros)
	case syntax.ExprList:
		return exprSliceHasPropagationTarget(expr.Elems, macros)
	case syntax.ExprString, syntax.ExprInt, syntax.ExprFloat, syntax.ExprBool:
	default:
	}
	return "", false
}

func varExprHasPropagationTarget(expr *syntax.Expr, macros map[string]bool) (string, bool) {
	if expr.Ident.Val == "block" && len(expr.Parts) > 0 &&
		expr.Parts[0].Kind == syntax.VarPartField && expr.Parts[0].IdentTok.Val == "Super" {
		return "block.Super", true
	}
	if macros[expr.Ident.Val] && len(expr.Parts) > 0 && expr.Parts[0].Kind == syntax.VarPartCall {
		return fmt.Sprintf("macro %s()", expr.Ident.Val), true
	}
	return varPartsHavePropagationTarget(expr.Parts, macros)
}

func varPartsHavePropagationTarget(parts []syntax.VarPart, macros map[string]bool) (string, bool) {
	for i := range parts {
		part := &parts[i]
		switch part.Kind {
		case syntax.VarPartSubscript:
			if desc, ok := exprHasPropagationTarget(part.Subscript, macros); ok {
				return desc, true
			}
		case syntax.VarPartCall:
			if desc, ok := exprSliceHasPropagationTarget(part.Args, macros); ok {
				return desc, true
			}
			for j := range part.NamedArgs {
				if desc, ok := exprHasPropagationTarget(part.NamedArgs[j].Value, macros); ok {
					return desc, true
				}
			}
		case syntax.VarPartField, syntax.VarPartIndex:
		default:
		}
	}
	return "", false
}

func relChainHasPropagationTarget(expr *syntax.Expr, macros map[string]bool) (string, bool) {
	if desc, ok := exprHasPropagationTarget(expr.Left, macros); ok {
		return desc, true
	}
	for i := range expr.Links {
		if desc, ok := exprHasPropagationTarget(expr.Links[i].Right, macros); ok {
			return desc, true
		}
	}
	return "", false
}

func exprSliceHasPropagationTarget(exprs []*syntax.Expr, macros map[string]bool) (string, bool) {
	for _, e := range exprs {
		if desc, ok := exprHasPropagationTarget(e, macros); ok {
			return desc, true
		}
	}
	return "", false
}
