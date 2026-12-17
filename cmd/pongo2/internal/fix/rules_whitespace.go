package fix

import (
	"bytes"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

const categoryWhitespace = "whitespace"

func whitespaceRules() []Rule {
	return []Rule{
		{
			ID:       "whitespace-comments-verbatim",
			Category: categoryWhitespace,
			Severity: SeverityWarn,
			Summary:  "Warn that post-v8.0.1 TrimBlocks/LStripBlocks also apply to {# ... #} comments and outside {% verbatim %}",
			Check:    checkWhitespaceCommentsVerbatim,
		},
		{
			ID:       "whitespace-extends-import",
			Category: categoryWhitespace,
			Severity: SeverityWarn,
			Summary:  "Warn that v8 TrimBlocks/LStripBlocks apply to {% extends %}/{% import %} templates, CRLF, and mid-line spacing",
			Check:    checkWhitespaceExtendsImport,
		},
	}
}

func checkWhitespaceCommentsVerbatim(doc *syntax.Document, opts Options) []Finding {
	if !opts.TrimBlocks && !opts.LStripBlocks {
		return nil
	}

	var findings []Finding
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		switch node.Kind {
		case syntax.NodeComment:
			findings = append(findings, Finding{
				RuleID:   "whitespace-comments-verbatim",
				Category: categoryWhitespace,
				Severity: SeverityWarn,
				Span:     node.Span,
				Summary:  "Post-v8.0.1 releases apply TrimBlocks/LStripBlocks to {# ... #} comments (v6 and v8.0.1 did not).",
				LongHelp: "In v6 and v8.0.1, single-line comments were ignored by TrimBlocks and LStripBlocks. Newer v8 releases strip leading indentation before {# ... #} under LStripBlocks and trailing newlines after {# ... #} under TrimBlocks. On post-v8.0.1 releases you can opt out per comment with {#+ ... +#}.",
			})
		case syntax.NodeVerbatim:
			findings = append(findings, Finding{
				RuleID:   "whitespace-comments-verbatim",
				Category: categoryWhitespace,
				Severity: SeverityWarn,
				Span:     node.Span,
				Summary:  "Post-v8.0.1 releases apply TrimBlocks/LStripBlocks outside {% verbatim %}...{% endverbatim %} blocks (v6 and v8.0.1 did not).",
				LongHelp: "In v6 and v8.0.1, TrimBlocks and LStripBlocks skipped {% verbatim %} delimiters. Newer v8 releases strip line-leading indentation before {% verbatim %} and trailing newlines after {% endverbatim %}. Do not insert {%+ / +%} unless targeting post-v8.0.1, because v8.0.1 rejects those delimiters.",
			})
		case syntax.NodeText, syntax.NodeCommentBlock, syntax.NodeVariable, syntax.NodeTag:
		default:
		}
	}, nil)
	return findings
}

func checkWhitespaceExtendsImport(doc *syntax.Document, opts Options) []Finding {
	if !opts.TrimBlocks && !opts.LStripBlocks {
		return nil
	}

	var findings []Finding
	var firstBlockTag *syntax.Node
	warnedSpan := false

	syntax.Walk(doc, syntax.WalkOptions{Autoescape: opts.Autoescape}, func(_ syntax.WalkContext, node *syntax.Node) {
		switch node.Kind {
		case syntax.NodeCommentBlock, syntax.NodeVerbatim:
			if firstBlockTag == nil {
				firstBlockTag = node
			}
		case syntax.NodeTag:
			if node.Tag == nil {
				return
			}
			if firstBlockTag == nil {
				firstBlockTag = node
			}
			switch node.Tag.Kind {
			case syntax.TagExtends:
				warnedSpan = true
				findings = append(findings, Finding{
					RuleID:   "whitespace-extends-import",
					Category: categoryWhitespace,
					Severity: SeverityWarn,
					Span:     node.Span,
					Summary:  "In v8, TrimBlocks/LStripBlocks also apply to parent templates loaded via {% extends %}, strip CRLF, and preserve mid-line spaces.",
					LongHelp: "In v6, TrimBlocks and LStripBlocks only trimmed the child template and ignored parent templates, left CRLF untrimmed, and stripped mid-line spaces before block tags. Review inherited template whitespace under v8.",
				})
			case syntax.TagImport:
				warnedSpan = true
				findings = append(findings, Finding{
					RuleID:   "whitespace-extends-import",
					Category: categoryWhitespace,
					Severity: SeverityWarn,
					Span:     node.Span,
					Summary:  "In v8, TrimBlocks/LStripBlocks also apply to macro templates loaded via {% import %}, strip CRLF, and preserve mid-line spaces.",
					LongHelp: "In v6, TrimBlocks and LStripBlocks were not applied to templates imported via {% import %}. In v8, imported macro templates are trimmed using the TemplateSet whitespace options.",
				})
			case syntax.TagIf, syntax.TagFor, syntax.TagFilter, syntax.TagAutoescape,
				syntax.TagSpaceless, syntax.TagWith, syntax.TagBlock, syntax.TagMacro,
				syntax.TagIfEqual, syntax.TagIfNotEqual, syntax.TagIfChanged, syntax.TagInclude,
				syntax.TagFirstof, syntax.TagCycle, syntax.TagSet, syntax.TagWidthRatio,
				syntax.TagSSI, syntax.TagLorem, syntax.TagNow, syntax.TagTemplateTag,
				syntax.TagUnknown:
			default:
			}
		case syntax.NodeText, syntax.NodeComment, syntax.NodeVariable:
		default:
		}
	}, nil)

	if firstBlockTag != nil && !warnedSpan && bytes.Contains(doc.Source, []byte("\r\n")) {
		findings = append(findings, Finding{
			RuleID:   "whitespace-extends-import",
			Category: categoryWhitespace,
			Severity: SeverityWarn,
			Span:     firstBlockTag.Span,
			Summary:  "Template uses CRLF line endings with block tags; v8 TrimBlocks strips CRLF (v6 only stripped LF) and LStripBlocks preserves mid-line spaces.",
			LongHelp: "In v6, TrimBlocks only stripped '\\n' and left '\\r\\n' untouched, while LStripBlocks stripped mid-line spaces before block tags. In v8, TrimBlocks strips both '\\r\\n' and '\\n' and LStripBlocks only strips leading line indentation.",
		})
	}

	return findings
}
