package pongo2

import (
	"errors"
	"fmt"
	"math"
	"reflect"
)

// Limits bounds the resources one render of a template may use, so that
// untrusted templates cannot exhaust memory or CPU. A zero field means no limit.
type Limits struct {
	// MaxSteps is the most nodes and loop iterations one render may execute.
	MaxSteps int

	// MaxOutputBytes is the most bytes one render may write; what a macro,
	// block.Super or the filter tag renders counts again when it is printed.
	MaxOutputBytes int

	// MaxValueBytes is the longest string a filter or the + operator may
	// create, and the largest list a list literal may create (one byte per
	// item plus the bytes of its strings, nested lists included).
	MaxValueBytes int
}

// SetLimits bounds the resources every render of this set's templates may
// use. Like BanTag, it must be called before the first template is added.
func (set *TemplateSet) SetLimits(limits Limits) error {
	set.configMu.Lock()
	defer set.configMu.Unlock()

	if set.firstTemplateCreated.Load() {
		return errors.New("you cannot set limits after you've added your first template to your template set")
	}
	if limits.MaxSteps < 0 || limits.MaxOutputBytes < 0 || limits.MaxValueBytes < 0 {
		return errors.New("limits must not be negative")
	}
	set.limits = limits
	return nil
}

// renderState is the state all execution contexts of one render share.
type renderState struct {
	limits     Limits
	depth      int // nesting depth of macro calls and includes
	steps      int // nodes and loop iterations executed
	output     int // bytes written
	nextLoopID uint64
	cycleState map[*tagCycleNode]int
}

// limitError returns the error for an exceeded render limit.
func (ctx *ExecutionContext) limitError(format string, limit int, token *Token) error {
	return ctx.Error("render limit exceeded: "+fmt.Sprintf(format, limit), token)
}

// countSteps counts n nodes or loop iterations against the render's step limit.
func (ctx *ExecutionContext) countSteps(n int) error {
	r := ctx.render
	r.steps += n
	if r.limits.MaxSteps > 0 && r.steps > r.limits.MaxSteps {
		return ctx.stepLimitError()
	}
	return nil
}

// stepLimitError reports that the render ran more steps than allowed.
func (ctx *ExecutionContext) stepLimitError() error {
	return ctx.limitError("more than %d steps", ctx.render.limits.MaxSteps, nil)
}

// countOutput counts n written bytes against the render's output limit.
func (ctx *ExecutionContext) countOutput(n int) error {
	r := ctx.render
	r.output += n
	if r.output > r.limits.MaxOutputBytes {
		return ctx.limitError("more than %d bytes of output", r.limits.MaxOutputBytes, nil)
	}
	return nil
}

// checkValueBytes reports an error if a new value of n bytes exceeds the
// render's value size limit.
func (ctx *ExecutionContext) checkValueBytes(n int, token *Token) error {
	limit := ctx.render.limits.MaxValueBytes
	if limit > 0 && n > limit {
		return ctx.limitError("value larger than %d bytes", limit, token)
	}
	return nil
}

// checkListBytes reports an error if a new list exceeds the render's value
// size limit.
func (ctx *ExecutionContext) checkListBytes(list reflect.Value, token *Token) error {
	limit := ctx.render.limits.MaxValueBytes
	if limit <= 0 {
		return nil
	}
	return ctx.checkValueBytes(addValueBytes(0, list, limit, 0), token)
}

// addValueBytes adds the size of v to size: the bytes of a string, or one per
// list item plus the size of the item. It stops once size exceeds limit and
// does not descend deeper than maxRenderDepth lists.
func addValueBytes(size int, v reflect.Value, limit, depth int) int {
	for unwrap := 0; unwrap < maxDerefDepth && v.IsValid(); unwrap++ {
		if v.Kind() == reflect.Interface {
			v = v.Elem()
			continue
		}
		if v.Type() == typeOfValuePtr {
			if v.IsNil() {
				return size
			}
			v = v.Interface().(*Value).val
			continue
		}
		break
	}
	if !v.IsValid() {
		return size
	}
	switch v.Kind() {
	case reflect.String:
		return size + v.Len()
	case reflect.Slice, reflect.Array:
		if v.Len() > 0 && depth >= maxRenderDepth {
			return limit + 1
		}
		for i := 0; i < v.Len() && size <= limit; i++ {
			size = addValueBytes(size+1, v.Index(i), limit, depth+1)
		}
	default:
		// Other values count as part of the item holding them.
	}
	return size
}

// filterOutputEstimates estimates the output size of filters whose output can
// be a multiple of their input, to reject it before it is allocated.
var filterOutputEstimates = map[string]func(in, param *Value, autoescape bool) int{
	"join": joinOutputBytes,
	"add":  addOutputBytes,
}

// joinOutputBytes returns a lower-bound byte estimate for a join output, with
// the separator escaped as join escapes it under autoescape.
func joinOutputBytes(in, param *Value, autoescape bool) int {
	if !in.CanSlice() {
		return 0
	}
	n := in.Len()
	if n == 0 {
		return 0
	}
	base := n
	if in.IsString() {
		base = len(in.String())
	}
	s := param.String()
	if autoescape && !param.isMarkedSafe() {
		s = htmlEscapeReplacer.Replace(s)
	}
	sep := len(s)
	if n == 1 || sep == 0 {
		return base
	}
	gaps := n - 1
	if gaps > (math.MaxInt-base)/sep {
		return math.MaxInt
	}
	return base + gaps*sep
}

// addOutputBytes estimates the output size of the add filter for strings and slices.
func addOutputBytes(in, param *Value, _ bool) int {
	if in.IsString() && param.IsString() {
		a, b := len(in.String()), len(param.String())
		if a > math.MaxInt-b {
			return math.MaxInt
		}
		return a + b
	}
	if in.IsSliceOrArray() && param.IsSliceOrArray() {
		a, b := in.Len(), param.Len()
		if a > math.MaxInt-b {
			return math.MaxInt
		}
		return a + b
	}
	return 0
}

// applyFilter applies the filter fn named name to in and param, keeping the
// value it creates within the render's value size limit.
func (ctx *ExecutionContext) applyFilter(name string, fn FilterFunction, in, param *Value, token *Token) (*Value, error) {
	if name == "urlize" && param != nil && param.IsBool() && !param.Bool() &&
		!ctx.template.set.isFilterReplaced("urlize") &&
		(ctx.template.set.isFilterBanned("safe") || ctx.template.set.isTagBanned("autoescape")) {
		return nil, ctx.Error("disabling escaping in filter 'urlize' is not allowed (sandbox restriction active)", token)
	}
	if ctx.render.limits.MaxValueBytes <= 0 {
		return fn(in, param)
	}
	if estimate, ok := filterOutputEstimates[name]; ok {
		if err := ctx.checkValueBytes(estimate(in, param, ctx.Autoescape), token); err != nil {
			return nil, err
		}
	}
	out, err := fn(in, param)
	if err != nil || out == nil {
		return out, err
	}
	if out.IsString() {
		return out, ctx.checkValueBytes(len(out.String()), token)
	}
	if out.IsSliceOrArray() {
		return out, ctx.checkListBytes(out.getResolvedValue(), token)
	}
	return out, nil
}

// limitedWriter counts the bytes written through it against the render's
// output limit.
type limitedWriter struct {
	w   TemplateWriter
	ctx *ExecutionContext
}

// Write counts p and writes it.
func (lw *limitedWriter) Write(p []byte) (int, error) {
	if err := lw.ctx.countOutput(len(p)); err != nil {
		return 0, err
	}
	return lw.w.Write(p)
}

// WriteString counts s and writes it.
func (lw *limitedWriter) WriteString(s string) (int, error) {
	if err := lw.ctx.countOutput(len(s)); err != nil {
		return 0, err
	}
	return lw.w.WriteString(s)
}

// limitWriter returns w counting its writes against the render's output
// limit, if there is one.
func (ctx *ExecutionContext) limitWriter(w TemplateWriter) TemplateWriter {
	if ctx.render.limits.MaxOutputBytes <= 0 {
		return w
	}
	if _, ok := w.(*limitedWriter); ok {
		return w
	}
	return &limitedWriter{w: w, ctx: ctx}
}

// uncountedWriter returns the writer behind w, for passing on buffered text
// whose bytes were already counted when they were written to the buffer.
func uncountedWriter(w TemplateWriter) TemplateWriter {
	if lw, ok := w.(*limitedWriter); ok {
		return lw.w
	}
	return w
}
