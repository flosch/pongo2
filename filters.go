package pongo2

import (
	"fmt"
	"maps"
	"reflect"
)

// FilterFunction is the type filter functions must fulfil
type FilterFunction func(in *Value, param *Value) (out *Value, err error)

type (
	valFilterFunction func(in Value, param Value) (Value, error)
	strFilterFunction func(in Value, param Value) (out string, safe bool, err error)
)

var (
	builtinFilters    = make(map[string]FilterFunction)
	builtinValFilters = make(map[string]valFilterFunction)
	builtinStrFilters = make(map[string]strFilterFunction)
)

// copyFilters creates a shallow copy of a filter map.
func copyFilters(src map[string]FilterFunction) map[string]FilterFunction {
	dst := make(map[string]FilterFunction, len(src))
	maps.Copy(dst, src)
	return dst
}

// BuiltinFilterExists returns true if the given filter is a built-in filter.
// Use TemplateSet.FilterExists to check filters in a specific template set.
func BuiltinFilterExists(name string) bool {
	_, existing := builtinFilters[name]
	return existing
}

// BuiltinTagExists returns true if the given tag is registered in builtinTags.
// Use TemplateSet.TagExists to check tags in a specific template set.
func BuiltinTagExists(name string) bool {
	_, existing := builtinTags[name]
	return existing
}

// registerFilterBuiltin registers a new filter to the global filter map.
// This is used during package initialization to register builtin filters.
func registerFilterBuiltin(name string, fn FilterFunction) error {
	if BuiltinFilterExists(name) {
		return fmt.Errorf("filter with name '%s' is already registered", name)
	}
	builtinFilters[name] = fn
	return nil
}

// MustApplyFilter behaves like ApplyFilter, but panics on an error.
// This function uses builtinFilters. Use TemplateSet.MustApplyFilter for set-specific filters.
func MustApplyFilter(name string, value *Value, param *Value) *Value {
	val, err := ApplyFilter(name, value, param)
	if err != nil {
		panic(err)
	}
	return val
}

// ApplyFilter applies a built-infilter to a given value using the given
// parameters. Returns a *pongo2.Value or an error. Use TemplateSet.ApplyFilter
// for set-specific filters.
func ApplyFilter(name string, value *Value, param *Value) (*Value, error) {
	fn, existing := builtinFilters[name]
	if !existing {
		return nil, &Error{
			Sender:    "applyfilter",
			OrigError: fmt.Errorf("filter with name '%s' not found", name),
		}
	}

	if value == nil {
		value = valueNil
	}
	// Make sure param is a *Value
	if param == nil {
		param = valueNil
	}

	return fn(value, param)
}

type filterCall struct {
	token *Token

	name      string
	parameter IEvaluator

	filterFunc     FilterFunction
	unescapedFunc  FilterFunction
	valFilter      valFilterFunction
	strFilter      strFilterFunction
	isEscape       bool
	isAutoescaping bool
}

// unescapedFilters are the variants of builtin filters that escape parts of
// their output themselves, for use while autoescape is off (like Django's
// needs_autoescape).
var unescapedFilters = map[string]FilterFunction{
	"join":           filterJoinUnescaped,
	"unordered_list": filterUnorderedListUnescaped,
	"urlize":         filterUrlizeUnescaped,
	"urlizetrunc":    filterUrlizetruncUnescaped,
}

// autoescapingFilters are builtin filters that HTML-escape unsafe input
// themselves, which they must only do while autoescape is on (like Django's
// needs_autoescape).
var autoescapingFilters = map[string]bool{
	"linebreaks":   true,
	"linebreaksbr": true,
}

// Execute evaluates the filter parameter and applies the filter to v.
func (fc *filterCall) Execute(v *Value, ctx *ExecutionContext) (*Value, error) {
	var param *Value
	var err error

	fn := fc.filterFunc
	replaced := ctx.template.set.isFilterReplaced(fc.name)
	if replaced {
		if latest, ok := ctx.template.set.getFilter(fc.name); ok {
			fn = latest
		}
	} else if !ctx.Autoescape && fc.unescapedFunc != nil {
		fn = fc.unescapedFunc
	}

	// With autoescape off, built-in escaping filters must treat their input as trusted
	// without promoting unescaped untrusted input to safe.
	clearSafe := false
	if !ctx.Autoescape && fc.isAutoescaping && !replaced {
		clearSafe = !v.isMarkedSafe()
		v = &Value{val: v.val, safe: true}
	}

	if fc.parameter != nil {
		param, err = fc.parameter.Evaluate(ctx)
		if err != nil {
			return nil, err
		}
	} else {
		param = valueNil
	}

	filteredValue, err := ctx.applyFilter(fc.name, fn, v, param, fc.token)
	if err != nil {
		return nil, updateErrorToken(err, ctx.template, fc.token)
	}
	if clearSafe && filteredValue != nil && filteredValue.safe {
		filteredValue = &Value{val: filteredValue.val, safe: false}
	}
	return filteredValue, nil
}

// executeVal applies the filter to val, through a builtin fast path if there
// is one and no value size limit has to be checked.
func (fc *filterCall) executeVal(val Value, ctx *ExecutionContext) (Value, error) {
	if ctx.render.limits.MaxValueBytes > 0 {
		// Only Execute checks the size of the value a filter creates.
		return fc.executeSlow(val, ctx)
	}
	// The fast path is the variant for use while autoescape is on.
	if fc.valFilter != nil && (ctx.Autoescape || fc.unescapedFunc == nil) && !ctx.template.set.isFilterReplaced(fc.name) && (fc.name != "join" || ctx.template.set.getCustomEscape() == nil) {
		clearSafe := false
		if !ctx.Autoescape && fc.isAutoescaping {
			clearSafe = !val.isMarkedSafe()
			val.safe = true
		}
		var param Value
		if fc.parameter != nil {
			var err error
			param, err = evalValue(fc.parameter, ctx)
			if err != nil {
				return Value{}, err
			}
		}
		out, err := fc.valFilter(val, param)
		if err != nil {
			return Value{}, updateErrorToken(err, ctx.template, fc.token)
		}
		if clearSafe {
			out.safe = false
		}
		return out, nil
	}
	if fc.strFilter != nil && !ctx.template.set.isFilterReplaced(fc.name) {
		clearSafe := false
		if !ctx.Autoescape && fc.isAutoescaping {
			clearSafe = !val.isMarkedSafe()
			val.safe = true
		}
		var param Value
		if fc.parameter != nil {
			var err error
			param, err = evalValue(fc.parameter, ctx)
			if err != nil {
				return Value{}, err
			}
		}
		s, safe, err := fc.strFilter(val, param)
		if err != nil {
			return Value{}, updateErrorToken(err, ctx.template, fc.token)
		}
		if clearSafe {
			safe = false
		}
		if s == "" {
			if safe {
				return *valueSafeEmpty, nil
			}
			return *valueEmpty, nil
		}
		if !safe && s == "s" {
			return *valueStrS, nil
		}
		return Value{val: reflect.ValueOf(s), safe: safe}, nil
	}
	return fc.executeSlow(val, ctx)
}

//go:noinline
func (fc *filterCall) executeSlow(val Value, ctx *ExecutionContext) (Value, error) {
	res, err := fc.Execute(&val, ctx)
	if err != nil {
		return Value{}, err
	}
	if res == nil {
		return Value{}, nil
	}
	return *res, nil
}

// Filter = IDENT | IDENT ":" FilterArg | IDENT "|" Filter
func (p *Parser) parseFilter() (*filterCall, error) {
	identToken := p.MatchType(TokenIdentifier)

	// Check filter ident
	if identToken == nil {
		return nil, p.Error("Filter name must be an identifier.", nil)
	}

	filter := &filterCall{
		token:          identToken,
		name:           identToken.Val,
		isAutoescaping: autoescapingFilters[identToken.Val],
	}

	// Check sandbox filter restriction
	if p.template.set.isFilterBanned(identToken.Val) {
		return nil, p.Error(fmt.Sprintf("Usage of filter '%s' is not allowed (sandbox restriction active).", identToken.Val), identToken)
	}

	// Get the appropriate filter function and bind it
	filterFn, exists := p.template.set.getFilter(identToken.Val)
	if !exists {
		return nil, p.Error(fmt.Sprintf("Filter '%s' does not exist.", identToken.Val), identToken)
	}

	filter.filterFunc = filterFn
	if !p.template.set.isFilterReplaced(identToken.Val) {
		filter.unescapedFunc = unescapedFilters[identToken.Val]
		filter.valFilter = builtinValFilters[identToken.Val]
		filter.strFilter = builtinStrFilters[identToken.Val]
		filter.isEscape = identToken.Val == "escape" || identToken.Val == "e"
	}

	// Check for filter-argument (2 tokens needed: ':' ARG)
	if p.Match(TokenSymbol, ":") != nil {
		if p.Peek(TokenSymbol, "}}") != nil {
			return nil, p.Error("Filter parameter required after ':'.", nil)
		}

		// Get filter argument expression
		v, err := p.parseVariableOrLiteral()
		if err != nil {
			return nil, err
		}
		filter.parameter = v
	}

	return filter, nil
}
