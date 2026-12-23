package pongo2

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
)

const (
	varTypeInt = iota
	varTypeIdent
	varTypeSubscript
	varTypeArray
	varTypeNil
	varTypeCall
)

var (
	typeOfValuePtr         = reflect.TypeFor[*Value]()
	typeOfExecCtxPtr       = reflect.TypeFor[*ExecutionContext]()
	typeOfBlockInformation = reflect.TypeFor[tagBlockInformation]()
	typeOfContext          = reflect.TypeFor[Context]()
	typeOfContextPtr       = reflect.TypeFor[*Context]()
)

type identLookupCache struct {
	typ           reflect.Type
	methodIndex   int
	directField   int
	fieldIndex    []int
	deref         bool
	missing       bool
	isValueMethod bool
	hasAnonMethod bool
}

type boundMethodKind uint8

const (
	methodNone boundMethodKind = iota
	methodBound
	methodGuardNilEmbed
)

type variablePart struct {
	typ       int
	s         string
	sVal      reflect.Value
	i         int
	subscript IEvaluator
	isNil     bool

	isFunctionCall bool
	callingArgs    []functionCallArgument // needed for a function call, represents all argument nodes (INode supports nested function calls)
	namedArgs      []namedCallArgument    // name=value arguments of a function call, only supported by macros

	cache atomic.Pointer[identLookupCache]
}

func (p *variablePart) String() string {
	switch p.typ {
	case varTypeInt:
		return strconv.Itoa(p.i)
	case varTypeIdent:
		return p.s
	case varTypeSubscript:
		return "[subscript]"
	case varTypeArray:
		return "[array]"
	case varTypeCall:
		return "()"
	}

	panic("unimplemented")
}

type functionCallArgument interface {
	Evaluate(*ExecutionContext) (*Value, error)
}

// namedCallArgument is a name=value argument of a function call.
type namedCallArgument struct {
	name  string
	value functionCallArgument
}

type valueEvaluator interface {
	evaluateVal(*ExecutionContext) (Value, error)
}

func evalValue(e IEvaluator, ctx *ExecutionContext) (Value, error) {
	if !ctx.enterNested() {
		ctx.leaveNested()
		return Value{}, ctx.Error(fmt.Sprintf("maximum render recursion depth reached (max is %v)", maxRenderDepth), e.GetPositionToken())
	}
	defer ctx.leaveNested()

	if ve, ok := e.(valueEvaluator); ok {
		return ve.evaluateVal(ctx)
	}
	v, err := e.Evaluate(ctx)
	if err != nil {
		return Value{}, err
	}
	if v == nil {
		return Value{}, nil
	}
	return *v, nil
}

// TODO: Add location tokens
type stringResolver struct {
	locationToken *Token
	val           string
	cachedVal     *Value
}

func newStringResolver(loc *Token, val string) *stringResolver {
	return &stringResolver{
		locationToken: loc,
		val:           val,
		cachedVal:     AsValue(val),
	}
}

type intResolver struct {
	locationToken *Token
	val           int
	cachedVal     *Value
}

type floatResolver struct {
	locationToken *Token
	val           float64
	cachedVal     *Value
}

type boolResolver struct {
	locationToken *Token
	val           bool
	cachedVal     *Value
}

type variableResolver struct {
	locationToken *Token

	parts   []*variablePart
	isArray bool
}

type nodeFilteredVariable struct {
	locationToken *Token

	resolver    IEvaluator
	filterChain []*filterCall
}

type nodeVariable struct {
	locationToken *Token
	expr          IEvaluator
	filtered      *nodeFilteredVariable
}

type executionCtxEval struct{}

// executeEvaluator is a helper that evaluates and writes a value to the writer,
// honoring ctx.Autoescape via writeValue.
func executeEvaluator(e IEvaluator, ctx *ExecutionContext, writer TemplateWriter) error {
	value, err := e.Evaluate(ctx)
	if err != nil {
		return err
	}
	if value == nil {
		return nil
	}
	return writeValue(ctx, writer, *value)
}

func (v *nodeFilteredVariable) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	return executeEvaluator(v, ctx, writer)
}

func (vr *variableResolver) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	return executeEvaluator(vr, ctx, writer)
}

func (s *stringResolver) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	return executeEvaluator(s, ctx, writer)
}

func (i *intResolver) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	return executeEvaluator(i, ctx, writer)
}

func (f *floatResolver) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	return executeEvaluator(f, ctx, writer)
}

func (b *boolResolver) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	return executeEvaluator(b, ctx, writer)
}

func (v *nodeFilteredVariable) GetPositionToken() *Token {
	return v.locationToken
}

func (vr *variableResolver) GetPositionToken() *Token {
	return vr.locationToken
}

func (s *stringResolver) GetPositionToken() *Token {
	return s.locationToken
}

func (i *intResolver) GetPositionToken() *Token {
	return i.locationToken
}

func (f *floatResolver) GetPositionToken() *Token {
	return f.locationToken
}

func (b *boolResolver) GetPositionToken() *Token {
	return b.locationToken
}

func (s *stringResolver) Evaluate(ctx *ExecutionContext) (*Value, error) {
	if s.cachedVal != nil {
		return s.cachedVal, nil
	}
	return AsValue(s.val), nil
}

func (s *stringResolver) evaluateVal(ctx *ExecutionContext) (Value, error) {
	if s.cachedVal != nil {
		return *s.cachedVal, nil
	}
	return *AsValue(s.val), nil
}

func (i *intResolver) Evaluate(ctx *ExecutionContext) (*Value, error) {
	if i.cachedVal != nil {
		return i.cachedVal, nil
	}
	return asIntValue(i.val), nil
}

func (i *intResolver) evaluateVal(ctx *ExecutionContext) (Value, error) {
	if i.cachedVal != nil {
		return *i.cachedVal, nil
	}
	return *asIntValue(i.val), nil
}

func (f *floatResolver) Evaluate(ctx *ExecutionContext) (*Value, error) {
	if f.cachedVal != nil {
		return f.cachedVal, nil
	}
	return AsValue(f.val), nil
}

func (f *floatResolver) evaluateVal(ctx *ExecutionContext) (Value, error) {
	if f.cachedVal != nil {
		return *f.cachedVal, nil
	}
	return *AsValue(f.val), nil
}

func (b *boolResolver) Evaluate(ctx *ExecutionContext) (*Value, error) {
	if b.cachedVal != nil {
		return b.cachedVal, nil
	}
	return asBoolValue(b.val), nil
}

func (b *boolResolver) evaluateVal(ctx *ExecutionContext) (Value, error) {
	if b.cachedVal != nil {
		return *b.cachedVal, nil
	}
	return *asBoolValue(b.val), nil
}

func (s *stringResolver) FilterApplied(name string) bool {
	return false
}

func (i *intResolver) FilterApplied(name string) bool {
	return false
}

func (f *floatResolver) FilterApplied(name string) bool {
	return false
}

func (b *boolResolver) FilterApplied(name string) bool {
	return false
}

func (nv *nodeVariable) FilterApplied(name string) bool {
	return nv.expr.FilterApplied(name)
}

func (nv *nodeVariable) Execute(ctx *ExecutionContext, writer TemplateWriter) error {
	if nv.filtered != nil {
		return nv.filtered.writeTo(ctx, writer)
	}
	value, err := evalValue(nv.expr, ctx)
	if err != nil {
		return err
	}

	return writeValue(ctx, writer, value)
}

func (executionCtxEval) Evaluate(ctx *ExecutionContext) (*Value, error) {
	return AsValue(ctx), nil
}

func (vr *variableResolver) FilterApplied(name string) bool {
	return false
}

func (vr *variableResolver) String() string {
	parts := make([]string, 0, len(vr.parts))
	for _, p := range vr.parts {
		parts = append(parts, p.String())
	}

	return strings.Join(parts, ".")
}

func (vr *variableResolver) resolve(ctx *ExecutionContext) (*Value, error) {
	v, err := vr.resolveVal(ctx)
	if err != nil {
		return nil, err
	}
	if !v.val.IsValid() && !v.safe {
		return valueNil, nil
	}
	return &v, nil
}

func (vr *variableResolver) resolveVal(ctx *ExecutionContext) (Value, error) {
	// Handle in-template array definition
	if vr.isArray {
		v, err := vr.resolveArrayDefinition(ctx)
		if err != nil {
			return Value{}, err
		}
		return *v, nil
	}

	var current reflect.Value
	var isSafe bool

	for idx, part := range vr.parts {
		var methodKind boundMethodKind
		if idx == 0 {
			current, isSafe = vr.lookupInitialValue(ctx)
		} else if part.typ != varTypeCall {
			// Safety of a container does not carry over to fields, map entries, or indexed elements.
			isSafe = false
			var isNil bool
			var err error
			if current = unwrapCycle(current); !current.IsValid() {
				return Value{}, nil
			}
			current, methodKind, isNil, err = vr.resolveNextPart(ctx, current, part)
			if err != nil {
				return Value{}, err
			}
			if isNil {
				return Value{}, nil
			}
		}

		if !current.IsValid() {
			return Value{}, nil
		}

		// Unpack interfaces and nested *Value wrappers if needed.
		if methodKind == methodNone {
			current, isSafe = vr.unpackValue(current, isSafe)
		}

		// Handle function call
		if part.isFunctionCall || current.Kind() == reflect.Func {
			var err error
			current, isSafe, err = vr.handleFunctionCall(ctx, current, part, methodKind)
			if err != nil {
				return Value{}, err
			}
		}

		if !current.IsValid() {
			return Value{}, nil
		}
	}

	return Value{val: current, safe: isSafe}, nil
}

// resolveArrayDefinition handles in-template array definitions like [a, b, c].
func (vr *variableResolver) resolveArrayDefinition(ctx *ExecutionContext) (*Value, error) {
	if err := ctx.countSteps(len(vr.parts)); err != nil {
		return nil, err
	}
	items := make([]*Value, 0, len(vr.parts))
	for _, part := range vr.parts {
		item, err := evalValue(part.subscript, ctx)
		if err != nil {
			return nil, err
		}
		items = append(items, &item)
	}
	list := reflect.ValueOf(items)
	if err := ctx.checkListBytes(list, vr.locationToken); err != nil {
		return nil, err
	}
	return &Value{val: list}, nil
}

// lookupInitialValue looks up the first part of the variable in the context.
func (vr *variableResolver) lookupInitialValue(ctx *ExecutionContext) (reflect.Value, bool) {
	name := vr.parts[0].s
	val, found := ctx.Private[name]
	if !found {
		val, found = ctx.Public[name]
	}
	if !found {
		val = builtinFunction(name)
	}
	if vp, ok := val.(*Value); ok {
		if vp == nil {
			return reflect.Value{}, false
		}
		return vp.val, vp.safe
	}
	return reflect.ValueOf(val), false
}

// unpackValue unwraps interfaces and nested *Value wrappers from current.
func (vr *variableResolver) unpackValue(current reflect.Value, isSafe bool) (reflect.Value, bool) {
	for depth := 0; depth < maxDerefDepth && current.IsValid(); depth++ {
		if current.Kind() == reflect.Interface {
			current = current.Elem()
			continue
		}
		if current.Type() == typeOfValuePtr && current.CanInterface() {
			tmpValue := current.Interface().(*Value)
			if tmpValue == nil {
				return reflect.Value{}, false
			}
			isSafe = tmpValue.safe
			current = tmpValue.val
			continue
		}
		break
	}
	return current, isSafe
}

// safeFieldByIndex navigates a struct field index path, returning an invalid
// reflect.Value if any intermediate embedded pointer is nil or the field is unexported.
func safeFieldByIndex(v reflect.Value, index []int) reflect.Value {
	for _, i := range index {
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return reflect.Value{}
			}
			v = v.Elem()
		}
		v = v.Field(i)
	}
	if !v.CanInterface() {
		return reflect.Value{}
	}
	return v
}

// typeHasEmbeddedMethod reports whether struct (or *struct) type t has an
// anonymous struct or pointer field whose type declares method name, or an
// anonymous interface field declaring method name, directly or through nested embedded structs.
func typeHasEmbeddedMethod(t reflect.Type, name string, depth int) bool {
	if depth >= maxDerefDepth {
		return false
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return false
	}
	for i := range t.NumField() {
		sf := t.Field(i)
		if !sf.Anonymous {
			continue
		}
		ft := sf.Type
		switch ft.Kind() {
		case reflect.Pointer:
			if _, ok := ft.Elem().MethodByName(name); ok {
				return true
			}
			if typeHasEmbeddedMethod(ft.Elem(), name, depth+1) {
				return true
			}
		case reflect.Interface:
			if _, ok := ft.MethodByName(name); ok {
				return true
			}
		case reflect.Struct:
			if _, ok := reflect.PointerTo(ft).MethodByName(name); ok {
				return true
			}
			if typeHasEmbeddedMethod(ft, name, depth+1) {
				return true
			}
		default:
		}
	}
	return false
}

// isNilPointer reports whether v is a nil pointer.
func isNilPointer(v reflect.Value) bool {
	return v.Kind() == reflect.Pointer && v.IsNil()
}

// hasNilEmbeddedMethod reports whether struct (or *struct) value v currently
// has a nil anonymous pointer or interface field that could promote method name.
func hasNilEmbeddedMethod(v reflect.Value, name string, depth int) bool {
	if depth >= maxDerefDepth || !v.IsValid() {
		return false
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return false
	}
	t := v.Type()
	for i := range t.NumField() {
		sf := t.Field(i)
		if !sf.Anonymous {
			continue
		}
		fv := v.Field(i)
		switch fv.Kind() {
		case reflect.Pointer:
			if fv.IsNil() {
				if _, ok := sf.Type.Elem().MethodByName(name); ok {
					return true
				}
				continue
			}
			if hasNilEmbeddedMethod(fv.Elem(), name, depth+1) {
				return true
			}
		case reflect.Interface:
			if fv.IsNil() {
				if _, ok := sf.Type.MethodByName(name); ok {
					return true
				}
				continue
			}
			ev := fv.Elem()
			if ev.Kind() == reflect.Pointer && ev.IsNil() {
				if _, ok := ev.Type().Elem().MethodByName(name); ok {
					return true
				}
				continue
			}
			if hasNilEmbeddedMethod(ev, name, depth+1) {
				return true
			}
		case reflect.Struct:
			if hasNilEmbeddedMethod(fv, name, depth+1) {
				return true
			}
		default:
		}
	}
	return false
}

// resolveCachedIdent resolves a struct field or method using a cached lookup entry.
func resolveCachedIdent(current reflect.Value, name string, c *identLookupCache) (reflect.Value, boundMethodKind, bool) {
	if c.methodIndex >= 0 {
		if c.isValueMethod && current.Kind() == reflect.Pointer && current.IsNil() {
			return reflect.Value{}, methodNone, true
		}
		kind := methodBound
		if c.hasAnonMethod && (isNilPointer(current) || hasNilEmbeddedMethod(current, name, 0)) {
			kind = methodGuardNilEmbed
		}
		return current.Method(c.methodIndex), kind, false
	}
	if c.missing {
		return reflect.Value{}, methodNone, true
	}
	if c.deref {
		if current.IsNil() {
			return reflect.Value{}, methodNone, true
		}
		current = current.Elem()
	}
	if c.directField >= 0 {
		f := current.Field(c.directField)
		if !f.CanInterface() {
			return reflect.Value{}, methodNone, true
		}
		return f, methodNone, false
	}
	return safeFieldByIndex(current, c.fieldIndex), methodNone, false
}

// resolveNextPart resolves the next part of a variable path from the current value.
// Returns (resolved value, methodKind, isNil, error).
func (vr *variableResolver) resolveNextPart(
	ctx *ExecutionContext,
	current reflect.Value,
	part *variablePart,
) (reflect.Value, boundMethodKind, bool, error) {
	if part.typ == varTypeIdent {
		origType := current.Type()
		if c := part.cache.Load(); c != nil && c.typ == origType {
			res, kind, isNil := resolveCachedIdent(current, part.s, c)
			return res, kind, isNil, nil
		}

		// Check for method call first; in a set with method calls banned only
		// block.Super is ever cached, so the cache above returns no other.
		// Context/*Context methods (such as Update) are never callable from
		// templates so shared metadata and nested Context maps stay read-only.
		if origType.NumMethod() > 0 && origType != typeOfContext && origType != typeOfContextPtr {
			if m, ok := origType.MethodByName(part.s); ok {
				// block.Super is the engine's own method and stays available.
				if ctx.template.set.methodCallsBanned.Load() && origType != typeOfBlockInformation {
					return reflect.Value{}, methodNone, false, fmt.Errorf("calling method '%s' is not allowed (sandbox restriction active)", part.s)
				}
				isValueMethod := false
				if origType.Kind() == reflect.Pointer {
					_, isValueMethod = origType.Elem().MethodByName(part.s)
				}
				hasAnonMethod := typeHasEmbeddedMethod(origType, part.s, 0)
				part.cache.Store(&identLookupCache{
					typ:           origType,
					methodIndex:   m.Index,
					directField:   -1,
					isValueMethod: isValueMethod,
					hasAnonMethod: hasAnonMethod,
				})
				if isValueMethod && current.IsNil() {
					return reflect.Value{}, methodNone, true, nil
				}
				kind := methodBound
				if hasAnonMethod && (isNilPointer(current) || hasNilEmbeddedMethod(current, part.s, 0)) {
					kind = methodGuardNilEmbed
				}
				return current.Method(m.Index), kind, false, nil
			}
		}

		// Resolve pointer
		deref := false
		if current.Kind() == reflect.Pointer {
			deref = true
			if current.IsNil() {
				return reflect.Value{}, methodNone, true, nil
			}
			current = current.Elem()
		}

		if current.Kind() == reflect.Struct {
			singleLevel := !deref || origType.Elem() == current.Type()
			sf, ok := current.Type().FieldByName(part.s)
			if !ok || !sf.IsExported() {
				if singleLevel {
					part.cache.Store(&identLookupCache{
						typ:         origType,
						methodIndex: -1,
						directField: -1,
						missing:     true,
					})
				}
				return reflect.Value{}, methodNone, true, nil
			}
			if len(sf.Index) == 1 {
				f := current.Field(sf.Index[0])
				if !f.CanInterface() {
					return reflect.Value{}, methodNone, true, nil
				}
				if singleLevel {
					part.cache.Store(&identLookupCache{
						typ:         origType,
						methodIndex: -1,
						directField: sf.Index[0],
						deref:       deref,
					})
				}
				return f, methodNone, false, nil
			}
			if singleLevel {
				part.cache.Store(&identLookupCache{
					typ:         origType,
					methodIndex: -1,
					directField: -1,
					fieldIndex:  sf.Index,
					deref:       deref,
				})
			}
			return safeFieldByIndex(current, sf.Index), methodNone, false, nil
		}

		res, isNil, err := vr.resolvePartByType(ctx, current, part)
		return res, methodNone, isNil, err
	}

	// Resolve pointer
	if current.Kind() == reflect.Pointer {
		current = current.Elem()
		if !current.IsValid() {
			return reflect.Value{}, methodNone, true, nil
		}
	}

	res, isNil, err := vr.resolvePartByType(ctx, current, part)
	return res, methodNone, isNil, err
}

// resolvePartByType resolves a variable part based on its type.
func (vr *variableResolver) resolvePartByType(
	ctx *ExecutionContext,
	current reflect.Value,
	part *variablePart,
) (reflect.Value, bool, error) {
	switch part.typ {
	case varTypeInt:
		return vr.resolveIntIndex(ctx, current, part)
	case varTypeIdent:
		return vr.resolveIdentifier(current, part)
	case varTypeSubscript:
		return vr.resolveSubscript(ctx, current, part)
	default:
		panic("unimplemented")
	}
}

// resolveIntIndex resolves an integer index access on a slice/array/string.
func (vr *variableResolver) resolveIntIndex(ctx *ExecutionContext, current reflect.Value, part *variablePart) (reflect.Value, bool, error) {
	switch current.Kind() {
	case reflect.String:
		return resolveStringIndex(ctx, current.String(), part.i)
	case reflect.Array, reflect.Slice:
		if part.i >= 0 && current.Len() > part.i {
			return current.Index(part.i), false, nil
		}
		return reflect.Value{}, true, nil
	default:
		return reflect.Value{}, false, fmt.Errorf("can't access an index on type %s (variable %s)",
			current.Kind().String(), vr.String())
	}
}

// resolveStringIndex resolves an index access on a string to the character
// (rune) at the index, like Django.
func resolveStringIndex(ctx *ExecutionContext, s string, i int) (reflect.Value, bool, error) {
	if err := ctx.countSteps(1); err != nil {
		return reflect.Value{}, false, err
	}
	r, ok := runeAt(s, i)
	if !ok {
		return reflect.Value{}, true, nil
	}
	return reflect.ValueOf(string(r)), false, nil
}

// resolveIdentifier resolves a field or map key access by name.
func (vr *variableResolver) resolveIdentifier(current reflect.Value, part *variablePart) (reflect.Value, bool, error) {
	switch current.Kind() {
	case reflect.Struct:
		return exportedFieldByName(current, part.s), false, nil
	case reflect.Map:
		if current.CanInterface() {
			switch m := current.Interface().(type) {
			case map[string]any:
				return reflect.ValueOf(m[part.s]), false, nil
			case Context:
				return reflect.ValueOf(m[part.s]), false, nil
			case pongo2Meta:
				return reflect.ValueOf(m[part.s]), false, nil
			default:
			}
		}
		keyType := current.Type().Key()
		if keyType.Kind() == reflect.String {
			if part.sVal.IsValid() && part.sVal.Type() == keyType {
				return current.MapIndex(part.sVal), false, nil
			}
			return current.MapIndex(reflect.ValueOf(part.s).Convert(keyType)), false, nil
		}
		if keyType.Kind() == reflect.Interface && reflect.TypeFor[string]().Implements(keyType) {
			if part.sVal.IsValid() {
				return current.MapIndex(part.sVal), false, nil
			}
			return current.MapIndex(reflect.ValueOf(part.s)), false, nil
		}
		return reflect.Value{}, true, nil
	default:
		return reflect.Value{}, false, fmt.Errorf("can't access a field by name on type %s (variable %s)",
			current.Kind().String(), vr.String())
	}
}

// subscriptIndex converts v to an index, unless it isn't a number.
func subscriptIndex(v *Value) (int, bool) {
	if v.IsFloat() {
		return v.Integer(), true
	}
	n, ok := exactInt64(v)
	return int(n), ok && int64(int(n)) == n
}

// resolveSubscript resolves a subscript access (e.g., foo[bar]).
func (vr *variableResolver) resolveSubscript(
	ctx *ExecutionContext,
	current reflect.Value,
	part *variablePart,
) (reflect.Value, bool, error) {
	svVal, err := evalValue(part.subscript, ctx)
	if err != nil {
		return reflect.Value{}, false, err
	}
	sv := &svVal

	switch current.Kind() {
	case reflect.String:
		si, ok := subscriptIndex(sv)
		if !ok {
			return reflect.Value{}, true, nil
		}
		return resolveStringIndex(ctx, current.String(), si)
	case reflect.Array, reflect.Slice:
		si, ok := subscriptIndex(sv)
		if ok && si >= 0 && current.Len() > si {
			return current.Index(si), false, nil
		}
		return reflect.Value{}, true, nil
	case reflect.Struct:
		return exportedFieldByName(current, sv.String()), false, nil
	case reflect.Map:
		if sv.IsNil() {
			return reflect.Value{}, true, nil
		}
		if mapKey, ok := convertMapKey(sv.getResolvedValue(), current.Type().Key()); ok {
			return current.MapIndex(mapKey), false, nil
		}
		return reflect.Value{}, true, nil
	default:
		return reflect.Value{}, false, fmt.Errorf("can't access an index on type %s (variable %s)",
			current.Kind().String(), vr.String())
	}
}

// handleFunctionCall processes a function call on the current value and returns the result.
func (vr *variableResolver) handleFunctionCall(
	ctx *ExecutionContext,
	current reflect.Value,
	part *variablePart,
	methodKind boundMethodKind,
) (reflect.Value, bool, error) {
	if current.Kind() != reflect.Func {
		return reflect.Value{}, false, fmt.Errorf("'%s' is not a function (it is %s)", vr.String(), current.Kind().String())
	}
	if current.IsNil() {
		return reflect.Value{}, false, nil
	}
	if err := ctx.countSteps(len(part.callingArgs) + len(part.namedArgs)); err != nil {
		return reflect.Value{}, false, err
	}

	if methodKind == methodNone && current.CanInterface() {
		switch fn := current.Interface().(type) {
		case macroFunc:
			return vr.callMacro(ctx, fn, part)
		case func(...*Value) (*Value, error):
			if len(part.namedArgs) == 0 {
				return vr.callValueFunc(ctx, fn, part.callingArgs)
			}
		}
	}
	if len(part.namedArgs) > 0 {
		return reflect.Value{}, false, fmt.Errorf("'%s' does not accept named arguments (only macros do)", vr.String())
	}

	t := current.Type()
	currArgs := part.callingArgs

	// If an implicit ExecCtx is needed
	var argBuf [5]functionCallArgument
	if t.NumIn() > 0 && t.In(0) == typeOfExecCtxPtr {
		if 1+len(currArgs) <= len(argBuf) {
			argBuf[0] = executionCtxEval{}
			copy(argBuf[1:], currArgs)
			currArgs = argBuf[:1+len(currArgs)]
		} else {
			withCtx := make([]functionCallArgument, 1+len(currArgs))
			withCtx[0] = executionCtxEval{}
			copy(withCtx[1:], currArgs)
			currArgs = withCtx
		}
	}

	// Validate input argument count
	if len(currArgs) != t.NumIn() && (len(currArgs) < t.NumIn()-1 || !t.IsVariadic()) {
		return reflect.Value{}, false, fmt.Errorf("function input argument count (%d) of '%s' must be equal to the calling argument count (%d)",
			t.NumIn(), vr.String(), len(currArgs))
	}

	// Validate output argument count
	if t.NumOut() != 1 && t.NumOut() != 2 {
		return reflect.Value{}, false, fmt.Errorf("'%s' must have exactly 1 or 2 output arguments, the second argument must be of type error", vr.String())
	}

	// Evaluate and prepare parameters
	var paramBuf [4]reflect.Value
	parameters, err := vr.prepareCallParameters(ctx, t, currArgs, paramBuf[:0])
	if err != nil {
		return reflect.Value{}, false, err
	}

	// Execute the function call
	return vr.executeCall(current, t, parameters, methodKind == methodGuardNilEmbed)
}

// callValueFunc evaluates the arguments and calls fn, a function taking and
// returning *Value.
func (vr *variableResolver) callValueFunc(
	ctx *ExecutionContext,
	fn func(...*Value) (*Value, error),
	callingArgs []functionCallArgument,
) (reflect.Value, bool, error) {
	var argBuf [4]*Value
	args, err := evaluateCallArgs(ctx, callingArgs, argBuf[:0])
	if err != nil {
		return reflect.Value{}, false, err
	}
	return valueResult(fn(args...))
}

// callMacro evaluates the positional and named arguments of part and calls
// the macro fn with them.
func (vr *variableResolver) callMacro(ctx *ExecutionContext, fn macroFunc, part *variablePart) (reflect.Value, bool, error) {
	var argBuf [4]*Value
	args, err := evaluateCallArgs(ctx, part.callingArgs, argBuf[:0])
	if err != nil {
		return reflect.Value{}, false, err
	}
	var named []namedValue
	if len(part.namedArgs) > 0 {
		named = make([]namedValue, len(part.namedArgs))
		for i, arg := range part.namedArgs {
			val, err := evalCallArgPtr(arg.value, ctx)
			if err != nil {
				return reflect.Value{}, false, err
			}
			named[i] = namedValue{name: arg.name, value: val}
		}
	}
	return valueResult(fn(ctx, args, named))
}

// evaluateCallArgs evaluates the positional arguments of a call and appends
// them to buf.
func evaluateCallArgs(ctx *ExecutionContext, callingArgs []functionCallArgument, buf []*Value) ([]*Value, error) {
	for _, arg := range callingArgs {
		val, err := evalCallArgPtr(arg, ctx)
		if err != nil {
			return nil, err
		}
		buf = append(buf, val)
	}
	return buf, nil
}

// valueResult converts the result of a function returning *Value into the
// resolver's reflect value and safe flag.
func valueResult(res *Value, err error) (reflect.Value, bool, error) {
	if err != nil {
		return reflect.Value{}, false, err
	}
	if res == nil {
		return reflect.Value{}, false, nil
	}
	return res.val, res.safe, nil
}

// prepareCallParameters evaluates arguments and prepares them for function call.
func (vr *variableResolver) prepareCallParameters(
	ctx *ExecutionContext,
	t reflect.Type,
	currArgs []functionCallArgument,
	buf []reflect.Value,
) ([]reflect.Value, error) {
	var parameters []reflect.Value
	if len(currArgs) <= cap(buf) {
		parameters = buf[:0]
	} else {
		parameters = make([]reflect.Value, 0, len(currArgs))
	}
	numArgs := t.NumIn()
	isVariadic := t.IsVariadic()

	for idx, arg := range currArgs {
		fnArg := vr.getFnArgType(t, idx, numArgs, isVariadic)

		var param reflect.Value
		var err error
		if fnArg == typeOfValuePtr {
			pv, evalErr := evalCallArgPtr(arg, ctx)
			if evalErr != nil {
				return nil, evalErr
			}
			param = reflect.ValueOf(pv)
		} else {
			pv, evalErr := evalValueArg(arg, ctx)
			if evalErr != nil {
				return nil, evalErr
			}
			param, err = vr.convertArgToParam(pv, fnArg, idx, isVariadic)
			if err != nil {
				return nil, err
			}
		}
		parameters = append(parameters, param)
	}

	// Validate all parameters
	for _, p := range parameters {
		if p.Kind() == reflect.Invalid {
			return nil, fmt.Errorf("calling a function using an invalid parameter")
		}
	}

	return parameters, nil
}

func evalCallArgPtr(arg functionCallArgument, ctx *ExecutionContext) (*Value, error) {
	if !ctx.enterNested() {
		ctx.leaveNested()
		return nil, ctx.Error(fmt.Sprintf("maximum render recursion depth reached (max is %v)", maxRenderDepth), nil)
	}
	defer ctx.leaveNested()
	return arg.Evaluate(ctx)
}

func evalValueArg(arg functionCallArgument, ctx *ExecutionContext) (Value, error) {
	if !ctx.enterNested() {
		ctx.leaveNested()
		return Value{}, ctx.Error(fmt.Sprintf("maximum render recursion depth reached (max is %v)", maxRenderDepth), nil)
	}
	defer ctx.leaveNested()
	if ve, ok := arg.(valueEvaluator); ok {
		return ve.evaluateVal(ctx)
	}
	pv, err := arg.Evaluate(ctx)
	if err != nil {
		return Value{}, err
	}
	if pv == nil {
		return Value{}, nil
	}
	return *pv, nil
}

// getFnArgType returns the expected type for a function argument at the given index.
func (vr *variableResolver) getFnArgType(t reflect.Type, idx, numArgs int, isVariadic bool) reflect.Type {
	if isVariadic && idx >= t.NumIn()-1 {
		return t.In(numArgs - 1).Elem()
	}
	return t.In(idx)
}

// convertArgToParam converts an evaluated Value to a reflect.Value suitable for function call.
func (vr *variableResolver) convertArgToParam(pv Value, fnArg reflect.Type, idx int, isVariadic bool) (reflect.Value, error) {
	ut := pv.unpackedValue()
	if ut.IsValid() && ut.Type() == fnArg {
		return ut, nil
	}

	// A nil argument becomes the zero value of an interface parameter.
	if pv.IsNil() {
		if fnArg.Kind() == reflect.Interface {
			return reflect.Zero(fnArg), nil
		}
		if isVariadic {
			return reflect.Value{}, fmt.Errorf("function variadic input argument of '%s' must be of type %s or *pongo2.Value (not %T)",
				vr.String(), fnArg.String(), nil)
		}
		return reflect.Value{}, fmt.Errorf("function input argument %d of '%s' must be of type %s or *pongo2.Value (not %T)",
			idx, vr.String(), fnArg.String(), nil)
	}

	if ut.IsValid() && fnArg.Kind() == reflect.Interface && ut.Type().Implements(fnArg) {
		return ut, nil
	}

	// Check type compatibility; interface parameters need a type implementing them.
	iface := pv.Interface()
	argType := reflect.TypeOf(iface)
	if fnArg != argType && (fnArg.Kind() != reflect.Interface || argType == nil || !argType.Implements(fnArg)) {
		if isVariadic {
			return reflect.Value{}, fmt.Errorf("function variadic input argument of '%s' must be of type %s or *pongo2.Value (not %T)",
				vr.String(), fnArg.String(), iface)
		}
		return reflect.Value{}, fmt.Errorf("function input argument %d of '%s' must be of type %s or *pongo2.Value (not %T)",
			idx, vr.String(), fnArg.String(), iface)
	}
	return reflect.ValueOf(iface), nil
}

// callReflectFunc invokes current.Call(parameters); when guardNilEmbed is true,
// it recovers from Go's autogenerated nil embedded receiver wrapper panic.
func callReflectFunc(current reflect.Value, parameters []reflect.Value, guardNilEmbed bool) (values []reflect.Value, recovered bool) {
	if guardNilEmbed {
		defer func() {
			if recover() != nil {
				values = nil
				recovered = true
			}
		}()
	}
	return current.Call(parameters), false
}

// executeCall performs the actual function call and processes the result.
func (vr *variableResolver) executeCall(
	current reflect.Value,
	t reflect.Type,
	parameters []reflect.Value,
	guardNilEmbed bool,
) (reflect.Value, bool, error) {
	values, recovered := callReflectFunc(current, parameters, guardNilEmbed)
	if recovered {
		return reflect.Value{}, false, nil
	}
	rv := values[0]

	// Check for error return value
	if t.NumOut() == 2 {
		if e := values[1].Interface(); e != nil {
			err, ok := e.(error)
			if !ok {
				return reflect.Value{}, false, fmt.Errorf("the second return value is not an error")
			}
			if err != nil {
				return reflect.Value{}, false, err
			}
		}
	}

	v := valueFromReflect(rv)
	return v.val, v.safe, nil
}

func (vr *variableResolver) Evaluate(ctx *ExecutionContext) (*Value, error) {
	value, err := vr.resolve(ctx)
	if err != nil {
		return valueNil, ctx.wrapError(err, vr.locationToken)
	}
	return value, nil
}

func (vr *variableResolver) evaluateVal(ctx *ExecutionContext) (Value, error) {
	value, err := vr.resolveVal(ctx)
	if err != nil {
		return Value{}, ctx.wrapError(err, vr.locationToken)
	}
	return value, nil
}

func (v *nodeFilteredVariable) FilterApplied(name string) bool {
	for _, filter := range v.filterChain {
		if filter.name == name {
			return true
		}
	}
	return false
}

func (v *nodeFilteredVariable) Evaluate(ctx *ExecutionContext) (*Value, error) {
	val, err := v.evaluateVal(ctx)
	if err != nil {
		return nil, err
	}
	return &val, nil
}

func (v *nodeFilteredVariable) evaluateVal(ctx *ExecutionContext) (Value, error) {
	if err := ctx.countSteps(len(v.filterChain)); err != nil {
		return Value{}, err
	}
	val, err := evalValue(v.resolver, ctx)
	if err != nil {
		return Value{}, err
	}

	for _, filter := range v.filterChain {
		val, err = filter.executeVal(val, ctx)
		if err != nil {
			return Value{}, err
		}
	}

	return val, nil
}

func (v *nodeFilteredVariable) writeTo(ctx *ExecutionContext, writer TemplateWriter) error {
	if err := ctx.countSteps(len(v.filterChain)); err != nil {
		return err
	}
	val, err := evalValue(v.resolver, ctx)
	if err != nil {
		return err
	}

	lastIdx := len(v.filterChain) - 1
	for _, filter := range v.filterChain[:lastIdx] {
		val, err = filter.executeVal(val, ctx)
		if err != nil {
			return err
		}
	}

	last := v.filterChain[lastIdx]
	if last.isEscape && ctx.template.set.getCustomEscape() == nil && !ctx.template.set.isFilterReplaced(last.name) && ctx.render.limits.MaxValueBytes == 0 {
		if last.parameter != nil {
			if _, err := evalValue(last.parameter, ctx); err != nil {
				return err
			}
		}
		s := val.String()
		if s == "" {
			return nil
		}
		return writeEscapedHTML(writer, s)
	}
	// The value size limit is only checked by executeVal's general path.
	if last.strFilter != nil && !ctx.template.set.isFilterReplaced(last.name) && ctx.render.limits.MaxValueBytes == 0 {
		clearSafe := false
		if !ctx.Autoescape && last.isAutoescaping {
			clearSafe = !val.isMarkedSafe()
			val.safe = true
		}
		var param Value
		if last.parameter != nil {
			param, err = evalValue(last.parameter, ctx)
			if err != nil {
				return err
			}
		}
		s, safe, err := last.strFilter(val, param)
		if err != nil {
			return updateErrorToken(err, ctx.template, last.token)
		}
		if clearSafe {
			safe = false
		}
		return writeStringValue(ctx, writer, s, safe)
	}

	val, err = last.executeVal(val, ctx)
	if err != nil {
		return err
	}
	return writeValue(ctx, writer, val)
}

// "[" [expr {, expr}] "]"
func (p *Parser) parseArray() (IEvaluator, error) {
	resolver := &variableResolver{
		locationToken: p.Current(),
		isArray:       true,
	}
	p.Consume() // We consume '['

	// We allow an empty list, so check for a closing bracket.
	if p.Match(TokenSymbol, "]") != nil {
		return resolver, nil
	}

	// parsing an array declaration with at least one expression
	for {
		if p.Remaining() == 0 {
			return nil, p.Error("Unexpected EOF, unclosed array list.", p.lastToken)
		}

		// No closing bracket, so we're parsing an expression
		exprArg, err := p.ParseExpression()
		if err != nil {
			return nil, err
		}

		resolver.parts = append(resolver.parts, &variablePart{
			typ:       varTypeArray,
			subscript: exprArg,
		})

		if p.Match(TokenSymbol, "]") != nil {
			// If there's a closing bracket after an expression, we will stop parsing the arguments
			break
		}

		// If there's NO closing bracket, there MUST be an comma
		if p.Match(TokenSymbol, ",") == nil {
			return nil, p.Error("Missing comma or closing bracket after argument.", p.Current())
		}
	}

	return resolver, nil
}

func (p *Parser) parseNumberLiteral(sign int, numToken *Token, locToken *Token) (IEvaluator, error) {
	// One exception to the rule that we don't have float64 literals is at the beginning
	// of an expression (or a variable name). Since we know we started with an integer
	// which can't obviously be a variable name, we can check whether the first number
	// is followed by dot (and then a number again). If so we're converting it to a float64.
	if p.Match(TokenSymbol, ".") != nil {
		t2 := p.MatchType(TokenNumber)
		if t2 == nil {
			return nil, p.Error("Expected a number after the '.'.", nil)
		}
		f, err := strconv.ParseFloat(fmt.Sprintf("%s.%s", numToken.Val, t2.Val), 64)
		if err != nil {
			return nil, p.Error(err.Error(), locToken)
		}
		val := float64(sign) * f
		return &floatResolver{locationToken: locToken, val: val, cachedVal: AsValue(val)}, nil
	}
	numStr := numToken.Val
	if sign < 0 {
		numStr = "-" + numStr
	}
	i, err := strconv.Atoi(numStr)
	if err != nil {
		return nil, p.Error(err.Error(), numToken)
	}
	return &intResolver{locationToken: locToken, val: i, cachedVal: asIntValue(i)}, nil
}

// IDENT | IDENT.(IDENT|NUMBER)... | IDENT[expr]... | "[" [ expr {, expr}] "]"
//
//nolint:cyclop,funlen // parser for variable expressions handles many token types
func (p *Parser) parseVariableOrLiteral() (IEvaluator, error) {
	t := p.Current()

	if t == nil {
		return nil, p.Error("Unexpected EOF, expected a number, string, keyword or identifier.", p.lastToken)
	}

	// Is first part a number or a string, there's nothing to resolve (because there's only to return the value then)
	switch t.Typ {
	case TokenNumber:
		p.Consume()
		return p.parseNumberLiteral(1, t, t)
	case TokenString:
		p.Consume()
		return newStringResolver(t, t.Val), nil
	case TokenKeyword:
		p.Consume()
		switch t.Val {
		case "true":
			return &boolResolver{
				locationToken: t,
				val:           true,
				cachedVal:     valueTrue,
			}, nil
		case "false":
			return &boolResolver{
				locationToken: t,
				val:           false,
				cachedVal:     valueFalse,
			}, nil
		default:
			return nil, p.Error("This keyword is not allowed here.", nil)
		}
	case TokenSymbol:
		if t.Val == "[" {
			// Parsing an array literal [expr {, expr}]
			return p.parseArray()
		}
		if t.Val == "-" || t.Val == "+" {
			// Signed number literal (e.g. filter arguments like |add:+3 or |add:-1.5)
			sign := 1
			if t.Val == "-" {
				sign = -1
			}
			p.Consume() // consume sign
			t2 := p.Current()
			if t2 == nil || t2.Typ != TokenNumber {
				return nil, p.Error(fmt.Sprintf("Expected a number after '%s'.", t.Val), t)
			}
			p.Consume() // consume the number
			return p.parseNumberLiteral(sign, t2, t)
		}
	default:
		// Identifiers are resolved below; other tokens are rejected there.
	}

	resolver := &variableResolver{
		locationToken: t,
	}

	if t.Typ != TokenIdentifier {
		// First part of a variable MUST be an identifier
		return nil, p.Error("Expected either a number, string, keyword or identifier.", t)
	}

	resolver.parts = append(resolver.parts, &variablePart{
		typ:  varTypeIdent,
		s:    t.Val,
		sVal: reflect.ValueOf(t.Val),
	})
	p.Consume() // we consumed the first identifier of the variable name

variableLoop:
	for p.Remaining() > 0 {
		if p.Match(TokenSymbol, ".") != nil {
			// Next variable part (can be either NUMBER or IDENT)
			t2 := p.Current()
			if t2 != nil {
				switch t2.Typ {
				case TokenIdentifier:
					resolver.parts = append(resolver.parts, &variablePart{
						typ:  varTypeIdent,
						s:    t2.Val,
						sVal: reflect.ValueOf(t2.Val),
					})
					p.Consume() // consume: IDENT
					continue variableLoop
				case TokenNumber:
					i, err := strconv.Atoi(t2.Val)
					if err != nil {
						return nil, p.Error(err.Error(), t2)
					}
					resolver.parts = append(resolver.parts, &variablePart{
						typ: varTypeInt,
						i:   i,
					})
					p.Consume() // consume: NUMBER
					continue variableLoop
				case TokenNil:
					resolver.parts = append(resolver.parts, &variablePart{
						typ:   varTypeNil,
						isNil: true,
					})
					p.Consume() // consume: NIL
					continue variableLoop
				default:
					return nil, p.Error("This token is not allowed within a variable name.", t2)
				}
			} else {
				// EOF
				return nil, p.Error("Unexpected EOF, expected either IDENTIFIER or NUMBER after DOT.",
					p.lastToken)
			}
		} else if p.Match(TokenSymbol, "[") != nil {
			// Variable subscript
			if p.Remaining() == 0 {
				return nil, p.Error("Unexpected EOF, expected subscript subscript.", p.lastToken)
			}

			exprSubscript, err := p.ParseExpression()
			if err != nil {
				return nil, err
			}
			resolver.parts = append(resolver.parts, &variablePart{
				typ:       varTypeSubscript,
				subscript: exprSubscript,
			})
			if p.Match(TokenSymbol, "]") == nil {
				return nil, p.Error("Missing closing bracket after subscript argument.", nil)
			}
			// A subscript may be followed by more parts, like a[0][1] or a[0].b
			continue variableLoop
		} else if p.Match(TokenSymbol, "(") != nil {
			// Function call
			// FunctionName '(' Comma-separated list of expressions ')'
			part := resolver.parts[len(resolver.parts)-1]
			if part.isFunctionCall {
				part = &variablePart{
					typ:            varTypeCall,
					isFunctionCall: true,
				}
				resolver.parts = append(resolver.parts, part)
			} else {
				part.isFunctionCall = true
			}
			if err := p.parseCallArguments(part); err != nil {
				return nil, err
			}
			// We're done parsing the function call, next variable part
			continue variableLoop
		}

		// No dot, subscript or function call? Then we're done with the variable parsing
		break
	}

	return resolver, nil
}

// parseCallArguments parses the comma-separated arguments of a function call
// into part, up to and including the closing bracket.
func (p *Parser) parseCallArguments(part *variablePart) error {
	names := make(map[string]bool)
	for p.Match(TokenSymbol, ")") == nil {
		if p.Remaining() == 0 {
			return p.Error("Unexpected EOF, expected function call argument list.", p.lastToken)
		}
		if err := p.parseCallArgument(part, names); err != nil {
			return err
		}
		if p.Match(TokenSymbol, ")") != nil {
			return nil
		}
		if p.Match(TokenSymbol, ",") == nil {
			return p.Error("Missing comma or closing bracket after argument.", nil)
		}
	}
	return nil
}

// parseCallArgument parses one positional or name=value argument of a
// function call into part; named arguments must come last, like in Jinja2, and
// have a name that is not in names yet.
func (p *Parser) parseCallArgument(part *variablePart, names map[string]bool) error {
	nameToken := p.PeekType(TokenIdentifier)
	if nameToken == nil || p.PeekN(1, TokenSymbol, "=") == nil {
		if len(part.namedArgs) > 0 {
			return p.Error("Positional argument after named argument.", nil)
		}
		expr, err := p.ParseExpression()
		if err != nil {
			return err
		}
		part.callingArgs = append(part.callingArgs, expr)
		return nil
	}
	if names[nameToken.Val] {
		return p.Error(fmt.Sprintf("Named argument '%s' given more than once.", nameToken.Val), nameToken)
	}
	names[nameToken.Val] = true
	p.ConsumeN(2)
	expr, err := p.ParseExpression()
	if err != nil {
		return err
	}
	part.namedArgs = append(part.namedArgs, namedCallArgument{name: nameToken.Val, value: expr})
	return nil
}

// parseVariableOrLiteralWithFilter parses a variable or literal followed by optional filters.
func (p *Parser) parseVariableOrLiteralWithFilter() (IEvaluator, error) {
	locToken := p.Current()

	// Parse the variable name
	resolver, err := p.parseVariableOrLiteral()
	if err != nil {
		return nil, err
	}

	return p.parseFilterChain(locToken, resolver)
}

// parseFilterChain parses the filters following expr and applies them to it.
func (p *Parser) parseFilterChain(locToken *Token, expr IEvaluator) (IEvaluator, error) {
	var filterChain []*filterCall

	// Parse all the filters
	for p.Match(TokenSymbol, "|") != nil {
		// Parse one single filter
		filter, err := p.parseFilter()
		if err != nil {
			return nil, err
		}

		// Check sandbox filter restriction
		if p.template.set.isFilterBanned(filter.name) {
			return nil, p.Error(fmt.Sprintf("Usage of filter '%s' is not allowed (sandbox restriction active).", filter.name), nil)
		}

		filterChain = append(filterChain, filter)
	}

	if len(filterChain) == 0 {
		return expr, nil
	}

	return &nodeFilteredVariable{
		locationToken: locToken,
		resolver:      expr,
		filterChain:   filterChain,
	}, nil
}

func (p *Parser) parseVariableElement() (INode, error) {
	node := &nodeVariable{
		locationToken: p.Current(),
	}

	p.Consume() // consume '{{'

	expr, err := p.ParseExpression()
	if err != nil {
		return nil, err
	}
	node.expr = expr
	node.filtered, _ = expr.(*nodeFilteredVariable)

	if p.Match(TokenSymbol, "}}") == nil {
		return nil, p.Error("'}}' expected", nil)
	}

	return node, nil
}
