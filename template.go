package pongo2

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"sync"
)

// TemplateWriter is the interface used for writing template output.
// It has io.Writer's Write method plus WriteString for efficient string writing.
// bytes.Buffer satisfies this interface natively.
type TemplateWriter interface {
	Write([]byte) (int, error)
	WriteString(string) (int, error)
}

// templateWriter wraps an io.Writer to satisfy the TemplateWriter interface.
// It provides a WriteString implementation for writers that don't have one.
type templateWriter struct {
	w io.Writer
}

// WriteString writes a string to the underlying writer by converting it to bytes.
func (tw *templateWriter) WriteString(s string) (int, error) {
	return tw.Write([]byte(s))
}

// Write writes bytes to the underlying writer and adds context to its errors.
func (tw *templateWriter) Write(b []byte) (int, error) {
	n, err := tw.w.Write(b)
	if err != nil {
		return n, fmt.Errorf("write template output: %w", err)
	}
	return n, nil
}

// maxLoadDepth caps the chain of templates loading one another during parsing
// (extends, include, import, ssi parsed) to prevent stack overflow.
const maxLoadDepth = maxParseDepth

// compileState is shared across all templates parsed as part of one root
// compilation so diamond-shaped include/import/ssi graphs are parsed linearly
// and parse-time file reads share one cumulative byte budget.
type compileState struct {
	parsed     map[string]*Template // immutable sub-templates by resolved filename
	ssiContent map[string]string    // deduplicated plaintext {% ssi %} contents
	ssiBytes   int                  // cumulative plaintext {% ssi %} bytes read
	srcBytes   int                  // cumulative template source bytes read
	render     *ExecutionContext    // render whose limits the compilation counts against, if any
}

// Template represents a parsed pongo2 template ready for execution.
// It holds the parsed AST (Abstract Syntax Tree) and supports template
// inheritance through parent/child relationships and block overrides.
//
// Templates are created via TemplateSet methods (FromString, FromFile, etc.)
// and should not be instantiated directly. Once parsed, a Template can be
// executed multiple times with different contexts.
//
// The execution flow is:
//
//	Template String → Lexer → Tokens → Parser → AST (root) → Execute → Output
type Template struct {
	// set is the TemplateSet this template belongs to. It provides access to
	// shared configuration, registered tags/filters, template loaders, and
	// global variables. Every template must belong to a TemplateSet.
	set *TemplateSet

	// --- Input fields (set during template creation) ---

	// isTplString indicates whether this template was created from a string
	// (true) or loaded from a file via a TemplateLoader (false). This affects
	// how template paths are resolved for {% include %} and {% extends %} tags.
	isTplString bool

	// name is the identifier for this template. For file-based templates, this
	// is the file path. For string-based templates, this is "<string>". The name
	// is used in error messages and for template caching in the TemplateSet.
	name string

	// loader is the TemplateLoader that originally loaded this file template,
	// or nil for string templates. Error.RawLine reads through it directly so
	// multi-loader sets do not re-resolve fallback templates via an earlier loader.
	loader TemplateLoader

	// size is the length of the template source in bytes. Used to estimate
	// output buffer sizes (templates typically expand ~30% during rendering).
	size int

	// Template inheritance fields: These fields implement Django-style template
	// inheritance. Child templates can extend parent templates and override
	// specific blocks. The inheritance chain is resolved at execution time by
	// walking up the parent chain.
	//
	// IMPORTANT: Block and macro maps use first-come-first-serve semantics.
	// Existing entries must not be overwritten to preserve inheritance
	// behavior.

	// level indicates the depth in the template inheritance hierarchy.
	// The base template has level 0, its child has level 1, and so on.
	// Used for debugging and to prevent infinite inheritance loops.
	level int

	// tokens is the sequence of lexer tokens produced from the template source.
	// These are consumed by the parser to build the AST. Token types include
	// HTML content, variable tags ({{ }}), block tags ({% %}), and comments ({# #}).
	tokens []*Token

	// parent points to the template this one extends (via {% extends %} tag).
	// nil if this is a base template with no parent. During execution,
	// the engine walks up this chain to find the root template to render.
	parent *Template

	// child points to the template that extends this one. This reverse link
	// allows parent templates to delegate block rendering to their children.
	// nil if no template extends this one.
	child *Template

	// loadedBy points to the template whose parsing loaded this one through
	// extends, include, import or ssi. It is set only while this template is
	// parsed and lets the tags detect cyclic template references.
	loadedBy *Template

	// extendsParent reports whether this template was parsed as an {% extends %}
	// parent whose .child link will be mutated by its child template. Such
	// templates must not be bound as standalone static {% include %} targets.
	extendsParent bool

	// parseDepth tracks the parser's active nesting depth while this template
	// is being parsed so sub-templates loaded via include/import/ssi share the
	// caller's maxParseDepth budget.
	parseDepth int

	// compile holds per-compilation memoization state shared across sub-templates
	// during parsing; cleared to nil once parsing finishes.
	compile *compileState

	// blocks maps block names to their NodeWrapper implementations. When a
	// child template defines {% block name %}...{% endblock %}, it registers
	// here. During execution, the most-derived (child-most) block is rendered.
	// Keys are block names, values are the parsed block node wrappers.
	blocks map[string]*NodeWrapper

	// exportedMacros contains macros defined in this template that are available
	// for use in other templates via {% import %}. Only macros explicitly marked
	// for export (or all macros in imported templates) appear here.
	exportedMacros map[string]*tagMacroNode

	// root is the root node of the parsed AST (Abstract Syntax Tree).
	// This nodeDocument contains all parsed template nodes and is the entry
	// point for template execution. Execute() calls root.Execute() to render.
	root *nodeDocument

	// definitions holds the {% macro %} and {% import %} tags at the top level
	// of root. They are registered before blocks render, because a child
	// template's top level outside of blocks is not executed itself.
	definitions []INode

	// referenced holds the names of definitions that the template refers to
	// besides defining them; only these are needed by imported macros.
	referenced map[string]bool

	// Options allow you to change the behavior of template-engine.
	// You can change the options before calling the Execute method.
	// Includes settings like TrimBlocks and LStripBlocks for whitespace control.
	Options *Options

	// whitespaceOnce ensures TrimBlocks/LStripBlocks whitespace trimming
	// is applied exactly once, even under concurrent execution.
	whitespaceOnce sync.Once
}

// newTemplateString creates a new template from a byte slice containing template source.
// The template is marked as a string template (not file-based), which affects path
// resolution for include/extends tags. Returns the parsed template or an error.
func newTemplateString(set *TemplateSet, tpl []byte) (*Template, error) {
	return newTemplate(set, templateSource{name: "<string>", isTplString: true, src: tpl})
}

// templateSource describes the source of a template to compile.
type templateSource struct {
	name          string         // file path, or "<string>" for string templates
	isTplString   bool           // true if created from a string instead of a file
	src           []byte         // raw template source
	loadedBy      *Template      // template whose parsing loads this one, if any
	extendsParent bool           // true when loaded as an {% extends %} parent
	loader        TemplateLoader // loader that opened this template, if any

	render *ExecutionContext // render that loads this template, if any
}

// loadingRender returns the render that loads tpl while it is parsed, if any.
func (tpl *Template) loadingRender() *ExecutionContext {
	if tpl == nil || tpl.compile == nil {
		return nil
	}
	return tpl.compile.render
}

// loadDepth returns the number of templates in the active loadedBy chain.
func (tpl *Template) loadDepth() int {
	depth := 0
	for t := tpl; t != nil; t = t.loadedBy {
		depth++
	}
	return depth
}

// findLoading returns the template currently being parsed on the loadedBy chain
// whose file name matches name, or nil.
func (tpl *Template) findLoading(name string) *Template {
	for t := tpl; t != nil; t = t.loadedBy {
		if !t.isTplString && t.name == name {
			return t
		}
	}
	return nil
}

// isLoading reports whether the file template name is being parsed by this
// template or by one of the templates that loaded it.
func (tpl *Template) isLoading(name string) bool {
	return tpl.findLoading(name) != nil
}

// newTemplate creates a new template with the given name and source.
// It performs the complete template compilation pipeline:
//  1. Initializes the TemplateSet's built-in tags/filters (once)
//  2. Creates the Template struct with inheritance support structures
//  3. Lexes the source into tokens
//  4. Parses tokens into an AST
//
// Parameters:
//   - set: The TemplateSet this template belongs to
//   - ts: The template's name, kind, source and loading template
func newTemplate(set *TemplateSet, ts templateSource) (*Template, error) {
	strTpl := string(ts.src)

	// Mark that a template has been created (prevents further tag/filter banning)
	// and ensure builtin tags/filters are initialized under configMu.
	set.configMu.Lock()
	set.firstTemplateCreated.Store(true)
	set.initOnce.Do(set.initBuiltins)
	set.configMu.Unlock()

	cs := &compileState{
		parsed:   make(map[string]*Template),
		srcBytes: len(strTpl),
		render:   ts.render,
	}
	if ts.loadedBy != nil && ts.loadedBy.compile != nil {
		cs = ts.loadedBy.compile
	}

	initialDepth := 0
	if ts.loadedBy != nil {
		initialDepth = ts.loadedBy.parseDepth + 1
	}

	// Create the template
	t := &Template{
		set:            set,
		isTplString:    ts.isTplString,
		name:           ts.name,
		loader:         ts.loader,
		loadedBy:       ts.loadedBy,
		extendsParent:  ts.extendsParent,
		parseDepth:     initialDepth,
		compile:        cs,
		size:           len(strTpl),
		blocks:         make(map[string]*NodeWrapper),
		exportedMacros: make(map[string]*tagMacroNode),
		Options:        newOptions(),
	}
	// Copy all settings from another Options.
	t.Options.Update(set.Options)

	// Tokenize it
	tokens, err := lex(ts.name, strTpl)
	if err != nil {
		// Attach the template so Error.RawLine can read the line through its loader.
		if e, ok := err.(*Error); ok && e.Template == nil {
			e.Template = t
		}
		t.loadedBy = nil
		t.compile = nil
		return nil, err
	}
	t.tokens = tokens
	if cs.render != nil {
		if err := cs.render.countSteps(len(tokens)); err != nil {
			t.loadedBy = nil
			t.compile = nil
			return nil, err
		}
	}

	// Parse it; the loading chain and compile state are only needed while parsing.
	err = t.parse()
	t.loadedBy = nil
	t.parseDepth = 0
	t.compile = nil
	if err != nil {
		return nil, err
	}

	return t, nil
}

// trimLeadingLineIndent removes spaces and tabs only when they start a source line.
func trimLeadingLineIndent(s string, col int) string {
	lineStart := strings.LastIndexByte(s, '\n') + 1
	if lineStart == 0 && col != 1 {
		return s
	}
	for i := lineStart; i < len(s); i++ {
		if s[i] != ' ' && s[i] != '\t' {
			return s
		}
	}
	return s[:lineStart]
}

// applyWhitespaceOptions trims each text token once, checking indentation before removing a newline.
func (tpl *Template) applyWhitespaceOptions() {
	if tpl.Options == nil || (!tpl.Options.TrimBlocks && !tpl.Options.LStripBlocks) {
		return
	}

	for _, t := range tpl.tokens {
		if tpl.Options.LStripBlocks && t.stripIndent {
			t.Val = trimLeadingLineIndent(t.Val, t.Col)
		}
		if tpl.Options.TrimBlocks && t.trimNewline {
			if strings.HasPrefix(t.Val, "\r\n") {
				t.Val = t.Val[2:]
			} else {
				t.Val = strings.TrimPrefix(t.Val, "\n")
			}
		}
	}
}

// newContextForExecution prepares the template and context for execution.
// It performs several tasks:
//  1. Walks up the inheritance chain to find the root parent template,
//     applying whitespace options to every template on the way
//  2. Merges global variables with the provided context
//  3. Validates context keys are valid identifiers
//  4. Checks for naming conflicts between context keys and macros
//
// The context belongs to the render whose state is render, or to a new
// render if render is nil.
//
// Returns the root parent template to execute, the execution context, and any error.
func (tpl *Template) newContextForExecution(context Context, render *renderState) (*Template, *ExecutionContext, error) {
	// Apply TrimBlocks/LStripBlocks exactly once to every template in the
	// inheritance chain, so the output never depends on which template of the
	// chain was executed first (e.g. via ExecuteBlocks). sync.Once keeps this
	// safe under concurrent execution.
	parent := tpl
	for t := tpl; t != nil; t = t.parent {
		t.whitespaceOnce.Do(t.applyWhitespaceOptions)
		parent = t
	}
	for t := tpl.child; t != nil; t = t.child {
		t.whitespaceOnce.Do(t.applyWhitespaceOptions)
	}

	var public Context
	globals := tpl.set.Globals
	if len(globals) == 0 {
		public = context
	} else if len(context) == 0 {
		public = globals
	} else {
		public = make(Context, len(globals)+len(context))
		public.Update(globals)
		public.Update(context)
	}

	if len(public) > 0 {
		// Check for context name syntax
		if err := public.checkForValidIdentifiers(); err != nil {
			return parent, nil, err
		}

		// Check for clashes with macro names across the inheritance chain.
		for cur := tpl; cur != nil; cur = cur.parent {
			if len(cur.exportedMacros) == 0 {
				continue
			}
			for k := range public {
				if _, has := cur.exportedMacros[k]; has {
					return parent, nil, &Error{
						Filename:  cur.name,
						Sender:    "execution",
						OrigError: fmt.Errorf("context key name '%s' clashes with macro '%s'", k, k),
					}
				}
			}
		}
	}

	ctx := acquireRootExecutionContext(parent, public, render)
	return parent, ctx, nil
}

// execute is the internal execution method that renders the template to a TemplateWriter.
// It prepares the execution context and runs the root document node's Execute method.
// This is the core execution path used by all public Execute* methods.
func (tpl *Template) execute(context Context, writer TemplateWriter) error {
	return tpl.executeInRender(context, writer, nil)
}

// executeInRender renders the template as part of the render whose state is
// render, or as a new render if render is nil.
func (tpl *Template) executeInRender(context Context, writer TemplateWriter, render *renderState) error {
	return tpl.executeInRenderWithAutoescape(context, writer, render, tpl.set.getAutoescape())
}

func (tpl *Template) executeInRenderWithAutoescape(context Context, writer TemplateWriter, render *renderState, autoescape bool) error {
	parent, ctx, err := tpl.newContextForExecution(context, render)
	if err != nil {
		return err
	}
	defer releaseRootExecutionContext(ctx)
	ctx.Autoescape = autoescape

	// The root template registers its own macros while it runs; those of
	// its children would not be available in their blocks otherwise. Mark
	// child definitions as overridden so parent top-level definitions do not
	// clobber them when parent.root executes.
	if tpl != parent {
		if err := tpl.registerDefinitions(ctx, parent); err != nil {
			return err
		}
		if err := tpl.markOverriddenDefs(ctx, parent); err != nil {
			return err
		}
	}

	// Run the selected document
	return parent.root.Execute(ctx, writer)
}

func (tpl *Template) markOverriddenDefs(ctx *ExecutionContext, stop *Template) error {
	for cur := tpl; cur != nil && cur != stop; cur = cur.parent {
		if len(cur.definitions) > 0 {
			if err := ctx.countSteps(len(cur.definitions)); err != nil {
				return err
			}
		}
		for _, def := range cur.definitions {
			if ctx.overriddenDefs == nil {
				ctx.overriddenDefs = make(map[string]bool)
			}
			switch d := def.(type) {
			case *tagMacroNode:
				ctx.overriddenDefs[d.name] = true
			case *tagImportNode:
				if len(d.macros) > 1 {
					if err := ctx.countSteps(len(d.macros) - 1); err != nil {
						return err
					}
				}
				for name := range d.macros {
					ctx.overriddenDefs[name] = true
				}
			}
		}
	}
	return nil
}

// collectDefinitions records the top-level macros and imports of tpl and which
// of their names occur in tpl apart from their definition.
func (tpl *Template) collectDefinitions() {
	counts := make(map[string]int)
	for _, node := range tpl.root.Nodes {
		switch node := node.(type) {
		case *tagMacroNode:
			tpl.definitions = append(tpl.definitions, node)
			counts[node.name] = 0
		case *tagImportNode:
			tpl.definitions = append(tpl.definitions, node)
			for name := range node.macros {
				counts[name] = 0
			}
		}
	}
	if len(counts) == 0 {
		return
	}
	// If the template includes another template, any top-level definition may
	// be invoked from inside the included template when called via a macro.
	hasInclude := false
	for i, t := range tpl.tokens {
		if t.Typ != TokenIdentifier {
			continue
		}
		if _, ok := counts[t.Val]; ok {
			counts[t.Val]++
		}
		if !hasInclude && (t.Val == "include" || t.Val == "ssi") && i > 0 {
			prev := tpl.tokens[i-1]
			if prev.Typ == TokenSymbol && (prev.Val == "{%" || prev.Val == "{%-" || prev.Val == "{%+") {
				hasInclude = true
			}
		}
	}
	for name, n := range counts {
		if hasInclude || n > 1 {
			if tpl.referenced == nil {
				tpl.referenced = make(map[string]bool)
			}
			tpl.referenced[name] = true
		}
	}
}

// registerDefinitions registers the top-level macros and imports of tpl and
// its parents below stop (all of them if stop is nil) in ctx; nearer templates win.
func (tpl *Template) registerDefinitions(ctx *ExecutionContext, stop *Template) error {
	if tpl == nil || tpl == stop {
		return nil
	}
	if err := tpl.parent.registerDefinitions(ctx, stop); err != nil {
		return err
	}
	if len(tpl.definitions) > 0 {
		if err := ctx.countSteps(len(tpl.definitions)); err != nil {
			return err
		}
	}
	for _, def := range tpl.definitions {
		if err := def.Execute(ctx, nil); err != nil {
			return err
		}
	}
	return nil
}

func (tpl *Template) estimatedSize() int {
	est := tpl.size + tpl.size/3
	if maxOut := tpl.set.getLimits().MaxOutputBytes; maxOut > 0 && est > maxOut {
		return maxOut
	}
	return est
}

var execBufferPool = sync.Pool{
	New: func() any {
		return new(bytes.Buffer)
	},
}

// executeNested renders the template like ExecuteWriter (nothing is written
// on error) as part of the render of ctx, sharing its depth and limits.
func (tpl *Template) executeNested(ctx *ExecutionContext, context Context, writer TemplateWriter) error {
	buf := execBufferPool.Get().(*bytes.Buffer)
	buf.Reset()
	// Cap nested pre-allocation so deep recursive includes cannot hold
	// maxRenderDepth huge buffers simultaneously.
	est := min(tpl.estimatedSize(), 64*1024)
	if maxOut := ctx.render.limits.MaxOutputBytes; maxOut > 0 {
		est = min(est, max(0, maxOut-ctx.render.output))
	}
	if buf.Cap() < est {
		buf.Grow(est)
	}
	err := tpl.executeInRenderWithAutoescape(context, buf, ctx.render, ctx.Autoescape)
	if err == nil {
		// The engine writer already wraps its errors.
		_, err = uncountedWriter(writer).Write(buf.Bytes())
	}
	if buf.Cap() <= 64*1024 {
		buf.Reset()
		execBufferPool.Put(buf)
	}
	return err
}

// newTemplateWriterAndExecute wraps an io.Writer in a templateWriter and executes.
// This allows any io.Writer to be used for template output.
func (tpl *Template) newTemplateWriterAndExecute(context Context, writer io.Writer) error {
	if tw, ok := writer.(TemplateWriter); ok {
		return tpl.execute(context, tw)
	}
	return tpl.execute(context, &templateWriter{w: writer})
}

// ExecuteWriter executes the template with the given context and writes to writer.
// The output is buffered internally, so nothing is written on error; instead the
// error is returned. This ensures atomic writes - either all output is written
// or none is. Context can be nil for templates that don't require variables.
//
// For high-performance scenarios where partial writes on error are acceptable,
// use ExecuteWriterUnbuffered instead.
func (tpl *Template) ExecuteWriter(context Context, writer io.Writer) error {
	buf := execBufferPool.Get().(*bytes.Buffer)
	buf.Reset()
	if est := tpl.estimatedSize(); buf.Cap() < est {
		buf.Grow(est)
	}
	err := tpl.execute(context, buf)
	if err == nil {
		if _, werr := buf.WriteTo(writer); werr != nil {
			err = fmt.Errorf("write template output: %w", werr)
		}
	}
	if buf.Cap() <= 64*1024 {
		buf.Reset()
		execBufferPool.Put(buf)
	}
	return err
}

// ExecuteWriterUnbuffered executes the template and writes directly to the writer
// without intermediate buffering. This provides better performance than ExecuteWriter
// but with a tradeoff: if an error occurs during execution, partial output may have
// already been written to the writer.
//
// Use this method when:
//   - You need maximum performance
//   - You're managing your own buffer pool
//   - Partial output on error is acceptable for your use case
//
// For atomic writes (nothing written on error), use ExecuteWriter instead.
func (tpl *Template) ExecuteWriterUnbuffered(context Context, writer io.Writer) error {
	return tpl.newTemplateWriterAndExecute(context, writer)
}

// ExecuteBytes executes the template and returns the rendered output as a byte slice.
// Context can be nil for templates that don't require variables.
// Returns nil and an error if template execution fails.
func (tpl *Template) ExecuteBytes(context Context) ([]byte, error) {
	buffer := bytes.NewBuffer(make([]byte, 0, tpl.estimatedSize()))
	if err := tpl.execute(context, buffer); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// Execute executes the template and returns the rendered output as a string.
// This is the most commonly used execution method for simple use cases.
// Context can be nil for templates that don't require variables.
// Returns an empty string and an error if template execution fails.
func (tpl *Template) Execute(context Context) (string, error) {
	var sb strings.Builder
	sb.Grow(tpl.estimatedSize())
	if err := tpl.execute(context, &sb); err != nil {
		return "", err
	}
	return sb.String(), nil
}

// collectSuperWrappers returns all parent block wrappers for blockName strictly
// above t in the inheritance chain, ordered from root parent to immediate parent.
func (tpl *Template) collectSuperWrappers(t *Template, blockName string) []*NodeWrapper {
	var chain []*NodeWrapper
	for cur := t.parent; cur != nil; cur = cur.parent {
		if w, ok := cur.blocks[blockName]; ok {
			chain = append(chain, w)
		}
	}
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain
}

// ExecuteBlocks executes only the specified named blocks and returns their rendered
// content as a map. This is useful when you need to render specific blocks without
// rendering the entire template, such as for AJAX partial page updates.
//
// Parameters:
//   - context: Variables available during block execution (can be nil)
//   - blocks: List of block names to render
//
// Returns a map where keys are block names and values are their rendered content.
// Blocks not found in the template (or its parents) are omitted from the result.
// The method walks up the template inheritance chain to find all requested blocks.
func (tpl *Template) ExecuteBlocks(context Context, blocks []string) (map[string]string, error) {
	if len(blocks) == 0 {
		return map[string]string{}, nil
	}
	// Apply whitespace options across the entire inheritance chain up front so
	// nested child blocks never race with concurrent Execute() calls.
	for cur := tpl; cur != nil; cur = cur.parent {
		cur.whitespaceOnce.Do(cur.applyWhitespaceOptions)
	}
	result := make(map[string]string, len(blocks))

	var parentsBuf [8]*Template
	parents := parentsBuf[:0]
	for parent := tpl; parent != nil; parent = parent.parent {
		// We only want to execute the template if it has a block we want
		for _, block := range blocks {
			if _, ok := parent.blocks[block]; ok {
				parents = append(parents, parent)
				break
			}
		}
	}

	var sb strings.Builder
	// With limits, the blocks of all parents share one budget.
	var render *renderState
	if lim := tpl.set.getLimits(); lim != (Limits{}) {
		render = &renderState{limits: lim}
	}
	var ctx *ExecutionContext
	defer func() {
		if ctx != nil {
			releaseRootExecutionContext(ctx)
		}
	}()
	for _, t := range parents {
		for _, blockName := range blocks {
			if _, ok := result[blockName]; ok {
				continue
			}
			if blockWrapper, ok := t.blocks[blockName]; ok {
				// assign the context once across all parents
				if ctx == nil {
					var err error
					_, ctx, err = tpl.newContextForExecution(context, render)
					if err != nil {
						return nil, err
					}
					ctx.render.publicSize = len(ctx.Public)
					// No template runs as a whole, so register the macros
					// and imports of the entire chain once for all blocks.
					if err = tpl.registerDefinitions(ctx, nil); err != nil {
						return nil, err
					}
				}
				blockCtx, bErr := acquireChildExecutionContext(ctx)
				if bErr != nil {
					return nil, bErr
				}
				blockCtx.Private["block"] = tagBlockInformation{
					ctx:      blockCtx,
					rootTpl:  blockCtx.template,
					wrappers: tpl.collectSuperWrappers(t, blockName),
				}
				sb.Reset()
				bErr = blockWrapper.Execute(blockCtx, &sb)
				releaseChildExecutionContext(blockCtx)
				if bErr != nil {
					return nil, bErr
				}
				result[blockName] = sb.String()
			}
		}
		// We have found all blocks
		if len(blocks) == len(result) {
			break
		}
	}

	return result, nil
}
