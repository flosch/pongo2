package pongo2

// tagCycleValue holds the current value and state of a cycle.
type tagCycleValue struct {
	node     *tagCycleNode
	value    *Value
	inString bool // guards String() against self-referencing values
}

// tagCycleNode represents the {% cycle %} tag.
//
// Verified against Django 4.2 with script (autoescape behavior).
//
// The cycle tag cycles through a list of values each time it is encountered.
// It's commonly used within loops to alternate between values (e.g., alternating
// row colors in a table).
//
// Basic usage (cycles through values on each iteration):
//
//	{% for item in items %}
//	    <tr class="{% cycle 'odd' 'even' %}">
//	        <td>{{ item }}</td>
//	    </tr>
//	{% endfor %}
//
// Output (for 4 items):
//
//	<tr class="odd"><td>...</td></tr>
//	<tr class="even"><td>...</td></tr>
//	<tr class="odd"><td>...</td></tr>
//	<tr class="even"><td>...</td></tr>
//
// Using "as" to store the cycle value in a variable:
//
//	{% cycle 'red' 'green' 'blue' as color %}
//	<p style="color: {{ color }}">Text</p>
//	{% cycle color %}  {# Advances to next value #}
//	<p style="color: {{ color }}">More text</p>
//
// Using "silent" to not output the value (only store it):
//
//	{% cycle 'a' 'b' 'c' as letter silent %}
//	Current letter: {{ letter }}
type tagCycleNode struct {
	position *Token
	args     []IEvaluator
	asName   string
	silent   bool
}

// String returns the string representation of the current cycle value, or an
// empty string if that value (indirectly) refers back to this cycle value.
func (cv *tagCycleValue) String() string {
	if cv.inString {
		return ""
	}
	cv.inString = true
	defer func() { cv.inString = false }()
	return cv.value.String()
}

// cycleIdx returns the current cycle index for this node from the shared render
// state and advances it, so advancing a named cycle across {% include %} shares
// the same counter.
func (node *tagCycleNode) cycleIdx(ctx *ExecutionContext) int {
	if ctx.render.cycleState == nil {
		ctx.render.cycleState = make(map[*tagCycleNode]int)
	}
	idx := ctx.render.cycleState[node]
	ctx.render.cycleState[node] = idx + 1
	return idx
}

// Execute outputs the next value in the cycle sequence. If the cycle was
// stored with "as", it updates the stored value and optionally outputs it
// (unless "silent" was specified).
func (node *tagCycleNode) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	// {% cycle cycleitem %} — advance the referenced cycle node only when called
	// with a single argument and neither "as" nor "silent".
	if len(node.args) == 1 && node.asName == "" && !node.silent {
		val, err := node.args[0].Evaluate(ctx)
		if err != nil {
			return err
		}
		if t := cycleValueOf(val); t != nil {
			refIdx := t.node.cycleIdx(ctx)
			item := t.node.args[refIdx%len(t.node.args)]

			nextVal, err := item.Evaluate(ctx)
			if err != nil {
				return err
			}

			// Unwrap a *tagCycleValue (e.g. {% cycle x 'b' as x %} advanced by
			// {% cycle x %}) so t.value does not chain back to itself.
			t.value = unwrapCycleValue(nextVal)

			if !t.node.silent {
				return writeCycleValue(ctx, writer, t.value)
			}
			return nil
		}
		return writeCycleValue(ctx, writer, val)
	}

	idx := node.cycleIdx(ctx)
	item := node.args[idx%len(node.args)]

	val, err := item.Evaluate(ctx)
	if err != nil {
		return err
	}

	// Regular call: unwrap a *tagCycleValue (e.g. {% cycle x 'b' as x %})
	// so the cycle value does not chain back to itself.
	val = unwrapCycleValue(val)

	cycleValue := &tagCycleValue{
		node:  node,
		value: val,
	}

	if node.asName != "" {
		ctx.Private[node.asName] = cycleValue
	}
	if !node.silent {
		return writeCycleValue(ctx, writer, cycleValue.value)
	}

	return nil
}

// cycleValueOf returns the cycle val refers to, or nil for any other value.
func cycleValueOf(val *Value) *tagCycleValue {
	if val == nil || !val.val.IsValid() || val.val.Type() != typeOfTagCycleValuePtr {
		return nil
	}
	return val.val.Interface().(*tagCycleValue)
}

// unwrapCycleValue unwraps nested *tagCycleValue references (e.g.
// {% cycle x 'b' as x %}) so stored cycle values do not chain back to
// themselves, while preserving explicit safe markings.
func unwrapCycleValue(val *Value) *Value {
	if val == nil {
		return nil
	}
	safe := val.safe
	for range maxDerefDepth {
		cv := cycleValueOf(val)
		if cv == nil || cv.value == nil {
			break
		}
		val = cv.value
		safe = safe || val.safe
	}
	if safe && !val.safe {
		return AsSafeValue(val)
	}
	return val
}

// writeCycleValue writes val, HTML-escaping it under autoescape unless it is
// marked safe (like Django's render_value_in_context).
func writeCycleValue(ctx *ExecutionContext, writer TemplateWriter, val *Value) error {
	if val == nil {
		return nil
	}
	return writeValue(ctx, writer, *val)
}

// tagCycleParser parses the {% cycle %} tag. It accepts multiple values
// to cycle through, with optional "as name" to store the cycle and "silent"
// to suppress output.
// HINT: We're not supporting the old comma-separated list of expressions argument-style
func tagCycleParser(doc *Parser, start *Token, arguments *Parser) (INodeTag, error) {
	cycleNode := &tagCycleNode{
		position: start,
	}

	for arguments.Remaining() > 0 {
		node, err := arguments.ParseExpression()
		if err != nil {
			return nil, err
		}
		cycleNode.args = append(cycleNode.args, node)

		if arguments.MatchOne(TokenKeyword, "as") != nil {
			// as

			nameToken := arguments.MatchType(TokenIdentifier)
			if nameToken == nil {
				return nil, arguments.Error("Name (identifier) expected after 'as'.", nil)
			}
			cycleNode.asName = nameToken.Val

			if arguments.MatchOne(TokenIdentifier, "silent") != nil {
				cycleNode.silent = true
			}

			// Now we're finished
			break
		}
	}

	if arguments.Remaining() > 0 {
		return nil, arguments.Error("Malformed cycle-tag.", nil)
	}

	if len(cycleNode.args) == 0 {
		return nil, arguments.Error("'cycle' tag requires at least one argument.", nil)
	}

	return cycleNode, nil
}

func init() {
	mustRegisterTag("cycle", tagCycleParser)
}
