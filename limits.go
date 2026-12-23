package pongo2

import (
	"errors"
	"fmt"
	"math"
	"math/bits"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Limits bounds the resources one render of a template may use, so that
// untrusted templates cannot exhaust memory or CPU. A zero field means no limit.
type Limits struct {
	// MaxSteps is the most steps one render may execute: nodes, loop
	// iterations, applied filters and operators, list items, call arguments
	// and variables copied into a new scope.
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
	limits          Limits
	depth           int // nesting depth of macro calls and includes
	steps           int // steps executed
	publicSize      int // number of variables not defined by templates
	output          int // bytes written
	lazyParsedBytes int // bytes read by dynamic {% include %} parses
	cycleState      map[*tagCycleNode]int
	ifchangedState  map[*tagIfchangedNode]*ifchangedState
	lazyIncludes    map[string]*Template
	shared          Context // the Shared context of all templates of the render
}

// newRenderState returns the state for a render of tpl with the variables public.
func newRenderState(tpl *Template, public Context) renderState {
	// Includes also copy the built-in variable "pongo2".
	return renderState{limits: tpl.set.getLimits(), publicSize: len(public) + 1}
}

// limitError returns the error for an exceeded render limit.
func (ctx *ExecutionContext) limitError(format string, limit int, token *Token) error {
	return ctx.Error("render limit exceeded: "+fmt.Sprintf(format, limit), token)
}

// countSteps counts n steps against the render's step limit.
func (ctx *ExecutionContext) countSteps(n int) error {
	r := ctx.render
	if r.limits.MaxSteps > 0 {
		if n < 0 || n > r.limits.MaxSteps-r.steps {
			r.steps = r.limits.MaxSteps
			return ctx.stepLimitError()
		}
	}
	r.steps += n
	return nil
}

// stepLimitError reports that the render ran more steps than allowed.
func (ctx *ExecutionContext) stepLimitError() error {
	return ctx.limitError("more than %d steps", ctx.render.limits.MaxSteps, nil)
}

// parseBudget returns how many bytes of dynamically included templates the
// render may still parse (0 for no limit), or an error if none are left.
func (ctx *ExecutionContext) parseBudget() (int, error) {
	limit := max(ctx.render.limits.MaxOutputBytes, ctx.render.limits.MaxValueBytes)
	if limit == 0 {
		return 0, nil
	}
	if ctx.render.lazyParsedBytes >= limit {
		return 0, ctx.limitError("more than %d bytes of dynamically parsed templates", limit, nil)
	}
	return limit - ctx.render.lazyParsedBytes, nil
}

// countOutput counts n written bytes against the render's output limit.
func (ctx *ExecutionContext) countOutput(n int) error {
	r := ctx.render
	if r.limits.MaxOutputBytes > 0 {
		if n < 0 || n > r.limits.MaxOutputBytes-r.output {
			r.output = r.limits.MaxOutputBytes
			return ctx.limitError("more than %d bytes of output", r.limits.MaxOutputBytes, nil)
		}
	}
	r.output += n
	return nil
}

// checkValueBytes reports an error if a new value of n bytes exceeds the
// render's value size limit.
func (ctx *ExecutionContext) checkValueBytes(n int, token *Token) error {
	limit := ctx.render.limits.MaxValueBytes
	if limit > 0 && (n < 0 || n > limit) {
		return ctx.limitError("value larger than %d bytes", limit, token)
	}
	return nil
}

// saturatingAdd returns a + b, clamping at math.MaxInt on overflow.
func saturatingAdd(a, b int) int {
	if a < 0 || b < 0 {
		return math.MaxInt
	}
	if a > math.MaxInt-b {
		return math.MaxInt
	}
	return a + b
}

// overLimit returns a value strictly greater than limit without overflowing int.
func overLimit(limit int) int {
	if limit >= math.MaxInt {
		return math.MaxInt
	}
	return limit + 1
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

// unwrapForBytes resolves interfaces, *Value, *tagCycleValue, and pointers up to
// maxDerefDepth. ok is false if the unwrap depth was exceeded (caller fails closed).
func unwrapForBytes(v reflect.Value) (reflect.Value, bool) {
	for range maxDerefDepth {
		if !v.IsValid() {
			return v, true
		}
		switch {
		case v.Kind() == reflect.Interface:
			v = v.Elem()
		case v.Type() == typeOfValuePtr:
			if v.IsNil() {
				return reflect.Value{}, true
			}
			v = v.Interface().(*Value).val
		case v.Type() == typeOfTagCycleValuePtr:
			if v.IsNil() {
				return reflect.Value{}, true
			}
			cv := v.Interface().(*tagCycleValue)
			if cv.value == nil {
				return reflect.Value{}, true
			}
			v = cv.value.val
		case v.Kind() == reflect.Pointer:
			if v.IsNil() {
				return reflect.Value{}, true
			}
			v = v.Elem()
		default:
			return v, true
		}
	}
	return reflect.Value{}, false
}

// addValueBytes adds the size of v to size: the bytes of a string, or one per
// list item plus the size of the item. It stops once size exceeds limit and
// fails closed past maxRenderDepth lists or maxDerefDepth pointer/wrapper hops.
func addValueBytes(size int, v reflect.Value, limit, depth int) int {
	v, ok := unwrapForBytes(v)
	if !ok {
		return overLimit(limit)
	}
	if !v.IsValid() {
		return size
	}
	switch v.Kind() {
	case reflect.String:
		if v.Len() > limit-size {
			return overLimit(limit)
		}
		return size + v.Len()
	case reflect.Slice, reflect.Array:
		if v.Len() > 0 && depth >= maxRenderDepth {
			return overLimit(limit)
		}
		for i := 0; i < v.Len() && size <= limit; i++ {
			if size >= limit {
				return overLimit(limit)
			}
			size = addValueBytes(size+1, v.Index(i), limit, depth+1)
		}
	default:
		// Other values count as part of the item holding them.
	}
	return size
}

// filterOutputEstimates estimates the output size of filters whose output can
// be a multiple of their input, to reject it before it is allocated.
var filterOutputEstimates = map[string]func(in, param *Value, limit int, autoescape bool) int{
	"join":             joinOutputBytes,
	"add":              addOutputBytes,
	"make_list":        makeListOutputBytes,
	"split":            splitOutputBytes,
	"safeseq":          seqOutputBytes,
	"escapeseq":        escapeseqOutputBytes,
	"dictsort":         dictsortOutputBytes,
	"dictsortreversed": dictsortOutputBytes,
	"linenumbers":      linenumbersOutputBytes,
	"unordered_list":   unorderedListOutputBytes,
	"stringformat":     stringformatOutputBytes,
}

// stringformatOutputBytes estimates the formatted string size from the format
// specification before fmt.Sprintf allocates output.
func stringformatOutputBytes(_, param *Value, limit int, _ bool) int {
	literalBytes, totalPad, verbs, err := analyzeStringformat(param.String())
	if err != nil {
		// Let filterStringformat report its format validation error.
		return 0
	}
	est := saturatingAdd(literalBytes, totalPad)
	if verbs > 1 {
		extra := verbs - 1
		if extra > math.MaxInt/12 {
			return overLimit(limit)
		}
		est = saturatingAdd(est, extra*12)
	}
	if est > limit {
		return overLimit(limit)
	}
	return est
}

// joinOutputBytes returns a lower-bound byte estimate for a join output, summing
// element string sizes and escaped separator bytes up to limit.
func joinOutputBytes(in, param *Value, limit int, autoescape bool) int {
	if !in.CanSlice() {
		return 0
	}
	n := in.Len()
	if n == 0 {
		return 0
	}
	var base int
	if in.IsString() {
		base = len(in.String())
	} else {
		rv := in.getResolvedValue()
		for i := 0; i < rv.Len() && base <= limit; i++ {
			item, ok := unwrapForBytes(rv.Index(i))
			if !ok {
				return overLimit(limit)
			}
			if item.IsValid() && item.Kind() == reflect.String {
				if item.Len() > limit-base {
					return overLimit(limit)
				}
				base += item.Len()
			}
		}
	}
	if base > limit {
		return overLimit(limit)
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
func addOutputBytes(in, param *Value, limit int, _ bool) int {
	if in.IsString() && param.IsString() {
		return saturatingAdd(len(in.String()), len(param.String()))
	}
	if in.IsSliceOrArray() && param.IsSliceOrArray() {
		size := addValueBytes(0, in.val, limit, 0)
		if size > limit {
			return size
		}
		return addValueBytes(size, param.val, limit, 0)
	}
	return 0
}

// makeListOutputBytes estimates the list-byte size of make_list before allocation.
func makeListOutputBytes(in, _ *Value, _ int, _ bool) int {
	if !in.IsString() && !in.IsInteger() {
		return 0
	}
	s := in.String()
	return saturatingAdd(len(s), utf8.RuneCountInString(s))
}

// splitOutputBytes estimates the list-byte size of split before allocation.
func splitOutputBytes(in, param *Value, _ int, _ bool) int {
	s := in.String()
	sep := param.String()
	if sep == "" {
		return saturatingAdd(len(s), utf8.RuneCountInString(s))
	}
	n := strings.Count(s, sep)
	parts := n + 1
	remBytes := len(s) - n*len(sep)
	return saturatingAdd(parts, remBytes)
}

// seqOutputBytes estimates the list-byte size of safeseq before allocation.
func seqOutputBytes(in, _ *Value, limit int, _ bool) int {
	if in.IsString() {
		s := in.String()
		return saturatingAdd(len(s), utf8.RuneCountInString(s))
	}
	if in.IsSliceOrArray() {
		return addValueBytes(0, in.val, limit, 0)
	}
	return 0
}

// escapeseqOutputBytes estimates the list-byte size of escapeseq before allocation.
func escapeseqOutputBytes(in, _ *Value, limit int, _ bool) int {
	if in.IsString() {
		s := in.String()
		size := utf8.RuneCountInString(s)
		for i := 0; i < len(s) && size <= limit; i++ {
			size = saturatingAdd(size, escapedByteLen(s[i]))
		}
		return size
	}
	if in.IsSliceOrArray() {
		return addValueBytes(0, in.val, limit, 0)
	}
	return 0
}

// escapedByteLen returns the byte length of b after HTML escaping.
func escapedByteLen(b byte) int {
	switch b {
	case '&':
		return 5 // &amp;
	case '<', '>':
		return 4 // &lt; / &gt;
	case '"':
		return 6 // &quot;
	case '\'':
		return 5 // &#39;
	default:
		return 1
	}
}

// dictsortOutputBytes estimates the list-byte size of dictsort before allocation.
func dictsortOutputBytes(in, _ *Value, limit int, _ bool) int {
	if !in.IsSliceOrArray() {
		return 0
	}
	return addValueBytes(0, in.val, limit, 0)
}

// countNormalizedLines counts lines and byte length of s after normalizing
// \r\n and lone \r to \n, without allocating a copy of s.
func countNormalizedLines(s string) (lines, normalizedLen int) {
	lines = 1
	normalizedLen = len(s)
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\r':
			lines++
			if i+1 < len(s) && s[i+1] == '\n' {
				normalizedLen--
				i++
			}
		case '\n':
			lines++
		}
	}
	return lines, normalizedLen
}

// linenumbersOutputBytes estimates the byte length of linenumbers before allocation.
func linenumbersOutputBytes(in, _ *Value, _ int, _ bool) int {
	lines, normalizedLen := countNormalizedLines(in.String())
	prefixLen := len(strconv.Itoa(lines)) + 2 // "<num>. "
	if lines > math.MaxInt/prefixLen {
		return math.MaxInt
	}
	return saturatingAdd(normalizedLen, lines*prefixLen)
}

// unorderedListOutputBytes estimates the byte length of unordered_list before allocation.
func unorderedListOutputBytes(in, _ *Value, limit int, _ bool) int {
	if !in.IsSliceOrArray() {
		return 0
	}
	return estimateUnorderedList(0, in.val, limit, 0)
}

// estimateUnorderedList adds a lower-bound byte estimate for unordered_list output.
func estimateUnorderedList(size int, v reflect.Value, limit, depth int) int {
	v, ok := unwrapForBytes(v)
	if !ok {
		return overLimit(limit)
	}
	if !v.IsValid() || (v.Kind() != reflect.Slice && v.Kind() != reflect.Array) {
		return size
	}
	if depth > maxUnorderedListDepth {
		return overLimit(limit)
	}
	for i := 0; i < v.Len() && size <= limit; i++ {
		elem, ok := unwrapForBytes(v.Index(i))
		if !ok {
			return overLimit(limit)
		}
		if elem.IsValid() && (elem.Kind() == reflect.Slice || elem.Kind() == reflect.Array) {
			if elem.Len() == 0 {
				continue
			}
			// "\t"*depth + "<ul>\n" ... "\t"*depth + "</ul>"
			size = saturatingAdd(size, 2*depth+10)
			size = estimateUnorderedList(size, elem, limit, depth+1)
			continue
		}
		// "\t"*depth + "<li>" + item + "</li>"
		itemLen := 0
		if elem.IsValid() && elem.Kind() == reflect.String {
			itemLen = elem.Len()
		}
		size = saturatingAdd(size, depth+9+itemLen)
	}
	return size
}

var errValueLimitExceeded = errors.New("value limit exceeded")

// valueLimitBuilder wraps strings.Builder and aborts writes as soon as its
// accumulated length would exceed limit (when limit > 0).
type valueLimitBuilder struct {
	strings.Builder
	limit int
	esc   FilterFunction
}

func (b *valueLimitBuilder) checkAdd(n int) error {
	if b.limit > 0 && (n < 0 || n > b.limit-b.Len()) {
		return errValueLimitExceeded
	}
	return nil
}

func (b *valueLimitBuilder) Write(p []byte) (int, error) {
	if err := b.checkAdd(len(p)); err != nil {
		return 0, err
	}
	n, _ := b.Builder.Write(p)
	return n, nil
}

func (b *valueLimitBuilder) WriteString(s string) (int, error) {
	if err := b.checkAdd(len(s)); err != nil {
		return 0, err
	}
	n, _ := b.Builder.WriteString(s)
	return n, nil
}

func (b *valueLimitBuilder) WriteByte(c byte) error {
	if err := b.checkAdd(1); err != nil {
		return err
	}
	_ = b.Builder.WriteByte(c)
	return nil
}

func (b *valueLimitBuilder) WriteRune(r rune) (int, error) {
	n := utf8.RuneLen(r)
	if n < 0 {
		n = utf8.RuneLen(utf8.RuneError)
	}
	if err := b.checkAdd(n); err != nil {
		return 0, err
	}
	written, _ := b.Builder.WriteRune(r)
	return written, nil
}

type limitedFilterFunc func(in, param *Value, limit int, autoescape bool) (*Value, error)

type customEscapeFilterFunc func(in, param *Value, limit int, autoescape bool, esc FilterFunction) (*Value, error)

// limitedFilters are built-in filters with incremental MaxValueBytes
// enforcement so they stop allocating as soon as output exceeds the limit.
var limitedFilters = map[string]limitedFilterFunc{
	"join":           filterJoinLimited,
	"escapeseq":      filterEscapeseqLimited,
	"unordered_list": filterUnorderedListLimited,
	"make_list":      filterMakelistLimited,
	"json_script":    filterJSONScriptLimited,
	"linenumbers":    preserveSafetyLimited(filterLinenumbersLimited),
	"urlize":         filterUrlizeLimited,
	"urlizetrunc":    filterUrlizetruncLimited,
	"linebreaks":     filterLinebreaksLimited,
	"linebreaksbr":   filterLinebreaksbrLimited,
	"escapejs":       filterEscapejsLimited,
	"slugify":        filterSlugifyLimited,
}

// customEscapingFilters are built-in filters that escape text themselves and
// mark output safe; when a TemplateSet replaces "escape"/"e", they delegate
// escaping to the custom escape filter instead of hardcoded HTML escaping.
var customEscapingFilters = map[string]customEscapeFilterFunc{
	"join":           filterJoinCustom,
	"escapeseq":      filterEscapeseqCustom,
	"unordered_list": filterUnorderedListCustom,
	"urlize":         filterUrlizeCustom,
	"urlizetrunc":    filterUrlizetruncCustom,
	"linebreaks":     filterLinebreaksCustom,
	"linebreaksbr":   filterLinebreaksbrCustom,
}

// preserveSafetyLimited is [preserveSafety] for a limited filter.
func preserveSafetyLimited(fn limitedFilterFunc) limitedFilterFunc {
	return func(in, param *Value, limit int, autoescape bool) (*Value, error) {
		return preserveSafety(func(in, param *Value) (*Value, error) {
			return fn(in, param, limit, autoescape)
		})(in, param)
	}
}

func (ctx *ExecutionContext) chargeDictsortSteps(name string, in *Value) error {
	if (name != "dictsort" && name != "dictsortreversed") ||
		ctx.template.set.isFilterReplaced(name) ||
		ctx.render.limits.MaxSteps <= 0 || !in.IsSliceOrArray() {
		return nil
	}
	if n := in.Len(); n > 1 {
		logN := max(1, bits.Len(uint(n))-1)
		if n > math.MaxInt/logN {
			return ctx.stepLimitError()
		}
		return ctx.countSteps(n * logN)
	}
	return nil
}

// applyFilter applies the filter fn named name to in and param, keeping the
// value it creates within the render's value size limit.
func (ctx *ExecutionContext) applyFilter(name string, fn FilterFunction, in, param *Value, token *Token) (*Value, error) {
	if name == "urlize" && param != nil && param.IsBool() && !param.Bool() &&
		!ctx.template.set.isFilterReplaced("urlize") &&
		(ctx.template.set.isFilterBanned("safe") || ctx.template.set.isTagBanned("autoescape")) {
		return nil, ctx.Error("disabling escaping in filter 'urlize' is not allowed (sandbox restriction active)", token)
	}
	if err := ctx.chargeDictsortSteps(name, in); err != nil {
		return nil, err
	}
	limit := ctx.render.limits.MaxValueBytes
	replaced := ctx.template.set.isFilterReplaced(name)
	customEsc := ctx.template.set.getCustomEscape()
	customFn, hasCustomEscFilter := customEscapingFilters[name]
	useCustomEsc := customEsc != nil && !replaced && hasCustomEscFilter
	if limit <= 0 && !useCustomEsc {
		return fn(in, param)
	}
	if limit > 0 && !replaced && !useCustomEsc {
		if estimate, ok := filterOutputEstimates[name]; ok {
			if err := ctx.checkValueBytes(estimate(in, param, limit, ctx.Autoescape), token); err != nil {
				return nil, err
			}
		}
	}
	out, err := ctx.runFilterBody(name, fn, in, param, limit, replaced, useCustomEsc, customFn, customEsc)
	if limit > 0 && !replaced && errors.Is(err, errValueLimitExceeded) {
		return nil, ctx.limitError("value larger than %d bytes", limit, token)
	}
	if err != nil || out == nil {
		return out, err
	}
	if limit > 0 {
		if out.IsString() {
			return out, ctx.checkValueBytes(len(out.String()), token)
		}
		if out.IsSliceOrArray() {
			return out, ctx.checkListBytes(out.getResolvedValue(), token)
		}
	}
	return out, nil
}

func (ctx *ExecutionContext) runFilterBody(
	name string,
	fn FilterFunction,
	in, param *Value,
	limit int,
	replaced, useCustomEsc bool,
	customFn customEscapeFilterFunc,
	customEsc FilterFunction,
) (*Value, error) {
	if useCustomEsc {
		return customFn(in, param, limit, ctx.Autoescape, customEsc)
	}
	if !replaced && limit > 0 {
		if limitedFn, ok := limitedFilters[name]; ok {
			return limitedFn(in, param, limit, ctx.Autoescape)
		}
	}
	return fn(in, param)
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

// valueLimitWriter counts bytes written into a buffered string value (such as
// a macro or block.Super result) against the render's MaxValueBytes limit.
type valueLimitWriter struct {
	w       TemplateWriter
	ctx     *ExecutionContext
	token   *Token
	written int
}

func (vw *valueLimitWriter) check(n int) error {
	limit := vw.ctx.render.limits.MaxValueBytes
	if limit > 0 && (n < 0 || n > limit-vw.written) {
		vw.written = limit
		return vw.ctx.limitError("value larger than %d bytes", limit, vw.token)
	}
	vw.written += n
	return nil
}

func (vw *valueLimitWriter) Write(p []byte) (int, error) {
	if err := vw.check(len(p)); err != nil {
		return 0, err
	}
	return vw.w.Write(p)
}

func (vw *valueLimitWriter) WriteString(s string) (int, error) {
	if err := vw.check(len(s)); err != nil {
		return 0, err
	}
	return vw.w.WriteString(s)
}

// valueLimitWriter returns a writer that rejects writes once the buffered value
// would exceed MaxValueBytes.
func (ctx *ExecutionContext) valueLimitWriter(w TemplateWriter, token *Token) TemplateWriter {
	if ctx.render.limits.MaxValueBytes <= 0 {
		return w
	}
	return &valueLimitWriter{w: w, ctx: ctx, token: token}
}
