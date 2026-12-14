package pongo2

import (
	"math"
	"strconv"
)

// tagWidthratioNode represents the {% widthratio %} tag.
//
// The widthratio tag calculates a ratio and multiplies it by a constant,
// useful for creating bar charts, progress indicators, and other proportional
// visualizations.
//
// Syntax: {% widthratio current_value max_value max_width %}
//
// The formula is: round(current_value / max_value * max_width)
// using banker's rounding (round half to even), matching Python's round().
//
// Basic usage (progress bar):
//
//	<div class="progress-bar" style="width: {% widthratio task.completed task.total 100 %}%">
//	</div>
//
// If task.completed=75 and task.total=100, output: "width: 75%"
//
// Creating a bar chart:
//
//	{% for item in items %}
//	    <div style="width: {% widthratio item.value max_value 200 %}px">
//	        {{ item.name }}
//	    </div>
//	{% endfor %}
//
// Storing result in a variable using "as":
//
//	{% widthratio current max 100 as percentage %}
//	<p>Progress: {{ percentage }}%</p>
//
// Example calculations:
//
//	{% widthratio 50 100 200 %}   {# Output: 100 (50/100 * 200) #}
//	{% widthratio 75 100 400 %}   {# Output: 300 (75/100 * 400) #}
//	{% widthratio 1 3 100 %}      {# Output: 33 (1/3 * 100, rounded) #}
type tagWidthratioNode struct {
	position     *Token
	current, max IEvaluator
	width        IEvaluator
	ctxName      string
}

// Execute calculates the ratio (current/max*width), rounds using banker's
// rounding, and either outputs the result or stores it in the context if "as" was specified.
func (node *tagWidthratioNode) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	current, err := node.current.Evaluate(ctx)
	if err != nil {
		return err
	}

	maxValue, err := node.max.Evaluate(ctx)
	if err != nil {
		return err
	}

	width, err := node.width.Evaluate(ctx)
	if err != nil {
		return err
	}

	var value int
	maxFloat := maxValue.Float()
	if maxFloat == 0 || math.IsNaN(maxFloat) || math.IsInf(maxFloat, 0) {
		value = 0
	} else {
		// Use banker's rounding (round half to even) to match Python's round().
		// Guard against NaN/Inf/overflow so results are deterministic across architectures.
		value = floatToInt(math.RoundToEven(current.Float() / maxFloat * width.Float()))
	}

	if node.ctxName == "" {
		if _, err := writer.WriteString(strconv.Itoa(value)); err != nil {
			return err
		}
	} else {
		ctx.Private[node.ctxName] = value
	}

	return nil
}

// tagWidthratioParser parses the {% widthratio %} tag. It requires three
// expressions (current, max, width) and optionally "as name" to store the result.
func tagWidthratioParser(doc *Parser, start *Token, arguments *Parser) (INodeTag, error) {
	widthratioNode := &tagWidthratioNode{
		position: start,
	}

	current, err := arguments.ParseExpression()
	if err != nil {
		return nil, err
	}
	widthratioNode.current = current

	maxValue, err := arguments.ParseExpression()
	if err != nil {
		return nil, err
	}
	widthratioNode.max = maxValue

	width, err := arguments.ParseExpression()
	if err != nil {
		return nil, err
	}
	widthratioNode.width = width

	if arguments.MatchOne(TokenKeyword, "as") != nil {
		// Name follows
		nameToken := arguments.MatchType(TokenIdentifier)
		if nameToken == nil {
			return nil, arguments.Error("Expected name (identifier).", nil)
		}
		widthratioNode.ctxName = nameToken.Val
	}

	if arguments.Remaining() > 0 {
		return nil, arguments.Error("Malformed widthratio-tag arguments.", nil)
	}

	return widthratioNode, nil
}

func init() {
	mustRegisterTag("widthratio", tagWidthratioParser)
}
