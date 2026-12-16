package pongo2

import (
	"math"
	"math/bits"
)

// tagForNode represents the {% for %} tag.
//
// The for tag loops over each item in a sequence (slice, array, map, or string).
// It provides loop variables through the special "forloop" object.
//
// Basic usage:
//
//	{% for item in items %}
//	    {{ item }}
//	{% endfor %}
//
// Iterating over maps with key and value:
//
//	{% for key, value in myMap %}
//	    {{ key }}: {{ value }}
//	{% endfor %}
//
// Using the empty clause (displayed when the sequence is empty):
//
//	{% for item in items %}
//	    {{ item }}
//	{% empty %}
//	    No items found.
//	{% endfor %}
//
// Using "reversed" to iterate in reverse order:
//
//	{% for item in items reversed %}
//	    {{ item }}
//	{% endfor %}
//
// Using "sorted" to iterate over maps in sorted key order:
//
//	{% for key, value in myMap sorted %}
//	    {{ key }}: {{ value }}
//	{% endfor %}
//
// Loop variables available via forloop:
//   - forloop.Counter: Current iteration (1-indexed)
//   - forloop.Counter0: Current iteration (0-indexed)
//   - forloop.Revcounter: Iterations remaining (1-indexed)
//   - forloop.Revcounter0: Iterations remaining (0-indexed)
//   - forloop.First: True if this is the first iteration
//   - forloop.Last: True if this is the last iteration
//   - forloop.Parentloop: Access parent loop in nested loops
//
// Example with loop variables:
//
//	{% for item in items %}
//	    {% if forloop.First %}<ul>{% endif %}
//	    <li>{{ forloop.Counter }}. {{ item }}</li>
//	    {% if forloop.Last %}</ul>{% endif %}
//	{% endfor %}
type tagForNode struct {
	key             string
	value           string // only for maps: for key, value in map
	objectEvaluator IEvaluator
	reversed        bool
	sorted          bool

	bodyWrapper  *NodeWrapper
	emptyWrapper *NodeWrapper
}

// tagForLoopInformation provides loop metadata accessible via "forloop" variable.
type tagForLoopInformation struct {
	Counter     int
	Counter0    int
	Revcounter  int
	Revcounter0 int
	First       bool
	Last        bool
	Parentloop  *tagForLoopInformation
	ended       bool
	ifchanged   map[*tagIfchangedNode]*ifchangedState
}

// currentForLoop returns the active enclosing forloop, checking Private before
// Public so loops inside {% include %} still see the caller's loop.
func currentForLoop(ctx *ExecutionContext) *tagForLoopInformation {
	val, ok := ctx.Private["forloop"]
	if !ok {
		val = ctx.Public["forloop"]
	}
	fl, _ := val.(*tagForLoopInformation)
	return fl
}

// Execute iterates over the object and renders the body for each item.
// If the object is empty, it renders the empty wrapper (if present).
func (node *tagForNode) Execute(ctx *ExecutionContext, writer TemplateWriter) (forError error) {
	// Evaluate iterable in the enclosing scope so outer forloop remains visible.
	obj, err := evalValue(node.objectEvaluator, ctx)
	if err != nil {
		return err
	}

	// Backup forloop (as parentloop in private context), key-name and value-name
	forCtx, err := acquireChildExecutionContext(ctx)
	if err != nil {
		return err
	}
	defer releaseChildExecutionContext(forCtx)

	// Allocate loop metadata independently of the pooled child context so a
	// retained reference (e.g. via custom tags or {% cycle %}) cannot alias
	// another render after releaseChildExecutionContext.
	loopInfo := &tagForLoopInformation{
		First:      true,
		Parentloop: currentForLoop(ctx),
	}
	defer func() {
		loopInfo.ended = true
		loopInfo.ifchanged = nil
	}()

	// Bound upfront O(N log N) sorting before IterateOrder allocates and sorts.
	if node.sorted && forCtx.render.limits.MaxSteps > 0 {
		if n := obj.Len(); n > 1 {
			logN := max(1, bits.Len(uint(n))-1)
			if n > math.MaxInt/logN {
				return forCtx.stepLimitError()
			}
			if err := forCtx.countSteps(n * logN); err != nil {
				return err
			}
		}
	}

	obj.IterateOrder(func(idx, count int, key, value *Value) bool {
		// There's something to iterate over (correct type and at least 1 item)
		if err := forCtx.countSteps(1); err != nil {
			forError = err
			return false
		}
		if idx == 0 {
			forCtx.Private["forloop"] = loopInfo
		}

		// Update loop infos and private context
		forCtx.Private[node.key] = key
		if node.value != "" {
			forCtx.Private[node.value] = value
		}
		loopInfo.Counter = idx + 1
		loopInfo.Counter0 = idx
		if idx == 1 {
			loopInfo.First = false
		}
		if idx+1 == count {
			loopInfo.Last = true
		}
		loopInfo.Revcounter = count - idx
		loopInfo.Revcounter0 = count - (idx + 1)

		// Render elements with updated context
		err := node.bodyWrapper.Execute(forCtx, writer)
		if err != nil {
			forError = err
			return false
		}
		return true
	}, func() {
		// Nothing to iterate over (maybe wrong type or no items)
		if node.emptyWrapper != nil {
			err := node.emptyWrapper.Execute(forCtx, writer)
			if err != nil {
				forError = err
			}
		}
	}, node.reversed, node.sorted)

	return forError
}

// tagForParser parses the {% for %} tag. It supports key/value iteration,
// "in" keyword, and optional "reversed" and "sorted" modifiers.
func tagForParser(doc *Parser, start *Token, arguments *Parser) (INodeTag, error) {
	forNode := &tagForNode{}

	// Arguments parsing
	var valueToken *Token
	keyToken := arguments.MatchType(TokenIdentifier)
	if keyToken == nil {
		return nil, arguments.Error("Expected an key identifier as first argument for 'for'-tag", nil)
	}

	if arguments.Match(TokenSymbol, ",") != nil {
		// Value name is provided
		valueToken = arguments.MatchType(TokenIdentifier)
		if valueToken == nil {
			return nil, arguments.Error("Value name must be an identifier.", nil)
		}
	}

	if arguments.Match(TokenKeyword, "in") == nil {
		return nil, arguments.Error("Expected keyword 'in'.", nil)
	}

	objectEvaluator, err := arguments.ParseExpression()
	if err != nil {
		return nil, err
	}
	forNode.objectEvaluator = objectEvaluator
	forNode.key = keyToken.Val
	if valueToken != nil {
		forNode.value = valueToken.Val
	}

	for {
		if !forNode.reversed && arguments.MatchOne(TokenIdentifier, "reversed") != nil {
			forNode.reversed = true
			continue
		}
		if !forNode.sorted && arguments.MatchOne(TokenIdentifier, "sorted") != nil {
			forNode.sorted = true
			continue
		}
		break
	}

	if arguments.Remaining() > 0 {
		return nil, arguments.Error("Malformed for-loop arguments.", nil)
	}

	// Body wrapping
	wrapper, endargs, err := doc.WrapUntilTag("empty", "endfor")
	if err != nil {
		return nil, err
	}
	forNode.bodyWrapper = wrapper

	if endargs.Count() > 0 {
		return nil, endargs.Error("Arguments not allowed here.", nil)
	}

	if wrapper.Endtag == "empty" {
		// if there's an else in the if-statement, we need the else-Block as well
		wrapper, endargs, err = doc.WrapUntilTag("endfor")
		if err != nil {
			return nil, err
		}
		forNode.emptyWrapper = wrapper

		if endargs.Count() > 0 {
			return nil, endargs.Error("Arguments not allowed here.", nil)
		}
	}

	return forNode, nil
}

func init() {
	mustRegisterTag("for", tagForParser)
}
