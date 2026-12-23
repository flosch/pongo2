package pongo2

import (
	"fmt"
	"strings"
)

// maxRenderDepth limits how deeply macro calls (local or imported) and
// includes may nest within one render. This prevents infinite recursion (e.g.,
// a macro calling itself or a template including itself without a base case)
// from overflowing the stack, which would crash the whole process. The limit
// of 1000 allows for reasonable nesting while protecting against runaway
// recursion.
const maxRenderDepth = 1000

// tagMacroNode represents the {% macro %} tag.
//
// The macro tag defines reusable template fragments that can be called like
// functions. Macros can accept arguments with optional default values.
//
// Basic macro definition:
//
//	{% macro greeting(name) %}
//	    Hello, {{ name }}!
//	{% endmacro %}
//
// Calling a macro:
//
//	{{ greeting("World") }}
//
// Output: "Hello, World!"
//
// Macro with default argument values:
//
//	{% macro button(text, type="primary", disabled=false) %}
//	    <button class="btn-{{ type }}"{% if disabled %} disabled{% endif %}>
//	        {{ text }}
//	    </button>
//	{% endmacro %}
//
//	{{ button("Click me") }}
//	{{ button("Submit", type="success") }}
//	{{ button("Disabled", disabled=true) }}
//
// Exporting macros for use in other templates:
//
//	{% macro input_field(name, label) export %}
//	    <label for="{{ name }}">{{ label }}</label>
//	    <input type="text" id="{{ name }}" name="{{ name }}">
//	{% endmacro %}
//
// Exported macros can be imported using the {% import %} tag:
//
//	{% import "forms/macros.html" input_field %}
//	{{ input_field("email", "Email Address") }}
//
// Note: Macro calls (local or imported) and includes may nest at most 1000
// levels deep to prevent infinite recursion.
type tagMacroNode struct {
	position  *Token
	name      string
	argsOrder []string
	argsIndex map[string]int // position of each name in argsOrder
	args      map[string]IEvaluator
	exported  bool

	wrapper *NodeWrapper
}

// Execute registers the macro as a callable function in the private context.
// The macro can then be called like {{ macro_name(args) }}.
func (node *tagMacroNode) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	if ctx == ctx.root && ctx.overriddenDefs[node.name] {
		return nil
	}
	ctx.Private[node.name] = node.boundFunc(ctx, ctx.template, nil)
	return nil
}

// macroFunc is a macro as stored in a context: called with the caller's
// execution context and the positional and named arguments of a call, it
// returns the rendered output.
type macroFunc func(callCtx *ExecutionContext, args []*Value, named []namedValue) (*Value, error)

// namedValue is an evaluated name=value argument of a macro call.
type namedValue struct {
	name  string
	value *Value
}

// macroScope holds the top-level macros and imports of an imported template
// as callables, so that its macros can call each other.
type macroScope map[string]macroFunc

// newMacroScope returns the top-level macros and imports that tpl refers to as
// callables that run in children of ctx, like the macros imported from tpl.
// seen memoizes constructed scopes per template within one import resolution
// so diamond import DAGs run in O(V+E) time and memory instead of O(K^D).
func newMacroScope(ctx *ExecutionContext, tpl *Template, seen map[*Template]macroScope) (macroScope, error) {
	if len(tpl.referenced) == 0 {
		return nil, nil
	}
	if s, ok := seen[tpl]; ok {
		return s, nil
	}
	if err := ctx.countSteps(max(1, len(tpl.definitions))); err != nil {
		return nil, err
	}
	scope := make(macroScope, len(tpl.referenced))
	seen[tpl] = scope
	for _, def := range tpl.definitions {
		switch def := def.(type) {
		case *tagMacroNode:
			if tpl.referenced[def.name] {
				scope[def.name] = def.boundFunc(ctx, tpl, scope)
			}
		case *tagImportNode:
			if len(def.macros) > 0 {
				if err := ctx.countSteps(len(def.macros)); err != nil {
					return nil, err
				}
			}
			var nested macroScope
			var resolved bool
			for name, macro := range def.macros {
				if !tpl.referenced[name] {
					continue
				}
				if !resolved {
					var err error
					nested, err = newMacroScope(ctx, def.source, seen)
					if err != nil {
						return nil, err
					}
					resolved = true
				}
				scope[name] = macro.boundFunc(ctx, def.source, nested)
			}
		}
	}
	return scope, nil
}

// boundFunc returns a callable that runs the macro as part of tpl, the template
// defining it, in a child of defCtx in which the names of scope are defined,
// honoring the call site's autoescape.
func (node *tagMacroNode) boundFunc(defCtx *ExecutionContext, tpl *Template, scope macroScope) macroFunc {
	defCtx.retained = true
	return func(callCtx *ExecutionContext, args []*Value, named []namedValue) (*Value, error) {
		return node.callNested(callCtx, defCtx, tpl, scope, args, named)
	}
}

// callNested calls the macro as part of callCtx's render and fails once macro
// calls and includes nest deeper than maxRenderDepth. The names of scope, the
// definitions of the template an imported macro comes from, are available in
// its body.
func (node *tagMacroNode) callNested(callCtx, defCtx *ExecutionContext, tpl *Template, scope macroScope, args []*Value, named []namedValue) (*Value, error) {
	if err := callCtx.countSteps(1); err != nil {
		return nil, err
	}
	ok := callCtx.enterNested()
	defer callCtx.leaveNested()
	if !ok {
		return nil, callCtx.Error(fmt.Sprintf("maximum recursive macro call depth reached (max is %v)", maxRenderDepth), node.position)
	}
	return node.call(callCtx, defCtx, tpl, scope, args, named)
}

// call executes the macro body with the provided arguments and the names of
// scope and returns the rendered output (marked safe only when autoescaping
// was active during rendering). It creates an isolated context for execution.
func (node *tagMacroNode) call(callCtx, defCtx *ExecutionContext, tpl *Template, scope macroScope, args []*Value, named []namedValue) (*Value, error) {
	// Make a context for the macro execution bound to callCtx's active render
	// state and inheriting template, Public, and Private from defCtx.
	macroCtx, err := acquireMacroExecutionContext(callCtx, defCtx)
	if err != nil {
		return valueSafeEmpty, updateErrorToken(err, callCtx.template, node.position)
	}
	defer releaseChildExecutionContext(macroCtx)
	macroCtx.template = tpl // the blocks of an imported macro belong to its template

	// An imported macro can call the other macros of its template, like in
	// Jinja2; arguments still win over them.
	if err := callCtx.countSteps(len(scope)); err != nil {
		return valueSafeEmpty, err
	}
	for name, fn := range scope {
		macroCtx.Private[name] = fn
	}

	if err := node.bindArgs(macroCtx, args, named); err != nil {
		return valueSafeEmpty, err
	}

	var b strings.Builder
	err = node.wrapper.Execute(macroCtx, macroCtx.valueLimitWriter(&b, node.position))
	if err != nil {
		return valueSafeEmpty, updateErrorToken(err, callCtx.template, node.position)
	}
	if err := callCtx.checkValueBytes(b.Len(), node.position); err != nil {
		return valueSafeEmpty, err
	}

	if macroCtx.Autoescape {
		return AsSafeValue(b.String()), nil
	}
	return AsValue(b.String()), nil
}

// bindArgs defines the macro's arguments in macroCtx.Private: positional and
// named arguments are bound first, and default expressions are evaluated lazily
// against macroCtx only for parameters not supplied by the caller.
func (node *tagMacroNode) bindArgs(macroCtx *ExecutionContext, args []*Value, named []namedValue) error {
	if len(args) > len(node.argsOrder) {
		return macroCtx.Error(fmt.Sprintf("Macro '%s' called with too many arguments (%d instead of %d).",
			node.name, len(args), len(node.argsOrder)), node.position)
	}

	// The caller has counted the arguments it passes, but not the defaults.
	if err := macroCtx.countSteps(max(0, len(node.argsOrder)-len(args)-len(named))); err != nil {
		return err
	}

	vars := macroCtx.Private
	provided := make([]bool, len(node.argsOrder))
	for idx, argValue := range args {
		vars[node.argsOrder[idx]] = argValue
		provided[idx] = true
	}

	for _, arg := range named {
		idx, known := node.argsIndex[arg.name]
		switch {
		case !known:
			return macroCtx.Error(fmt.Sprintf("Macro '%s' has no argument named '%s'.", node.name, arg.name), node.position)
		case provided[idx]:
			return macroCtx.Error(fmt.Sprintf("Macro '%s' got multiple values for argument '%s'.", node.name, arg.name), node.position)
		}
		vars[arg.name] = arg.value
		provided[idx] = true
	}

	for idx, name := range node.argsOrder {
		if provided[idx] {
			continue
		}
		defaultExpr := node.args[name]
		if defaultExpr == nil {
			vars[name] = nil
			continue
		}
		valueExpr, err := defaultExpr.Evaluate(macroCtx)
		if err != nil {
			macroCtx.Logf("%s", err.Error())
			return err
		}
		vars[name] = valueExpr
	}
	return nil
}

// tagMacroParser parses the {% macro %} tag. It requires a name, argument list
// with optional defaults, and optionally "export" to make it available via import.
func tagMacroParser(doc *Parser, start *Token, arguments *Parser) (INodeTag, error) {
	macroNode := &tagMacroNode{
		position:  start,
		argsIndex: make(map[string]int),
		args:      make(map[string]IEvaluator),
	}

	nameToken := arguments.MatchType(TokenIdentifier)
	if nameToken == nil {
		return nil, arguments.Error("Macro-tag needs at least an identifier as name.", nil)
	}
	macroNode.name = nameToken.Val

	if arguments.MatchOne(TokenSymbol, "(") == nil {
		return nil, arguments.Error("Expected '('.", nil)
	}

	for arguments.Match(TokenSymbol, ")") == nil {
		argNameToken := arguments.MatchType(TokenIdentifier)
		if argNameToken == nil {
			return nil, arguments.Error("Expected argument name as identifier.", nil)
		}
		if _, dup := macroNode.args[argNameToken.Val]; dup {
			return nil, arguments.Error(fmt.Sprintf("Duplicate argument name '%s' in macro '%s'.", argNameToken.Val, macroNode.name), argNameToken)
		}
		macroNode.argsIndex[argNameToken.Val] = len(macroNode.argsOrder)
		macroNode.argsOrder = append(macroNode.argsOrder, argNameToken.Val)

		if arguments.Match(TokenSymbol, "=") != nil {
			// Default expression follows
			argDefaultExpr, err := arguments.ParseExpression()
			if err != nil {
				return nil, err
			}
			macroNode.args[argNameToken.Val] = argDefaultExpr
		} else {
			// No default expression
			macroNode.args[argNameToken.Val] = nil
		}

		if arguments.Match(TokenSymbol, ")") != nil {
			break
		}
		if arguments.Match(TokenSymbol, ",") == nil {
			return nil, arguments.Error("Expected ',' or ')'.", nil)
		}
	}

	if arguments.Match(TokenKeyword, "export") != nil {
		macroNode.exported = true
	}

	if arguments.Remaining() > 0 {
		return nil, arguments.Error("Malformed macro-tag.", nil)
	}

	// Body wrapping
	wrapper, endargs, err := doc.WrapUntilTag("endmacro")
	if err != nil {
		return nil, err
	}
	macroNode.wrapper = wrapper

	if endargs.Count() > 0 {
		return nil, endargs.Error("Arguments not allowed here.", nil)
	}

	if macroNode.exported {
		// Now register the macro if it wants to be exported
		_, has := doc.template.exportedMacros[macroNode.name]
		if has {
			return nil, doc.Error(fmt.Sprintf("another macro with name '%s' already exported", macroNode.name), start)
		}
		doc.template.exportedMacros[macroNode.name] = macroNode
	}

	return macroNode, nil
}

func init() {
	mustRegisterTag("macro", tagMacroParser)
}
