package pongo2

import (
	"errors"
	"fmt"
	"maps"
	"sync"
)

// A Context type provides constants, variables, instances or functions to a template.
//
// pongo2 automatically provides meta-information or functions through the "pongo2"-key.
// Currently, context["pongo2"] contains the following keys:
//  1. version: returns the version string
//
// Template examples for accessing items from your context:
//
//	{{ myconstant }}
//	{{ myfunc("test", 42) }}
//	{{ user.name }}
//	{{ pongo2.version }}
type Context map[string]any

// checkForValidIdentifiers returns an error naming the first key that is not a valid identifier.
func (c Context) checkForValidIdentifiers() error {
	for k := range c {
		if !isValidIdentifier(k) {
			// The value is left out on purpose: it may hold secrets that end up in logs.
			return &Error{
				Sender:    "checkForValidIdentifiers",
				OrigError: fmt.Errorf("context-key '%s' is not a valid identifier", k),
			}
		}
	}
	return nil
}

var validIdentChars = [256]bool{
	'_': true,
	'0': true, '1': true, '2': true, '3': true, '4': true,
	'5': true, '6': true, '7': true, '8': true, '9': true,
	'A': true, 'B': true, 'C': true, 'D': true, 'E': true, 'F': true, 'G': true, 'H': true, 'I': true, 'J': true, 'K': true, 'L': true, 'M': true,
	'N': true, 'O': true, 'P': true, 'Q': true, 'R': true, 'S': true, 'T': true, 'U': true, 'V': true, 'W': true, 'X': true, 'Y': true, 'Z': true,
	'a': true, 'b': true, 'c': true, 'd': true, 'e': true, 'f': true, 'g': true, 'h': true, 'i': true, 'j': true, 'k': true, 'l': true, 'm': true,
	'n': true, 'o': true, 'p': true, 'q': true, 'r': true, 's': true, 't': true, 'u': true, 'v': true, 'w': true, 'x': true, 'y': true, 'z': true,
}

func isValidIdentifier(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !validIdentChars[s[i]] {
			return false
		}
	}
	return true
}

// Update updates this context with the key/value-pairs from another context.
func (c Context) Update(other Context) Context {
	if c == nil || len(other) == 0 {
		return c
	}
	maps.Copy(c, other)
	return c
}

// ExecutionContext holds the runtime state during template rendering.
//
// Custom tags receive this in their Execute() method. Use NewChildExecutionContext
// to create scoped child contexts within tags.
//
// Context hierarchy:
//   - Public: User data (READ-ONLY)
//   - Private: Scoped engine data (copied per child context)
//   - Shared: Global state (same instance across all contexts)
type ExecutionContext struct {
	// The template being executed (provides config, inheritance, and TemplateSet access).
	template *Template

	// root points to the top-level ExecutionContext of this render.
	root *ExecutionContext

	// State shared by all contexts of one render: nesting depth and the
	// resources used against the template set's Limits. A root context
	// keeps its own in renderVal.
	render    *renderState
	renderVal renderState

	// When true, {{ variable }} output is HTML-escaped. Toggle with {% autoescape %}.
	// The |safe filter bypasses escaping.
	Autoescape bool

	// User-provided data from Execute(). Treat as READ-ONLY to avoid side effects.
	Public Context

	// Engine-managed scoped data (e.g., "forloop" from {% for %}, variables
	// from {% set %}, or macros). Child contexts receive a copy, enabling
	// isolated modifications.
	Private Context

	// Data shared across all contexts during a single render. Use for cross-scope
	// tag communication.
	Shared Context

	// overriddenDefs records top-level macro/import names already registered
	// by child templates so the base template's top-level definitions do not
	// overwrite child overrides during Execute.
	overriddenDefs map[string]bool

	// retained marks an ExecutionContext captured by a macro closure so
	// releaseRootExecutionContext/releaseChildExecutionContext do not clear or
	// return it to a sync.Pool while a retained macro may still reference it.
	retained bool

	// nested marks the root context of an included template, whose Shared
	// belongs to the template that started the render.
	nested bool

	// Preallocated scratch storage for number formatting.
	numBuf [32]byte
}

// pongo2Meta is an unexported methodless map type for engine-provided metadata
// so templates can read pongo2.version without invoking Context.Update.
type pongo2Meta map[string]any

var pongo2MetaContext = pongo2Meta{
	"version": Version,
}

var rootExecCtxPool = sync.Pool{
	New: func() any {
		return &ExecutionContext{
			Private: make(Context, 8),
			Shared:  make(Context),
		}
	},
}

var childExecCtxPool = sync.Pool{
	New: func() any {
		return &ExecutionContext{
			Private: make(Context, 8),
		}
	},
}

func newExecutionContext(tpl *Template, ctx Context) *ExecutionContext {
	privateCtx := make(Context, 4)

	// Make the pongo2-related funcs/vars available to the context
	privateCtx["pongo2"] = pongo2MetaContext

	ec := &ExecutionContext{
		template: tpl,

		Public:     ctx,
		Private:    privateCtx,
		Shared:     make(Context),
		Autoescape: tpl.set.getAutoescape(),
	}
	ec.root = ec
	ec.renderVal = newRenderState(tpl, ctx)
	ec.render = &ec.renderVal
	return ec
}

// acquireRootExecutionContext takes a root context from the pool for a render
// of tpl, or for part of the render whose state is render (if not nil).
func acquireRootExecutionContext(tpl *Template, public Context, render *renderState) *ExecutionContext {
	ctx := rootExecCtxPool.Get().(*ExecutionContext)
	ctx.template = tpl
	ctx.root = ctx
	ctx.Autoescape = tpl.set.getAutoescape()
	ctx.Public = public
	ctx.Private["pongo2"] = pongo2MetaContext
	if render != nil {
		ctx.render = render
	} else {
		ctx.renderVal = newRenderState(tpl, public)
		ctx.render = &ctx.renderVal
	}
	if ctx.render.shared == nil {
		if ctx.Shared == nil {
			ctx.Shared = make(Context)
		}
		ctx.render.shared = ctx.Shared
	} else {
		ctx.Shared = ctx.render.shared
		ctx.nested = true
	}
	return ctx
}

func releaseRootExecutionContext(ctx *ExecutionContext) {
	if ctx.retained {
		return
	}
	if len(ctx.Private) > 64 {
		ctx.Private = make(Context, 8)
	} else {
		clear(ctx.Private)
	}
	if ctx.nested || len(ctx.Shared) > 64 {
		ctx.Shared = nil // The including template may still use it.
		ctx.nested = false
	} else {
		clear(ctx.Shared)
	}
	if ctx.overriddenDefs != nil {
		if len(ctx.overriddenDefs) > 64 {
			ctx.overriddenDefs = nil
		} else {
			clear(ctx.overriddenDefs)
		}
	}
	ctx.template = nil
	ctx.root = nil
	ctx.Public = nil
	ctx.render = nil
	ctx.renderVal = renderState{}
	rootExecCtxPool.Put(ctx)
}

func acquireChildExecutionContext(parent *ExecutionContext) (*ExecutionContext, error) {
	// Charge template-defined private bindings (beyond the built-in "pongo2"
	// entry) before copying parent.Private so nested scopes stay O(MaxSteps).
	if extra := len(parent.Private) - 1; extra > 0 {
		if err := parent.countSteps(extra); err != nil {
			return nil, err
		}
	}
	ctx := childExecCtxPool.Get().(*ExecutionContext)
	ctx.template = parent.template
	if parent.root != nil {
		ctx.root = parent.root
	} else {
		ctx.root = parent
	}
	ctx.render = parent.render
	ctx.Autoescape = parent.Autoescape
	ctx.Public = parent.Public
	ctx.Shared = parent.Shared
	maps.Copy(ctx.Private, parent.Private)
	return ctx, nil
}

// acquireMacroExecutionContext acquires a pooled child context bound to
// callCtx's active render state (render, root, Shared, Autoescape) while
// inheriting template, Public, and Private from the macro's defining context.
func acquireMacroExecutionContext(callCtx, defCtx *ExecutionContext) (*ExecutionContext, error) {
	if extra := len(defCtx.Private) - 1; extra > 0 {
		if err := callCtx.countSteps(extra); err != nil {
			return nil, err
		}
	}
	ctx := childExecCtxPool.Get().(*ExecutionContext)
	ctx.template = defCtx.template
	if callCtx.root != nil {
		ctx.root = callCtx.root
	} else {
		ctx.root = callCtx
	}
	ctx.render = callCtx.render
	ctx.Autoescape = callCtx.Autoescape
	ctx.Public = defCtx.Public
	ctx.Shared = callCtx.Shared
	maps.Copy(ctx.Private, defCtx.Private)
	return ctx, nil
}

func releaseChildExecutionContext(ctx *ExecutionContext) {
	if ctx.retained {
		return
	}
	if len(ctx.Private) > 64 {
		ctx.Private = make(Context, 8)
	} else {
		clear(ctx.Private)
	}
	ctx.template = nil
	ctx.root = nil
	ctx.Public = nil
	ctx.Shared = nil // Never clear parent's Shared map.
	ctx.render = nil
	childExecCtxPool.Put(ctx)
}

// NewChildExecutionContext creates a new execution context that inherits from
// a parent context. The child context shares the same Public context and Shared
// context as the parent, but gets its own Private context (pre-populated with
// copies of the parent's private data). This is useful for custom tags that need
// to create isolated scopes while maintaining access to the template's data.
func NewChildExecutionContext(parent *ExecutionContext) *ExecutionContext {
	root := parent.root
	if root == nil {
		root = parent
	}
	newctx := &ExecutionContext{
		template:   parent.template,
		root:       root,
		Public:     parent.Public,
		Private:    make(Context, len(parent.Private)+2),
		Autoescape: parent.Autoescape,
		render:     parent.render,
	}
	newctx.Shared = parent.Shared

	// Copy all existing private items
	newctx.Private.Update(parent.Private)

	return newctx
}

// enterNested counts a macro call or include into the render's nesting depth
// and reports whether the depth is still within maxRenderDepth.
func (ctx *ExecutionContext) enterNested() bool {
	ctx.render.depth++
	return ctx.render.depth <= maxRenderDepth
}

// leaveNested undoes enterNested once the macro call or include returns.
func (ctx *ExecutionContext) leaveNested() {
	ctx.render.depth--
}

// Error returns an execution error with msg located at token.
func (ctx *ExecutionContext) Error(msg string, token *Token) error {
	return ctx.OrigError(errors.New(msg), token)
}

// OrigError returns an execution error wrapping err, located at token or the current template.
func (ctx *ExecutionContext) OrigError(err error, token *Token) error {
	filename := ctx.template.name
	var line, col int
	if token != nil {
		// No tokens available
		// TODO: Add location (from where?)
		filename = token.Filename
		line = token.Line
		col = token.Col
	}
	return &Error{
		Template:  ctx.template,
		Filename:  filename,
		Line:      line,
		Column:    col,
		Token:     token,
		Sender:    "execution",
		OrigError: err,
	}
}

// wrapError ensures err is a *Error with location information without
// double-wrapping an existing *Error or discarding err's unwrap chain.
func (ctx *ExecutionContext) wrapError(err error, token *Token) error {
	if e, ok := err.(*Error); ok {
		return e.updateFromTokenIfNeeded(ctx.template, token)
	}
	return ctx.OrigError(err, token)
}

// Logf logs a formatted message through the template set when its Debug flag is on.
func (ctx *ExecutionContext) Logf(format string, args ...any) {
	ctx.template.set.logf(format, args...)
}
