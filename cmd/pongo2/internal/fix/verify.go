package fix

import (
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"

	"github.com/flosch/pongo2/v8"
)

// VerifyV8 validates that src is syntactically valid pongo2 v8 template source.
//
// Verification runs in two layers:
//  1. Strict v8 grammar validation via [syntax.ParseStrictV8].
//  2. Official pongo2/v8 parser verification via an ephemeral [pongo2.TemplateSet]
//     populated with no-op stub filters for referenced non-builtin filters and an
//     in-memory stub loader that serves empty templates for extends/include/ssi
//     and synthesizes exported macro stubs for static {% import %} tags.
//
// Layer 2 is skipped gracefully when the template contains unrecognized custom
// tags ([syntax.TagUnknown]) or post-v8.0.1 syntax accepted by Layer 1 (such as
// "{%+" / "+%}" markers, "with only=..." include bindings, or signed "+N"
// filter arguments), relying on Layer 1 in those cases.
func VerifyV8(filename string, src []byte) error {
	doc, err := syntax.ParseStrictV8(filename, src)
	if err != nil {
		return fmt.Errorf("strict v8 syntax check: %w", err)
	}

	meta := collectVerifyMeta(doc)
	if meta.skipLayer2 {
		return nil
	}

	loader := newVerifyStubLoader(meta.importedMacros)
	set := pongo2.NewSet("verify", loader)

	for _, name := range meta.filterNames() {
		if !set.FilterExists(name) {
			if err := set.RegisterFilter(name, noopFilter); err != nil {
				return fmt.Errorf("register stub filter %q: %w", name, err)
			}
		}
	}

	if _, err := set.FromBytes(src); err != nil {
		return fmt.Errorf("pongo2 v8 verification: %w", err)
	}
	return nil
}

type verifyMeta struct {
	skipLayer2     bool
	filters        map[string]struct{}
	importedMacros map[string][]string
}

func collectVerifyMeta(doc *syntax.Document) verifyMeta {
	meta := verifyMeta{
		filters:        make(map[string]struct{}),
		importedMacros: make(map[string][]string),
	}

	syntax.Walk(doc, syntax.WalkOptions{},
		func(_ syntax.WalkContext, node *syntax.Node) {
			meta.inspectNode(node)
		},
		func(_ syntax.WalkContext, expr *syntax.Expr) {
			if expr.Kind == syntax.ExprFiltered {
				for i := range expr.Filters {
					meta.addFilter(expr.Filters[i].Name)
					if isPlusSignedLiteral(expr.Filters[i].Arg) {
						meta.skipLayer2 = true
					}
				}
			}
		},
	)

	return meta
}

func (m *verifyMeta) inspectNode(node *syntax.Node) {
	switch node.Kind {
	case syntax.NodeText, syntax.NodeComment:
		return
	case syntax.NodeVerbatim:
		if node.Verbatim != nil && hasPlusVerbatim(node.Verbatim.Token) {
			m.skipLayer2 = true
		}
	case syntax.NodeCommentBlock:
		if node.CommentBlock != nil &&
			(hasPlusHeader(node.CommentBlock.OpenTag) || hasPlusEndTag(node.CommentBlock.CloseTag)) {
			m.skipLayer2 = true
		}
	case syntax.NodeVariable:
		if node.Variable != nil &&
			(node.Variable.OpenTok.Marker == '+' || node.Variable.CloseTok.Marker == '+') {
			m.skipLayer2 = true
		}
	case syntax.NodeTag:
		if node.Tag == nil {
			return
		}
		m.inspectTag(node.Tag)
	default:
	}
}

func (m *verifyMeta) inspectTag(tag *syntax.TagNode) {
	if hasPlusTag(tag) {
		m.skipLayer2 = true
	}

	switch tag.Kind {
	case syntax.TagUnknown:
		m.skipLayer2 = true
	case syntax.TagFilter:
		if tag.Filter != nil {
			for i := range tag.Filter.Filters {
				m.addFilter(tag.Filter.Filters[i].Name)
				if isPlusSignedLiteral(tag.Filter.Filters[i].Arg) {
					m.skipLayer2 = true
				}
			}
		}
	case syntax.TagInclude:
		if tag.Include != nil {
			for i := range tag.Include.WithPairs {
				if tag.Include.WithPairs[i].NameTok.Val == "only" {
					m.skipLayer2 = true
					break
				}
			}
		}
	case syntax.TagImport:
		if tag.Import != nil {
			target := cleanStubPath(tag.Import.PathTok.Decoded)
			for i := range tag.Import.Specs {
				m.addImportedMacro(target, tag.Import.Specs[i].NameTok.Val)
			}
		}
	case syntax.TagIf, syntax.TagFor, syntax.TagAutoescape, syntax.TagSpaceless,
		syntax.TagWith, syntax.TagBlock, syntax.TagMacro, syntax.TagIfEqual,
		syntax.TagIfNotEqual, syntax.TagIfChanged,
		syntax.TagExtends, syntax.TagFirstof, syntax.TagCycle, syntax.TagSet,
		syntax.TagWidthRatio, syntax.TagSSI, syntax.TagLorem, syntax.TagNow,
		syntax.TagTemplateTag:
		// Handled by stub loader defaults (empty template) and expression walker.
	default:
	}
}

func (m *verifyMeta) addFilter(name string) {
	if name != "" {
		m.filters[name] = struct{}{}
	}
}

func (m *verifyMeta) addImportedMacro(target, macroName string) {
	if target == "" || macroName == "" {
		return
	}
	if !slices.Contains(m.importedMacros[target], macroName) {
		m.importedMacros[target] = append(m.importedMacros[target], macroName)
	}
}

func (m *verifyMeta) filterNames() []string {
	names := make([]string, 0, len(m.filters))
	for name := range m.filters {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func hasPlusVerbatim(tok syntax.Token) bool {
	return tok.OpenLeftMarker == '+' || tok.OpenRightMarker == '+' ||
		tok.CloseLeftMarker == '+' || tok.CloseRightMarker == '+'
}

func isPlusSignedLiteral(arg *syntax.Expr) bool {
	u := syntax.UnwrapParens(arg)
	if u == nil {
		return false
	}
	return (u.Kind == syntax.ExprInt || u.Kind == syntax.ExprFloat) &&
		u.SignTok != nil && u.SignTok.Val == "+"
}

func hasPlusHeader(h syntax.TagHeader) bool {
	return h.OpenTok.Marker == '+' || h.CloseTok.Marker == '+'
}

func hasPlusEndTag(e syntax.EndTag) bool {
	return e.OpenTok.Marker == '+' || e.CloseTok.Marker == '+'
}

func hasPlusHeaderPtr(h *syntax.TagHeader) bool {
	return h != nil && hasPlusHeader(*h)
}

func hasPlusTag(tag *syntax.TagNode) bool {
	if hasPlusHeader(tag.OpenTag) {
		return true
	}

	switch tag.Kind {
	case syntax.TagIf:
		return hasPlusIfTag(tag.If)
	case syntax.TagFor:
		return tag.For != nil && (hasPlusHeaderPtr(tag.For.EmptyTag) || hasPlusEndTag(tag.For.EndTag))
	case syntax.TagIfEqual, syntax.TagIfNotEqual:
		return tag.IfEqual != nil && (hasPlusHeaderPtr(tag.IfEqual.ElseTag) || hasPlusEndTag(tag.IfEqual.EndTag))
	case syntax.TagIfChanged:
		return tag.IfChanged != nil && (hasPlusHeaderPtr(tag.IfChanged.ElseTag) || hasPlusEndTag(tag.IfChanged.EndTag))
	case syntax.TagFilter, syntax.TagAutoescape, syntax.TagSpaceless,
		syntax.TagWith, syntax.TagBlock, syntax.TagMacro:
		return hasPlusSimpleBlockEndTag(tag)
	case syntax.TagImport, syntax.TagInclude, syntax.TagExtends, syntax.TagFirstof,
		syntax.TagCycle, syntax.TagSet, syntax.TagWidthRatio, syntax.TagSSI,
		syntax.TagLorem, syntax.TagNow, syntax.TagTemplateTag, syntax.TagUnknown:
		return false
	default:
		return false
	}
}

func hasPlusIfTag(t *syntax.IfTag) bool {
	if t == nil {
		return false
	}
	for i := range t.Branches {
		if hasPlusHeader(t.Branches[i].Tag) {
			return true
		}
	}
	return hasPlusEndTag(t.EndTag)
}

func hasPlusSimpleBlockEndTag(tag *syntax.TagNode) bool {
	switch tag.Kind {
	case syntax.TagFilter:
		return tag.Filter != nil && hasPlusEndTag(tag.Filter.EndTag)
	case syntax.TagAutoescape:
		return tag.Autoescape != nil && hasPlusEndTag(tag.Autoescape.EndTag)
	case syntax.TagSpaceless:
		return tag.Spaceless != nil && hasPlusEndTag(tag.Spaceless.EndTag)
	case syntax.TagWith:
		return tag.With != nil && hasPlusEndTag(tag.With.EndTag)
	case syntax.TagBlock:
		return tag.Block != nil && hasPlusEndTag(tag.Block.EndTag)
	case syntax.TagMacro:
		return tag.Macro != nil && hasPlusEndTag(tag.Macro.EndTag)
	default:
		return false
	}
}

func cleanStubPath(name string) string {
	if name == "" {
		return ""
	}
	return path.Clean(name)
}

type verifyStubLoader struct {
	templates map[string]string
}

func newVerifyStubLoader(importedMacros map[string][]string) *verifyStubLoader {
	templates := make(map[string]string, len(importedMacros))
	for target, macros := range importedMacros {
		var b strings.Builder
		for _, name := range macros {
			fmt.Fprintf(&b, "{%% macro %s() export %%}{%% endmacro %%}", name)
		}
		templates[target] = b.String()
	}
	return &verifyStubLoader{templates: templates}
}

func (l *verifyStubLoader) Abs(_, name string) string {
	return cleanStubPath(name)
}

func (l *verifyStubLoader) Get(target string) (io.Reader, error) {
	cleaned := cleanStubPath(target)
	if cleaned == "" {
		return nil, errors.New("empty template path")
	}
	return strings.NewReader(l.templates[cleaned]), nil
}

func noopFilter(in *pongo2.Value, _ *pongo2.Value) (*pongo2.Value, error) {
	return in, nil
}
