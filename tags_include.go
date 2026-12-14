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

// Execute renders the included template with the appropriate context.
// For lazy includes, the filename is evaluated at runtime; otherwise
// the pre-parsed template is executed directly.
func (node *tagIncludeNode) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	ok := ctx.enterNested()
	defer ctx.leaveNested()
	if !ok {
		return ctx.Error(fmt.Sprintf("maximum include depth reached (max is %v)", maxRenderDepth), nil)
	}

	// Building the context for the template
	capHint := len(node.withPairs)
	if !node.only {
		capHint += len(ctx.Public) + len(ctx.Private)
	}
	includeCtx := make(Context, capHint)

	// Fill the context with all data from the parent
	if !node.only {
		includeCtx.Update(ctx.Public)
		includeCtx.Update(ctx.Private)
	}

	// Put all custom with-pairs into the context
	for key, value := range node.withPairs {
		val, err := value.Evaluate(ctx)
		if err != nil {
			return err
		}
		includeCtx[key] = val
	}

	// Execute the template
	if node.lazy {
		// Evaluate the filename
		filename, err := node.filenameEvaluator.Evaluate(ctx)
		if err != nil {
			return err
		}

		if filename.String() == "" {
			return ctx.Error("Filename for 'include'-tag evaluated to an empty string.", nil)
		}

		// Resolve like a static include: relative to the template containing the
		// tag, not to the template being rendered (e.g. a base template rendering
		// a block of node.base, or a template calling a macro imported from it).
		includedTpl, err2 := ctx.template.set.fromFileRelative(node.base, filename.String())
		if err2 != nil {
			// if this is ReadFile error, and "if_exists" flag is enabled
			if e, ok := err2.(*Error); ok && node.ifExists && e.Sender == "fromfile" {
				return nil
			}
			return err2
		}
		err2 = includedTpl.executeNested(ctx, includeCtx, writer)
		if err2 != nil {
			return err2
		}
		return nil
	}
	// Template is already parsed with static filename
	err := node.tpl.executeNested(ctx, includeCtx, writer)
	if err != nil {
		return err
	}
	return nil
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
	includedFilename, fd, err := set.openTemplateFile(doc.template, filenameToken.Val)
	if err != nil {
		if node.ifExists {
			return false, nil
		}
		return false, updateErrorToken(err, doc.template, filenameToken)
	}
	node.filename = includedFilename

	// Check if this template is currently being parsed (recursive include)
	// If so, we must use lazy evaluation to avoid infinite recursion at parse time
	if doc.template.isLoading(includedFilename) {
		node.lazy = true
		// Create a simple evaluator that returns the static filename
		node.filenameEvaluator = newStringResolver(filenameToken, filenameToken.Val)
		if err := closeTemplateFile(fd); err != nil {
			return false, updateErrorToken(&Error{
				Filename:  includedFilename,
				Sender:    "fromfile",
				OrigError: err,
			}, doc.template, filenameToken)
		}
		return true, nil
	}

	// Parse the included template
	errorFilename := set.errorFilename(doc.template, filenameToken.Val)
	includedTpl, err := set.parseTemplateFile(errorFilename, includedFilename, fd, doc.template)
	if err != nil {
		// if this is ReadFile error, and "if_exists" token presents we should create and empty node
		if e, ok := err.(*Error); ok && e.Sender == "fromfile" && node.ifExists {
			return false, nil
		}
		return false, updateErrorToken(err, doc.template, filenameToken)
	}
	node.tpl = includedTpl
	return true, nil
}

// tagIncludeParser parses the {% include %} tag. It supports static or dynamic
// filenames, "if_exists" flag, "with" context pairs, and "only" isolation.
func tagIncludeParser(doc *Parser, start *Token, arguments *Parser) (INodeTag, error) {
	includeNode := &tagIncludeNode{
		base:      doc.template,
		withPairs: make(map[string]IEvaluator),
	}

	if filenameToken := arguments.MatchType(TokenString); filenameToken != nil {
		// prepared, static template
		includeNode.ifExists = arguments.Match(TokenIdentifier, "if_exists") != nil // "if_exists" flag
		found, err := includeNode.parseStatic(doc, filenameToken)
		if err != nil {
			return nil, err
		}
		if !found {
			return &tagIncludeEmptyNode{}, nil
		}
	} else {
		// No String, then the user wants to use lazy-evaluation (slower, but possible)
		filenameEvaluator, err := arguments.ParseExpression()
		if err != nil {
			return nil, updateErrorToken(err, doc.template, start)
		}
		includeNode.filenameEvaluator = filenameEvaluator
		includeNode.lazy = true
		includeNode.ifExists = arguments.Match(TokenIdentifier, "if_exists") != nil // "if_exists" flag
	}

	// After having parsed the filename we're gonna parse the with+only options
	if arguments.Match(TokenIdentifier, "with") != nil {
		for arguments.Remaining() > 0 {
			// We have at least one key=expr pair (because of starting "with")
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

			// Only?
			if arguments.Match(TokenIdentifier, "only") != nil {
				includeNode.only = true
				break // stop parsing arguments because it's the last option
			}
		}
	}

	// Support "only" without "with" (Django allows {% include "file" only %})
	if arguments.Match(TokenIdentifier, "only") != nil {
		includeNode.only = true
	}

	if arguments.Remaining() > 0 {
		return nil, arguments.Error("Malformed 'include'-tag arguments.", nil)
	}

	return includeNode, nil
}

func init() {
	mustRegisterTag("include", tagIncludeParser)
}
