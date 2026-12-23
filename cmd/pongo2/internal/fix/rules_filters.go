package fix

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

const (
	categoryFilter            = "filter"
	maxCharPaddingLimit       = 10000
	maxFloatformatDecimals    = 1000
	maxSmallWordwrapWidth     = 20
	wordwrapCharsPerWord      = 6
	minEstimatedWordwrapWidth = maxSmallWordwrapWidth + 4
)

// filterRules returns all v6-to-v8 filter semantic migration rules.
func filterRules() []Rule {
	return []Rule{
		{
			ID:       "add-filter",
			Category: categoryFilter,
			Severity: SeverityPrompt,
			Summary:  "Update |add: filters where v8 Django integer-parsing or empty-string fallback differs from v6 concatenation",
			Check:    checkAddFilter,
		},
		{
			ID:       "yesno-two-args",
			Category: categoryFilter,
			Severity: SeverityPrompt,
			Summary:  "Update 2-argument |yesno:\"a,b\" where v8 maps nil to the second option instead of \"maybe\"",
			Check:    checkYesnoTwoArgs,
		},
		{
			ID:       "rjust-negative",
			Category: categoryFilter,
			Severity: SeverityPrompt,
			Summary:  "Rewrite negative |rjust:-N to |ljust:N and warn on padding widths above 10,000",
			Check:    checkRjustNegative,
		},
		{
			ID:       "floatformat-empty-arg",
			Category: categoryFilter,
			Severity: SeverityPrompt,
			Summary:  "Fix |floatformat:\"\" runtime errors and warn on >1000 decimals or rounding changes",
			Check:    checkFloatformat,
		},
		{
			ID:       "urlencode-arg",
			Category: categoryFilter,
			Severity: SeverityPrompt,
			Summary:  "Review |urlencode:arg (now honored in v8) and warn on %20 vs + space encoding",
			Check:    checkUrlencode,
		},
		{
			ID:       "wordwrap-width",
			Category: categoryFilter,
			Severity: SeverityPrompt,
			Summary:  "Update |wordwrap:N from v6 word count to v8 character column width",
			Check:    checkWordwrap,
		},
		{
			ID:       "removetags-invalid-arg",
			Category: categoryFilter,
			Severity: SeverityPrompt,
			Summary:  "Fix space-separated |removetags args and warn on invalid tag names or striptags/removetags behavior changes",
			Check:    checkRemovetagsAndStriptags,
		},
		{
			ID:       "stringformat-validation",
			Category: categoryFilter,
			Severity: SeverityWarn,
			Summary:  "Warn on |stringformat verbs rejected or altered by v8 hardening",
			Check:    checkStringformat,
		},
		{
			ID:       "truncate-ellipsis",
			Category: categoryFilter,
			Severity: SeverityWarn,
			Summary:  "Warn that |truncatechars and |truncatewords now use Unicode ellipsis (…) instead of \"...\"",
			Check:    checkTruncateEllipsis,
		},
		{
			ID:       "strict-int-filters",
			Category: categoryFilter,
			Severity: SeverityWarn,
			Summary:  "Warn that |length_is and |divisibleby now reject nil, floats, and non-integer inputs",
			Check:    checkStrictIntFilters,
		},
		{
			ID:       "filter-output-changes",
			Category: categoryFilter,
			Severity: SeverityWarn,
			Summary:  "Warn on output formatting changes across built-in filters migrated in v8",
			Check:    checkFilterOutputChanges,
		},
	}
}

// walkFilterCalls invokes fn for every FilterCall in both expression filter
// chains (with owning expr and filter index) and {% filter ... %} tags (with
// expr == nil).
func walkFilterCalls(
	doc *syntax.Document,
	opts Options,
	fn func(ctx syntax.WalkContext, fc syntax.FilterCall, expr *syntax.Expr, idx int),
) {
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape},
		func(ctx syntax.WalkContext, node *syntax.Node) {
			if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagFilter || node.Tag.Filter == nil {
				return
			}
			for i := range node.Tag.Filter.Filters {
				fn(ctx, node.Tag.Filter.Filters[i], nil, i)
			}
		},
		func(ctx syntax.WalkContext, expr *syntax.Expr) {
			if expr.Kind != syntax.ExprFiltered {
				return
			}
			for i := range expr.Filters {
				fn(ctx, expr.Filters[i], expr, i)
			}
		},
	)
}

func checkAddFilter(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, nil, func(ctx syntax.WalkContext, expr *syntax.Expr) {
		if expr.Kind != syntax.ExprFiltered {
			return
		}
		// In v6, -1|add:x was -(1|add:x): unary-minus-filter has to settle the
		// sign first.
		if expr.Base != nil && expr.Base.SignTok != nil && expr.Base.SignTok.Val == "-" {
			return
		}
		for i := range expr.Filters {
			fc := expr.Filters[i]
			if fc.Name != "add" || fc.Arg == nil || fc.PipeSpan.IsEmpty() || fc.ColonSpan.IsEmpty() {
				continue
			}
			if i == 0 && addIsProvablyUnchanged(expr.Base, fc.Arg) {
				continue
			}

			prefixScope := syntax.Span{Start: expr.Base.Span.Start, End: fc.Span.End}
			needsParens := addNeedsOuterParens(ctx, expr, i)

			var edits []Edit
			if needsParens {
				edits = append(edits, guardPrevTagArgEditsFromCtx(ctx, prefixScope.Start)...)
				edits = append(edits, Edit{
					Span:    syntax.Span{Start: prefixScope.Start, End: prefixScope.Start},
					NewText: "(",
					Scope:   prefixScope,
					Side:    SideOpen,
					Layer:   LayerExpr,
					Order:   -1,
				})
			}
			edits = append(edits, Edit{
				Span:    syntax.Span{Start: fc.PipeSpan.Start, End: fc.ColonSpan.End},
				NewText: " + ",
				Scope:   prefixScope,
				Side:    SideReplace,
				Layer:   LayerExpr,
			})
			if needsParens {
				edits = append(edits, Edit{
					Span:    syntax.Span{Start: prefixScope.End, End: prefixScope.End},
					NewText: ")",
					Scope:   prefixScope,
					Side:    SideClose,
					Layer:   LayerExpr,
					Order:   -1,
				})
			}

			findings = append(findings, Finding{
				RuleID:   "add-filter",
				Category: categoryFilter,
				Severity: SeverityPrompt,
				Span:     prefixScope,
				Summary:  "|add: in v8 parses integer strings numerically and returns \"\" for mismatched types instead of v6 string concatenation.",
				LongHelp: "In pongo2 v6, |add: added two numbers and concatenated everything else via String(). " +
					"In v8 (matching Django), |add: parses integer strings (e.g. \"1\"|add:\"2\" -> 3, \"10\"|add:5 -> 15) " +
					"and returns \"\" when types are incompatible (e.g. 5|add:\"test\" -> \"\", \"1.5\"|add:1 -> \"\"). " +
					"The + operator in v8 still concatenates strings with numbers.",
				Choices: []Choice{
					{
						Key:         ChoiceCompat,
						Label:       "Replace |add: with + operator (preserve v6 string concatenation)",
						Description: "Rewrites X|add:Y to X + Y (parenthesized when needed for precedence).",
						Edits:       edits,
					},
					{
						Key:         ChoiceV8,
						Label:       "Keep |add: (adopt v8 Django semantics)",
						Description: "Leaves |add: unchanged; integer strings sum numerically and mismatched types yield \"\".",
					},
				},
			})
		}
	})
	return findings
}

func addIsProvablyUnchanged(base, arg *syntax.Expr) bool {
	x := syntax.UnwrapParens(base)
	y := syntax.UnwrapParens(arg)
	if syntax.IsNumericLiteral(x) && syntax.IsNumericLiteral(y) {
		return true
	}
	xs, xStr := syntax.IsStringLiteral(x)
	ys, yStr := syntax.IsStringLiteral(y)
	if xStr && yStr && (!isPyIntString(xs) || !isPyIntString(ys)) {
		return true
	}
	return false
}

// isPyIntString mirrors pongo2 v8's parsePyInt so add-filter detects string
// literals that v8 parses as integers.
func isPyIntString(s string) bool {
	s = strings.TrimSpace(s)
	sign := ""
	if s != "" && (s[0] == '+' || s[0] == '-') {
		sign, s = s[:1], s[1:]
	}
	if s == "" || s[0] == '_' || s[len(s)-1] == '_' || strings.Contains(s, "__") {
		return false
	}
	digits := strings.ReplaceAll(s, "_", "")
	for i := range len(digits) {
		if digits[i] < '0' || digits[i] > '9' {
			return false
		}
	}
	_, err := strconv.Atoi(sign + digits)
	return err == nil
}

func addNeedsOuterParens(ctx syntax.WalkContext, expr *syntax.Expr, filterIdx int) bool {
	if filterIdx < len(expr.Filters)-1 {
		return true
	}
	for j := range filterIdx {
		if expr.Filters[j].Name == "safe" {
			return true
		}
	}
	if ctx.InTag == syntax.TagCycle {
		return true
	}
	if len(ctx.ParentExprs) == 0 {
		return false
	}
	parent := ctx.ParentExprs[len(ctx.ParentExprs)-1]
	switch parent.Kind {
	case syntax.ExprUnary, syntax.ExprNot:
		return true
	case syntax.ExprBinary:
		switch parent.OpTok.Val {
		case "*", "/", "%", "^":
			return true
		case "+", "-":
			return parent.Right == expr
		default:
			return false
		}
	case syntax.ExprRelChain:
		for i := range parent.Links {
			if isOrderedOp(parent.Links[i].OpTok.Val) {
				return true
			}
		}
		return false
	case syntax.ExprLogicChain, syntax.ExprFiltered,
		syntax.ExprParen, syntax.ExprVar, syntax.ExprString,
		syntax.ExprInt, syntax.ExprFloat, syntax.ExprBool, syntax.ExprList:
		return false
	default:
		return false
	}
}

func checkYesnoTwoArgs(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	walkFilterCalls(doc, opts, func(_ syntax.WalkContext, fc syntax.FilterCall, _ *syntax.Expr, _ int) {
		if fc.Name != "yesno" || fc.Arg == nil || fc.Arg.Kind != syntax.ExprString {
			return
		}
		if strings.Count(fc.Arg.StringTok.Decoded, ",") != 1 {
			return
		}

		insertPos := fc.Arg.StringTok.InnerSpan.End
		findings = append(findings, Finding{
			RuleID:   "yesno-two-args",
			Category: categoryFilter,
			Severity: SeverityPrompt,
			Span:     fc.Span,
			Summary:  "2-argument |yesno:\"a,b\" now maps nil to the second option instead of \"maybe\".",
			LongHelp: "In pongo2 v6, |yesno:\"a,b\" defaulted its third (nil) option to \"maybe\". " +
				"In v8 (matching Django), nil falls back to the second option (\"b\"). " +
				"Appending ,maybe preserves exact v6 output for nil values.",
			Choices: []Choice{
				{
					Key:         ChoiceCompat,
					Label:       "Append ,maybe to preserve v6 nil behavior",
					Description: "Inserts ,maybe before the closing quote while preserving quote style.",
					Edits: []Edit{
						{
							Span:    syntax.Span{Start: insertPos, End: insertPos},
							NewText: ",maybe",
							Scope:   fc.Arg.StringTok.InnerSpan,
							Side:    SideClose,
							Layer:   LayerExpr,
						},
					},
				},
				{
					Key:         ChoiceV8,
					Label:       "Keep 2-argument |yesno (adopt v8/Django nil -> second option)",
					Description: "Leaves the filter unchanged so nil renders the second option.",
				},
			},
		})
	})
	return findings
}

func checkRjustNegative(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	walkFilterCalls(doc, opts, func(_ syntax.WalkContext, fc syntax.FilterCall, _ *syntax.Expr, _ int) {
		switch fc.Name {
		case "rjust", "ljust", "center":
		default:
			return
		}
		if fc.Arg == nil {
			return
		}

		val, neg, ok, overflow := parseSignedIntLiteral(fc.Arg)
		if !ok {
			return
		}

		if fc.Name == "rjust" && neg && (overflow || val < 0) {
			argExpr := syntax.UnwrapParens(fc.Arg)
			if argExpr != nil && argExpr.SignTok != nil {
				findings = append(findings, Finding{
					RuleID:   "rjust-negative",
					Category: categoryFilter,
					Severity: SeverityPrompt,
					Span:     fc.Span,
					Summary:  "Negative |rjust:-N leaves the value unchanged in v8 instead of left-aligning like v6.",
					LongHelp: "In pongo2 v6, |rjust:-N passed a negative width to fmt.Sprintf (\"%-Ns\"), which left-aligned the value. " +
						"In v8, negative widths on |rjust leave the string unchanged. Replacing |rjust:-N with |ljust:N reproduces v6 left-alignment.",
					Choices: []Choice{
						{
							Key:         ChoiceCompat,
							Label:       "Replace negative |rjust:-N with |ljust:N (preserve v6 left-alignment)",
							Description: "Rewrites rjust to ljust and removes the leading minus sign.",
							Edits: []Edit{
								{
									Span:    fc.NameSpan,
									NewText: "ljust",
									Scope:   fc.Span,
									Side:    SideReplace,
									Layer:   LayerExpr,
								},
								{
									Span:    syntax.Span{Start: argExpr.SignTok.Span.Start, End: argExpr.NumTok.Span.Start},
									NewText: "",
									Scope:   fc.Span,
									Side:    SideReplace,
									Layer:   LayerExpr,
								},
							},
						},
						{
							Key:         ChoiceV8,
							Label:       "Keep |rjust:-N (v8 leaves value unchanged)",
							Description: "Leaves the filter unchanged; negative widths become a no-op in v8.",
						},
					},
				})
			}
			if overflow || val < -maxCharPaddingLimit {
				findings = append(findings, makePaddingLimitWarning(fc))
			}
			return
		}

		if !neg && (overflow || val > maxCharPaddingLimit) {
			findings = append(findings, makePaddingLimitWarning(fc))
		}
	})
	return findings
}

func makePaddingLimitWarning(fc syntax.FilterCall) Finding {
	return Finding{
		RuleID:   "rjust-negative",
		Category: categoryFilter,
		Severity: SeverityWarn,
		Span:     fc.Span,
		Summary:  fmt.Sprintf("|%s width exceeds v8's 10,000-character padding limit and will fail at runtime.", fc.Name),
		LongHelp: "In pongo2 v8, |rjust, |ljust, and |center cap padding at 10,000 characters and return an execution error if exceeded. " +
			"Reduce the width to 10,000 or less.",
	}
}

func checkFloatformat(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	walkFilterCalls(doc, opts, func(_ syntax.WalkContext, fc syntax.FilterCall, _ *syntax.Expr, _ int) {
		if fc.Name != "floatformat" {
			return
		}

		if fc.Arg != nil && fc.Arg.Kind == syntax.ExprString && fc.Arg.StringTok.Decoded == "" && !fc.ColonSpan.IsEmpty() {
			findings = append(findings, Finding{
				RuleID:   "floatformat-empty-arg",
				Category: categoryFilter,
				Severity: SeverityPrompt,
				Span:     fc.Span,
				Summary:  "|floatformat:\"\" is now a runtime error in v8 (v6 treated empty arg as 0 decimals).",
				LongHelp: "In pongo2 v6, |floatformat:\"\" parsed the empty argument as 0 decimals. " +
					"In v8, an empty string argument returns an execution error (\"floatformat argument must not be empty\"). " +
					"Use |floatformat:0 to round to an integer or |floatformat for the default (-1).",
				Choices: []Choice{
					{
						Key:         ChoiceCompat,
						Label:       "Replace empty argument with 0 (|floatformat:0)",
						Description: "Rewrites |floatformat:\"\" to |floatformat:0 (closest to v6 decimals=0).",
						Edits: []Edit{
							{
								Span:    fc.Arg.Span,
								NewText: "0",
								Scope:   fc.Span,
								Side:    SideReplace,
								Layer:   LayerExpr,
							},
						},
					},
					{
						Key:         ChoiceV8,
						Label:       "Remove empty argument (|floatformat default -1)",
						Description: "Removes :\"\" so |floatformat uses the default (-1).",
						Edits: []Edit{
							{
								Span:    syntax.Span{Start: fc.ColonSpan.Start, End: fc.Arg.Span.End},
								NewText: "",
								Scope:   fc.Span,
								Side:    SideReplace,
								Layer:   LayerExpr,
							},
						},
					},
				},
			})
			return
		}

		if floatformatExceedsLimit(fc.Arg) {
			findings = append(findings, Finding{
				RuleID:   "floatformat-empty-arg",
				Category: categoryFilter,
				Severity: SeverityWarn,
				Span:     fc.Span,
				Summary:  "|floatformat decimal count exceeds v8's +/-1000 limit and will fail at runtime.",
				LongHelp: "In pongo2 v8, |floatformat rejects precision values above 1000 or below -1000 with an execution error. " +
					"Reduce the decimal count to the [-1000, 1000] range.",
			})
			return
		}

		findings = append(findings, Finding{
			RuleID:   "floatformat-empty-arg",
			Category: categoryFilter,
			Severity: SeverityWarn,
			Span:     fc.Span,
			Summary:  "|floatformat changed in v8: half-up rounding, \"-0.00\" -> \"0.00\", and non-numeric inputs return \"\".",
			LongHelp: "In pongo2 v8 (matching Django), |floatformat uses exact decimal half-up rounding instead of IEEE-754 half-to-even, " +
				"strips negative zero signs (\"-0.00\" -> \"0.00\"), returns \"\" for non-numeric inputs (v6 returned \"0\"), " +
				"returns input unchanged on non-integer arguments, and formats booleans as 1/0.",
		})
	})
	return findings
}

func floatformatExceedsLimit(arg *syntax.Expr) bool {
	if arg == nil {
		return false
	}
	if val, _, ok, overflow := parseSignedIntLiteral(arg); ok {
		return overflow || val > maxFloatformatDecimals || val < -maxFloatformatDecimals
	}
	if s, ok := syntax.IsStringLiteral(syntax.UnwrapParens(arg)); ok {
		trimmed := strings.TrimSpace(s)
		trimmed = strings.TrimRight(trimmed, "gu")
		if trimmed == "" {
			return false
		}
		n, err := strconv.ParseInt(trimmed, 10, 64)
		if errors.Is(err, strconv.ErrRange) {
			return true
		}
		if err == nil {
			return n > maxFloatformatDecimals || n < -maxFloatformatDecimals
		}
	}
	return false
}

func checkUrlencode(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	walkFilterCalls(doc, opts, func(_ syntax.WalkContext, fc syntax.FilterCall, _ *syntax.Expr, _ int) {
		if fc.Name != "urlencode" && fc.Name != "iriencode" {
			return
		}

		if fc.Name == "urlencode" && fc.Arg != nil && !fc.ColonSpan.IsEmpty() && !isEmptyStringLiteral(fc.Arg) {
			findings = append(findings, Finding{
				RuleID:   "urlencode-arg",
				Category: categoryFilter,
				Severity: SeverityPrompt,
				Span:     fc.Span,
				Summary:  "|urlencode:arg now honors its safe-characters argument in v8 (v6 ignored it).",
				LongHelp: "In pongo2 v6, |urlencode ignored any argument and escaped all non-unreserved characters. " +
					"In v8 (matching Django), ASCII characters in the argument (for example \"/\") are left unescaped. " +
					"Remove the argument if you relied on v6 escaping those characters.",
				Choices: []Choice{
					{
						Key:         ChoiceCompat,
						Label:       "Remove argument to match v6 (|urlencode)",
						Description: "Removes :arg so characters listed in arg continue to be percent-encoded.",
						Edits: []Edit{
							{
								Span:    syntax.Span{Start: fc.ColonSpan.Start, End: fc.Arg.Span.End},
								NewText: "",
								Scope:   fc.Span,
								Side:    SideReplace,
								Layer:   LayerExpr,
							},
						},
					},
					{
						Key:         ChoiceV8,
						Label:       "Keep |urlencode:arg (adopt v8/Django safe-character list)",
						Description: "Leaves the argument in place so v8 leaves those ASCII characters unescaped.",
					},
				},
			})
		}

		findings = append(findings, Finding{
			RuleID:   "urlencode-arg",
			Category: categoryFilter,
			Severity: SeverityWarn,
			Span:     fc.Span,
			Summary:  fmt.Sprintf("|%s now encodes spaces as %%20 instead of + in v8.", fc.Name),
			LongHelp: "In pongo2 v6, |urlencode and |iriencode used url.QueryEscape, which encoded spaces as '+'. " +
				"In v8 (RFC 3986 / Django), spaces encode as '%20'. Verify any downstream URL parsers or tests expecting '+'.",
		})
	})
	return findings
}

func isEmptyStringLiteral(e *syntax.Expr) bool {
	s, ok := syntax.IsStringLiteral(syntax.UnwrapParens(e))
	return ok && s == ""
}

func checkWordwrap(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	walkFilterCalls(doc, opts, func(_ syntax.WalkContext, fc syntax.FilterCall, _ *syntax.Expr, _ int) {
		if fc.Name != "wordwrap" {
			return
		}

		if fc.Arg != nil {
			if val, neg, ok, overflow := parseSignedIntLiteral(fc.Arg); ok && !neg && !overflow && val > 0 && val <= maxSmallWordwrapWidth {
				estWidth := max(val*wordwrapCharsPerWord, minEstimatedWordwrapWidth)
				label := fmt.Sprintf("Use estimated character column width %d (%d words * %d chars)", estWidth, val, wordwrapCharsPerWord)
				if val*wordwrapCharsPerWord < minEstimatedWordwrapWidth {
					label = fmt.Sprintf("Use estimated character column width %d (minimum column width for %d words)", estWidth, val)
				}
				findings = append(findings, Finding{
					RuleID:   "wordwrap-width",
					Category: categoryFilter,
					Severity: SeverityPrompt,
					Span:     fc.Span,
					Summary:  fmt.Sprintf("|wordwrap:%d changed from %d words per line (v6) to %d characters per line (v8).", val, val, val),
					LongHelp: "In pongo2 v6, |wordwrap:N wrapped text every N words and collapsed whitespace. " +
						"In v8 (matching Django), N is the maximum character column width per line and existing newlines are preserved. " +
						"A small argument such as 5 now wraps every 5 characters instead of every 5 words.",
					Choices: []Choice{
						{
							Key:         ChoiceCompat,
							Label:       label,
							Description: fmt.Sprintf("Rewrites |wordwrap:%d to |wordwrap:%d as an approximate character width.", val, estWidth),
							Edits: []Edit{
								{
									Span:    fc.Arg.Span,
									NewText: strconv.FormatInt(estWidth, 10),
									Scope:   fc.Span,
									Side:    SideReplace,
									Layer:   LayerExpr,
								},
							},
						},
						{
							Key:         ChoiceV8,
							Label:       fmt.Sprintf("Keep |wordwrap:%d (wrap at %d characters)", val, val),
							Description: "Leaves the argument unchanged to adopt v8 character-column wrapping.",
						},
					},
				})
				return
			}
		}

		findings = append(findings, Finding{
			RuleID:   "wordwrap-width",
			Category: categoryFilter,
			Severity: SeverityWarn,
			Span:     fc.Span,
			Summary:  "|wordwrap changed from word count (v6) to character column width (v8).",
			LongHelp: "In pongo2 v6, |wordwrap:N wrapped every N words. In v8 (matching Django), N is the character column width " +
				"and existing line breaks are preserved. Review the argument value to make sure it expresses character width.",
		})
	})
	return findings
}

func checkRemovetagsAndStriptags(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	walkFilterCalls(doc, opts, func(_ syntax.WalkContext, fc syntax.FilterCall, expr *syntax.Expr, _ int) {
		switch fc.Name {
		case "removetags":
			findings = append(findings, analyzeRemovetags(fc, expr))
		case "striptags":
			findings = append(findings, Finding{
				RuleID:   "removetags-invalid-arg",
				Category: categoryFilter,
				Severity: SeverityWarn,
				Span:     fc.Span,
				Summary:  "|striptags in v8 preserves non-tag '<' sequences (e.g. \"1 < 2\") and enforces a 50-pass convergence cap.",
				LongHelp: "In pongo2 v8, |striptags strips tags iteratively (returning an error if input does not converge within 50 passes), " +
					"handles quoted '>' in attributes, removes NUL bytes, and no longer strips non-tag '<' text such as \"1 < 2 and 3 > 2\".",
			})
		}
	})
	return findings
}

func analyzeRemovetags(fc syntax.FilterCall, expr *syntax.Expr) Finding {
	if fc.Arg != nil && fc.Arg.Kind == syntax.ExprString {
		decoded := fc.Arg.StringTok.Decoded
		if invalid, reason := checkRemovetagsLiteral(decoded); invalid {
			fields := strings.Fields(decoded)
			if len(fields) >= 2 && allValidHTMLTagNames(fields) {
				commaList := strings.Join(fields, ",")
				choices := []Choice{
					{
						Key:         ChoiceV8,
						Label:       fmt.Sprintf("Convert to comma-separated tag list %q", commaList),
						Description: "Replaces the space-separated tag list with valid comma-separated tag names.",
						Edits: []Edit{
							{
								Span:    fc.Arg.StringTok.InnerSpan,
								NewText: commaList,
								Scope:   fc.Span,
								Side:    SideReplace,
								Layer:   LayerExpr,
							},
						},
					},
				}
				if expr != nil {
					choices = append(choices, Choice{
						Key:         ChoiceCompat,
						Label:       fmt.Sprintf("Remove dead |removetags:%q filter (matched zero tags in v6)", decoded),
						Description: "Removes the filter to preserve v6 behavior where space-separated tag lists matched no tags.",
						Edits: []Edit{
							{
								Span:    fc.Span,
								NewText: "",
								Scope:   expr.Span,
								Side:    SideReplace,
								Layer:   LayerExpr,
							},
						},
					})
				}
				choices = append(choices, Choice{
					Key:         ChoiceSkip,
					Label:       "Leave unchanged for manual edit",
					Description: "Keeps the existing argument unchanged (will fail at runtime in v8).",
				})
				return Finding{
					RuleID:   "removetags-invalid-arg",
					Category: categoryFilter,
					Severity: SeverityPrompt,
					Span:     fc.Span,
					Summary:  fmt.Sprintf("|removetags argument %q uses spaces instead of commas and will error in v8.", decoded),
					LongHelp: "In pongo2 v8, |removetags validates every comma-separated tag name against ^[a-zA-Z][a-zA-Z0-9]*$ " +
						"and returns \"invalid tag name in 'removetags'-filter\" on whitespace-separated lists. " +
						"In v6, a space-separated list was treated as a single invalid tag name and stripped nothing; " +
						"note also that v8 |removetags no longer trims surrounding whitespace and strips tags case-insensitively with attributes.",
					Choices: choices,
				}
			}
			return Finding{
				RuleID:   "removetags-invalid-arg",
				Category: categoryFilter,
				Severity: SeverityWarn,
				Span:     fc.Span,
				Summary:  fmt.Sprintf("|removetags argument %q is invalid in v8 (%s) and will fail at runtime.", decoded, reason),
				LongHelp: "In pongo2 v8, each comma-separated tag name in |removetags must match ^[a-zA-Z][a-zA-Z0-9]*$ " +
					"(letters and digits starting with a letter). Hyphens, wildcards, punctuation, and empty tag lists are rejected or ineffective.",
			}
		}
	}

	return Finding{
		RuleID:   "removetags-invalid-arg",
		Category: categoryFilter,
		Severity: SeverityWarn,
		Span:     fc.Span,
		Summary:  "|removetags in v8 no longer trims surrounding whitespace and now strips tags case-insensitively with attributes.",
		LongHelp: "In pongo2 v6, |removetags called strings.TrimSpace on the result, matched tag names case-sensitively, " +
			"and skipped tags with attributes. In v8, surrounding whitespace is preserved, matching is case-insensitive with attributes, " +
			"and non-converging input errors after 100 iterations.",
	}
}

func checkRemovetagsLiteral(s string) (bool, string) {
	if strings.TrimSpace(s) == "" {
		return true, "empty tag list"
	}
	parts := strings.Split(s, ",")
	validCount := 0
	for _, part := range parts {
		tag := strings.TrimSpace(part)
		if tag == "" {
			continue
		}
		if !isValidHTMLTagName(tag) {
			return true, fmt.Sprintf("tag name %q fails ^[a-zA-Z][a-zA-Z0-9]*$", tag)
		}
		validCount++
	}
	if validCount == 0 {
		return true, "empty tag list"
	}
	return false, ""
}

func allValidHTMLTagNames(tags []string) bool {
	for _, tag := range tags {
		if !isValidHTMLTagName(tag) {
			return false
		}
	}
	return true
}

func isValidHTMLTagName(s string) bool {
	if s == "" {
		return false
	}
	c0 := s[0]
	if (c0 < 'a' || c0 > 'z') && (c0 < 'A' || c0 > 'Z') {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && !isDigit {
			return false
		}
	}
	return true
}

func checkStringformat(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	walkFilterCalls(doc, opts, func(_ syntax.WalkContext, fc syntax.FilterCall, _ *syntax.Expr, _ int) {
		if fc.Name != "stringformat" || fc.Arg == nil || fc.Arg.Kind != syntax.ExprString {
			return
		}
		format := fc.Arg.StringTok.Decoded
		invalidReason, hasTypeVerb := inspectStringformatLiteral(format)
		if invalidReason != "" {
			findings = append(findings, Finding{
				RuleID:   "stringformat-validation",
				Category: categoryFilter,
				Severity: SeverityWarn,
				Span:     fc.Span,
				Summary:  fmt.Sprintf("|stringformat format %q will fail with a runtime error in v8: %s.", format, invalidReason),
				LongHelp: "In pongo2 v8, |stringformat rejects argument indexes (%[1]s), dynamic width/precision (*), " +
					"width or precision above 10,000, and malformed flags before '%' (e.g. %-%). Update the format string.",
			})
			return
		}
		if hasTypeVerb {
			findings = append(findings, Finding{
				RuleID:   "stringformat-validation",
				Category: categoryFilter,
				Severity: SeverityWarn,
				Span:     fc.Span,
				Summary:  fmt.Sprintf("|stringformat format %q changes output in v8 for structs, maps, slices, and defined scalars.", format),
				LongHelp: "In pongo2 v8, |stringformat converts structs, maps, and slices via String() before fmt.Sprintf and " +
					"normalizes defined scalar types to Go primitives, so %+v, %#v, and %T no longer expose struct fields or defined type names.",
			})
		}
	})
	return findings
}

func inspectStringformatLiteral(format string) (invalidReason string, hasTypeVerb bool) {
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		i++
		if i >= len(format) {
			break
		}
		if format[i] == '%' {
			continue
		}
		hasPlus := false
		hasSharp := false
		for i < len(format) && isFmtFlag(format[i]) {
			if format[i] == '+' {
				hasPlus = true
			}
			if format[i] == '#' {
				hasSharp = true
			}
			i++
		}
		var errReason string
		i, errReason = scanFmtLimitNumber(format, i, "width")
		if errReason != "" {
			return errReason, false
		}
		if i < len(format) && format[i] == '.' {
			i++
			i, errReason = scanFmtLimitNumber(format, i, "precision")
			if errReason != "" {
				return errReason, false
			}
		}
		if i >= len(format) {
			break
		}
		switch format[i] {
		case '[':
			return "argument index '%[' is not supported", false
		case '*':
			return "dynamic width/precision '*' is not supported", false
		case '%':
			return "malformed flags or width before '%'", false
		case 'T':
			hasTypeVerb = true
		case 'v':
			if hasPlus || hasSharp {
				hasTypeVerb = true
			}
		}
		_, size := utf8.DecodeRuneInString(format[i:])
		i += size - 1
	}
	return "", hasTypeVerb
}

func isFmtFlag(b byte) bool {
	return b == '+' || b == '-' || b == '#' || b == ' ' || b == '0'
}

func scanFmtLimitNumber(format string, i int, label string) (int, string) {
	num := 0
	for ; i < len(format) && format[i] >= '0' && format[i] <= '9'; i++ {
		num = num*10 + int(format[i]-'0')
		if num > maxCharPaddingLimit {
			return i, fmt.Sprintf("%s exceeds maximum of %d", label, maxCharPaddingLimit)
		}
	}
	return i, ""
}

func checkTruncateEllipsis(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	walkFilterCalls(doc, opts, func(_ syntax.WalkContext, fc syntax.FilterCall, _ *syntax.Expr, _ int) {
		if fc.Name != "truncatechars" && fc.Name != "truncatewords" {
			return
		}
		findings = append(findings, Finding{
			RuleID:   "truncate-ellipsis",
			Category: categoryFilter,
			Severity: SeverityWarn,
			Span:     fc.Span,
			Summary:  fmt.Sprintf("|%s now uses Unicode ellipsis '…' (U+2026) instead of ASCII \"...\" in v8.", fc.Name),
			LongHelp: "In pongo2 v8 (matching Django), |truncatechars and |truncatewords append '…' (U+2026) instead of \"...\". " +
				"|truncatechars therefore keeps 2 extra visible characters, and limits <= 0 return \"…\" for non-empty strings.",
		})
	})
	return findings
}

func checkStrictIntFilters(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	walkFilterCalls(doc, opts, func(_ syntax.WalkContext, fc syntax.FilterCall, _ *syntax.Expr, _ int) {
		switch fc.Name {
		case "length_is":
			if fc.Arg != nil {
				if val, _, ok, overflow := parseSignedIntLiteral(fc.Arg); ok && !overflow && val == 0 {
					findings = append(findings, Finding{
						RuleID:   "strict-int-filters",
						Category: categoryFilter,
						Severity: SeverityWarn,
						Span:     fc.Span,
						Summary:  "|length_is:0 now returns false (instead of v6 true) when the input is nil, undefined, or non-lengthable.",
						LongHelp: "In pongo2 v6, |length_is:0 coerced nil and non-lengthable values to length 0 and returned true. " +
							"In v8, |length_is requires a string, slice, array, map, or chan and a strict integer argument. " +
							"Use |length == 0 or 'not x' if nil/undefined should match.",
					})
					return
				}
			}
			findings = append(findings, Finding{
				RuleID:   "strict-int-filters",
				Category: categoryFilter,
				Severity: SeverityWarn,
				Span:     fc.Span,
				Summary:  "|length_is now returns false for nil, numbers, structs, or non-integer arguments instead of coercing to 0.",
				LongHelp: "In pongo2 v8, |length_is only succeeds on lengthable types (string, slice, array, map, chan) " +
					"with a strict integer argument; nil, floats, and non-integer strings return false.",
			})
		case "divisibleby":
			findings = append(findings, Finding{
				RuleID:   "strict-int-filters",
				Category: categoryFilter,
				Severity: SeverityWarn,
				Span:     fc.Span,
				Summary:  "|divisibleby now requires strict integer operands and returns false for nil, floats, bools, and non-integer strings.",
				LongHelp: "In pongo2 v6, |divisibleby coerced nil/strings to 0 and truncated floats (e.g. 2.5|divisibleby:2 was true). " +
					"In v8, both input and divisor must be strict integers or |divisibleby returns false.",
			})
		}
	})
	return findings
}

type filterOutputChange struct {
	summary  string
	longHelp string
}

var filterOutputChanges = map[string]filterOutputChange{
	"title": {
		summary:  "|title now uses Django titlecase rules (e.g. \"it's\" -> \"It's\", \"1st\" -> \"1st\" instead of v6 \"It'S\", \"1St\").",
		longHelp: "In pongo2 v8, |title avoids capitalizing letters after apostrophes and digits and handles Unicode consistently with Django.",
	},
	"linenumbers": {
		summary:  "|linenumbers now zero-pads line numbers to the width of the total line count (e.g. \"01. \"..\"10. \") and normalizes line endings.",
		longHelp: "In pongo2 v6, |linenumbers emitted unpadded numbers (\"1. \"..\"10. \"). In v8 (matching Django), multi-digit outputs are zero-padded and \\r\\n/\\r are normalized.",
	},
	"pluralize": {
		summary:  "|pluralize now treats non-integral floats like 1.5 as plural (\"s\") instead of truncating to 1.",
		longHelp: "In pongo2 v6, |pluralize checked in.Integer() != 1, treating 1.5 as singular. In v8, it checks in.Float() != 1.",
	},
	"escapejs": {
		summary:  "|escapejs now uses Django's JS escape table (leaves digits, normal punctuation, and Unicode unescaped; escapes '$', '{', '\\\\' and marks output safe).",
		longHelp: "In pongo2 v6, |escapejs escaped every character except ASCII letters, space, and '/' as \\uXXXX. In v8, output is much cleaner and marked safe.",
	},
	"center": {
		summary:  "|center now counts UTF-8 runes, works accurately on non-strings, and follows Python str.center() odd-space padding bias.",
		longHelp: "In pongo2 v8, |center measures rune width of in.String() (v6 treated non-strings as length 0) and places the extra odd space on the right when width is even and padding is odd.",
	},
	"capfirst": {
		summary:  "|capfirst now works on non-string values via String() instead of returning empty or unchanged values.",
		longHelp: "In pongo2 v8 (matching Django), |capfirst converts non-string inputs with String() before uppercasing the first UTF-8 rune and preserves the safe flag.",
	},
	"get_digit": {
		summary:  "|get_digit now returns the original value unchanged on non-integer strings and returns int instead of uint8.",
		longHelp: "In pongo2 v6, |get_digit coerced non-integer strings to 0 and returned uint8. In v8 (matching Django), non-integer strings return the original input unchanged and valid digits return int.",
	},
	"safeseq": {
		summary:  "|safeseq is now built into pongo2 v8 (marks each string element in a sequence safe).",
		longHelp: "If migrating from pongo2-addons or a custom filter, remove duplicate RegisterFilter calls (or use ReplaceFilter) and verify sequence-element safety behavior.",
	},
	"escapeseq": {
		summary:  "|escapeseq is now built into pongo2 v8 (HTML-escapes each string element in a sequence).",
		longHelp: "If migrating from pongo2-addons or a custom filter, remove duplicate RegisterFilter calls (or use ReplaceFilter) and verify sequence-element escaping behavior.",
	},
	"json_script": {
		summary:  "|json_script is now built into pongo2 v8 (renders JSON inside an escaped <script type=\"application/json\"> tag marked safe).",
		longHelp: "If migrating from pongo2-addons or a custom filter, remove duplicate RegisterFilter calls (or use ReplaceFilter) and verify JSON script tag output.",
	},
	"timesince": {
		summary:  "|timesince is now built into pongo2 v8 with calendar-aware Django month/year arithmetic and 2-unit adjacency rules.",
		longHelp: "If migrating from pongo2-addons or a custom filter, remove duplicate RegisterFilter calls (or use ReplaceFilter) and verify calendar duration formatting.",
	},
	"timeuntil": {
		summary:  "|timeuntil is now built into pongo2 v8 with calendar-aware Django month/year arithmetic and 2-unit adjacency rules.",
		longHelp: "If migrating from pongo2-addons or a custom filter, remove duplicate RegisterFilter calls (or use ReplaceFilter) and verify calendar duration formatting.",
	},
	"filesizeformat": {
		summary:  "|filesizeformat is now built into pongo2 v8 (uses non-breaking space \\u00a0, singular \"byte\" for +/-1, and negative values).",
		longHelp: "If migrating from pongo2-addons or a custom filter, remove duplicate RegisterFilter calls and verify formatting expecting ASCII spaces or \"bytes\".",
	},
	"unordered_list": {
		summary:  "|unordered_list is now built into pongo2 v8 (tab indentation, \\n between items, omits empty sublists, respects autoescape).",
		longHelp: "If migrating from pongo2-addons or a custom filter, remove duplicate RegisterFilter calls and verify whitespace, autoescaping, and empty sublist handling.",
	},
	"slugify": {
		summary:  "|slugify is now built into pongo2 v8 (NFKD normalization, preserves '_', maps whitespace runs to '-').",
		longHelp: "If migrating from pongo2-addons or a custom filter, remove duplicate RegisterFilter calls and verify slug normalization differences.",
	},
	"dictsort": {
		summary:  "|dictsort is now built into pongo2 v8 (stable sort, numeric key comparison, rejects plain strings).",
		longHelp: "If migrating from pongo2-addons or a custom filter, remove duplicate RegisterFilter calls and verify sorting behavior on numeric keys or string inputs.",
	},
	"dictsortreversed": {
		summary:  "|dictsortreversed is now built into pongo2 v8 (stable reverse sort, numeric key comparison, rejects plain strings).",
		longHelp: "If migrating from pongo2-addons or a custom filter, remove duplicate RegisterFilter calls and verify sorting behavior on numeric keys or string inputs.",
	},
}

func checkFilterOutputChanges(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	walkFilterCalls(doc, opts, func(_ syntax.WalkContext, fc syntax.FilterCall, _ *syntax.Expr, _ int) {
		info, ok := filterOutputChanges[fc.Name]
		if !ok {
			return
		}
		findings = append(findings, Finding{
			RuleID:   "filter-output-changes",
			Category: categoryFilter,
			Severity: SeverityWarn,
			Span:     fc.Span,
			Summary:  info.summary,
			LongHelp: info.longHelp,
		})
	})
	return findings
}

// parseSignedIntLiteral parses an ExprInt literal (unwrapping parentheses) and
// returns its signed value, whether a leading '-' sign was present, whether e
// was an ExprInt, and whether the magnitude overflowed int64.
func parseSignedIntLiteral(e *syntax.Expr) (val int64, neg bool, ok bool, overflow bool) {
	e = syntax.UnwrapParens(e)
	if e == nil || e.Kind != syntax.ExprInt {
		return 0, false, false, false
	}
	raw := e.NumTok.Val
	if e.SignTok != nil && e.SignTok.Val == "-" {
		neg = true
		raw = "-" + raw
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		if errors.Is(err, strconv.ErrRange) {
			return 0, neg, true, true
		}
		return 0, neg, false, false
	}
	return n, neg, true, false
}
