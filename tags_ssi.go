package pongo2

import (
	"fmt"
)

// tagSSINode represents the {% ssi %} tag.
//
// DEPRECATED: This tag was removed from Django in version 1.10.
// Use {% include %} instead, which provides better functionality and security.
//
// See: https://code.djangoproject.com/ticket/24022
//
// The ssi (Server Side Include) tag includes the contents of another file
// into the template. It can include files as plain text or as parsed templates.
//
// Including a file as plain text (content is not parsed):
//
//	{% ssi "static/robots.txt" %}
//
// Output: Contents of robots.txt displayed as-is
//
// Including a file as a parsed template:
//
//	{% ssi "includes/header.html" parsed %}
//
// With "parsed", the file is treated as a template and has access to
// the current context variables.
//
// Deprecated: Use {% include %} instead.
type tagSSINode struct {
	position *Token
	filename string
	content  string
	template *Template
}

// Execute outputs the file content. If "parsed" was specified, the content
// is executed as a template with the current context; otherwise it's output as-is.
func (node *tagSSINode) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	if node.template != nil {
		ok := ctx.enterNested()
		defer ctx.leaveNested()
		if !ok {
			return ctx.Error(fmt.Sprintf("maximum ssi nesting depth reached (max is %v)", maxRenderDepth), node.position)
		}

		// Execute the template within the current context, skipping parent
		// macros whose names match exported macros of the included template.
		includeCtx, err := ctx.copyVariablesFor(node.template)
		if err != nil {
			return err
		}

		err = node.template.executeInRenderWithAutoescape(includeCtx, writer, ctx.render, ctx.Autoescape)
		if err != nil {
			return err
		}
	} else {
		// Just print out the content
		_, err := writer.WriteString(node.content)
		return err
	}
	return nil
}

// tagSSIParser parses the {% ssi %} tag. It requires a filename string and
// optionally accepts "parsed" to treat the file as a template.
func tagSSIParser(doc *Parser, start *Token, arguments *Parser) (INodeTag, error) {
	fileToken := arguments.MatchType(TokenString)
	if fileToken == nil {
		return nil, arguments.Error("First argument must be a string.", nil)
	}

	parsed := arguments.Match(TokenIdentifier, "parsed") != nil
	if arguments.Remaining() > 0 {
		return nil, arguments.Error("Malformed SSI-tag argument.", nil)
	}

	SSINode := &tagSSINode{
		position: start,
		filename: fileToken.Val,
	}

	if parsed {
		temporaryTpl, err := doc.template.set.fromFileLoadedBy(doc.template, fileToken.Val, true)
		if err != nil {
			return nil, updateErrorToken(err, doc.template, fileToken)
		}
		SSINode.template = temporaryTpl
		return SSINode, nil
	}

	// plaintext - check deduplication cache before calling loader.Get so
	// repeated plaintext {% ssi %} tags do not re-open the same file.
	cs := doc.template.compile
	cacheKey := doc.template.set.cacheKeyForBase(doc.template, fileToken.Val)
	if cs != nil {
		if cached, ok := cs.ssiContent[cacheKey]; ok {
			SSINode.content = cached
			return SSINode, nil
		}
	}

	resolvedName, _, fd, err := doc.template.set.resolveTemplate(doc.template, fileToken.Val)
	if err != nil {
		return nil, updateErrorToken(&Error{
			Sender:    "tag:ssi",
			OrigError: err,
		}, doc.template, fileToken)
	}
	if doc.template.isLoading(resolvedName) {
		_ = closeTemplateFile(fd)
		return nil, updateErrorToken(&Error{
			Sender:    "tag:ssi",
			OrigError: fmt.Errorf("template cycle detected: '%s' is already being parsed", resolvedName),
		}, doc.template, fileToken)
	}
	// limit is the limit that maxBytes, the most bytes left to read, results from.
	limit, maxBytes := doc.template.set.getLimits().MaxOutputBytes, -1
	if limit > 0 {
		maxBytes = limit
		if cs != nil {
			maxBytes = max(0, limit-cs.ssiBytes)
		}
	}
	render := doc.template.loadingRender()
	if render != nil {
		budget, err := render.parseBudget()
		if err != nil {
			_ = closeTemplateFile(fd) // the exceeded limit is the error to report
			return nil, updateErrorToken(err, doc.template, fileToken)
		}
		if budget > 0 && (maxBytes < 0 || budget < maxBytes) {
			limit, maxBytes = budget, budget
		}
	}
	buf, err := readTemplateFile(fd, maxBytes)
	if err == nil && maxBytes >= 0 && len(buf) > maxBytes {
		err = fmt.Errorf("render limit exceeded: more than %d bytes of output", limit)
	}
	if err != nil {
		return nil, updateErrorToken(&Error{
			Sender:    "tag:ssi",
			OrigError: err,
		}, doc.template, fileToken)
	}
	if render != nil {
		render.render.lazyParsedBytes += len(buf)
	}
	content := string(buf)
	if cs != nil {
		if cs.ssiContent == nil {
			cs.ssiContent = make(map[string]string)
		}
		cs.ssiContent[cacheKey] = content
		cs.ssiBytes += len(buf)
	}
	SSINode.content = content
	return SSINode, nil
}

func init() {
	mustRegisterTag("ssi", tagSSIParser)
}
