package syntax

// EscapeSource identifies how [WalkContext.Autoescape] was determined at the
// current AST position.
type EscapeSource uint8

const (
	// EscapeDefault indicates Autoescape was inherited from WalkOptions.Autoescape.
	EscapeDefault EscapeSource = iota + 1
	// EscapeExplicitOn indicates an enclosing {% autoescape on %} block set Autoescape.
	EscapeExplicitOn
	// EscapeExplicitOff indicates an enclosing {% autoescape off %} block cleared Autoescape.
	EscapeExplicitOff
)

// String returns a human-readable label for the escape source.
func (s EscapeSource) String() string {
	switch s {
	case EscapeDefault:
		return "default"
	case EscapeExplicitOn:
		return "explicit-on"
	case EscapeExplicitOff:
		return "explicit-off"
	default:
		return "invalid"
	}
}

// WalkOptions configures the initial traversal state passed to [Walk].
type WalkOptions struct {
	// Autoescape sets the initial HTML autoescaping state before any {% autoescape %} tag.
	Autoescape bool
}

// WalkContext describes the lexical environment at the node or expression
// currently visited by [Walk].
type WalkContext struct {
	// Doc is the Document being traversed.
	Doc *Document
	// Autoescape is the effective HTML autoescaping state at the current AST position.
	Autoescape bool
	// AutoescapeSrc reports whether Autoescape comes from defaults or an enclosing autoescape tag.
	AutoescapeSrc EscapeSource
	// InTag is the TagKind whose header expressions are currently being visited, or 0 outside tag headers.
	InTag TagKind
	// InVariable is true while visiting expressions inside a {{ ... }} variable tag.
	InVariable bool
	// InCondition is true when the current expression is observed solely for truthiness
	// (top-level {% if %}/{% elif %} conditions and their direct logical/not/paren subexpressions).
	InCondition bool
	// InFilterArg is true while visiting expressions inside a filter's ":arg" position.
	InFilterArg bool
	// ParentExprs lists strict ancestor expressions from outermost to immediate parent.
	ParentExprs []*Expr
	// ParentNodes lists strict ancestor nodes from outermost to immediate parent.
	// While visiting expressions owned by a NodeVariable or NodeTag, that owning node is last.
	ParentNodes []*Node
	// LoopDepth is the nesting count of enclosing {% for %} bodies (excluding {% empty %} clauses
	// and isolated {% macro %} bodies).
	LoopDepth int
	// InMacro is true while traversing inside a {% macro %} definition.
	InMacro bool
	// BoundVars tracks variable names locally bound in the current lexical scope by
	// for, set, with, macro, import, cycle-as, or widthratio-as. Treat as read-only;
	// it changes after the visit.
	BoundVars map[string]bool
}

// IsBound reports whether name is bound in the current lexical template scope.
func (c WalkContext) IsBound(name string) bool {
	return c.BoundVars[name]
}

// Walk performs a pre-order traversal over doc, invoking visitNode on every
// [Node] and visitExpr on every [Expr] with an up-to-date [WalkContext].
// Either callback may be nil. Walk visits [NodeVerbatim] and [NodeCommentBlock]
// nodes themselves (so rules can inspect their delimiters) but never descends
// into their opaque bodies.
func Walk(
	doc *Document,
	opts WalkOptions,
	visitNode func(WalkContext, *Node),
	visitExpr func(WalkContext, *Expr),
) {
	if doc == nil {
		return
	}

	w := &walker{
		ctx: WalkContext{
			Doc:           doc,
			Autoescape:    opts.Autoescape,
			AutoescapeSrc: EscapeDefault,
		},
		visitNode: visitNode,
		visitExpr: visitExpr,
	}
	w.walkNodes(doc.Nodes, false)
}

type walker struct {
	ctx       WalkContext
	bound     []string // names in ctx.BoundVars in the order they were bound
	visitNode func(WalkContext, *Node)
	visitExpr func(WalkContext, *Expr)
}

func (w *walker) snapshot() WalkContext {
	snap := w.ctx
	if len(snap.ParentExprs) > 0 {
		snap.ParentExprs = snap.ParentExprs[:len(snap.ParentExprs):len(snap.ParentExprs)]
	}
	if len(snap.ParentNodes) > 0 {
		snap.ParentNodes = snap.ParentNodes[:len(snap.ParentNodes):len(snap.ParentNodes)]
	}
	return snap
}

// bindInScope binds names until the enclosing scope ends.
func (w *walker) bindInScope(names ...string) {
	for _, name := range names {
		if name == "" || w.ctx.BoundVars[name] {
			continue
		}
		if w.ctx.BoundVars == nil {
			w.ctx.BoundVars = make(map[string]bool)
		}
		w.ctx.BoundVars[name] = true
		w.bound = append(w.bound, name)
	}
}

// endScope unbinds all names bound since w.bound had the length mark.
func (w *walker) endScope(mark int) {
	for _, name := range w.bound[mark:] {
		delete(w.ctx.BoundVars, name)
	}
	w.bound = w.bound[:mark]
}

func (w *walker) walkNodes(nodes []*Node, isolateScope bool) {
	mark := len(w.bound)
	for _, node := range nodes {
		if node == nil {
			continue
		}
		w.walkNode(node)
	}
	if isolateScope {
		w.endScope(mark)
	}
}

func (w *walker) walkNode(node *Node) {
	if w.visitNode != nil {
		w.visitNode(w.snapshot(), node)
	}

	switch node.Kind {
	case NodeText, NodeComment, NodeVerbatim, NodeCommentBlock:
		// Leaf or opaque regions: never descend into their bodies.
		return
	case NodeVariable:
		if node.Variable == nil || node.Variable.Expr == nil {
			return
		}
		w.pushNode(node)
		savedInVar := w.ctx.InVariable
		savedInTag := w.ctx.InTag
		savedCond := w.ctx.InCondition
		savedFilterArg := w.ctx.InFilterArg
		w.ctx.InVariable = true
		w.ctx.InTag = 0
		w.ctx.InCondition = false
		w.ctx.InFilterArg = false
		w.walkExpr(node.Variable.Expr)
		w.ctx.InVariable = savedInVar
		w.ctx.InTag = savedInTag
		w.ctx.InCondition = savedCond
		w.ctx.InFilterArg = savedFilterArg
		w.popNode()
	case NodeTag:
		if node.Tag == nil {
			return
		}
		w.walkTag(node, node.Tag)
	default:
	}
}

func (w *walker) pushNode(node *Node) {
	w.ctx.ParentNodes = append(w.ctx.ParentNodes, node)
}

func (w *walker) popNode() {
	w.ctx.ParentNodes = w.ctx.ParentNodes[:len(w.ctx.ParentNodes)-1]
}

func (w *walker) walkTagExpr(tagKind TagKind, inCondition bool, inFilterArg bool, expr *Expr) {
	if expr == nil {
		return
	}
	savedInTag := w.ctx.InTag
	savedInVar := w.ctx.InVariable
	savedCond := w.ctx.InCondition
	savedFilterArg := w.ctx.InFilterArg

	w.ctx.InTag = tagKind
	w.ctx.InVariable = false
	w.ctx.InCondition = inCondition
	w.ctx.InFilterArg = inFilterArg

	w.walkExpr(expr)

	w.ctx.InTag = savedInTag
	w.ctx.InVariable = savedInVar
	w.ctx.InCondition = savedCond
	w.ctx.InFilterArg = savedFilterArg
}

func (w *walker) walkBody(nodes []*Node, isolateScope bool) {
	savedInTag := w.ctx.InTag
	savedInVar := w.ctx.InVariable
	savedCond := w.ctx.InCondition
	savedFilterArg := w.ctx.InFilterArg

	w.ctx.InTag = 0
	w.ctx.InVariable = false
	w.ctx.InCondition = false
	w.ctx.InFilterArg = false

	w.walkNodes(nodes, isolateScope)

	w.ctx.InTag = savedInTag
	w.ctx.InVariable = savedInVar
	w.ctx.InCondition = savedCond
	w.ctx.InFilterArg = savedFilterArg
}

func (w *walker) walkTag(node *Node, tag *TagNode) {
	w.pushNode(node)
	defer w.popNode()

	switch tag.Kind {
	case TagIf:
		w.walkIfTag(tag.If)
	case TagFor:
		w.walkForTag(tag.For)
	case TagFilter:
		w.walkFilterTag(tag.Filter)
	case TagAutoescape:
		w.walkAutoescapeTag(tag.Autoescape)
	case TagSpaceless:
		if tag.Spaceless != nil {
			w.walkBody(tag.Spaceless.Body, false)
		}
	case TagWith:
		w.walkWithTag(tag.With)
	case TagBlock:
		if tag.Block != nil {
			w.walkBody(tag.Block.Body, true)
		}
	case TagMacro:
		w.walkMacroTag(tag.Macro)
	case TagIfEqual, TagIfNotEqual:
		w.walkIfEqualTag(tag.Kind, tag.IfEqual)
	case TagIfChanged:
		w.walkIfChangedTag(tag.IfChanged)
	case TagImport:
		w.walkImportTag(tag.Import)
	case TagInclude:
		w.walkIncludeTag(tag.Include)
	case TagFirstof:
		if tag.Firstof != nil {
			for _, arg := range tag.Firstof.Args {
				w.walkTagExpr(TagFirstof, false, false, arg)
			}
		}
	case TagCycle:
		w.walkCycleTag(tag.Cycle)
	case TagSet:
		w.walkSetTag(tag.Set)
	case TagWidthRatio:
		w.walkWidthRatioTag(tag.WidthRatio)
	case TagExtends, TagSSI, TagLorem, TagNow, TagTemplateTag, TagUnknown:
		// Standalone tags without child expressions or bodies.
	default:
	}
}

func (w *walker) walkIfTag(t *IfTag) {
	if t == nil {
		return
	}
	for i := range t.Branches {
		branch := &t.Branches[i]
		if branch.Cond != nil {
			w.walkTagExpr(TagIf, true, false, branch.Cond)
		}
		w.walkBody(branch.Body, true)
	}
}

func (w *walker) walkForTag(t *ForTag) {
	if t == nil {
		return
	}
	// Iterable evaluates in the outer scope before loop variables are bound.
	w.walkTagExpr(TagFor, false, false, t.Iter)

	mark := len(w.bound)
	valName := ""
	if t.ValTok != nil {
		valName = t.ValTok.Val
	}
	w.bindInScope(t.KeyTok.Val, valName, "forloop")
	w.ctx.LoopDepth++
	w.walkBody(t.Body, true)
	w.ctx.LoopDepth--
	w.endScope(mark)

	if len(t.EmptyBody) > 0 {
		// {% empty %} executes in the outer loop depth without loop variables bound.
		w.walkBody(t.EmptyBody, true)
	}
}

func (w *walker) walkFilterTag(t *FilterTag) {
	if t == nil {
		return
	}
	for i := range t.Filters {
		if t.Filters[i].Arg != nil {
			w.walkTagExpr(TagFilter, false, true, t.Filters[i].Arg)
		}
	}
	w.walkBody(t.Body, false)
}

func (w *walker) walkAutoescapeTag(t *AutoescapeTag) {
	if t == nil {
		return
	}
	savedAuto := w.ctx.Autoescape
	savedSrc := w.ctx.AutoescapeSrc

	if t.Mode == "on" {
		w.ctx.Autoescape = true
		w.ctx.AutoescapeSrc = EscapeExplicitOn
	} else {
		w.ctx.Autoescape = false
		w.ctx.AutoescapeSrc = EscapeExplicitOff
	}
	w.walkBody(t.Body, false)

	w.ctx.Autoescape = savedAuto
	w.ctx.AutoescapeSrc = savedSrc
}

func (w *walker) walkWithTag(t *WithTag) {
	if t == nil {
		return
	}
	names := make([]string, 0, len(t.Pairs))
	for i := range t.Pairs {
		w.walkTagExpr(TagWith, false, false, t.Pairs[i].Value)
		names = append(names, t.Pairs[i].NameTok.Val)
	}

	mark := len(w.bound)
	w.bindInScope(names...)
	w.walkBody(t.Body, true)
	w.endScope(mark)
}

func (w *walker) walkMacroTag(t *MacroTag) {
	if t == nil {
		return
	}

	mark := len(w.bound)
	savedInMacro := w.ctx.InMacro
	savedLoopDepth := w.ctx.LoopDepth

	// Macro name is visible inside its own body for recursive calls and in the
	// enclosing scope for subsequent sibling nodes.
	w.ctx.InMacro = true
	w.ctx.LoopDepth = 0
	w.bindInScope(t.NameTok.Val)

	for i := range t.Params {
		if t.Params[i].Default != nil {
			w.walkTagExpr(TagMacro, false, false, t.Params[i].Default)
		}
		w.bindInScope(t.Params[i].NameTok.Val)
	}

	w.walkBody(t.Body, true)

	w.ctx.InMacro = savedInMacro
	w.ctx.LoopDepth = savedLoopDepth
	w.endScope(mark)
	w.bindInScope(t.NameTok.Val)
}

func (w *walker) walkIfEqualTag(kind TagKind, t *IfEqualTag) {
	if t == nil {
		return
	}
	// ifequal/ifnotequal compare actual values via EqualValueTo, not truthiness.
	w.walkTagExpr(kind, false, false, t.Left)
	w.walkTagExpr(kind, false, false, t.Right)
	w.walkBody(t.Body, true)
	if len(t.ElseBody) > 0 {
		w.walkBody(t.ElseBody, true)
	}
}

func (w *walker) walkIfChangedTag(t *IfChangedTag) {
	if t == nil {
		return
	}
	for _, expr := range t.Watched {
		w.walkTagExpr(TagIfChanged, false, false, expr)
	}
	w.walkBody(t.Body, true)
	if len(t.ElseBody) > 0 {
		w.walkBody(t.ElseBody, true)
	}
}

func (w *walker) walkImportTag(t *ImportTag) {
	if t == nil {
		return
	}
	names := make([]string, 0, len(t.Specs))
	for i := range t.Specs {
		if t.Specs[i].AliasTok != nil {
			names = append(names, t.Specs[i].AliasTok.Val)
		} else {
			names = append(names, t.Specs[i].NameTok.Val)
		}
	}
	w.bindInScope(names...)
}

func (w *walker) walkIncludeTag(t *IncludeTag) {
	if t == nil {
		return
	}
	if t.Filename != nil {
		w.walkTagExpr(TagInclude, false, false, t.Filename)
	}
	for i := range t.WithPairs {
		w.walkTagExpr(TagInclude, false, false, t.WithPairs[i].Value)
	}
}

func (w *walker) walkCycleTag(t *CycleTag) {
	if t == nil {
		return
	}
	for _, arg := range t.Args {
		w.walkTagExpr(TagCycle, false, false, arg)
	}
	if t.AsNameTok != nil {
		w.bindInScope(t.AsNameTok.Val)
	}
}

func (w *walker) walkSetTag(t *SetTag) {
	if t == nil {
		return
	}
	w.walkTagExpr(TagSet, false, false, t.Value)
	w.bindInScope(t.VarTok.Val)
}

func (w *walker) walkWidthRatioTag(t *WidthRatioTag) {
	if t == nil {
		return
	}
	w.walkTagExpr(TagWidthRatio, false, false, t.Current)
	w.walkTagExpr(TagWidthRatio, false, false, t.Max)
	w.walkTagExpr(TagWidthRatio, false, false, t.Width)
	if t.AsNameTok != nil {
		w.bindInScope(t.AsNameTok.Val)
	}
}

func (w *walker) walkExpr(expr *Expr) {
	if expr == nil {
		return
	}
	if w.visitExpr != nil {
		w.visitExpr(w.snapshot(), expr)
	}

	w.ctx.ParentExprs = append(w.ctx.ParentExprs, expr)
	defer func() {
		w.ctx.ParentExprs = w.ctx.ParentExprs[:len(w.ctx.ParentExprs)-1]
	}()

	switch expr.Kind {
	case ExprLogicChain:
		// Truthiness-only context propagates to direct operands of and/or.
		for _, term := range expr.Terms {
			w.walkExpr(term)
		}
	case ExprNot:
		// Truthiness-only context propagates through not/!.
		w.walkExpr(expr.Inner)
	case ExprParen:
		// Truthiness-only context propagates through grouping parentheses.
		w.walkExpr(expr.Inner)
	case ExprRelChain:
		w.walkValueChild(expr.Left)
		for i := range expr.Links {
			w.walkValueChild(expr.Links[i].Right)
		}
	case ExprBinary:
		w.walkValueChild(expr.Left)
		w.walkValueChild(expr.Right)
	case ExprUnary:
		w.walkValueChild(expr.Inner)
	case ExprFiltered:
		w.walkValueChild(expr.Base)
		savedCond := w.ctx.InCondition
		savedFilterArg := w.ctx.InFilterArg
		w.ctx.InCondition = false
		w.ctx.InFilterArg = true
		for i := range expr.Filters {
			if expr.Filters[i].Arg != nil {
				w.walkExpr(expr.Filters[i].Arg)
			}
		}
		w.ctx.InCondition = savedCond
		w.ctx.InFilterArg = savedFilterArg
	case ExprVar:
		w.walkVarParts(expr.Parts)
	case ExprList:
		for _, elem := range expr.Elems {
			w.walkValueChild(elem)
		}
	case ExprString, ExprInt, ExprFloat, ExprBool:
		// Leaf expressions have no children.
	default:
	}
}

func (w *walker) walkValueChild(expr *Expr) {
	if expr == nil {
		return
	}
	savedCond := w.ctx.InCondition
	w.ctx.InCondition = false
	w.walkExpr(expr)
	w.ctx.InCondition = savedCond
}

func (w *walker) walkVarParts(parts []VarPart) {
	for i := range parts {
		part := &parts[i]
		switch part.Kind {
		case VarPartField, VarPartIndex:
		case VarPartSubscript:
			w.walkValueChild(part.Subscript)
		case VarPartCall:
			for _, arg := range part.Args {
				w.walkValueChild(arg)
			}
			for j := range part.NamedArgs {
				w.walkValueChild(part.NamedArgs[j].Value)
			}
		default:
		}
	}
}
