package pongo2

import (
	"bytes"
	"fmt"
)

// nodeFilterCall represents a single filter call with its name and optional parameter.
type nodeFilterCall struct {
	name      string
	paramExpr IEvaluator
}

// bodySafeFilters are builtin filters that Django does not declare is_safe but
// that the filter tag lets keep the safe marking of its rendered body, which
// Django's filter tag never escapes, because they only change its letter case.
var bodySafeFilters = map[string]bool{
	"upper": true,
}

// tagFilterNode represents the {% filter %} tag.
//
// The filter tag applies one or more filters to a block of template content.
// This is useful when you want to apply a filter to a large block of text
// rather than a single variable.
//
// Usage with a single filter:
//
//	{% filter upper %}
//	    This text will be converted to uppercase.
//	{% endfilter %}
//
// Output: "THIS TEXT WILL BE CONVERTED TO UPPERCASE."
//
// Usage with filter parameters:
//
//	{% filter truncatewords:3 %}
//	    This is a longer text that will be truncated.
//	{% endfilter %}
//
// Output: "This is a ..."
//
// Chaining multiple filters:
//
//	{% filter lower|capfirst %}
//	    THIS TEXT WILL BE LOWERCASED THEN CAPITALIZED.
//	{% endfilter %}
//
// Output: "This text will be lowercased then capitalized."
//
// Combining escape and linebreaksbr:
//
//	{% filter escape|linebreaksbr %}
//	Line 1
//	Line 2
//	{% endfilter %}
//
// Output: "Line 1<br />Line 2"
type tagFilterNode struct {
	position    *Token
	bodyWrapper *NodeWrapper
	filterChain []*nodeFilterCall
}

// Execute renders the block content, then applies the filter chain to the
// result. Each filter transforms the output of the previous one.
func (node *tagFilterNode) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	if err := ctx.countSteps(len(node.filterChain)); err != nil {
		return err
	}
	temp := bytes.NewBuffer(make([]byte, 0, 1024)) // 1 KiB size

	err := node.bodyWrapper.Execute(ctx, temp)
	if err != nil {
		return err
	}

	// The body is rendered template output (already escaped when autoescaping is
	// enabled), so it is marked safe only when ctx.Autoescape is active.
	value := AsValue(temp.String())
	if ctx.Autoescape {
		value = AsSafeValue(temp.String())
	}

	for _, call := range node.filterChain {
		var param *Value
		if call.paramExpr != nil {
			param, err = call.paramExpr.Evaluate(ctx)
			if err != nil {
				return err
			}
		} else {
			param = valueNil
		}
		in := value
		clearSafe := false
		if !ctx.Autoescape && autoescapingFilters[call.name] && !ctx.template.set.isFilterReplaced(call.name) && !in.safe {
			clearSafe = !in.isMarkedSafe()
			in = &Value{val: in.val, safe: true}
		}
		var fn FilterFunction = func(in, param *Value) (*Value, error) {
			unescaped := unescapedFilters[call.name]
			if unescaped != nil && !ctx.Autoescape && !ctx.template.set.isFilterReplaced(call.name) {
				return unescaped(in, param)
			}
			return ctx.template.set.ApplyFilter(call.name, in, param)
		}
		if bodySafeFilters[call.name] && !ctx.template.set.isFilterReplaced(call.name) {
			fn = preserveSafety(fn)
		}
		value, err = ctx.applyFilter(call.name, fn, in, param, node.position)
		if err != nil {
			return ctx.wrapError(err, node.position)
		}
		if value == nil {
			value = valueNil
		} else if clearSafe && value.safe {
			value = &Value{val: value.val, safe: false}
		}
	}

	return writeValue(ctx, writer, *value)
}

// tagFilterParser parses the {% filter %} tag. It requires at least one filter
// name and supports filter chaining with | and parameters with :.
func tagFilterParser(doc *Parser, start *Token, arguments *Parser) (INodeTag, error) {
	filterNode := &tagFilterNode{
		position: start,
	}

	wrapper, endargs, err := doc.WrapUntilTag("endfilter")
	if err != nil {
		return nil, err
	}
	if endargs.Count() > 0 {
		return nil, endargs.Error("Arguments not allowed here.", nil)
	}
	filterNode.bodyWrapper = wrapper

	// Django requires at least one filter
	if arguments.Count() == 0 {
		return nil, arguments.Error("Tag 'filter' requires at least one filter.", nil)
	}

	for arguments.Remaining() > 0 {
		filterCall := &nodeFilterCall{}

		nameToken := arguments.MatchType(TokenIdentifier)
		if nameToken == nil {
			return nil, arguments.Error("Expected a filter name (identifier).", nil)
		}
		filterCall.name = nameToken.Val

		// Check sandbox filter restriction
		if doc.template.set.isFilterBanned(nameToken.Val) {
			return nil, arguments.Error(fmt.Sprintf("Usage of filter '%s' is not allowed (sandbox restriction active).", nameToken.Val), nameToken)
		}
		if !doc.template.set.FilterExists(nameToken.Val) {
			return nil, arguments.Error(fmt.Sprintf("Filter '%s' does not exist.", nameToken.Val), nameToken)
		}

		if arguments.MatchOne(TokenSymbol, ":") != nil {
			// Filter parameter
			// NOTICE: we can't use ParseExpression() here, because it would parse the next filter "|..." as well in the argument list
			expr, err := arguments.parseVariableOrLiteral()
			if err != nil {
				return nil, err
			}
			filterCall.paramExpr = expr
		}

		filterNode.filterChain = append(filterNode.filterChain, filterCall)

		if pipe := arguments.MatchOne(TokenSymbol, "|"); pipe != nil {
			if arguments.Remaining() == 0 {
				return nil, arguments.Error("Expected a filter name (identifier).", pipe)
			}
			continue
		}
		break
	}

	if arguments.Remaining() > 0 {
		return nil, arguments.Error("Malformed filter-tag arguments.", nil)
	}

	return filterNode, nil
}

func init() {
	mustRegisterTag("filter", tagFilterParser)
}
