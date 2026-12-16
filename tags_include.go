package pongo2

import "fmt"

// tagIncludeNode represents the {% include %} tag.
//
// The include tag renders another template and inserts its output at the
// current location. The included template has access to the current context.
//
// Basic usage:
//
//	{% include "header.html" %}
//	<main>Content here</main>
//	{% include "footer.html" %}
//
// Using "if_exists" to silently skip missing templates:
//
//	{% include "optional_sidebar.html" if_exists %}
//
// Passing additional context with "with":
//
//	{% include "user_card.html" with username=user.name avatar=user.avatar %}
//
// Using "only" to exclude parent context (included template only sees with variables):
//
//	{% include "widget.html" with title="My Widget" only %}
//
// Dynamic template names (lazy evaluation):
//
//	{% include template_name %}
//	{% include "partials/"|add:partial_name|add:".html" %}
//
// The "only" keyword must come after all with pairs:
//
//	{% include "card.html" with title="Hello" subtitle="World" only %}
//
// Note: Static filenames (strings) are parsed at compile time for better
// performance. Dynamic filenames are resolved at runtime by the set's loaders,
// so never build them from unchecked user input: a LocalFilesystemLoader
// opens any file for names with ".." or absolute paths. Both are resolved
// relative to the template containing the tag, even when its block is
// rendered by a base template or its macro is imported elsewhere.
type tagIncludeNode struct {
	base              *Template // template containing the tag
	tpl               *Template
	filenameEvaluator IEvaluator
	lazy              bool
	only              bool
	filename          string
	withPairs         map[string]IEvaluator
	ifExists          bool
}

// buildIncludeContext constructs the context passed to includedTpl.
// When !only, parent Public and Private variables are copied, excluding parent
// macros whose names match exported macros of includedTpl (so self-includes and
// import+include of the same library do not trigger spurious macro clashes).
func (node *tagIncludeNode) buildIncludeContext(ctx *ExecutionContext, includedTpl *Template) (Context, error) {
	capHint := len(node.withPairs)
	if !node.only {
		capHint += len(ctx.Public) + len(ctx.Private)
	}
	includeCtx := make(Context, capHint)

	if !node.only {
		includeCtx.Update(ctx.Public)
		for k, v := range ctx.Private {
			if k == "block" || k == "pongo2" {
				continue
			}
			if _, isMacro := v.(macroFunc); isMacro && hasExportedMacro(includedTpl, k) {
				continue
			}
			includeCtx[k] = v
		}
	}

	for key, value := range node.withPairs {
		val, err := value.Evaluate(ctx)
		if err != nil {
			return nil, err
		}
		includeCtx[key] = val
	}
	return includeCtx, nil
}

func hasExportedMacro(tpl *Template, name string) bool {
	for cur := tpl; cur != nil; cur = cur.parent {
		if _, ok := cur.exportedMacros[name]; ok {
			return true
		}
	}
	return false
}

// Execute renders the included template with the appropriate context.
// For lazy includes, the filename is evaluated at runtime; otherwise
// the pre-parsed template is executed directly.
func (node *tagIncludeNode) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	ok := ctx.enterNested()
	defer ctx.leaveNested()
	if !ok {
		return ctx.Error(fmt.Sprintf("maximum include depth reached (max is %v)", maxRenderDepth), nil)
	}

	includedTpl := node.tpl
	if node.lazy {
		filename, err := node.filenameEvaluator.Evaluate(ctx)
		if err != nil {
			return err
		}

		name := filename.String()
		if name == "" {
			return ctx.Error("Filename for 'include'-tag evaluated to an empty string.", nil)
		}

		set := ctx.template.set
		cacheKey := set.cacheKeyForBase(node.base, name)
		if cached, ok := ctx.render.lazyIncludes[cacheKey]; ok {
			includedTpl = cached
		} else {
			// Open first so if_exists only suppresses a missing target file and never
			// swallows nested missing extends/include errors inside an existing template.
			resolvedName, loader, fd, openErr := set.openTemplateFile(node.base, name)
			if openErr != nil {
				if node.ifExists && !isNonMissingOpenError(openErr) {
					return nil
				}
				return openErr
			}
			var maxBytes int
			if byteBudget := max(ctx.render.limits.MaxOutputBytes, ctx.render.limits.MaxValueBytes); byteBudget > 0 {
				rem := byteBudget - ctx.render.lazyParsedBytes
				if rem <= 0 {
					_ = closeTemplateFile(fd)
					return ctx.limitError("more than %d bytes of dynamically parsed templates", byteBudget, nil)
				}
				maxBytes = rem
			}
			var parseErr error
			includedTpl, parseErr = set.parseTemplateFileWithLimit(set.errorFilename(node.base, name), resolvedName, loader, fd, nil, maxBytes, false)
			if parseErr != nil {
				return parseErr
			}
			ctx.render.lazyParsedBytes += includedTpl.size
			if ctx.render.limits.MaxSteps > 0 && len(includedTpl.tokens) > 0 {
				if err := ctx.countSteps(len(includedTpl.tokens)); err != nil {
					return err
				}
			}
			if ctx.render.lazyIncludes == nil {
				ctx.render.lazyIncludes = make(map[string]*Template)
			}
			ctx.render.lazyIncludes[cacheKey] = includedTpl
		}
	}

	includeCtx, err := node.buildIncludeContext(ctx, includedTpl)
	if err != nil {
		return err
	}
	return includedTpl.executeNested(ctx, includeCtx, writer)
}

// tagIncludeEmptyNode is a placeholder node returned when a static include
// with "if_exists" references a non-existent file at parse time.
type tagIncludeEmptyNode struct{}

// Execute is a no-op for empty include nodes (missing template with if_exists).
func (node *tagIncludeEmptyNode) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	return nil
}

// parseStatic loads the template a static include names, or defers it to
// execution if it is still being parsed (a recursive include). It reports
// false for a template that is missing while "if_exists" is set.
func (node *tagIncludeNode) parseStatic(doc *Parser, filenameToken *Token) (bool, error) {
	set := doc.template.set

	// Open the included template through the first loader resolving it
	includedFilename, loader, fd, err := set.openTemplateFile(doc.template, filenameToken.Val)
	if err != nil {
		if node.ifExists && !isNonMissingOpenError(err) {
			return false, nil
		}
		return false, updateErrorToken(err, doc.template, filenameToken)
	}
	node.filename = includedFilename

	// Check if this template is currently being parsed (recursive include).
	// Bind directly to a shareable ancestor Template so execution does not
	// re-read and re-parse the file on every recursive call, but never bind to
	// an {% extends %} parent whose .child link will be mutated by its child.
	if ancestor := doc.template.findLoading(includedFilename); ancestor != nil && !ancestor.extendsParent {
		node.tpl = ancestor
		if ancestor != doc.template {
			for cur := doc.template; cur != nil && cur != ancestor; cur = cur.loadedBy {
				cur.boundToLoading = true
			}
		}
		if err := closeTemplateFile(fd); err != nil {
			return false, updateErrorToken(&Error{
				Filename:  includedFilename,
				Sender:    "fromfile",
				OrigError: err,
			}, doc.template, filenameToken)
		}
		return true, nil
	}

	// Reuse already-compiled sub-templates within the same root compilation so
	// diamond-shaped include graphs parse in linear time instead of O(2^N).
	if doc.template.compile != nil {
		if cached, ok := doc.template.compile.parsed[includedFilename]; ok {
			node.tpl = cached
			if err := closeTemplateFile(fd); err != nil {
				return false, updateErrorToken(&Error{
					Filename:  includedFilename,
					Sender:    "fromfile",
					OrigError: err,
				}, doc.template, filenameToken)
			}
			return true, nil
		}
	}

	if doc.template.loadDepth() >= maxLoadDepth {
		_ = closeTemplateFile(fd)
		return false, updateErrorToken(&Error{
			Template:  doc.template,
			Filename:  doc.template.name,
			Sender:    "parser",
			OrigError: fmt.Errorf("maximum template load depth reached (max is %d)", maxLoadDepth),
		}, doc.template, filenameToken)
	}

	// Parse the included template. openTemplateFile already handled missing
	// target files for if_exists, so errors here (such as nested missing
	// extends/include/import) must always be reported.
	errorFilename := set.errorFilename(doc.template, filenameToken.Val)
	includedTpl, err := set.parseTemplateFile(errorFilename, includedFilename, loader, fd, doc.template)
	if err != nil {
		return false, updateErrorToken(err, doc.template, filenameToken)
	}
	if doc.template.compile != nil && !includedTpl.boundToLoading {
		doc.template.compile.parsed[includedFilename] = includedTpl
	}
	node.tpl = includedTpl
	return true, nil
}

// isStaticIncludeFilename reports whether the next tokens form a standalone
// static string filename rather than a string-leading expression (e.g. "a"|add:b).
func isStaticIncludeFilename(arguments *Parser) bool {
	if arguments.PeekTypeN(0, TokenString) == nil {
		return false
	}
	next := arguments.PeekTypeN(1, TokenIdentifier)
	if arguments.Get(arguments.idx+1) == nil {
		return true
	}
	return next != nil && (next.Val == "if_exists" || next.Val == "with" || next.Val == "only")
}

// tagIncludeParser parses the {% include %} tag. It supports static or dynamic
// filenames, "if_exists" flag, "with" context pairs, and "only" isolation.
func tagIncludeParser(doc *Parser, start *Token, arguments *Parser) (INodeTag, error) {
	includeNode := &tagIncludeNode{
		base:      doc.template,
		withPairs: make(map[string]IEvaluator),
	}

	found := true
	if isStaticIncludeFilename(arguments) {
		filenameToken := arguments.MatchType(TokenString)
		if filenameToken.Val == "" {
			return nil, arguments.Error("Filename for 'include'-tag cannot be empty.", filenameToken)
		}
		// prepared, static template
		includeNode.ifExists = arguments.Match(TokenIdentifier, "if_exists") != nil // "if_exists" flag
		var err error
		found, err = includeNode.parseStatic(doc, filenameToken)
		if err != nil {
			return nil, err
		}
	} else {
		// Dynamic filename expression (lazy evaluation)
		filenameEvaluator, err := arguments.ParseExpression()
		if err != nil {
			return nil, updateErrorToken(err, doc.template, start)
		}
		includeNode.filenameEvaluator = filenameEvaluator
		includeNode.lazy = true
		includeNode.ifExists = arguments.Match(TokenIdentifier, "if_exists") != nil // "if_exists" flag
	}

	// Always validate with+only options (even when static if_exists target was missing).
	if arguments.Match(TokenIdentifier, "with") != nil {
		if arguments.Remaining() == 0 {
			return nil, arguments.Error("Expected at least one key=value pair after 'with'.", nil)
		}
		for arguments.Remaining() > 0 {
			if arguments.Peek(TokenIdentifier, "only") != nil && arguments.PeekN(1, TokenSymbol, "=") == nil {
				arguments.Consume()
				if len(includeNode.withPairs) == 0 {
					return nil, arguments.Error("Expected at least one key=value pair after 'with'.", nil)
				}
				includeNode.only = true
				break
			}
			keyToken := arguments.MatchType(TokenIdentifier)
			if keyToken == nil {
				return nil, arguments.Error("Expected an identifier", nil)
			}
			if arguments.Match(TokenSymbol, "=") == nil {
				return nil, arguments.Error("Expected '='.", nil)
			}
			valueExpr, err := arguments.ParseExpression()
			if err != nil {
				return nil, updateErrorToken(err, doc.template, keyToken)
			}

			includeNode.withPairs[keyToken.Val] = valueExpr
		}
	}

	// Support "only" without "with" (Django allows {% include "file" only %})
	if !includeNode.only && arguments.Match(TokenIdentifier, "only") != nil {
		includeNode.only = true
	}

	if arguments.Remaining() > 0 {
		return nil, arguments.Error("Malformed 'include'-tag arguments.", nil)
	}

	if !found {
		return &tagIncludeEmptyNode{}, nil
	}

	return includeNode, nil
}

func init() {
	mustRegisterTag("include", tagIncludeParser)
}
