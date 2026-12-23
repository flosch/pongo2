package fix

import (
	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

// guardPrevTagArgEditsFromCtx emits parentheses around the preceding argument
// of a space-separated multi-arg tag (firstof, cycle, ifchanged, widthratio,
// ifequal, ifnotequal) when inserting a leading '(' at targetStart would cause
// pongo2's whitespace-insensitive grammar to parse "prev (expr)" as a function
// call.
func guardPrevTagArgEditsFromCtx(wctx syntax.WalkContext, targetStart int) []Edit {
	if wctx.InTag == 0 || wctx.InFilterArg || len(wctx.ParentNodes) == 0 {
		return nil
	}
	owner := wctx.ParentNodes[len(wctx.ParentNodes)-1]
	if owner == nil || owner.Kind != syntax.NodeTag {
		return nil
	}
	return guardPrevTagArgEdits(owner.Tag, targetStart)
}

// guardPrevTagArgEdits is guardPrevTagArgEditsFromCtx for the arguments of tag.
func guardPrevTagArgEdits(tag *syntax.TagNode, targetStart int) []Edit {
	args := multiArgTagExprs(tag)
	for i := 1; i < len(args); i++ {
		if args[i] == nil || args[i].Span.Start != targetStart {
			continue
		}
		// The parentheses around an argument need the same guard in turn.
		var edits []Edit
		for j := i - 1; j >= 0 && endsInCallableVar(args[j]); j-- {
			prev := args[j]
			edits = append(edits,
				Edit{
					Span:      syntax.Span{Start: prev.Span.Start, End: prev.Span.Start},
					NewText:   "(",
					Scope:     prev.Span,
					Side:      SideOpen,
					Layer:     LayerTag,
					GuardSpan: prev.Span,
				},
				Edit{
					Span:      syntax.Span{Start: prev.Span.End, End: prev.Span.End},
					NewText:   ")",
					Scope:     prev.Span,
					Side:      SideClose,
					Layer:     LayerTag,
					GuardSpan: prev.Span,
				},
			)
		}
		return edits
	}
	return nil
}

func multiArgTagExprs(tag *syntax.TagNode) []*syntax.Expr {
	if tag == nil {
		return nil
	}
	switch tag.Kind {
	case syntax.TagFirstof:
		if tag.Firstof != nil {
			return tag.Firstof.Args
		}
	case syntax.TagCycle:
		if tag.Cycle != nil {
			return tag.Cycle.Args
		}
	case syntax.TagIfChanged:
		if tag.IfChanged != nil {
			return tag.IfChanged.Watched
		}
	case syntax.TagWidthRatio:
		if tag.WidthRatio != nil {
			return []*syntax.Expr{tag.WidthRatio.Current, tag.WidthRatio.Max, tag.WidthRatio.Width}
		}
	case syntax.TagIfEqual, syntax.TagIfNotEqual:
		if tag.IfEqual != nil {
			return []*syntax.Expr{tag.IfEqual.Left, tag.IfEqual.Right}
		}
	case syntax.TagIf, syntax.TagFor, syntax.TagFilter, syntax.TagAutoescape,
		syntax.TagSpaceless, syntax.TagWith, syntax.TagBlock, syntax.TagMacro,
		syntax.TagImport, syntax.TagInclude, syntax.TagExtends, syntax.TagSet,
		syntax.TagSSI, syntax.TagLorem, syntax.TagNow, syntax.TagTemplateTag,
		syntax.TagUnknown:
	default:
	}
	return nil
}

// endsInCallableVar reports whether e ends in an unparenthesized variable
// expression (including a variable inside a trailing filter argument) that
// would consume an immediately following '(' token as a function call in
// pongo2's grammar.
func endsInCallableVar(e *syntax.Expr) bool {
	if e == nil {
		return false
	}
	switch e.Kind {
	case syntax.ExprVar:
		return true
	case syntax.ExprFiltered:
		if len(e.Filters) == 0 {
			return endsInCallableVar(e.Base)
		}
		last := e.Filters[len(e.Filters)-1]
		if last.Arg != nil {
			return endsInCallableVar(last.Arg)
		}
		return false
	case syntax.ExprBinary:
		return endsInCallableVar(e.Right)
	case syntax.ExprLogicChain:
		if len(e.Terms) == 0 {
			return false
		}
		return endsInCallableVar(e.Terms[len(e.Terms)-1])
	case syntax.ExprRelChain:
		if len(e.Links) == 0 {
			return false
		}
		return endsInCallableVar(e.Links[len(e.Links)-1].Right)
	case syntax.ExprNot, syntax.ExprUnary:
		return endsInCallableVar(e.Inner)
	case syntax.ExprParen, syntax.ExprString, syntax.ExprInt, syntax.ExprFloat,
		syntax.ExprBool, syntax.ExprList:
		return false
	default:
		return false
	}
}

// wrapNodeEdits produces LayerTagWrapper edits that wrap node with
// "{% <openBody> %}...{% <closeBody> %}", moving any outer '-' trim markers
// from node's opening and closing delimiters onto the wrapper tags so adjacent
// whitespace trimming is preserved.
func wrapNodeEdits(node *syntax.Node, openBody, closeBody string, guardSpan syntax.Span) []Edit {
	openTok, closeTok, hasDelims := nodeOuterDelims(node)

	openText := "{% " + openBody + " %}"
	closeText := "{% " + closeBody + " %}"
	edits := make([]Edit, 0, 4)

	stripLeft := hasDelims && openTok.Marker == '-' && openTok.Span.Len() == 3
	stripRight := hasDelims && closeTok.Marker == '-' && closeTok.Span.Len() == 3
	if stripLeft {
		openText = "{%- " + openBody + " %}"
	}
	if stripRight {
		closeText = "{% " + closeBody + " -%}"
	}

	edits = append(edits, Edit{
		Span:      syntax.Span{Start: node.Span.Start, End: node.Span.Start},
		NewText:   openText,
		Scope:     node.Span,
		Side:      SideOpen,
		Layer:     LayerTagWrapper,
		GuardSpan: guardSpan,
	})
	if stripLeft {
		edits = append(edits, Edit{
			Span:      syntax.Span{Start: openTok.Span.Start + 2, End: openTok.Span.End},
			NewText:   "",
			Scope:     node.Span,
			Side:      SideReplace,
			Layer:     LayerTag,
			GuardSpan: guardSpan,
		})
	}
	if stripRight {
		edits = append(edits, Edit{
			Span:      syntax.Span{Start: closeTok.Span.Start, End: closeTok.Span.Start + 1},
			NewText:   "",
			Scope:     node.Span,
			Side:      SideReplace,
			Layer:     LayerTag,
			GuardSpan: guardSpan,
		})
	}
	edits = append(edits, Edit{
		Span:      syntax.Span{Start: node.Span.End, End: node.Span.End},
		NewText:   closeText,
		Scope:     node.Span,
		Side:      SideClose,
		Layer:     LayerTagWrapper,
		GuardSpan: guardSpan,
	})
	return edits
}

// prependTagEdits inserts "{% <tagBody> %}" immediately before node, moving
// any leading '-' trim marker from node's opening delimiter onto the prepended
// tag so whitespace before the statement continues to be trimmed.
func prependTagEdits(node *syntax.Node, tagBody string) []Edit {
	openTok, _, hasDelims := nodeOuterDelims(node)
	openText := "{% " + tagBody + " %}"
	stripLeft := hasDelims && openTok.Marker == '-' && openTok.Span.Len() == 3
	if stripLeft {
		openText = "{%- " + tagBody + " %}"
	}

	edits := make([]Edit, 0, 2)
	edits = append(edits, Edit{
		Span:    syntax.Span{Start: node.Span.Start, End: node.Span.Start},
		NewText: openText,
		Scope:   node.Span,
		Side:    SideOpen,
		Layer:   LayerTagWrapper,
	})
	if stripLeft {
		edits = append(edits, Edit{
			Span:    syntax.Span{Start: openTok.Span.Start + 2, End: openTok.Span.End},
			NewText: "",
			Scope:   node.Span,
			Side:    SideReplace,
			Layer:   LayerTag,
		})
	}
	return edits
}

func nodeOuterDelims(node *syntax.Node) (openTok, closeTok syntax.Token, ok bool) {
	if node == nil {
		return syntax.Token{}, syntax.Token{}, false
	}
	switch node.Kind {
	case syntax.NodeVariable:
		if node.Variable != nil {
			return node.Variable.OpenTok, node.Variable.CloseTok, true
		}
	case syntax.NodeTag:
		if node.Tag != nil {
			openTok = node.Tag.OpenTag.OpenTok
			closeTok = node.Tag.OpenTag.CloseTok
			if endTag, hasEnd := tagEndTag(node.Tag); hasEnd {
				closeTok = endTag.CloseTok
			}
			return openTok, closeTok, true
		}
	case syntax.NodeText, syntax.NodeComment, syntax.NodeVerbatim, syntax.NodeCommentBlock:
	default:
	}
	return syntax.Token{}, syntax.Token{}, false
}

func tagEndTag(tag *syntax.TagNode) (syntax.EndTag, bool) {
	switch tag.Kind {
	case syntax.TagIf:
		if tag.If != nil {
			return tag.If.EndTag, true
		}
	case syntax.TagFor:
		if tag.For != nil {
			return tag.For.EndTag, true
		}
	case syntax.TagFilter:
		if tag.Filter != nil {
			return tag.Filter.EndTag, true
		}
	case syntax.TagAutoescape:
		if tag.Autoescape != nil {
			return tag.Autoescape.EndTag, true
		}
	case syntax.TagSpaceless:
		if tag.Spaceless != nil {
			return tag.Spaceless.EndTag, true
		}
	case syntax.TagWith:
		if tag.With != nil {
			return tag.With.EndTag, true
		}
	case syntax.TagBlock:
		if tag.Block != nil {
			return tag.Block.EndTag, true
		}
	case syntax.TagMacro:
		if tag.Macro != nil {
			return tag.Macro.EndTag, true
		}
	case syntax.TagIfEqual, syntax.TagIfNotEqual:
		if tag.IfEqual != nil {
			return tag.IfEqual.EndTag, true
		}
	case syntax.TagIfChanged:
		if tag.IfChanged != nil {
			return tag.IfChanged.EndTag, true
		}
	case syntax.TagImport, syntax.TagInclude, syntax.TagExtends, syntax.TagFirstof,
		syntax.TagCycle, syntax.TagSet, syntax.TagWidthRatio, syntax.TagSSI,
		syntax.TagLorem, syntax.TagNow, syntax.TagTemplateTag, syntax.TagUnknown:
	default:
	}
	return syntax.EndTag{}, false
}
