package syntax_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"
)

func assertNodePartition(t *testing.T, doc *syntax.Document) {
	t.Helper()
	var rebuilt bytes.Buffer
	cursor := 0
	for _, n := range doc.Nodes {
		if n.Span.Start != cursor || n.Span.End < n.Span.Start || n.Span.End > len(doc.Source) {
			t.Fatalf("non-contiguous top-level node %s span %+v at cursor %d (len=%d)",
				n.Kind, n.Span, cursor, len(doc.Source))
		}
		rebuilt.Write(n.Span.Slice(doc.Source))
		cursor = n.Span.End
	}
	if cursor != len(doc.Source) {
		t.Fatalf("top-level nodes ended at %d, want %d", cursor, len(doc.Source))
	}
	if !bytes.Equal(rebuilt.Bytes(), doc.Source) {
		t.Fatalf("node partition did not reproduce source byte-for-byte")
	}
}

func parseStrictExpr(t *testing.T, exprSrc string) (*syntax.Document, *syntax.Expr) {
	t.Helper()
	src := []byte("{{ " + exprSrc + " }}")
	doc, err := syntax.ParseStrictV8("expr.html", src)
	if err != nil {
		t.Fatalf("ParseStrictV8(%q) failed: %v", exprSrc, err)
	}
	return doc, doc.Nodes[0].Variable.Expr
}

func TestParse_AllBuiltinAndCustomTags(t *testing.T) {
	t.Parallel()

	tpl := strings.Join([]string{
		`{% extends "base.html" %}`,
		`{% import "macros.html" btn, link as nav_link %}`,
		`{# note #}`,
		`{% verbatim %}{{ ignored }}{% endverbatim %}`,
		`{% comment %}broken {{ 1 + }} {% unknown %}{% endcomment note %}`,
		`{% block content %}`,
		`{% autoescape off %}{{ raw }}{% endautoescape %}`,
		`{% spaceless %}<p> {{ a }} </p>{% endspaceless %}`,
		`{% filter lower|truncatechars:10 %}HI{% endfilter %}`,
		`{% with x=1 y="two" %}{{ x }}{% endwith %}`,
		`{% with user.name as uname %}{{ uname }}{% endwith %}`,
		`{% for k, v in items sorted reversed %}{{ k }}={{ v }}{% empty %}none{% endfor %}`,
		`{% if a %}1{% elif b %}2{% else %}3{% endif %}`,
		`{% ifequal a b %}eq{% else %}neq{% endifequal %}`,
		`{% ifnotequal a b %}neq{% endifnotequal %}`,
		`{% ifchanged a b %}ch{% else %}same{% endifchanged %}`,
		`{% macro greet(name, loud=false) export %}Hi {{ name }}{% endmacro %}`,
		`{% include "part.html" if_exists with only=true k=1 only %}`,
		`{% include "dir/"|add:name only %}`,
		`{% firstof a b "fallback" %}`,
		`{% cycle "odd" "even" as row silent %}`,
		`{% set total = a + b %}`,
		`{% widthratio cur max 100 as pct %}`,
		`{% ssi "inc.html" parsed %}`,
		`{% lorem 3 p random %}`,
		`{% now "2006-01-02" fake %}`,
		`{% templatetag openblock %}`,
		`{% csrf_token %}`,
		`{% url "home" id=42 %}`,
		`{% endblock content %}`,
	}, "\n")

	doc, err := syntax.ParseStrictV8("full.html", []byte(tpl))
	if err != nil {
		t.Fatalf("ParseStrictV8 failed: %v", err)
	}
	assertNodePartition(t, doc)

	seenTags := make(map[syntax.TagKind]int)
	var seenCommentBlock, seenVerbatim, seenComment int
	syntax.Walk(doc, syntax.WalkOptions{Autoescape: true}, func(_ syntax.WalkContext, n *syntax.Node) {
		switch n.Kind {
		case syntax.NodeCommentBlock:
			seenCommentBlock++
			assertCommentBlockPayload(t, doc, n.CommentBlock)
		case syntax.NodeVerbatim:
			seenVerbatim++
		case syntax.NodeComment:
			seenComment++
		case syntax.NodeTag:
			seenTags[n.Tag.Kind]++
			assertStructuredTagPayload(t, n.Tag)
		case syntax.NodeText, syntax.NodeVariable:
		}
	}, nil)

	if seenCommentBlock != 1 || seenVerbatim != 1 || seenComment != 1 {
		t.Fatalf("special nodes = (commentBlock=%d, verbatim=%d, comment=%d)", seenCommentBlock, seenVerbatim, seenComment)
	}
	if seenTags[syntax.TagUnknown] != 2 {
		t.Fatalf("TagUnknown count = %d, want 2 (csrf_token and url)", seenTags[syntax.TagUnknown])
	}
	if seenTags[syntax.TagInclude] != 2 || seenTags[syntax.TagWith] != 2 {
		t.Fatalf("expected 2 includes and 2 with tags, got %+v", seenTags)
	}
}

func assertCommentBlockPayload(t *testing.T, doc *syntax.Document, cb *syntax.CommentBlockNode) {
	t.Helper()
	if got := string(cb.BodySpan.Slice(doc.Source)); got != "broken {{ 1 + }} {% unknown %}" {
		t.Fatalf("CommentBlock.BodySpan = %q", got)
	}
	if len(cb.CloseTag.Args) != 1 || cb.CloseTag.Args[0].Val != "note" {
		t.Fatalf("CommentBlock.CloseTag.Args = %+v, want [note]", cb.CloseTag.Args)
	}
}

func assertStructuredTagPayload(t *testing.T, tag *syntax.TagNode) {
	t.Helper()
	switch tag.Kind {
	case syntax.TagInclude:
		assertIncludePayload(t, tag.Include)
	case syntax.TagFor:
		assertForPayload(t, tag.For)
	case syntax.TagImport:
		assertImportPayload(t, tag.Import)
	case syntax.TagMacro:
		assertMacroPayload(t, tag.Macro)
	case syntax.TagWith:
		assertWithPayload(t, tag.With)
	case syntax.TagIf, syntax.TagFilter, syntax.TagAutoescape, syntax.TagSpaceless,
		syntax.TagBlock, syntax.TagIfEqual, syntax.TagIfNotEqual, syntax.TagIfChanged,
		syntax.TagExtends, syntax.TagFirstof, syntax.TagCycle, syntax.TagSet,
		syntax.TagWidthRatio, syntax.TagSSI, syntax.TagLorem, syntax.TagNow,
		syntax.TagTemplateTag, syntax.TagUnknown:
	}
}

func assertIncludePayload(t *testing.T, inc *syntax.IncludeTag) {
	t.Helper()
	if inc.IsStaticString {
		if !inc.IfExists || !inc.Only || len(inc.WithPairs) != 2 || inc.WithPairs[0].NameTok.Val != "only" {
			t.Fatalf("static include parsed unexpectedly: %+v", inc)
		}
		return
	}
	if !inc.Only || inc.Filename.Kind != syntax.ExprFiltered {
		t.Fatalf("dynamic include parsed unexpectedly: %+v", inc)
	}
}

func assertForPayload(t *testing.T, f *syntax.ForTag) {
	t.Helper()
	if f.KeyTok.Val != "k" || f.ValTok == nil || f.ValTok.Val != "v" || !f.Sorted || !f.Reversed || f.EmptyTag == nil {
		t.Fatalf("for tag parsed unexpectedly: %+v", f)
	}
}

func assertImportPayload(t *testing.T, imp *syntax.ImportTag) {
	t.Helper()
	if len(imp.Specs) != 2 || imp.Specs[1].AliasTok == nil || imp.Specs[1].AliasTok.Val != "nav_link" {
		t.Fatalf("import tag parsed unexpectedly: %+v", imp)
	}
}

func assertMacroPayload(t *testing.T, m *syntax.MacroTag) {
	t.Helper()
	if m.NameTok.Val != "greet" || len(m.Params) != 2 || m.Params[1].Default == nil || m.ExportTok == nil {
		t.Fatalf("macro tag parsed unexpectedly: %+v", m)
	}
}

func assertWithPayload(t *testing.T, w *syntax.WithTag) {
	t.Helper()
	if !w.OldStyle && len(w.Pairs) != 2 {
		t.Fatalf("new-style with pairs = %+v", w.Pairs)
	}
	if w.OldStyle && (len(w.Pairs) != 1 || w.Pairs[0].NameTok.Val != "uname") {
		t.Fatalf("old-style with pairs = %+v", w.Pairs)
	}
}

func assertPermissiveOnly(t *testing.T, give string) *syntax.Document {
	t.Helper()
	doc, err := syntax.Parse("v6.html", []byte(give))
	if err != nil {
		t.Fatalf("permissive Parse(%q) failed: %v", give, err)
	}
	assertNodePartition(t, doc)

	_, strictErr := syntax.ParseStrictV8("v6.html", []byte(give))
	if strictErr == nil {
		t.Fatalf("ParseStrictV8(%q) succeeded, want parse error", give)
	}
	if _, ok := errors.AsType[*syntax.ParseError](strictErr); !ok {
		t.Fatalf("ParseStrictV8 error type = %T, want *syntax.ParseError", strictErr)
	}
	return doc
}

func TestParse_V6ToleratedBlockTagsVsStrictV8(t *testing.T) {
	t.Parallel()

	t.Run("empty_and_trailing_pipe_filter", func(t *testing.T) {
		t.Parallel()
		doc := assertPermissiveOnly(t, "{% filter %}hello{% endfilter %}")
		if ft := doc.Nodes[0].Tag.Filter; len(ft.Filters) != 0 || ft.TrailingPipe != nil {
			t.Fatalf("FilterTag = %+v, want empty filters", ft)
		}
		doc2 := assertPermissiveOnly(t, "{% filter upper| %}hello{% endfilter %}")
		if ft := doc2.Nodes[0].Tag.Filter; len(ft.Filters) != 1 || ft.TrailingPipe == nil || ft.TrailingPipe.Val != "|" {
			t.Fatalf("FilterTag = %+v, want 1 filter + TrailingPipe", ft)
		}
	})

	t.Run("if_branch_order_and_duplicate_else", func(t *testing.T) {
		t.Parallel()
		doc := assertPermissiveOnly(t, "{% if a %}1{% else %}2{% elif b %}3{% endif %}")
		b := doc.Nodes[0].Tag.If.Branches
		if len(b) != 3 || b[1].Keyword != "else" || b[2].Keyword != "elif" {
			t.Fatalf("branches = %+v, want [if, else, elif]", b)
		}
		doc2 := assertPermissiveOnly(t, "{% if a %}1{% else %}2{% else %}3{% endif %}")
		b2 := doc2.Nodes[0].Tag.If.Branches
		if len(b2) != 3 || b2[1].Keyword != "else" || b2[2].Keyword != "else" {
			t.Fatalf("branches = %+v, want [if, else, else]", b2)
		}
	})

	t.Run("endtag_extra_args", func(t *testing.T) {
		t.Parallel()
		doc1 := assertPermissiveOnly(t, "{% autoescape on %}x{% endautoescape on %}")
		if args := doc1.Nodes[0].Tag.Autoescape.EndTag.Args; len(args) != 1 || args[0].Val != "on" {
			t.Fatalf("endautoescape args = %+v", args)
		}
		doc2 := assertPermissiveOnly(t, "{% filter upper %}x{% endfilter upper %}")
		if args := doc2.Nodes[0].Tag.Filter.EndTag.Args; len(args) != 1 || args[0].Val != "upper" {
			t.Fatalf("endfilter args = %+v", args)
		}
		doc3 := assertPermissiveOnly(t, "{% spaceless %}<b>x</b>{% endspaceless extra %}")
		if args := doc3.Nodes[0].Tag.Spaceless.EndTag.Args; len(args) != 1 || args[0].Val != "extra" {
			t.Fatalf("endspaceless args = %+v", args)
		}
	})

	t.Run("named_verbatim_rejected_in_strict_v8", func(t *testing.T) {
		t.Parallel()
		doc := assertPermissiveOnly(t, "{% verbatim foo %}raw{% endverbatim foo %}")
		if v := doc.Nodes[0].Verbatim; v == nil || v.Token.VerbatimName != "foo" {
			t.Fatalf("Verbatim = %+v, want VerbatimName='foo'", v)
		}
	})
}

func TestParse_V6ToleratedStandaloneTagsVsStrictV8(t *testing.T) {
	t.Parallel()

	t.Run("empty_firstof_and_cycle", func(t *testing.T) {
		t.Parallel()
		doc := assertPermissiveOnly(t, "{% firstof %}")
		if len(doc.Nodes[0].Tag.Firstof.Args) != 0 {
			t.Fatalf("expected 0 firstof args")
		}
		doc2 := assertPermissiveOnly(t, "{% cycle %}")
		if len(doc2.Nodes[0].Tag.Cycle.Args) != 0 {
			t.Fatalf("expected 0 cycle args")
		}
	})

	t.Run("macro_dup_param_and_import_trailing_comma", func(t *testing.T) {
		t.Parallel()
		doc := assertPermissiveOnly(t, "{% macro m(a, b=1, a=2) %}{{ a }}{% endmacro %}")
		if params := doc.Nodes[0].Tag.Macro.Params; len(params) != 3 || params[0].NameTok.Val != "a" || params[2].NameTok.Val != "a" {
			t.Fatalf("Params = %+v, want duplicate 'a'", params)
		}
		doc2 := assertPermissiveOnly(t, `{% import "lib.html" m1, m2, %}`)
		if imp := doc2.Nodes[0].Tag.Import; len(imp.Specs) != 2 || imp.TrailingComma == nil || imp.TrailingComma.Val != "," {
			t.Fatalf("Import = %+v, want TrailingComma", imp)
		}
	})

	t.Run("include_empty_with_and_empty_filename", func(t *testing.T) {
		t.Parallel()
		doc1 := assertPermissiveOnly(t, `{% include "f.html" with %}`)
		if inc := doc1.Nodes[0].Tag.Include; inc.WithTok == nil || !inc.EmptyWith || len(inc.WithPairs) != 0 {
			t.Fatalf("Include = %+v, want EmptyWith", inc)
		}
		doc2 := assertPermissiveOnly(t, `{% include "f.html" with only %}`)
		if inc := doc2.Nodes[0].Tag.Include; inc.WithTok == nil || !inc.EmptyWith || !inc.Only {
			t.Fatalf("Include = %+v, want EmptyWith + Only", inc)
		}
		doc3 := assertPermissiveOnly(t, `{% include "" %}`)
		if inc := doc3.Nodes[0].Tag.Include; !inc.IsStaticString || inc.Filename.StringTok.Decoded != "" {
			t.Fatalf("Include = %+v, want empty static filename", inc)
		}
	})
}

func TestParse_V6ToleratedRHSNotVsStrictV8(t *testing.T) {
	t.Parallel()

	t.Run("relational_rhs_not_and_bang", func(t *testing.T) {
		t.Parallel()
		doc1 := assertPermissiveOnly(t, "{% if a == not b %}x{% endif %}")
		rhs1 := doc1.Nodes[0].Tag.If.Branches[0].Cond.Links[0].Right
		if rhs1.Kind != syntax.ExprNot || !rhs1.InRHS || rhs1.OpTok.Val != "not" {
			t.Fatalf("rhs1 = %+v, want ExprNot{InRHS:true}", rhs1)
		}

		doc2 := assertPermissiveOnly(t, "{% if a != !b %}x{% endif %}")
		rhs2 := doc2.Nodes[0].Tag.If.Branches[0].Cond.Links[0].Right
		if rhs2.Kind != syntax.ExprNot || !rhs2.InRHS || rhs2.OpTok.Val != "!" {
			t.Fatalf("rhs2 = %+v, want ExprNot{InRHS:true, !}", rhs2)
		}
	})

	t.Run("rhs_not_precedes_plus_and_binds_over_mul", func(t *testing.T) {
		t.Parallel()
		doc := assertPermissiveOnly(t, "{% if a == not b + c %}x{% endif %}")
		rhs := doc.Nodes[0].Tag.If.Branches[0].Cond.Links[0].Right
		if rhs.Kind != syntax.ExprBinary || rhs.OpTok.Val != "+" {
			t.Fatalf("rhs = %+v, want Binary(+)", rhs)
		}
		if rhs.Left.Kind != syntax.ExprNot || !rhs.Left.InRHS || string(rhs.Left.Span.Slice(doc.Source)) != "not b" {
			t.Fatalf("rhs.Left = %+v (%q), want ExprNot('not b')", rhs.Left, string(rhs.Left.Span.Slice(doc.Source)))
		}

		docMul := assertPermissiveOnly(t, "{% if a == not b * c %}x{% endif %}")
		rhsMul := docMul.Nodes[0].Tag.If.Branches[0].Cond.Links[0].Right
		if rhsMul.Kind != syntax.ExprNot || !rhsMul.InRHS || rhsMul.Inner.Kind != syntax.ExprBinary || rhsMul.Inner.OpTok.Val != "*" {
			t.Fatalf("rhsMul = %+v, want ExprNot{InRHS:true, Inner: Binary(*)}", rhsMul)
		}
	})

	t.Run("arithmetic_and_unary_rhs_not", func(t *testing.T) {
		t.Parallel()
		doc1 := assertPermissiveOnly(t, "{{ 1 + not a }}")
		if e := doc1.Nodes[0].Variable.Expr; e.Kind != syntax.ExprBinary || e.Right.Kind != syntax.ExprNot || !e.Right.InRHS {
			t.Fatalf("1 + not a = %+v, want Binary with RHS ExprNot", e)
		}

		doc2 := assertPermissiveOnly(t, "{{ -not x }}")
		if e := doc2.Nodes[0].Variable.Expr; e.Kind != syntax.ExprUnary || e.Inner.Kind != syntax.ExprNot || !e.Inner.InRHS {
			t.Fatalf("-not x = %+v, want Unary(-, ExprNot{InRHS:true})", e)
		}
	})
}

func TestParse_ExpressionLogicAndRelationalShapes(t *testing.T) {
	t.Parallel()

	t.Run("flat_logic_chain_with_explicit_parens", func(t *testing.T) {
		t.Parallel()
		_, e := parseStrictExpr(t, "(a and b) or c && d || e")
		if e.Kind != syntax.ExprLogicChain || len(e.Terms) != 4 || len(e.Ops) != 3 {
			t.Fatalf("got %+v, want flat 4-term LogicChain", e)
		}
		if e.Terms[0].Kind != syntax.ExprParen {
			t.Fatalf("Terms[0].Kind = %s, want Paren", e.Terms[0].Kind)
		}
		wantOps := []string{"or", "&&", "||"}
		for i, op := range wantOps {
			if e.Ops[i].Val != op {
				t.Fatalf("Ops[%d] = %q, want %q", i, e.Ops[i].Val, op)
			}
		}
	})

	t.Run("not_over_relational_and_not_in", func(t *testing.T) {
		t.Parallel()
		_, e := parseStrictExpr(t, "not a not in b")
		if e.Kind != syntax.ExprNot || e.InRHS {
			t.Fatalf("got %+v, want top-level ExprNot", e)
		}
		rel := e.Inner
		if rel.Kind != syntax.ExprRelChain || len(rel.Links) != 1 || rel.Links[0].NotTok == nil || rel.Links[0].OpTok.Val != "in" {
			t.Fatalf("inner = %+v, want RelChain with 'not in'", rel)
		}
	})

	t.Run("chained_relational_including_in", func(t *testing.T) {
		t.Parallel()
		_, e := parseStrictExpr(t, "a == b in c")
		if e.Kind != syntax.ExprRelChain || len(e.Links) != 2 || e.Links[0].OpTok.Val != "==" || e.Links[1].OpTok.Val != "in" {
			t.Fatalf("got %+v, want 2-link RelChain (==, in)", e)
		}
	})
}

func TestParse_ExpressionUnaryFolding(t *testing.T) {
	t.Parallel()

	_, e1 := parseStrictExpr(t, "-5|add:10")
	if e1.Kind != syntax.ExprFiltered || e1.Base.Kind != syntax.ExprInt || e1.Base.SignTok == nil || e1.Base.SignTok.Val != "-" {
		t.Fatalf("-5|add:10 = %+v, want Filtered(signed ExprInt)", e1)
	}
	_, e2 := parseStrictExpr(t, "+1.5|floatformat:1")
	if e2.Kind != syntax.ExprFiltered || e2.Base.Kind != syntax.ExprFloat || e2.Base.SignTok == nil || e2.Base.SignTok.Val != "+" {
		t.Fatalf("+1.5|floatformat:1 = %+v, want Filtered(signed ExprFloat)", e2)
	}
	_, e3 := parseStrictExpr(t, "-2 ^ 2")
	if e3.Kind != syntax.ExprUnary || e3.OpTok.Val != "-" || e3.Inner.Kind != syntax.ExprBinary || e3.Inner.OpTok.Val != "^" {
		t.Fatalf("-2 ^ 2 = %+v, want Unary(-, Binary(^))", e3)
	}
	_, e4 := parseStrictExpr(t, "-5|add:10 ^ 2")
	if e4.Kind != syntax.ExprBinary || e4.OpTok.Val != "^" || e4.Left.Kind != syntax.ExprFiltered {
		t.Fatalf("-5|add:10 ^ 2 = %+v, want Binary(^, Filtered, 2)", e4)
	}
	_, e5 := parseStrictExpr(t, "-(5|add:10)")
	if e5.Kind != syntax.ExprUnary || e5.Inner.Kind != syntax.ExprParen {
		t.Fatalf("-(5|add:10) = %+v, want Unary(-, Paren)", e5)
	}
}

func TestParse_ExpressionFiltersVarsAndHelpers(t *testing.T) {
	t.Parallel()

	t.Run("filter_args_and_variable_chains", func(t *testing.T) {
		t.Parallel()
		_, e := parseStrictExpr(t, "x|add:+3|add:-1.5|join:[1, 2]")
		if e.Kind != syntax.ExprFiltered || len(e.Filters) != 3 {
			t.Fatalf("got %+v, want 3 filters", e)
		}
		if e.Filters[0].Arg.SignTok == nil || e.Filters[0].Arg.SignTok.Val != "+" {
			t.Fatalf("filter[0].Arg = %+v, want signed +3", e.Filters[0].Arg)
		}
		if e.Filters[1].Arg.SignTok == nil || e.Filters[1].Arg.SignTok.Val != "-" {
			t.Fatalf("filter[1].Arg = %+v, want signed -1.5", e.Filters[1].Arg)
		}
		if e.Filters[2].Arg.Kind != syntax.ExprList || len(e.Filters[2].Arg.Elems) != 2 {
			t.Fatalf("filter[2].Arg = %+v, want 2-elem list", e.Filters[2].Arg)
		}

		_, v := parseStrictExpr(t, "obj.0[k](1, name=v, )(2).field")
		if v.Kind != syntax.ExprVar || v.Ident.Val != "obj" || len(v.Parts) != 5 {
			t.Fatalf("got %+v, want ExprVar with 5 parts", v)
		}
		wantKinds := []syntax.VarPartKind{
			syntax.VarPartIndex,
			syntax.VarPartSubscript,
			syntax.VarPartCall,
			syntax.VarPartCall,
			syntax.VarPartField,
		}
		for i, wk := range wantKinds {
			if v.Parts[i].Kind != wk {
				t.Fatalf("Parts[%d].Kind = %s, want %s", i, v.Parts[i].Kind, wk)
			}
		}
	})

	t.Run("expr_predicate_helpers", func(t *testing.T) {
		t.Parallel()
		boolCases := []struct {
			expr string
			want bool
		}{
			{"true", true},
			{"(a == b)", true},
			{"a == 1 or b < 2", true},
			{"a == 1 or b", false},
			{"not (a == b)", true},
			{"not 5", false},
			{"x|divisibleby:2", true},
			{"x|length_is:0", true},
			{"x|upper", false},
		}
		for _, bc := range boolCases {
			_, e := parseStrictExpr(t, bc.expr)
			if got := syntax.IsProvablyBool(e); got != bc.want {
				t.Fatalf("IsProvablyBool(%q) = %v, want %v", bc.expr, got, bc.want)
			}
		}

		_, strE := parseStrictExpr(t, `"<br>"`)
		if val, ok := syntax.IsStringLiteral(strE); !ok || val != "<br>" {
			t.Fatalf("IsStringLiteral = (%q, %v), want (<br>, true)", val, ok)
		}
		_, numE := parseStrictExpr(t, "-42")
		if !syntax.IsNumericLiteral(numE) {
			t.Fatalf("expected IsNumericLiteral(-42) == true")
		}
		_, parenE := parseStrictExpr(t, "((x))")
		if u := syntax.UnwrapParens(parenE); u.Kind != syntax.ExprVar || u.Ident.Val != "x" {
			t.Fatalf("UnwrapParens = %+v, want ExprVar(x)", u)
		}
	})
}

func TestParse_ErrorsAndDepthLimit(t *testing.T) {
	t.Parallel()

	invalidCases := []struct {
		name string
		give string
	}{
		{name: "parenthesized_filter_arg", give: `{{ items|join:("<br>"|safe) }}`},
		{name: "missing_filter_arg", give: `{{ items|join: }}`},
		{name: "missing_filter_name", give: `{{ items| }}`},
		{name: "empty_variable_tag", give: `{{ }}`},
		{name: "extra_tokens_in_variable", give: `{{ a b }}`},
		{name: "mismatched_var_close", give: `{{ a %}`},
		{name: "mismatched_tag_close", give: `{% if a }}`},
		{name: "unclosed_if", give: `{% if a %}hello`},
		{name: "stray_endif", give: `{% endif %}`},
		{name: "stray_else", give: `{% else %}`},
		{name: "mismatched_endblock_name", give: `{% block a %}{% endblock b %}`},
		{name: "invalid_autoescape_mode", give: `{% autoescape maybe %}{% endautoescape %}`},
		{name: "invalid_lorem_method", give: `{% lorem 2 x %}`},
		{name: "invalid_templatetag", give: `{% templatetag bogus %}`},
		{name: "positional_after_named_call_arg", give: `{{ f(a=1, 2) }}`},
		{name: "duplicate_named_call_arg", give: `{{ f(a=1, a=2) }}`},
		{name: "unclosed_list", give: `{{ [1, 2 }}`},
		{name: "unclosed_comment_block", give: `{% comment %}abc`},
		{name: "comment_with_args", give: `{% comment note %}abc{% endcomment %}`},
		{name: "else_with_args", give: `{% if a %}1{% else foo %}2{% endif %}`},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := syntax.Parse("bad.html", []byte(tc.give)); err == nil {
				t.Fatalf("Parse(%q) succeeded, want error", tc.give)
			}
			if _, err := syntax.ParseStrictV8("bad.html", []byte(tc.give)); err == nil {
				t.Fatalf("ParseStrictV8(%q) succeeded, want error", tc.give)
			}
		})
	}

	t.Run("nesting_depth_guard", func(t *testing.T) {
		t.Parallel()
		deepCases := []string{
			strings.Repeat("{% if a %}", 1005) + strings.Repeat("{% endif %}", 1005),
			"{{ " + strings.Repeat("(", 1005) + "1" + strings.Repeat(")", 1005) + " }}",
			"{{ 1" + strings.Repeat(" + 1", 1005) + " }}",
			"{{ " + strings.Repeat("not ", 1005) + "a }}",
		}
		for _, src := range deepCases {
			_, err := syntax.Parse("deep.html", []byte(src))
			if err == nil {
				t.Fatalf("expected depth limit error, got nil")
			}
			if _, ok := errors.AsType[*syntax.ParseError](err); !ok {
				t.Fatalf("error type = %T, want *syntax.ParseError", err)
			}
		}
	})
}

func TestWalk_AutoescapeAndConditionContext(t *testing.T) {
	t.Parallel()

	t.Run("autoescape_stack", func(t *testing.T) {
		t.Parallel()
		src := `{{ a }}{% autoescape off %}{{ b }}{% autoescape on %}{{ c }}{% endautoescape %}{{ d }}{% endautoescape %}{{ e }}`
		doc, err := syntax.Parse("ae.html", []byte(src))
		if err != nil {
			t.Fatalf("Parse error = %v", err)
		}

		type rec struct {
			auto bool
			src  syntax.EscapeSource
		}
		got := make(map[string]rec)
		syntax.Walk(doc, syntax.WalkOptions{Autoescape: true}, nil, func(ctx syntax.WalkContext, e *syntax.Expr) {
			if e.Kind == syntax.ExprVar {
				got[e.Ident.Val] = rec{auto: ctx.Autoescape, src: ctx.AutoescapeSrc}
			}
		})

		want := map[string]rec{
			"a": {true, syntax.EscapeDefault},
			"b": {false, syntax.EscapeExplicitOff},
			"c": {true, syntax.EscapeExplicitOn},
			"d": {false, syntax.EscapeExplicitOff},
			"e": {true, syntax.EscapeDefault},
		}
		for k, w := range want {
			if got[k] != w {
				t.Fatalf("var %q autoescape = %+v, want %+v", k, got[k], w)
			}
		}
	})

	t.Run("condition_vs_value_and_filter_arg", func(t *testing.T) {
		t.Parallel()
		src := `{% if a and b %}{% elif (c or d) == true %}{% elif not (e or f) %}{% endif %}{{ g or h }}{% ifequal i or j k %}{% endifequal %}{{ x|join:sep }}{% filter default:fb %}{% endfilter %}`
		doc, err := syntax.Parse("cond.html", []byte(src))
		if err != nil {
			t.Fatalf("Parse error = %v", err)
		}

		logicCond := make(map[string]bool)
		filterArgs := make(map[string]bool)
		syntax.Walk(doc, syntax.WalkOptions{Autoescape: true}, nil, func(ctx syntax.WalkContext, e *syntax.Expr) {
			if e.Kind == syntax.ExprLogicChain {
				logicCond[string(e.Span.Slice(doc.Source))] = ctx.InCondition
			}
			if e.Kind == syntax.ExprVar && ctx.InFilterArg {
				filterArgs[e.Ident.Val] = true
			}
		})

		wantCond := map[string]bool{
			"a and b": true,
			"c or d":  false,
			"e or f":  true,
			"g or h":  false,
			"i or j":  false,
		}
		for exprText, want := range wantCond {
			if got, ok := logicCond[exprText]; !ok || got != want {
				t.Fatalf("InCondition(%q) = (%v, seen=%v), want %v", exprText, got, ok, want)
			}
		}
		if !filterArgs["sep"] || !filterArgs["fb"] || filterArgs["x"] {
			t.Fatalf("filterArgs = %+v, want sep=true, fb=true, x=false", filterArgs)
		}
	})
}

func TestWalk_BoundVarsOpaqueRegionsAndParents(t *testing.T) {
	t.Parallel()

	t.Run("bound_vars_loop_depth_and_opaque_regions", func(t *testing.T) {
		t.Parallel()
		src := strings.Join([]string{
			`{% for range in range %}{{ range }}{% for inner in items %}{{ inner }}{% empty %}{{ empty_inner }}{% endfor %}{% empty %}{{ range }}{% endfor %}`,
			`{{ range }}`,
			`{% with range=range %}{{ range }}{% endwith %}{{ range }}`,
			`{% for x in xs %}{% macro m(range) %}{{ range }}{{ m() }}{% endmacro %}{% endfor %}`,
			`{% set range = range %}{{ range }}`,
			`{% verbatim %}{{ in_verbatim }}{% endverbatim %}`,
			`{% comment %}{{ in_comment }}{% endcomment %}`,
		}, "")
		doc, err := syntax.Parse("scope.html", []byte(src))
		if err != nil {
			t.Fatalf("Parse error = %v", err)
		}

		type varSighting struct {
			name      string
			bound     bool
			loopDepth int
			inMacro   bool
		}
		var sightings []varSighting
		syntax.Walk(doc, syntax.WalkOptions{Autoescape: true}, nil, func(ctx syntax.WalkContext, e *syntax.Expr) {
			if e.Kind != syntax.ExprVar {
				return
			}
			sightings = append(sightings, varSighting{
				name:      e.Ident.Val,
				bound:     ctx.IsBound(e.Ident.Val),
				loopDepth: ctx.LoopDepth,
				inMacro:   ctx.InMacro,
			})
		})

		want := []varSighting{
			{"range", false, 0, false},
			{"range", true, 1, false},
			{"items", false, 1, false},
			{"inner", true, 2, false},
			{"empty_inner", false, 1, false},
			{"range", false, 0, false},
			{"range", false, 0, false},
			{"range", false, 0, false},
			{"range", true, 0, false},
			{"range", false, 0, false},
			{"xs", false, 0, false},
			{"range", true, 0, true},
			{"m", true, 0, true},
			{"range", false, 0, false},
			{"range", true, 0, false},
		}
		if len(sightings) != len(want) {
			t.Fatalf("got %d sightings (%+v), want %d", len(sightings), sightings, len(want))
		}
		for i, w := range want {
			if sightings[i] != w {
				t.Fatalf("sighting[%d] = %+v, want %+v", i, sightings[i], w)
			}
		}
	})

	t.Run("parent_nodes_and_exprs", func(t *testing.T) {
		t.Parallel()
		doc, err := syntax.Parse("parents.html", []byte(`{% if ok %}{{ items|join:"<br>" }}{% endif %}`))
		if err != nil {
			t.Fatalf("Parse error = %v", err)
		}

		checked := false
		syntax.Walk(doc, syntax.WalkOptions{Autoescape: true}, nil, func(ctx syntax.WalkContext, e *syntax.Expr) {
			if e.Kind == syntax.ExprString && e.StringTok.Decoded == "<br>" {
				checked = true
				if !ctx.InVariable || !ctx.InFilterArg {
					t.Fatalf("expected InVariable && InFilterArg, got (%v, %v)", ctx.InVariable, ctx.InFilterArg)
				}
				if len(ctx.ParentNodes) != 2 || ctx.ParentNodes[0].Kind != syntax.NodeTag || ctx.ParentNodes[1].Kind != syntax.NodeVariable {
					t.Fatalf("ParentNodes = %+v, want [NodeTag(if), NodeVariable]", ctx.ParentNodes)
				}
				if len(ctx.ParentExprs) != 1 || ctx.ParentExprs[0].Kind != syntax.ExprFiltered {
					t.Fatalf("ParentExprs = %+v, want [ExprFiltered]", ctx.ParentExprs)
				}
			}
		})
		if !checked {
			t.Fatalf("expected to visit string literal '<br>'")
		}
	})
}

func FuzzParse(f *testing.F) {
	seeds := []string{
		"",
		"{{ a and b or c|safe|upper }}",
		"{% if a == not b + c %}x{% else %}y{% elif d %}z{% endif %}",
		"{% for k, v in items sorted reversed %}{{ k }}{% empty %}none{% endfor %}",
		"{% filter upper| %}body{% endfilter extra %}",
		"{% autoescape off %}{{ x|join:\"<br>\"|safe }}{% endautoescape off %}",
		"{% verbatim myb %}{{ raw }}{% endverbatim %}{% endverbatim myb %}",
		"{#--- comment ---#}{#-#}{#--#}",
		"{% comment %}unparsed {{ @@@ }}{% endcomment %}",
		`{% include "f.html" if_exists with only=true a=1 only %}`,
		`{% import "lib.html" m1 as a1, m2, %}`,
		`{% macro m(a=1, a=2) export %}{{ a }}{% endmacro %}`,
		"{{ -5|add:10 ^ 2 + (-2 ^ 2) }}",
		"{{ obj.0[a + b](1, k=v)(2).c }}",
		"\xEF\xBB\xBF{{- 123abc -}}\r\n",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		doc, err := syntax.Parse("fuzz.html", data)
		if err == nil {
			assertNodePartition(t, doc)
			syntax.Walk(doc, syntax.WalkOptions{Autoescape: true}, func(_ syntax.WalkContext, n *syntax.Node) {
				if n.Span.Start < 0 || n.Span.End < n.Span.Start || n.Span.End > len(doc.Source) {
					t.Fatalf("node %s span %+v out of bounds (len=%d)", n.Kind, n.Span, len(doc.Source))
				}
			}, func(_ syntax.WalkContext, e *syntax.Expr) {
				if e.Span.Start < 0 || e.Span.End < e.Span.Start || e.Span.End > len(doc.Source) {
					t.Fatalf("expr %s span %+v out of bounds (len=%d)", e.Kind, e.Span, len(doc.Source))
				}
			})
		}

		// Strict parse must never panic either.
		_, _ = syntax.ParseStrictV8("fuzz.html", data)
	})
}
