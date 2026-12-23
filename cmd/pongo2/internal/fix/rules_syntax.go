package fix

import (
	"bytes"
	"fmt"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

const categorySyntax = "syntax"

func syntaxRules() []Rule {
	return []Rule{
		{
			ID:       "comment-trim-marker",
			Category: categorySyntax,
			Severity: SeverityAuto,
			Summary:  "Insert padding spaces inside {# ... #} comments whose body touches - or + delimiters",
			Check:    checkCommentTrimMarker,
		},
		{
			ID:       "empty-filter-tag",
			Category: categorySyntax,
			Severity: SeverityAuto,
			Summary:  "Unwrap empty {% filter %} blocks and remove trailing pipes in {% filter f| %}",
			Check:    checkEmptyFilterTag,
		},
		{
			ID:       "empty-firstof-tag",
			Category: categorySyntax,
			Severity: SeverityAuto,
			Summary:  "Remove empty {% firstof %} tags rejected by v8",
			Check:    checkEmptyFirstofTag,
		},
		{
			ID:       "empty-cycle-tag",
			Category: categorySyntax,
			Severity: SeverityWarn,
			Summary:  "Warn on empty {% cycle %} tags (parse error in v8; panicked in v6)",
			Check:    checkEmptyCycleTag,
		},
		{
			ID:       "if-branch-order",
			Category: categorySyntax,
			Severity: SeverityPrompt,
			Summary:  "Fix {% elif %} after {% else %} or duplicate {% else %} branches rejected by v8",
			Check:    checkIfBranchOrder,
		},
		{
			ID:       "endtag-extra-args",
			Category: categorySyntax,
			Severity: SeverityAuto,
			Summary:  "Strip unexpected arguments from endautoescape, endfilter, and endspaceless",
			Check:    checkEndtagExtraArgs,
		},
		{
			ID:       "macro-dup-param",
			Category: categorySyntax,
			Severity: SeverityWarn,
			Summary:  "Warn on duplicate parameter names in {% macro %} declarations",
			Check:    checkMacroDupParam,
		},
		{
			ID:       "import-trailing-comma",
			Category: categorySyntax,
			Severity: SeverityAuto,
			Summary:  "Remove trailing commas from {% import %} macro lists",
			Check:    checkImportTrailingComma,
		},
		{
			ID:       "include-empty-with",
			Category: categorySyntax,
			Severity: SeverityAuto,
			Summary:  "Remove empty 'with' in {% include %} and warn on empty static include filenames",
			Check:    checkIncludeEmptyWith,
		},
	}
}

func checkCommentTrimMarker(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		if node.Kind != syntax.NodeComment || node.Comment == nil {
			return
		}
		tok := node.Comment.Token
		if tok.LeftMarker == 0 && tok.RightMarker == 0 {
			return
		}

		body := tok.BodySpan
		rawBody := body.Slice(doc.Source)
		if len(rawBody) == 0 {
			return
		}

		needLeft := rawBody[0] == '-' || rawBody[0] == '+'
		needRight := rawBody[len(rawBody)-1] == '-' || rawBody[len(rawBody)-1] == '+'
		if !needLeft && !needRight {
			return
		}

		var edits []Edit
		if needLeft {
			edits = append(edits, Edit{
				Span:    syntax.Span{Start: body.Start, End: body.Start},
				NewText: " ",
				Scope:   body,
				Side:    SideOpen,
				Layer:   LayerTag,
			})
		}
		if needRight {
			edits = append(edits, Edit{
				Span:    syntax.Span{Start: body.End, End: body.End},
				NewText: " ",
				Scope:   body,
				Side:    SideClose,
				Layer:   LayerTag,
			})
		}

		findings = append(findings, Finding{
			RuleID:    "comment-trim-marker",
			Category:  categorySyntax,
			Severity:  SeverityAuto,
			Span:      node.Span,
			Summary:   "Comment body starts or ends with '-' or '+', which v8 interprets as whitespace trim/keep markers.",
			LongHelp:  "In post-v8.0.1 releases, {#- / -#} trim surrounding whitespace even when TrimBlocks/LStripBlocks are disabled, and {#+ / +#} alter whitespace options. Inserting a single space inside the comment delimiters preserves exact v6 behavior in both v8.0.1 and newer v8 releases.",
			AutoEdits: edits,
		})
	}, nil)
	return findings
}

func checkEmptyFilterTag(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagFilter || node.Tag.Filter == nil {
			return
		}
		tag := node.Tag
		ft := tag.Filter

		if len(ft.Filters) == 0 && ft.TrailingPipe == nil {
			findings = append(findings, buildEmptyFilterFinding(doc.Source, node, tag, ft, opts))
			return
		}

		if ft.TrailingPipe != nil {
			prevEnd := tag.OpenTag.NameTok.Span.End
			if len(ft.Filters) > 0 {
				prevEnd = ft.Filters[len(ft.Filters)-1].Span.End
			}
			delSpan := trimLeadingSpaceForDelete(doc.Source, ft.TrailingPipe.Span, prevEnd)
			findings = append(findings, Finding{
				RuleID:   "empty-filter-tag",
				Category: categorySyntax,
				Severity: SeverityAuto,
				Span:     ft.TrailingPipe.Span,
				Summary:  "Trailing '|' in {% filter %} tag is a parse error in v8.",
				LongHelp: "In v6, {% filter upper| %} silently stopped parsing at the trailing pipe. In v8, a trailing '|' without a following filter name is a parse error.",
				AutoEdits: []Edit{{
					Span:    delSpan,
					NewText: "",
					Scope:   tag.OpenTag.Span,
					Side:    SideReplace,
					Layer:   LayerTag,
				}},
			})
		}
	}, nil)
	return findings
}

// buildEmptyFilterFinding builds the finding that unwraps a {% filter %} block
// without filters.
func buildEmptyFilterFinding(src []byte, node *syntax.Node, tag *syntax.TagNode, ft *syntax.FilterTag, opts Options) Finding {
	openSpan := withTrimmedSpace(src, tag.OpenTag.OpenTok, tag.OpenTag.CloseTok, 0, opts)
	endSpan := withTrimmedSpace(src, ft.EndTag.OpenTok, ft.EndTag.CloseTok, openSpan.End, opts)
	return Finding{
		RuleID:   "empty-filter-tag",
		Category: categorySyntax,
		Severity: SeverityAuto,
		Span:     tag.OpenTag.Span,
		Summary:  "Empty {% filter %} tag is a parse error in v8; unwrap and keep its body.",
		LongHelp: "In v6, {% filter %}body{% endfilter %} rendered body unchanged. In v8, the filter tag requires at least one filter name. Whitespace that the tags trimmed is removed with them.",
		AutoEdits: []Edit{
			{
				Span:    openSpan,
				NewText: "",
				Scope:   node.Span,
				Side:    SideReplace,
				Layer:   LayerTag,
			},
			{
				Span:    endSpan,
				NewText: "",
				Scope:   node.Span,
				Side:    SideReplace,
				Layer:   LayerTag,
			},
		},
	}
}

func checkEmptyFirstofTag(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagFirstof || node.Tag.Firstof == nil {
			return
		}
		if len(node.Tag.Firstof.Args) > 0 {
			return
		}

		findings = append(findings, Finding{
			RuleID:   "empty-firstof-tag",
			Category: categorySyntax,
			Severity: SeverityAuto,
			Span:     node.Span,
			Summary:  "Empty {% firstof %} tag is a parse error in v8; remove it.",
			LongHelp: "In v6, {% firstof %} with no arguments emitted nothing. In v8, {% firstof %} requires at least one argument. Whitespace that the tag trimmed is removed with it.",
			AutoEdits: []Edit{{
				Span:    withTrimmedSpace(doc.Source, node.Tag.OpenTag.OpenTok, node.Tag.OpenTag.CloseTok, 0, opts),
				NewText: "",
				Scope:   node.Span,
				Side:    SideReplace,
				Layer:   LayerTag,
			}},
		})
	}, nil)
	return findings
}

func checkEmptyCycleTag(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagCycle || node.Tag.Cycle == nil {
			return
		}
		if len(node.Tag.Cycle.Args) > 0 {
			return
		}
		findings = append(findings, Finding{
			RuleID:   "empty-cycle-tag",
			Category: categorySyntax,
			Severity: SeverityWarn,
			Span:     node.Span,
			Summary:  "Empty {% cycle %} tag is a parse error in v8 (and panicked at runtime in v6).",
			LongHelp: "Provide at least one argument to {% cycle %} or remove the broken tag.",
		})
	}, nil)
	return findings
}

func checkIfBranchOrder(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagIf || node.Tag.If == nil {
			return
		}
		ifTag := node.Tag.If
		firstElseIdx := -1

		for i := range ifTag.Branches {
			branch := &ifTag.Branches[i]
			if branch.Keyword == "else" && firstElseIdx < 0 {
				firstElseIdx = i
				continue
			}
			if firstElseIdx < 0 {
				continue
			}

			branchStart := branch.Tag.Span.Start
			branchEnd := ifTag.EndTag.Span.Start
			if i+1 < len(ifTag.Branches) {
				branchEnd = ifTag.Branches[i+1].Tag.Span.Start
			}
			branchSpan := syntax.Span{Start: branchStart, End: branchEnd}

			trimmed := withTrimmedSpace(doc.Source, branch.Tag.OpenTok, branch.Tag.CloseTok, ifTag.Branches[i-1].Tag.Span.End, opts)
			deleteEdit := Edit{
				Span:    syntax.Span{Start: trimmed.Start, End: branchEnd},
				NewText: "",
				Scope:   node.Span,
				Side:    SideReplace,
				Layer:   LayerTag,
				Order:   i,
			}

			if branch.Keyword == "elif" {
				elsePos := ifTag.Branches[firstElseIdx].Tag.Span.Start
				branchText := string(branchSpan.Slice(doc.Source))
				findings = append(findings, Finding{
					RuleID:   "if-branch-order",
					Category: categorySyntax,
					Severity: SeverityPrompt,
					Span:     branch.Tag.Span,
					Summary:  "{% elif %} after {% else %} is a parse error in v8 (was unreachable dead code in v6).",
					LongHelp: "In v6, {% else %} matched unconditionally so any following {% elif %} branch never executed. Choose whether to remove the dead branch to preserve v6 behavior, or move it before {% else %} if the clauses were misordered.",
					Choices: []Choice{
						{
							Key:         ChoiceCompat,
							Label:       "Remove unreachable {% elif %} branch (preserve v6 behavior)",
							Description: "Deletes the unreachable {% elif %} header and body.",
							Edits:       []Edit{deleteEdit},
						},
						{
							Key:         ChoiceMoveBeforeElse,
							Label:       "Move {% elif %} branch before {% else %}",
							Description: "Relocates this {% elif %} clause ahead of {% else %} so it can execute.",
							Edits: []Edit{
								{
									Span:    syntax.Span{Start: elsePos, End: elsePos},
									NewText: branchText,
									Scope:   syntax.Span{Start: elsePos, End: elsePos},
									Side:    SideReplace,
									Layer:   LayerTag,
									Order:   i,
								},
								deleteEdit,
							},
						},
					},
				})
				continue
			}

			findings = append(findings, Finding{
				RuleID:   "if-branch-order",
				Category: categorySyntax,
				Severity: SeverityPrompt,
				Span:     branch.Tag.Span,
				Summary:  "Duplicate {% else %} branch is a parse error in v8 (was unreachable dead code in v6).",
				LongHelp: "In v6, the first {% else %} branch always matched and later {% else %} branches never ran. Remove the duplicate branch to preserve v6 runtime behavior, or skip to edit manually.",
				Choices: []Choice{
					{
						Key:         ChoiceCompat,
						Label:       "Remove unreachable duplicate {% else %} branch (preserve v6 behavior)",
						Description: "Deletes the unreachable duplicate {% else %} header and body.",
						Edits:       []Edit{deleteEdit},
					},
				},
			})
		}
	}, nil)
	return findings
}

func checkEndtagExtraArgs(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		if node.Kind != syntax.NodeTag || node.Tag == nil {
			return
		}
		endTag, ok := endTagWithForbiddenArgs(node.Tag)
		if !ok || len(endTag.Args) == 0 {
			return
		}

		delSpan := syntax.Span{Start: endTag.NameTok.Span.End, End: endTag.CloseTok.Span.Start}
		findings = append(findings, Finding{
			RuleID:   "endtag-extra-args",
			Category: categorySyntax,
			Severity: SeverityAuto,
			Span:     endTag.Span,
			Summary:  fmt.Sprintf("Unexpected arguments on {%% %s %%} are a parse error in v8.", endTag.NameTok.Val),
			LongHelp: "In v6, endautoescape, endfilter, and endspaceless silently ignored trailing arguments. In v8, arguments on these closing tags cause a parse error.",
			AutoEdits: []Edit{{
				Span:    delSpan,
				NewText: " ",
				Scope:   endTag.Span,
				Side:    SideReplace,
				Layer:   LayerTag,
			}},
		})
	}, nil)
	return findings
}

func endTagWithForbiddenArgs(tag *syntax.TagNode) (syntax.EndTag, bool) {
	switch tag.Kind {
	case syntax.TagAutoescape:
		if tag.Autoescape != nil {
			return tag.Autoescape.EndTag, true
		}
	case syntax.TagFilter:
		if tag.Filter != nil {
			return tag.Filter.EndTag, true
		}
	case syntax.TagSpaceless:
		if tag.Spaceless != nil {
			return tag.Spaceless.EndTag, true
		}
	case syntax.TagIf, syntax.TagFor, syntax.TagWith, syntax.TagBlock, syntax.TagMacro,
		syntax.TagIfEqual, syntax.TagIfNotEqual, syntax.TagIfChanged, syntax.TagImport,
		syntax.TagInclude, syntax.TagExtends, syntax.TagFirstof, syntax.TagCycle,
		syntax.TagSet, syntax.TagWidthRatio, syntax.TagSSI, syntax.TagLorem,
		syntax.TagNow, syntax.TagTemplateTag, syntax.TagUnknown:
		return syntax.EndTag{}, false
	default:
		return syntax.EndTag{}, false
	}
	return syntax.EndTag{}, false
}

func checkMacroDupParam(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagMacro || node.Tag.Macro == nil {
			return
		}
		macro := node.Tag.Macro
		seen := make(map[string]bool, len(macro.Params))
		for i := range macro.Params {
			nameTok := macro.Params[i].NameTok
			if seen[nameTok.Val] {
				findings = append(findings, Finding{
					RuleID:   "macro-dup-param",
					Category: categorySyntax,
					Severity: SeverityWarn,
					Span:     nameTok.Span,
					Summary:  fmt.Sprintf("Duplicate parameter %q in macro %q is a parse error in v8.", nameTok.Val, macro.NameTok.Val),
					LongHelp: "In v6, duplicate macro parameter names silently overwrote earlier bindings. Rename or remove the duplicate parameter and update call sites accordingly.",
				})
				continue
			}
			seen[nameTok.Val] = true
		}
	}, nil)
	return findings
}

func checkImportTrailingComma(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagImport || node.Tag.Import == nil {
			return
		}
		imp := node.Tag.Import
		if imp.TrailingComma == nil {
			return
		}

		prevEnd := imp.PathTok.Span.End
		if len(imp.Specs) > 0 {
			prevEnd = imp.Specs[len(imp.Specs)-1].Span.End
		}
		delSpan := trimLeadingSpaceForDelete(doc.Source, imp.TrailingComma.Span, prevEnd)

		findings = append(findings, Finding{
			RuleID:   "import-trailing-comma",
			Category: categorySyntax,
			Severity: SeverityAuto,
			Span:     imp.TrailingComma.Span,
			Summary:  "Trailing comma in {% import %} macro list is rejected in post-v8.0.1 releases.",
			LongHelp: "Removing the trailing comma keeps the {% import %} tag valid in both v8.0.1 and newer v8 releases.",
			AutoEdits: []Edit{{
				Span:    delSpan,
				NewText: "",
				Scope:   node.Span,
				Side:    SideReplace,
				Layer:   LayerTag,
			}},
		})
	}, nil)
	return findings
}

func checkIncludeEmptyWith(doc *syntax.Document, opts Options) []Finding {
	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		if node.Kind != syntax.NodeTag || node.Tag == nil || node.Tag.Kind != syntax.TagInclude || node.Tag.Include == nil {
			return
		}
		inc := node.Tag.Include

		if inc.EmptyWith && inc.WithTok != nil {
			prevEnd := node.Tag.OpenTag.NameTok.Span.End
			if inc.IfExistsTok != nil {
				prevEnd = inc.IfExistsTok.Span.End
			} else if inc.Filename != nil {
				prevEnd = inc.Filename.Span.End
			}

			delStart := inc.WithTok.Span.Start
			for delStart > prevEnd && isHorizSpace(doc.Source[delStart-1]) {
				delStart--
			}

			findings = append(findings, Finding{
				RuleID:   "include-empty-with",
				Category: categorySyntax,
				Severity: SeverityAuto,
				Span:     inc.WithTok.Span,
				Summary:  "Empty 'with' clause in {% include %} is a parse error in v8; remove 'with'.",
				LongHelp: "In v8, 'with' in {% include %} must be followed by at least one key=value pair. Use {% include \"file\" %} or {% include \"file\" only %} instead.",
				AutoEdits: []Edit{{
					Span:    syntax.Span{Start: delStart, End: inc.WithTok.Span.End},
					NewText: "",
					Scope:   node.Span,
					Side:    SideReplace,
					Layer:   LayerTag,
				}},
			})
		}

		if inc.IsStaticString && inc.Filename != nil &&
			inc.Filename.Kind == syntax.ExprString && inc.Filename.StringTok.Decoded == "" {
			findings = append(findings, Finding{
				RuleID:   "include-empty-with",
				Category: categorySyntax,
				Severity: SeverityWarn,
				Span:     inc.Filename.Span,
				Summary:  "Empty static filename \"\" in {% include %} is rejected in post-v8.0.1 releases.",
				LongHelp: "Provide a non-empty template path or remove the {% include \"\" %} tag.",
			})
		}
	}, nil)
	return findings
}

// withTrimmedSpace returns the span of the tag between openTok and closeTok with
// the whitespace around it that pongo2 v6 trimmed because of the tag, but
// nothing before minStart.
func withTrimmedSpace(src []byte, openTok, closeTok syntax.Token, minStart int, opts Options) syntax.Span {
	const spaceChars = " \n\r\t"
	start, end := openTok.Span.Start, closeTok.Span.End
	before, after := src[min(minStart, start):start], src[end:]
	switch {
	case openTok.Marker == '-':
		start -= len(before) - len(bytes.TrimRight(before, spaceChars))
	case opts.LStripBlocks:
		start -= len(before) - len(bytes.TrimRight(before, " \t"))
	}
	switch {
	case closeTok.Marker == '-':
		end += len(after) - len(bytes.TrimLeft(after, spaceChars))
	case opts.TrimBlocks && bytes.HasPrefix(after, []byte("\n")):
		end++
	}
	return syntax.Span{Start: start, End: end}
}

func isHorizSpace(b byte) bool {
	return b == ' ' || b == '\t'
}

// trimLeadingSpaceForDelete extends span.Start left over horizontal whitespace
// (down to minStart) when span.End is already followed by horizontal space,
// avoiding double spaces when deleting a dangling punctuation token such as
// '|' or ','.
func trimLeadingSpaceForDelete(src []byte, span syntax.Span, minStart int) syntax.Span {
	if span.End < len(src) && isHorizSpace(src[span.End]) {
		start := span.Start
		for start > minStart && isHorizSpace(src[start-1]) {
			start--
		}
		return syntax.Span{Start: start, End: span.End}
	}
	return span
}
