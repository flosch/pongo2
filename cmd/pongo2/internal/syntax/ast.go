package syntax

// Document is the root lossless syntax tree of a parsed pongo2 template.
// Source is retained untouched so every Span in the tree slices directly into it.
type Document struct {
	// Filename is the template path or label supplied to Parse or ParseStrictV8.
	Filename string
	// Source is the unmodified template bytes.
	Source []byte
	// Lines indexes line starts and line endings for Source.
	Lines *LineIndex
	// Nodes is the ordered slice of top-level template nodes.
	Nodes []*Node
}

// NodeKind classifies a template AST node.
type NodeKind uint8

const (
	// NodeText is raw text or HTML outside template delimiters.
	NodeText NodeKind = iota + 1
	// NodeComment is a single-line {# ... #} comment.
	NodeComment
	// NodeVerbatim is a {% verbatim %}...{% endverbatim %} block with an opaque body.
	NodeVerbatim
	// NodeCommentBlock is a {% comment %}...{% endcomment %} block with an opaque body.
	NodeCommentBlock
	// NodeVariable is a {{ expr }} variable output element.
	NodeVariable
	// NodeTag is a {% tag ... %} standalone or block template tag.
	NodeTag
)

// String returns a human-readable name for the node kind.
func (k NodeKind) String() string {
	switch k {
	case NodeText:
		return "Text"
	case NodeComment:
		return "Comment"
	case NodeVerbatim:
		return "Verbatim"
	case NodeCommentBlock:
		return "CommentBlock"
	case NodeVariable:
		return "Variable"
	case NodeTag:
		return "Tag"
	default:
		return "Invalid"
	}
}

// Node is a concrete tagged AST node representing one element in a template body.
// Exactly one payload pointer matching Kind is populated.
type Node struct {
	// Kind selects which payload field on Node is active.
	Kind NodeKind
	// Span is the exact half-open byte range of the node in Document.Source.
	Span Span

	// Text holds the raw text token when Kind is NodeText.
	Text *TextNode
	// Comment holds the single-line comment token when Kind is NodeComment.
	Comment *CommentNode
	// Verbatim holds the verbatim block token when Kind is NodeVerbatim.
	Verbatim *VerbatimNode
	// CommentBlock holds the multi-line comment block when Kind is NodeCommentBlock.
	CommentBlock *CommentBlockNode
	// Variable holds the variable output delimiters and expression when Kind is NodeVariable.
	Variable *VariableNode
	// Tag holds the parsed template tag when Kind is NodeTag.
	Tag *TagNode
}

// TextNode wraps a raw [TokText] token outside template delimiters.
type TextNode struct {
	// Token is the lossless raw text token.
	Token Token
}

// CommentNode wraps a single-line {# ... #} [TokComment] token.
type CommentNode struct {
	// Token carries the comment Span, BodySpan, LeftMarker, and RightMarker.
	Token Token
}

// VerbatimNode wraps a {% verbatim %}...{% endverbatim %} [TokVerbatim] token.
type VerbatimNode struct {
	// Token carries OpenSpan, BodySpan, CloseSpan, delimiter markers, and optional VerbatimName.
	Token Token
}

// CommentBlockNode represents a {% comment %}...{% endcomment %} block whose body is opaque.
type CommentBlockNode struct {
	// OpenTag is the opening {% comment %} delimiter header.
	OpenTag TagHeader
	// BodySpan is the opaque byte interval between OpenTag.Span.End and CloseTag.Span.Start.
	BodySpan Span
	// CloseTag is the closing {% endcomment %} tag, retaining any ignored trailing arguments.
	CloseTag EndTag
}

// VariableNode represents a {{ expr }} (or {{- expr -}}) output element.
type VariableNode struct {
	// OpenTok is the opening "{{" or "{{-" delimiter token.
	OpenTok Token
	// Expr is the parsed expression evaluated and written by the variable tag.
	Expr *Expr
	// CloseTok is the closing "}}" or "-}}" delimiter token.
	CloseTok Token
}

// TagHeader records the delimiter tokens and span of an opening or intermediate tag
// such as {% if ... %}, {% elif ... %}, {% else %}, or {% empty %}.
type TagHeader struct {
	// Span covers the full "{% ... %}" tag header from OpenTok.Span.Start to CloseTok.Span.End.
	Span Span
	// OpenTok is the "{%", "{%-", or "{%+" opening delimiter token.
	OpenTok Token
	// NameTok is the tag keyword identifier immediately after OpenTok.
	NameTok Token
	// Args holds raw unparsed argument tokens when retained by the owning node.
	Args []Token
	// CloseTok is the "%}", "-%}", or "+%}" closing delimiter token.
	CloseTok Token
}

// EndTag records the delimiter tokens, span, and optional trailing arguments of a
// closing block tag such as {% endif %}, {% endautoescape %}, or {% endblock name %}.
type EndTag struct {
	// Span covers the full "{% end... %}" tag from OpenTok.Span.Start to CloseTok.Span.End.
	Span Span
	// OpenTok is the "{%", "{%-", or "{%+" opening delimiter token.
	OpenTok Token
	// NameTok is the closing tag identifier (for example "endif" or "endfilter").
	NameTok Token
	// Args holds any tokens between NameTok and CloseTok (for example endblock name or v6 extra args).
	Args []Token
	// CloseTok is the "%}", "-%}", or "+%}" closing delimiter token.
	CloseTok Token
}

// TagKind identifies the specific built-in pongo2 tag or [TagUnknown] for custom tags.
type TagKind uint8

const (
	// TagIf is {% if %}...{% elif %}...{% else %}...{% endif %}.
	TagIf TagKind = iota + 1
	// TagFor is {% for ... in ... %}...{% empty %}...{% endfor %}.
	TagFor
	// TagFilter is {% filter ... %}...{% endfilter %}.
	TagFilter
	// TagAutoescape is {% autoescape on|off %}...{% endautoescape %}.
	TagAutoescape
	// TagSpaceless is {% spaceless %}...{% endspaceless %}.
	TagSpaceless
	// TagWith is {% with ... %}...{% endwith %}.
	TagWith
	// TagBlock is {% block name %}...{% endblock %}.
	TagBlock
	// TagMacro is {% macro name(...) %}...{% endmacro %}.
	TagMacro
	// TagIfEqual is the deprecated {% ifequal a b %}...{% endifequal %}.
	TagIfEqual
	// TagIfNotEqual is the deprecated {% ifnotequal a b %}...{% endifnotequal %}.
	TagIfNotEqual
	// TagIfChanged is {% ifchanged ... %}...{% endifchanged %}.
	TagIfChanged
	// TagImport is {% import "file" m1, ... %}.
	TagImport
	// TagInclude is {% include target ... %}.
	TagInclude
	// TagExtends is {% extends "parent" %}.
	TagExtends
	// TagFirstof is {% firstof expr... %}.
	TagFirstof
	// TagCycle is {% cycle expr... [as name [silent]] %}.
	TagCycle
	// TagSet is {% set name = expr %}.
	TagSet
	// TagWidthRatio is {% widthratio current max width [as name] %}.
	TagWidthRatio
	// TagSSI is the deprecated {% ssi "file" [parsed] %}.
	TagSSI
	// TagLorem is {% lorem [count] [w|p|b] [random] %}.
	TagLorem
	// TagNow is {% now "layout" [fake] %}.
	TagNow
	// TagTemplateTag is {% templatetag name %}.
	TagTemplateTag
	// TagUnknown preserves any unrecognized user-registered custom tag.
	TagUnknown
)

// String returns the canonical pongo2 tag name or "unknown" for [TagUnknown].
func (k TagKind) String() string {
	switch k {
	case TagIf:
		return "if"
	case TagFor:
		return "for"
	case TagFilter:
		return "filter"
	case TagAutoescape:
		return "autoescape"
	case TagSpaceless:
		return "spaceless"
	case TagWith:
		return "with"
	case TagBlock:
		return "block"
	case TagMacro:
		return "macro"
	case TagIfEqual:
		return "ifequal"
	case TagIfNotEqual:
		return "ifnotequal"
	case TagIfChanged:
		return "ifchanged"
	case TagImport:
		return "import"
	case TagInclude:
		return "include"
	case TagExtends:
		return "extends"
	case TagFirstof:
		return "firstof"
	case TagCycle:
		return "cycle"
	case TagSet:
		return "set"
	case TagWidthRatio:
		return "widthratio"
	case TagSSI:
		return "ssi"
	case TagLorem:
		return "lorem"
	case TagNow:
		return "now"
	case TagTemplateTag:
		return "templatetag"
	case TagUnknown:
		return "unknown"
	default:
		return "invalid"
	}
}

// TagNode holds a parsed standalone or block template tag.
// Exactly one concrete tag payload pointer matching Kind is populated.
type TagNode struct {
	// Kind identifies the tag variant.
	Kind TagKind
	// Span covers the full tag from OpenTag.Span.Start through the closing delimiter or EndTag.
	Span Span
	// OpenTag holds the opening "{% name ... %}" header tokens and span.
	OpenTag TagHeader

	// If holds the payload when Kind is TagIf.
	If *IfTag
	// For holds the payload when Kind is TagFor.
	For *ForTag
	// Filter holds the payload when Kind is TagFilter.
	Filter *FilterTag
	// Autoescape holds the payload when Kind is TagAutoescape.
	Autoescape *AutoescapeTag
	// Spaceless holds the payload when Kind is TagSpaceless.
	Spaceless *SpacelessTag
	// With holds the payload when Kind is TagWith.
	With *WithTag
	// Block holds the payload when Kind is TagBlock.
	Block *BlockTag
	// Macro holds the payload when Kind is TagMacro.
	Macro *MacroTag
	// IfEqual holds the payload when Kind is TagIfEqual or TagIfNotEqual.
	IfEqual *IfEqualTag
	// IfChanged holds the payload when Kind is TagIfChanged.
	IfChanged *IfChangedTag
	// Import holds the payload when Kind is TagImport.
	Import *ImportTag
	// Include holds the payload when Kind is TagInclude.
	Include *IncludeTag
	// Extends holds the payload when Kind is TagExtends.
	Extends *ExtendsTag
	// Firstof holds the payload when Kind is TagFirstof.
	Firstof *FirstofTag
	// Cycle holds the payload when Kind is TagCycle.
	Cycle *CycleTag
	// Set holds the payload when Kind is TagSet.
	Set *SetTag
	// WidthRatio holds the payload when Kind is TagWidthRatio.
	WidthRatio *WidthRatioTag
	// SSI holds the payload when Kind is TagSSI.
	SSI *SSITag
	// Lorem holds the payload when Kind is TagLorem.
	Lorem *LoremTag
	// Now holds the payload when Kind is TagNow.
	Now *NowTag
	// TemplateTag holds the payload when Kind is TagTemplateTag.
	TemplateTag *TemplateTagNode
	// Unknown holds the payload when Kind is TagUnknown.
	Unknown *UnknownTag
}

// IfBranch is a single {% if %}, {% elif %}, or {% else %} branch inside an [IfTag].
type IfBranch struct {
	// Tag is the opening header of this branch.
	Tag TagHeader
	// Keyword is "if", "elif", or "else".
	Keyword string
	// Cond is the condition expression for "if" and "elif" branches, or nil for "else".
	Cond *Expr
	// ExtraArgs holds unexpected argument tokens on "else" retained in permissive mode.
	ExtraArgs []Token
	// Body holds the child nodes rendered when this branch is active.
	Body []*Node
}

// IfTag represents a {% if %}...{% endif %} block, including v6-tolerated branch orderings.
type IfTag struct {
	// Branches lists all if, elif, and else clauses in source order.
	Branches []IfBranch
	// EndTag is the closing {% endif %} tag.
	EndTag EndTag
}

// ForTag represents a {% for key[, val] in iter [reversed] [sorted] %}...{% endfor %} loop.
type ForTag struct {
	// KeyTok is the primary iteration variable identifier.
	KeyTok Token
	// ValTok is the optional second iteration variable identifier (for maps), or nil.
	ValTok *Token
	// InTok is the "in" keyword token.
	InTok Token
	// Iter is the iterable expression evaluated in the enclosing scope.
	Iter *Expr
	// Reversed reports whether the "reversed" modifier is present.
	Reversed bool
	// ReversedTok is the "reversed" identifier token when Reversed is true.
	ReversedTok *Token
	// Sorted reports whether the "sorted" modifier is present.
	Sorted bool
	// SortedTok is the "sorted" identifier token when Sorted is true.
	SortedTok *Token
	// Body holds the loop body nodes.
	Body []*Node
	// EmptyTag is the optional {% empty %} tag header, or nil when absent.
	EmptyTag *TagHeader
	// EmptyBody holds the nodes rendered when Iter is empty.
	EmptyBody []*Node
	// EndTag is the closing {% endfor %} tag.
	EndTag EndTag
}

// FilterTag represents a {% filter f1|f2 %}...{% endfilter %} block.
type FilterTag struct {
	// Filters lists the filter invocations in application order (may be empty in permissive mode).
	Filters []FilterCall
	// TrailingPipe is the dangling "|" token tolerated at the end of v6 filter tags, or nil.
	TrailingPipe *Token
	// Body holds the filtered block content.
	Body []*Node
	// EndTag is the closing {% endfilter %} tag (EndTag.Args retains v6 extra arguments).
	EndTag EndTag
}

// AutoescapeTag represents a {% autoescape on|off %}...{% endautoescape %} block.
type AutoescapeTag struct {
	// Mode is "on" or "off".
	Mode string
	// ModeSpan is the byte span of the mode identifier token.
	ModeSpan Span
	// Body holds the nodes evaluated under Mode.
	Body []*Node
	// EndTag is the closing {% endautoescape %} tag (EndTag.Args retains v6 extra arguments).
	EndTag EndTag
}

// SpacelessTag represents a {% spaceless %}...{% endspaceless %} block.
type SpacelessTag struct {
	// Body holds the nodes whose inter-tag whitespace is collapsed.
	Body []*Node
	// EndTag is the closing {% endspaceless %} tag (EndTag.Args retains v6 extra arguments).
	EndTag EndTag
}

// NamedExpr is a variable binding in {% with %} or {% include ... with %}.
type NamedExpr struct {
	// Span covers the binding from its first token through its last token.
	Span Span
	// NameTok is the bound variable identifier token.
	NameTok Token
	// OpTok is the "=" symbol token (new style) or "as" keyword token (legacy with style).
	OpTok Token
	// Value is the bound expression.
	Value *Expr
}

// WithTag represents a {% with ... %}...{% endwith %} block.
type WithTag struct {
	// OldStyle reports whether bindings use the legacy "expr as name" syntax.
	OldStyle bool
	// Pairs lists the variable bindings in source order.
	Pairs []NamedExpr
	// Body holds the nodes evaluated with Pairs bound.
	Body []*Node
	// EndTag is the closing {% endwith %} tag.
	EndTag EndTag
}

// BlockTag represents a {% block name %}...{% endblock [name] %} inheritance block.
type BlockTag struct {
	// NameTok is the block name identifier token.
	NameTok Token
	// Body holds the default or overriding block content.
	Body []*Node
	// EndTag is the closing {% endblock %} tag (EndTag.Args holds any optional matching name).
	EndTag EndTag
}

// MacroParam is a parameter declaration in a {% macro %} signature.
type MacroParam struct {
	// Span covers NameTok and any optional "=Default" expression.
	Span Span
	// NameTok is the parameter identifier token.
	NameTok Token
	// EqTok is the "=" symbol token when Default is non-nil.
	EqTok *Token
	// Default is the optional default value expression, or nil.
	Default *Expr
}

// MacroTag represents a {% macro name(params...) [export] %}...{% endmacro %} definition.
type MacroTag struct {
	// NameTok is the macro identifier token.
	NameTok Token
	// OpenParenTok is the "(" token starting the parameter list.
	OpenParenTok Token
	// Params lists parameters in source order (duplicate names are preserved in permissive mode).
	Params []MacroParam
	// CloseParenTok is the ")" token ending the parameter list.
	CloseParenTok Token
	// ExportTok is the optional "export" keyword token, or nil.
	ExportTok *Token
	// Body holds the macro body nodes.
	Body []*Node
	// EndTag is the closing {% endmacro %} tag.
	EndTag EndTag
}

// IfEqualTag represents a deprecated {% ifequal a b %} or {% ifnotequal a b %} block.
type IfEqualTag struct {
	// Left is the first compared expression.
	Left *Expr
	// Right is the second compared expression.
	Right *Expr
	// Body holds the branch nodes rendered when the comparison succeeds.
	Body []*Node
	// ElseTag is the optional {% else %} header, or nil.
	ElseTag *TagHeader
	// ElseBody holds the optional else branch nodes.
	ElseBody []*Node
	// EndTag is the closing {% endifequal %} or {% endifnotequal %} tag.
	EndTag EndTag
}

// IfChangedTag represents a {% ifchanged [exprs...] %}...{% endifchanged %} block.
type IfChangedTag struct {
	// Watched lists the watched expressions, or is empty when watching rendered body content.
	Watched []*Expr
	// Body holds the nodes rendered when the watched value or content changed.
	Body []*Node
	// ElseTag is the optional {% else %} header, or nil.
	ElseTag *TagHeader
	// ElseBody holds the nodes rendered when unchanged.
	ElseBody []*Node
	// EndTag is the closing {% endifchanged %} tag.
	EndTag EndTag
}

// ImportSpec is one macro entry ("name" or "name as alias") in an [ImportTag].
type ImportSpec struct {
	// Span covers NameTok and any optional "as AliasTok".
	Span Span
	// NameTok is the exported macro identifier in the imported template.
	NameTok Token
	// AsTok is the optional "as" keyword token, or nil.
	AsTok *Token
	// AliasTok is the optional local alias identifier token, or nil.
	AliasTok *Token
}

// ImportTag represents a {% import "file" m1 [as a1], ... %} standalone tag.
type ImportTag struct {
	// PathTok is the imported template path string literal token.
	PathTok Token
	// Specs lists the imported macro specifications in source order.
	Specs []ImportSpec
	// TrailingComma is the trailing "," token tolerated in permissive mode, or nil.
	TrailingComma *Token
}

// IncludeTag represents a {% include target [if_exists] [with k=v ...] [only] %} tag.
type IncludeTag struct {
	// Filename is the template path expression (an ExprString when IsStaticString is true).
	Filename *Expr
	// IsStaticString reports whether Filename is a standalone static string literal.
	IsStaticString bool
	// IfExists reports whether the "if_exists" modifier is present.
	IfExists bool
	// IfExistsTok is the "if_exists" identifier token when IfExists is true.
	IfExistsTok *Token
	// WithTok is the "with" identifier token when present, or nil.
	WithTok *Token
	// EmptyWith reports whether "with" appeared with zero key=value pairs (permissive mode only).
	EmptyWith bool
	// WithPairs lists the key=value overrides passed after "with".
	WithPairs []NamedExpr
	// Only reports whether the "only" isolation modifier is present.
	Only bool
	// OnlyTok is the "only" identifier token when Only is true.
	OnlyTok *Token
}

// ExtendsTag represents a {% extends "parent" %} standalone tag.
type ExtendsTag struct {
	// PathTok is the parent template path string literal token.
	PathTok Token
}

// FirstofTag represents a {% firstof expr... %} standalone tag.
type FirstofTag struct {
	// Args lists fallback expressions in evaluation order (may be empty in permissive mode).
	Args []*Expr
}

// CycleTag represents a {% cycle expr... [as name [silent]] %} standalone tag.
type CycleTag struct {
	// Args lists cycled expressions (may be empty in permissive mode).
	Args []*Expr
	// AsTok is the optional "as" keyword token, or nil.
	AsTok *Token
	// AsNameTok is the optional cycle variable identifier token, or nil.
	AsNameTok *Token
	// SilentTok is the optional "silent" identifier token, or nil.
	SilentTok *Token
}

// SetTag represents a {% set name = expr %} standalone assignment tag.
type SetTag struct {
	// VarTok is the destination variable identifier token.
	VarTok Token
	// EqTok is the "=" symbol token.
	EqTok Token
	// Value is the assigned expression.
	Value *Expr
}

// WidthRatioTag represents a {% widthratio current max width [as name] %} standalone tag.
type WidthRatioTag struct {
	// Current is the numerator expression.
	Current *Expr
	// Max is the denominator expression.
	Max *Expr
	// Width is the scale multiplier expression.
	Width *Expr
	// AsTok is the optional "as" keyword token, or nil.
	AsTok *Token
	// AsNameTok is the optional destination variable identifier token, or nil.
	AsNameTok *Token
}

// SSITag represents a deprecated {% ssi "file" [parsed] %} standalone tag.
type SSITag struct {
	// PathTok is the file path string literal token.
	PathTok Token
	// ParsedTok is the optional "parsed" identifier token, or nil.
	ParsedTok *Token
}

// LoremTag represents a {% lorem [count] [w|p|b] [random] %} standalone tag.
type LoremTag struct {
	// CountTok is the optional item count number token, or nil (defaults to 1).
	CountTok *Token
	// MethodTok is the optional method identifier ("w", "p", or "b"), or nil (defaults to "b").
	MethodTok *Token
	// RandomTok is the optional "random" identifier token, or nil.
	RandomTok *Token
}

// NowTag represents a {% now "layout" [fake] %} standalone tag.
type NowTag struct {
	// FormatTok is the Go reference-time format string literal token.
	FormatTok Token
	// FakeTok is the optional "fake" identifier token, or nil.
	FakeTok *Token
}

// TemplateTagNode represents a {% templatetag name %} standalone tag.
type TemplateTagNode struct {
	// ArgTok is the delimiter name identifier token (for example "openblock").
	ArgTok Token
}

// UnknownTag preserves a user-registered custom tag without failing parsing.
type UnknownTag struct {
	// NameTok is the unrecognized tag identifier token.
	NameTok Token
	// Args holds all unparsed tokens between NameTok and the closing tag delimiter.
	Args []Token
}

// ExprKind classifies a template expression AST node.
type ExprKind uint8

const (
	// ExprLogicChain is a flat sequence of two or more terms joined by and/&&/or/||.
	ExprLogicChain ExprKind = iota + 1
	// ExprNot is a unary logical negation ("not" or "!").
	ExprNot
	// ExprRelChain is a relational comparison or chained comparison.
	ExprRelChain
	// ExprBinary is a binary arithmetic or power operation (+, -, *, /, %, ^).
	ExprBinary
	// ExprUnary is a unary arithmetic "+" or "-" not folded into a numeric literal.
	ExprUnary
	// ExprFiltered is a base expression followed by one or more |filter[:arg] calls.
	ExprFiltered
	// ExprParen is an explicitly parenthesized expression "(inner)".
	ExprParen
	// ExprVar is a variable root identifier with optional postfix accesses and calls.
	ExprVar
	// ExprString is a quoted string literal.
	ExprString
	// ExprInt is an integer literal, optionally with a folded leading "+" or "-" sign.
	ExprInt
	// ExprFloat is a floating-point literal, optionally with a folded leading "+" or "-" sign.
	ExprFloat
	// ExprBool is a "true" or "false" boolean literal.
	ExprBool
	// ExprList is a bracketed list literal "[e1, e2, ...]".
	ExprList
)

// String returns a human-readable name for the expression kind.
func (k ExprKind) String() string {
	switch k {
	case ExprLogicChain:
		return "LogicChain"
	case ExprNot:
		return "Not"
	case ExprRelChain:
		return "RelChain"
	case ExprBinary:
		return "Binary"
	case ExprUnary:
		return "Unary"
	case ExprFiltered:
		return "Filtered"
	case ExprParen:
		return "Paren"
	case ExprVar:
		return "Var"
	case ExprString:
		return "String"
	case ExprInt:
		return "Int"
	case ExprFloat:
		return "Float"
	case ExprBool:
		return "Bool"
	case ExprList:
		return "List"
	default:
		return "Invalid"
	}
}

// RelLink is one relational operator and its right-hand operand in an [ExprRelChain].
type RelLink struct {
	// NotTok is the "not" keyword token for "not in", or nil for all other relational operators.
	NotTok *Token
	// OpTok is the comparison operator token (==, !=, <>, <, <=, >, >=, or in).
	OpTok Token
	// Right is the right-hand operand expression.
	Right *Expr
}

// FilterCall is a single filter invocation inside an [ExprFiltered] chain or [FilterTag].
type FilterCall struct {
	// Span covers the full filter call from PipeSpan (when present) or NameSpan through Arg or NameSpan.
	Span Span
	// PipeSpan is the byte span of the leading "|" token, or empty for the first filter in {% filter %}.
	PipeSpan Span
	// Name is the filter identifier text.
	Name string
	// NameSpan is the byte span of the filter identifier token.
	NameSpan Span
	// ColonSpan is the byte span of the ":" token when Arg is non-nil, or empty otherwise.
	ColonSpan Span
	// Arg is the optional filter argument parsed via variable-or-literal grammar, or nil.
	Arg *Expr
}

// VarPartKind classifies a postfix step on an [ExprVar].
type VarPartKind uint8

const (
	// VarPartField is a ".ident" attribute or map key access.
	VarPartField VarPartKind = iota + 1
	// VarPartIndex is a ".N" integer index access (for example "word.0").
	VarPartIndex
	// VarPartSubscript is a "[expr]" bracket subscript access.
	VarPartSubscript
	// VarPartCall is a "(args...)" function or macro invocation.
	VarPartCall
)

// String returns a human-readable name for the variable part kind.
func (k VarPartKind) String() string {
	switch k {
	case VarPartField:
		return "Field"
	case VarPartIndex:
		return "Index"
	case VarPartSubscript:
		return "Subscript"
	case VarPartCall:
		return "Call"
	default:
		return "Invalid"
	}
}

// CallNamedArg is a "name=value" keyword argument in a [VarPartCall].
type CallNamedArg struct {
	// Span covers NameTok through Value.
	Span Span
	// NameTok is the keyword parameter identifier token.
	NameTok Token
	// EqTok is the "=" symbol token.
	EqTok Token
	// Value is the argument expression.
	Value *Expr
}

// VarPart is a single postfix field, index, subscript, or call step on an [ExprVar].
type VarPart struct {
	// Kind identifies the postfix operation.
	Kind VarPartKind
	// Span covers the full step from OpenTok through its closing token or IdentTok.
	Span Span
	// OpenTok is the ".", "[", or "(" token introducing this step.
	OpenTok Token
	// CloseTok is the closing "]" or ")" token for subscript/call parts, or zero for dot parts.
	CloseTok Token
	// IdentTok is the field identifier (VarPartField) or index digits (VarPartIndex).
	IdentTok Token
	// Subscript is the index expression for VarPartSubscript.
	Subscript *Expr
	// Args lists positional argument expressions for VarPartCall.
	Args []*Expr
	// NamedArgs lists keyword arguments for VarPartCall.
	NamedArgs []CallNamedArg
}

// Expr is a concrete tagged AST node representing a pongo2 expression.
// Only the fields corresponding to Kind are populated.
type Expr struct {
	// Kind identifies the expression variant.
	Kind ExprKind
	// InRHS is true on ExprNot when "not" or "!" appeared directly on the RHS of a
	// relational, binary, or unary operator (valid in v6, parse error in v8).
	InRHS bool
	// BoolVal is the literal boolean value when Kind is ExprBool.
	BoolVal bool
	// Span is the exact half-open byte range of the expression in Document.Source.
	Span Span

	// Terms holds the operands of an ExprLogicChain (len(Terms) == len(Ops)+1).
	Terms []*Expr
	// Ops holds the "and", "&&", "or", or "||" tokens joining Terms in an ExprLogicChain.
	Ops []Token

	// OpTok is the operator token for ExprNot, ExprBinary, and ExprUnary.
	OpTok Token
	// Left is the left operand for ExprRelChain and ExprBinary.
	Left *Expr
	// Right is the right operand for ExprBinary.
	Right *Expr
	// Inner is the wrapped expression for ExprNot, ExprUnary, and ExprParen.
	Inner *Expr

	// Links holds the comparison steps for ExprRelChain (len(Links) >= 1).
	Links []RelLink

	// Base is the underlying expression for ExprFiltered.
	Base *Expr
	// Filters lists the filter invocations for ExprFiltered (len(Filters) >= 1).
	Filters []FilterCall

	// OpenTok is "(" for ExprParen or "[" for ExprList.
	OpenTok Token
	// CloseTok is ")" for ExprParen or "]" for ExprList.
	CloseTok Token
	// Elems holds the element expressions for ExprList.
	Elems []*Expr

	// Ident is the root identifier token for ExprVar.
	Ident Token
	// Parts holds postfix field, index, subscript, and call steps for ExprVar.
	Parts []VarPart

	// SignTok is the folded leading "+" or "-" token on ExprInt or ExprFloat, or nil.
	SignTok *Token
	// NumTok is the digit token for ExprInt.
	NumTok Token
	// IntTok is the integer-part digit token for ExprFloat.
	IntTok Token
	// DotTok is the "." symbol token for ExprFloat.
	DotTok Token
	// FracTok is the fractional-part digit token for ExprFloat.
	FracTok Token
	// StringTok is the string literal token for ExprString.
	StringTok Token
	// BoolTok is the "true" or "false" keyword token for ExprBool.
	BoolTok Token
}

// UnwrapParens strips any outer [ExprParen] wrappers around e and returns the
// innermost expression (or nil if e is nil).
func UnwrapParens(e *Expr) *Expr {
	for e != nil && e.Kind == ExprParen {
		e = e.Inner
	}
	return e
}

// IsProvablyBool reports whether e is guaranteed to evaluate to a Go bool in
// both pongo2 v6 and v8. Note that unary "not" on non-booleans (such as numbers)
// returns an int or float in pongo2, so ExprNot is provably bool only when its
// operand is provably bool.
func IsProvablyBool(e *Expr) bool {
	e = UnwrapParens(e)
	if e == nil {
		return false
	}

	switch e.Kind {
	case ExprBool:
		return true
	case ExprRelChain:
		return len(e.Links) > 0
	case ExprNot:
		return IsProvablyBool(e.Inner)
	case ExprLogicChain:
		if len(e.Terms) == 0 {
			return false
		}
		for _, term := range e.Terms {
			if !IsProvablyBool(term) {
				return false
			}
		}
		return true
	case ExprFiltered:
		if len(e.Filters) == 0 {
			return false
		}
		last := e.Filters[len(e.Filters)-1].Name
		return last == "divisibleby" || last == "length_is"
	case ExprBinary, ExprUnary, ExprParen, ExprVar, ExprString, ExprInt, ExprFloat, ExprList:
		return false
	default:
		return false
	}
}

// IsStringLiteral reports whether e is a direct [ExprString] literal and returns
// its decoded value.
func IsStringLiteral(e *Expr) (string, bool) {
	if e == nil || e.Kind != ExprString {
		return "", false
	}
	return e.StringTok.Decoded, true
}

// IsNumericLiteral reports whether e is a direct [ExprInt] or [ExprFloat] literal.
func IsNumericLiteral(e *Expr) bool {
	return e != nil && (e.Kind == ExprInt || e.Kind == ExprFloat)
}
