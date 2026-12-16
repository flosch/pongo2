package pongo2

import (
	"fmt"
	"io"
	"math"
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
		includeCtx := make(Context, len(ctx.Public)+len(ctx.Private))
		includeCtx.Update(ctx.Public)
		for k, v := range ctx.Private {
			if k == "block" || k == "pongo2" {
				continue
			}
			if _, isMacro := v.(macroFunc); isMacro && hasExportedMacro(node.template, k) {
				continue
			}
			includeCtx[k] = v
		}

		err := node.template.executeInRenderWithAutoescape(includeCtx, writer, ctx.render, ctx.Autoescape)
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
	reader := fd
	maxBytes := doc.template.set.getLimits().MaxOutputBytes
	rem := maxBytes
	if maxBytes > 0 && cs != nil {
		rem = maxBytes - cs.ssiBytes
		if rem < 0 {
			rem = 0
		}
	}
	if maxBytes > 0 {
		limit := int64(rem)
		if limit < math.MaxInt64 {
			limit++
		}
		reader = io.LimitReader(fd, limit)
	}
	buf, err := io.ReadAll(reader)
	if closeErr := closeTemplateFile(fd); closeErr != nil && err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, updateErrorToken(&Error{
			Sender:    "tag:ssi",
			OrigError: err,
		}, doc.template, fileToken)
	}
	if maxBytes > 0 && len(buf) > rem {
		return nil, updateErrorToken(&Error{
			Sender:    "tag:ssi",
			OrigError: fmt.Errorf("render limit exceeded: more than %d bytes of output", maxBytes),
		}, doc.template, fileToken)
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
