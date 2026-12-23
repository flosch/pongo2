package fix

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

const (
	categoryTag   = "tag"
	maxLoremCount = 100000
)

// tagRules returns all v6-to-v8 tag migration rules.
func tagRules() []Rule {
	return []Rule{
		{
			ID:       "deprecated-ifequal",
			Category: categoryTag,
			Severity: SeverityPrompt,
			Summary:  "Rewrite deprecated {% ifequal %}/{% ifnotequal %} tags to {% if a == b %}/{% if a != b %}",
			Check:    checkDeprecatedIfEqual,
		},
		{
			ID:       "deprecated-ssi",
			Category: categoryTag,
			Severity: SeverityPrompt,
			Summary:  "Rewrite deprecated {% ssi \"file\" parsed %} to {% include \"file\" %} and warn on plaintext {% ssi %}",
			Check:    checkDeprecatedSSI,
		},
		{
			ID:       "for-loop-scope",
			Category: categoryTag,
			Severity: SeverityWarn,
			Summary:  "Warn on {% for k, v %} nil-shadowing on slices/strings outer forloop scope inside {% empty %} and {% ifchanged %} in nested loops",
			Check:    checkForLoopScope,
		},
		{
			ID:       "dynamic-include-path",
			Category: categoryTag,
			Severity: SeverityWarn,
			Summary:  "Warn that dynamic {% include expr %} paths resolve relative to the containing template in v8",
			Check:    checkDynamicIncludePath,
		},
		{
			ID:       "widthratio-changes",
			Category: categoryTag,
			Severity: SeverityPrompt,
			Summary:  "Guard {% widthratio %} for v6.1 max=0 compatibility and warn on banker's rounding changes",
			Check:    checkWidthRatio,
		},
		{
			ID:       "spaceless-trim",
			Category: categoryTag,
			Severity: SeverityWarn,
			Summary:  "Warn that {% spaceless %} now trims leading and trailing whitespace around block content",
			Check:    checkSpacelessTrim,
		},
		{
			ID:       "lorem-changes",
			Category: categoryTag,
			Severity: SeverityWarn,
			Summary:  "Warn on {% lorem %} multi-paragraph \\n\\n separator changes and >100,000 count errors",
			Check:    checkLoremChanges,
		},
	}
}

func checkDeprecatedIfEqual(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.IfEqual == nil {
			return
		}
		var opText, tagName, endName string
		switch node.Tag.Kind {
		case syntax.TagIfEqual:
			opText = " == "
			tagName = "ifequal"
			endName = "endifequal"
		case syntax.TagIfNotEqual:
			opText = " != "
			tagName = "ifnotequal"
			endName = "endifnotequal"
		case syntax.TagIf, syntax.TagFor, syntax.TagFilter, syntax.TagAutoescape,
			syntax.TagSpaceless, syntax.TagWith, syntax.TagBlock, syntax.TagMacro,
			syntax.TagIfChanged, syntax.TagImport, syntax.TagInclude, syntax.TagExtends,
			syntax.TagFirstof, syntax.TagCycle, syntax.TagSet, syntax.TagWidthRatio,
			syntax.TagSSI, syntax.TagLorem, syntax.TagNow, syntax.TagTemplateTag,
			syntax.TagUnknown:
			return
		default:
			return
		}

		t := node.Tag.IfEqual
		openTag := node.Tag.OpenTag
		if t.Left == nil || t.Right == nil {
			return
		}

		edits := make([]Edit, 0, 7)
		edits = append(edits, Edit{
			Span:    openTag.NameTok.Span,
			NewText: "if",
			Scope:   node.Span,
			Side:    SideReplace,
			Layer:   LayerTag,
		})
		if exprNeedsEqualityParens(t.Left) {
			edits = append(edits,
				Edit{
					Span:    syntax.Span{Start: t.Left.Span.Start, End: t.Left.Span.Start},
					NewText: "(",
					Scope:   t.Left.Span,
					Side:    SideOpen,
					Layer:   LayerTag,
				},
				Edit{
					Span:    syntax.Span{Start: t.Left.Span.End, End: t.Left.Span.End},
					NewText: ")",
					Scope:   t.Left.Span,
					Side:    SideClose,
					Layer:   LayerTag,
				},
			)
		}
		edits = append(edits, Edit{
			Span:    syntax.Span{Start: t.Left.Span.End, End: t.Right.Span.Start},
			NewText: opText,
			Scope:   node.Span,
			Side:    SideReplace,
			Layer:   LayerTag,
		})
		if exprNeedsEqualityParens(t.Right) {
			edits = append(edits,
				Edit{
					Span:    syntax.Span{Start: t.Right.Span.Start, End: t.Right.Span.Start},
					NewText: "(",
					Scope:   t.Right.Span,
					Side:    SideOpen,
					Layer:   LayerTag,
				},
				Edit{
					Span:    syntax.Span{Start: t.Right.Span.End, End: t.Right.Span.End},
					NewText: ")",
					Scope:   t.Right.Span,
					Side:    SideClose,
					Layer:   LayerTag,
				},
			)
		}
		edits = append(edits, Edit{
			Span:    t.EndTag.NameTok.Span,
			NewText: "endif",
			Scope:   node.Span,
			Side:    SideReplace,
			Layer:   LayerTag,
		})

		opSym := strings.TrimSpace(opText)
		findings = append(findings, Finding{
			RuleID:   "deprecated-ifequal",
			Category: categoryTag,
			Severity: SeverityPrompt,
			Span:     openTag.Span,
			Summary:  fmt.Sprintf("{%% %s %%}...{%% %s %%} is deprecated in v8; prefer {%% if a %s b %%}...{%% endif %%}.", tagName, endName, opSym),
			LongHelp: "Django removed ifequal/ifnotequal in 4.0 and pongo2 v8 deprecates both tags. " +
				"Rewriting to {% if %} preserves exact EqualValueTo comparison semantics, trim markers, and operator precedence.",
			Choices: []Choice{
				{
					Key:         ChoiceCompat,
					Label:       fmt.Sprintf("Keep deprecated {%% %s %%} tag (still supported in v8)", tagName),
					Description: "Leaves the deprecated tag unchanged.",
				},
				{
					Key:         ChoiceV8,
					Label:       fmt.Sprintf("Rewrite to {%% if a %s b %%}...{%% endif %%}", opSym),
					Description: "Replaces the deprecated tag with {% if %} while parenthesizing lower-precedence operands.",
					Edits:       edits,
				},
			},
		})
	}, nil)
	return findings
}

func exprNeedsEqualityParens(e *syntax.Expr) bool {
	if e == nil {
		return false
	}
	switch e.Kind {
	case syntax.ExprLogicChain, syntax.ExprNot, syntax.ExprRelChain:
		return true
	case syntax.ExprBinary, syntax.ExprUnary, syntax.ExprFiltered,
		syntax.ExprParen, syntax.ExprVar, syntax.ExprString,
		syntax.ExprInt, syntax.ExprFloat, syntax.ExprBool, syntax.ExprList:
		return false
	default:
		return false
	}
}

func checkDeprecatedSSI(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagSSI || node.Tag.SSI == nil {
			return
		}
		t := node.Tag.SSI
		openTag := node.Tag.OpenTag

		if t.ParsedTok != nil {
			if t.PathTok.Decoded == "" {
				findings = append(findings, Finding{
					RuleID:   "deprecated-ssi",
					Category: categoryTag,
					Severity: SeverityWarn,
					Span:     openTag.Span,
					Summary:  "Deprecated {% ssi \"\" parsed %} has an empty filename and cannot be rewritten to {% include \"\" %} (rejected in v8).",
					LongHelp: "In pongo2 v8, {% ssi %} is deprecated and {% include \"\" %} rejects empty static filenames. Provide a valid template path or remove the tag.",
				})
				return
			}
			findings = append(findings, Finding{
				RuleID:   "deprecated-ssi",
				Category: categoryTag,
				Severity: SeverityPrompt,
				Span:     openTag.Span,
				Summary:  "{% ssi ... parsed %} is deprecated in v8 (and banned in CLI -sandbox); prefer {% include %}.",
				LongHelp: "In pongo2 v8, {% ssi %} is deprecated, rejects cyclic includes, and is banned under CLI -sandbox. " +
					"Rewriting {% ssi \"file\" parsed %} to {% include \"file\" %} uses the standard template inclusion tag while preserving trim markers.",
				Choices: []Choice{
					{
						Key:         ChoiceCompat,
						Label:       "Keep deprecated {% ssi ... parsed %} (still supported outside -sandbox)",
						Description: "Leaves the {% ssi %} tag unchanged.",
					},
					{
						Key:         ChoiceV8,
						Label:       "Rewrite to {% include \"...\" %}",
						Description: "Replaces 'ssi' with 'include' and removes the 'parsed' modifier.",
						Edits: []Edit{
							{
								Span:    openTag.NameTok.Span,
								NewText: "include",
								Scope:   node.Span,
								Side:    SideReplace,
								Layer:   LayerTag,
							},
							{
								Span:    syntax.Span{Start: t.PathTok.Span.End, End: t.ParsedTok.Span.End},
								NewText: "",
								Scope:   node.Span,
								Side:    SideReplace,
								Layer:   LayerTag,
							},
						},
					},
				},
			})
			return
		}

		findings = append(findings, Finding{
			RuleID:   "deprecated-ssi",
			Category: categoryTag,
			Severity: SeverityWarn,
			Span:     openTag.Span,
			Summary:  "Plaintext {% ssi %} is deprecated in v8, reads through TemplateLoader since v6.1, and is banned in CLI -sandbox.",
			LongHelp: "In pongo2 v6.0.0, plaintext {% ssi %} read files directly from disk via ioutil.ReadFile. " +
				"Since v6.1.0 it reads through TemplateLoader.Get(), and in v8 it is deprecated, rejects cyclic includes, and is banned in CLI -sandbox.",
		})
	}, nil)
	return findings
}

func checkForLoopScope(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(ctx syntax.WalkContext, node *syntax.Node) {
		if node.Kind == syntax.NodeTag && node.Tag != nil && node.Tag.Kind == syntax.TagIfChanged && ctx.LoopDepth > 1 {
			findings = append(findings, Finding{
				RuleID:   "for-loop-scope",
				Category: categoryTag,
				Severity: SeverityWarn,
				Span:     node.Tag.OpenTag.Span,
				Summary:  "In v8, {% ifchanged %} in a nested {% for %} starts anew whenever the inner loop does.",
				LongHelp: "In pongo2 v6, {% ifchanged %} compared the first iteration of the inner loop with the last one of its previous run. " +
					"In v8, as in Django, the first iteration of every run of the inner loop counts as changed.",
			})
		}
		if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagFor || node.Tag.For == nil {
			return
		}
		t := node.Tag.For

		if t.ValTok != nil {
			findings = append(findings, Finding{
				RuleID:   "for-loop-scope",
				Category: categoryTag,
				Severity: SeverityWarn,
				Span:     node.Tag.OpenTag.Span,
				Summary:  fmt.Sprintf("In v8, second loop variable %q in {%% for %%} is explicitly bound to nil on slices/strings instead of leaking an outer variable.", t.ValTok.Val),
				LongHelp: "In pongo2 v6, {% for k, v in slice %} skipped setting v when the iterable produced nil values, " +
					"causing v to leak any outer variable of the same name. In v8, v is explicitly bound to nil inside the loop.",
			})
		}

		if ctx.LoopDepth > 0 && len(t.EmptyBody) > 0 && nodesReferenceOuterForloop(t.EmptyBody) {
			span := node.Tag.OpenTag.Span
			if t.EmptyTag != nil {
				span = t.EmptyTag.Span
			}
			findings = append(findings, Finding{
				RuleID:   "for-loop-scope",
				Category: categoryTag,
				Severity: SeverityWarn,
				Span:     span,
				Summary:  "In v8, 'forloop' inside {% empty %} of a nested {% for %} refers to the outer loop instead of a zeroed inner loop.",
				LongHelp: "In pongo2 v6, the inner loop initialized forloop before running {% empty %}. " +
					"In v8, {% empty %} runs in the enclosing scope so forloop resolves to the enclosing outer {% for %} loop.",
			})
		}
	}, nil)
	return findings
}

func nodesReferenceOuterForloop(nodes []*syntax.Node) bool {
	found := false
	syntax.Walk(&syntax.Document{Nodes: nodes}, syntax.WalkOptions{}, nil, func(ctx syntax.WalkContext, expr *syntax.Expr) {
		if found || ctx.LoopDepth > 0 || ctx.InMacro {
			return
		}
		if expr.Kind == syntax.ExprVar && expr.Ident.Val == "forloop" {
			found = true
		}
	})
	return found
}

func checkDynamicIncludePath(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagInclude || node.Tag.Include == nil {
			return
		}
		if node.Tag.Include.IsStaticString {
			return
		}
		findings = append(findings, Finding{
			RuleID:   "dynamic-include-path",
			Category: categoryTag,
			Severity: SeverityWarn,
			Span:     node.Tag.OpenTag.Span,
			Summary:  "Dynamic {% include %} paths now resolve relative to the containing template rather than the root/caller template.",
			LongHelp: "In pongo2 v6, dynamic {% include var %} paths resolved relative to the root template in an {% extends %} chain " +
				"or the importing template for macros. In v8, dynamic includes resolve relative to the template containing the {% include %} tag.",
		})
	}, nil)
	return findings
}

func checkWidthRatio(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(ctx syntax.WalkContext, node *syntax.Node) {
		if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagWidthRatio || node.Tag.WidthRatio == nil {
			return
		}
		t := node.Tag.WidthRatio
		if opts.From == VersionV6_1 &&
			t.AsTok == nil &&
			t.Max != nil &&
			!isNonZeroNumericLiteral(t.Max) &&
			!isWidthRatioGuarded(doc.Source, ctx.ParentNodes, node, t.Max) {
			guardMax := formatGuardOperand(doc.Source, t.Max)
			findings = append(findings, Finding{
				RuleID:       "widthratio-changes",
				Category:     categoryTag,
				Severity:     SeverityPrompt,
				Span:         node.Tag.OpenTag.Span,
				deferToInner: true,
				Summary:      "{% widthratio %} renders 0 when max == 0 in v8 (v6.1 rendered \"\") and switched to banker's rounding.",
				LongHelp: "In pongo2 v6.1, {% widthratio cur max width %} rendered an empty string when max == 0, " +
					"whereas v8 renders 0. Wrapping with {% if max != 0 %}...{% endif %} reproduces v6.1 empty output for max == 0. " +
					"Note also that rounding changed from v6's ceil(x + 0.5) to Django round-half-to-even.",
				Choices: []Choice{
					{
						Key:         ChoiceCompat,
						Label:       fmt.Sprintf("Wrap with {%% if %s != 0 %%}...{%% endif %%} (preserve v6.1 empty output on max == 0)", guardMax),
						Description: "Guards the tag so max == 0 renders an empty string like v6.1.",
						Edits:       wrapNodeEdits(node, fmt.Sprintf("if %s != 0", guardMax), "endif", t.Max.Span),
					},
					{
						Key:         ChoiceV8,
						Label:       "Keep {% widthratio %} as-is (adopt v8 output 0 on max == 0 and banker's rounding)",
						Description: "Leaves the tag unchanged.",
					},
				},
			})
			return
		}

		findings = append(findings, Finding{
			RuleID:   "widthratio-changes",
			Category: categoryTag,
			Severity: SeverityWarn,
			Span:     node.Tag.OpenTag.Span,
			Summary:  "{% widthratio %} switched from v6 ceil(x + 0.5) to banker's rounding and outputs 0 when max == 0.",
			LongHelp: "In pongo2 v6, {% widthratio %} used math.Ceil(x + 0.5) (adding +1 to exact integers) and produced " +
				"overflow garbage (v6.0) or \"\" (v6.1) when max == 0. In v8, it uses round-half-to-even (Django/Python round) and outputs 0 for max == 0.",
		})
	}, nil)
	return findings
}

func formatGuardOperand(src []byte, e *syntax.Expr) string {
	raw := strings.TrimSpace(string(e.Span.Slice(src)))
	if exprNeedsEqualityParens(e) {
		return "(" + raw + ")"
	}
	return raw
}

func isWidthRatioGuarded(src []byte, parentNodes []*syntax.Node, targetNode *syntax.Node, maxExpr *syntax.Expr) bool {
	for i := len(parentNodes) - 1; i >= 0; i-- {
		p := parentNodes[i]
		if p == nil || p.Kind != syntax.NodeTag || p.Tag == nil {
			continue
		}
		if p.Tag.Kind == syntax.TagMacro {
			return false
		}
		if p.Tag.Kind != syntax.TagIf || p.Tag.If == nil {
			continue
		}
		for j := range p.Tag.If.Branches {
			br := &p.Tag.If.Branches[j]
			if br.Cond != nil && branchContainsSpan(br.Body, targetNode.Span) && condGuardsMax(src, br.Cond, maxExpr) {
				return true
			}
		}
	}
	return false
}

func branchContainsSpan(nodes []*syntax.Node, target syntax.Span) bool {
	for _, n := range nodes {
		if n != nil && n.Span.Contains(target) {
			return true
		}
	}
	return false
}

func condGuardsMax(src []byte, cond, target *syntax.Expr) bool {
	cond = syntax.UnwrapParens(cond)
	target = syntax.UnwrapParens(target)
	if cond == nil || target == nil {
		return false
	}
	switch cond.Kind {
	case syntax.ExprLogicChain:
		for _, op := range cond.Ops {
			if op.Val != "and" && op.Val != "&&" {
				return false
			}
		}
		for _, term := range cond.Terms {
			if condGuardsMax(src, term, target) {
				return true
			}
		}
		return false
	case syntax.ExprRelChain:
		if len(cond.Links) != 1 || cond.Links[0].NotTok != nil {
			return false
		}
		op := cond.Links[0].OpTok.Val
		right := cond.Links[0].Right
		switch op {
		case "!=", "<>":
			return (exprMatchesSource(src, cond.Left, target) && isZeroNumericLiteral(right)) ||
				(exprMatchesSource(src, right, target) && isZeroNumericLiteral(cond.Left))
		case ">":
			return exprMatchesSource(src, cond.Left, target) && isZeroNumericLiteral(right)
		default:
			return false
		}
	case syntax.ExprNot, syntax.ExprBinary, syntax.ExprUnary, syntax.ExprFiltered,
		syntax.ExprParen, syntax.ExprVar, syntax.ExprString,
		syntax.ExprInt, syntax.ExprFloat, syntax.ExprBool, syntax.ExprList:
		return exprMatchesSource(src, cond, target)
	default:
		return false
	}
}

func exprMatchesSource(src []byte, a, b *syntax.Expr) bool {
	a = syntax.UnwrapParens(a)
	b = syntax.UnwrapParens(b)
	if a == nil || b == nil {
		return false
	}
	return strings.TrimSpace(string(a.Span.Slice(src))) == strings.TrimSpace(string(b.Span.Slice(src)))
}

func isNonZeroNumericLiteral(e *syntax.Expr) bool {
	e = syntax.UnwrapParens(e)
	if e == nil {
		return false
	}
	switch e.Kind {
	case syntax.ExprInt:
		val, _, ok, overflow := parseSignedIntLiteral(e)
		return ok && (overflow || val != 0)
	case syntax.ExprFloat:
		f, err := strconv.ParseFloat(floatLiteralString(e), 64)
		return err == nil && f != 0
	case syntax.ExprLogicChain, syntax.ExprNot, syntax.ExprRelChain, syntax.ExprBinary,
		syntax.ExprUnary, syntax.ExprFiltered, syntax.ExprParen, syntax.ExprVar,
		syntax.ExprString, syntax.ExprBool, syntax.ExprList:
		return false
	default:
		return false
	}
}

func floatLiteralString(e *syntax.Expr) string {
	raw := e.IntTok.Val + "." + e.FracTok.Val
	if e.SignTok != nil && e.SignTok.Val == "-" {
		return "-" + raw
	}
	return raw
}

func checkSpacelessTrim(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagSpaceless {
			return
		}
		findings = append(findings, Finding{
			RuleID:   "spaceless-trim",
			Category: categoryTag,
			Severity: SeverityWarn,
			Span:     node.Tag.OpenTag.Span,
			Summary:  "{% spaceless %} now trims leading and trailing whitespace around the block's rendered content.",
			LongHelp: "In pongo2 v6, {% spaceless %} only removed whitespace between HTML tags and preserved leading/trailing whitespace outside outermost tags. " +
				"In v8 (matching Django), {% spaceless %} trims leading and trailing whitespace of the entire rendered block and handles multiline tags and quoted '>'.",
		})
	}, nil)
	return findings
}

func checkLoremChanges(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagLorem || node.Tag.Lorem == nil {
			return
		}
		t := node.Tag.Lorem
		if t.CountTok == nil {
			return
		}

		count, err := strconv.Atoi(t.CountTok.Val)
		if err != nil || count > maxLoremCount {
			findings = append(findings, Finding{
				RuleID:   "lorem-changes",
				Category: categoryTag,
				Severity: SeverityWarn,
				Span:     node.Tag.OpenTag.Span,
				Summary:  fmt.Sprintf("{%% lorem %%} count exceeds v8's maximum of %d and will fail with a runtime error.", maxLoremCount),
				LongHelp: "In pongo2 v8, {% lorem %} enforces a hard limit of 100,000 items to prevent unbounded output.",
			})
			return
		}

		method := "b"
		if t.MethodTok != nil {
			method = t.MethodTok.Val
		}
		if count > 1 && method != "w" {
			findings = append(findings, Finding{
				RuleID:   "lorem-changes",
				Category: categoryTag,
				Severity: SeverityWarn,
				Span:     node.Tag.OpenTag.Span,
				Summary:  "{% lorem %} now separates multiple paragraphs with \"\\n\\n\" instead of v6's single \"\\n\".",
				LongHelp: "In pongo2 v8 (matching Django), {% lorem %} with count > 1 and paragraph method ('b' or 'p') separates paragraphs with double newlines (\"\\n\\n\").",
			})
		}
	}, nil)
	return findings
}
