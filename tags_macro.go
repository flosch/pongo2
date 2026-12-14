package pongo2

import (
	"fmt"
	"slices"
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
	args      map[string]IEvaluator
	exported  bool

	wrapper *NodeWrapper
}

// Execute registers the macro as a callable function in the private context.
// The macro can then be called like {{ macro_name(args) }}.
func (node *tagMacroNode) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	ctx.Private[node.name] = node.boundFunc(ctx, nil)
	return nil
}

// macroFunc is a macro as stored in a context: called with the positional and
// named arguments of a call, it returns the rendered output.
type macroFunc func(args []*Value, named []namedValue) (*Value, error)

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
func newMacroScope(ctx *ExecutionContext, tpl *Template) macroScope {
	if len(tpl.referenced) == 0 {
		return nil
	}
	scope := make(macroScope, len(tpl.referenced))
	for _, def := range tpl.definitions {
		switch def := def.(type) {
		case *tagMacroNode:
			if tpl.referenced[def.name] {
				scope[def.name] = def.boundFunc(ctx, scope)
			}
		case *tagImportNode:
			var nested macroScope
			for name, macro := range def.macros {
				if !tpl.referenced[name] {
					continue
				}
				if nested == nil {
					nested = newMacroScope(ctx, def.source)
				}
				scope[name] = macro.boundFunc(ctx, nested)
			}
		}
	}
	return scope
}

// boundFunc returns a callable that runs the macro in a child of ctx in which
// the names of scope are defined.
func (node *tagMacroNode) boundFunc(ctx *ExecutionContext, scope macroScope) macroFunc {
	return func(args []*Value, named []namedValue) (*Value, error) {
		return node.callNested(ctx, scope, args, named)
	}
}

// callNested calls the macro as part of ctx's render and fails once macro
// calls and includes nest deeper than maxRenderDepth. The names of scope, the
// definitions of the template an imported macro comes from, are available in
// its body.
func (node *tagMacroNode) callNested(ctx *ExecutionContext, scope macroScope, args []*Value, named []namedValue) (*Value, error) {
	if err := ctx.countSteps(1); err != nil {
		return nil, err
	}
	ok := ctx.enterNested()
	defer ctx.leaveNested()
	if !ok {
		return nil, ctx.Error(fmt.Sprintf("maximum recursive macro call depth reached (max is %v)", maxRenderDepth), node.position)
	}
	return node.call(ctx, scope, args, named)
}

// call executes the macro body with the provided arguments and the names of
// scope and returns the rendered output as a safe value. It creates an
// isolated context for execution.
func (node *tagMacroNode) call(ctx *ExecutionContext, scope macroScope, args []*Value, named []namedValue) (*Value, error) {
	// Make a context for the macro execution
	macroCtx := acquireChildExecutionContext(ctx)
	defer releaseChildExecutionContext(macroCtx)

	// An imported macro can call the other macros of its template, like in
	// Jinja2; arguments still win over them.
	for name, fn := range scope {
		macroCtx.Private[name] = fn
	}

	if err := node.bindArgs(ctx, macroCtx.Private, args, named); err != nil {
		return valueSafeEmpty, err
	}

	var b strings.Builder
	err := node.wrapper.Execute(macroCtx, &b)
	if err != nil {
		return valueSafeEmpty, updateErrorToken(err, ctx.template, node.position)
	}

	return AsSafeValue(b.String()), nil
}

// bindArgs defines the macro's arguments in vars: the default values first,
// then the positional and named arguments of the call.
func (node *tagMacroNode) bindArgs(ctx *ExecutionContext, vars Context, args []*Value, named []namedValue) error {
	if len(args) > len(node.argsOrder) {
		return ctx.Error(fmt.Sprintf("Macro '%s' called with too many arguments (%d instead of %d).",
			node.name, len(args), len(node.argsOrder)), node.position)
	}

	for k, v := range node.args {
		if v == nil {
			// User did not provide a default value
			vars[k] = nil
			continue
		}
		valueExpr, err := v.Evaluate(ctx)
		if err != nil {
			ctx.Logf(err.Error())
			return err
		}
		vars[k] = valueExpr
	}

	for idx, argValue := range args {
		vars[node.argsOrder[idx]] = argValue
	}

	for _, arg := range named {
		switch idx := slices.Index(node.argsOrder, arg.name); {
		case idx < 0:
			return ctx.Error(fmt.Sprintf("Macro '%s' has no argument named '%s'.", node.name, arg.name), node.position)
		case idx < len(args):
			return ctx.Error(fmt.Sprintf("Macro '%s' got multiple values for argument '%s'.", node.name, arg.name), node.position)
		}
		vars[arg.name] = arg.value
	}
	return nil
}

// tagMacroParser parses the {% macro %} tag. It requires a name, argument list
// with optional defaults, and optionally "export" to make it available via import.
func tagMacroParser(doc *Parser, start *Token, arguments *Parser) (INodeTag, error) {
	macroNode := &tagMacroNode{
		position: start,
		args:     make(map[string]IEvaluator),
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
