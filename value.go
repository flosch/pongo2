package pongo2

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	minCachedInt = -16
	maxCachedInt = 256
)

var (
	valueNil       = &Value{}
	valueTrue      = &Value{val: reflect.ValueOf(true)}
	valueFalse     = &Value{val: reflect.ValueOf(false)}
	valueEmpty     = &Value{val: reflect.ValueOf("")}
	valueSafeEmpty = &Value{val: reflect.ValueOf(""), safe: true}
	valueStrS      = &Value{val: reflect.ValueOf("s")}

	cachedIntValues [maxCachedInt - minCachedInt + 1]Value

	typeOfStringer         = reflect.TypeFor[fmt.Stringer]()
	typeOfTime             = reflect.TypeFor[time.Time]()
	typeOfTagCycleValuePtr = reflect.TypeFor[*tagCycleValue]()
)

func init() {
	for i := minCachedInt; i <= maxCachedInt; i++ {
		cachedIntValues[i-minCachedInt] = Value{val: reflect.ValueOf(i)}
	}
}

func asBoolValue(b bool) *Value {
	if b {
		return valueTrue
	}
	return valueFalse
}

func asIntValue(n int) *Value {
	if n >= minCachedInt && n <= maxCachedInt {
		return &cachedIntValues[n-minCachedInt]
	}
	return &Value{val: reflect.ValueOf(n)}
}

// Value wraps any Go value for use in templates and tracks whether it is marked safe.
type Value struct {
	val  reflect.Value
	safe bool // used to indicate whether a Value needs explicit escaping in the template
}

// AsValue converts any given value to a pongo2.Value
// Usually being used within own functions passed to a template
// through a Context or within filter functions.
//
// Example:
//
//	AsValue("my string")
func AsValue(i any) *Value {
	if i == nil {
		return valueNil
	}
	switch v := i.(type) {
	case *Value:
		if v == nil {
			return valueNil
		}
		return v
	case Value:
		return &v
	case bool:
		return asBoolValue(v)
	case int:
		return asIntValue(v)
	case string:
		if v == "" {
			return valueEmpty
		}
	}
	return &Value{
		val: reflect.ValueOf(i),
	}
}

// AsSafeValue works like AsValue, but does not apply the 'escape' filter.
func AsSafeValue(i any) *Value {
	switch v := i.(type) {
	case *Value:
		if v == nil {
			return &Value{safe: true}
		}
		return &Value{val: v.val, safe: true}
	case Value:
		return &Value{val: v.val, safe: true}
	case string:
		if v == "" {
			return valueSafeEmpty
		}
	}
	return &Value{
		val:  reflect.ValueOf(i),
		safe: true,
	}
}

// valueFromReflect unwraps any nested interfaces and *Value wrappers from rv,
// preserving whether any wrapper was marked safe.
func valueFromReflect(rv reflect.Value) Value {
	var safe bool
	for depth := 0; depth < maxDerefDepth && rv.IsValid(); depth++ {
		if rv.Kind() == reflect.Interface {
			rv = rv.Elem()
			continue
		}
		if rv.Type() == typeOfValuePtr && rv.CanInterface() {
			vp := rv.Interface().(*Value)
			if vp == nil {
				return Value{}
			}
			if vp.safe {
				safe = true
			}
			rv = vp.val
			continue
		}
		break
	}
	return Value{val: rv, safe: safe}
}

func (v *Value) unpackedValue() reflect.Value {
	return unwrapCycle(v.val)
}

// unwrapCycle returns the value rv holds, which is the current value for the
// variable of a {% cycle ... as name %} tag.
func unwrapCycle(rv reflect.Value) reflect.Value {
	for range maxDerefDepth {
		if !rv.IsValid() {
			break
		}
		if rv.Kind() == reflect.Interface {
			rv = rv.Elem()
			continue
		}
		if rv.Type() != typeOfTagCycleValuePtr {
			break
		}
		cv := rv.Interface().(*tagCycleValue)
		if cv == nil || cv.value == nil {
			return reflect.Value{}
		}
		rv = cv.value.val
	}
	return rv
}

// maxSafeUnwrapDepth bounds the wrapper chain isMarkedSafe inspects, so
// self-referencing cycle values cannot make it loop forever.
const maxSafeUnwrapDepth = 16

// isMarkedSafe reports whether v, or a *Value or cycle value it wraps, is
// marked safe and must therefore not be autoescaped.
func (v *Value) isMarkedSafe() bool {
	for depth := 0; v != nil && depth < maxSafeUnwrapDepth; depth++ {
		if v.safe {
			return true
		}
		rv := v.val
		if rv.IsValid() && rv.Kind() == reflect.Interface {
			rv = rv.Elem()
		}
		if !rv.IsValid() || rv.Kind() != reflect.Pointer || !rv.CanInterface() {
			return false
		}
		switch rv.Type() {
		case typeOfValuePtr:
			v = rv.Interface().(*Value)
		case typeOfTagCycleValuePtr:
			inner := rv.Interface().(*tagCycleValue)
			if inner == nil {
				return false
			}
			v = inner.value
		default:
			return false
		}
	}
	return false
}

// maxDerefDepth bounds pointer/interface dereferencing so cyclic pointers
// cannot cause an infinite loop.
const maxDerefDepth = 64

func (v *Value) getResolvedValue() reflect.Value {
	rv := v.val
	// Unwrap interfaces, *Value wrappers, and pointers to get to the underlying value.
	for depth := 0; depth < maxDerefDepth && rv.IsValid(); depth++ {
		if rv.Kind() == reflect.Interface {
			rv = rv.Elem()
			continue
		}
		if rv.Type() == typeOfValuePtr && rv.CanInterface() {
			vp := rv.Interface().(*Value)
			if vp == nil {
				return reflect.Value{}
			}
			rv = vp.val
			continue
		}
		if rv.Kind() == reflect.Pointer {
			if rv.Type() == typeOfTagCycleValuePtr {
				inner := unwrapCycle(rv)
				if inner.IsValid() && inner.Type() == typeOfTagCycleValuePtr {
					return reflect.Value{} // refers to itself
				}
				rv = inner
				continue
			}
			rv = rv.Elem()
			continue
		}
		break
	}
	return rv
}

// IsString checks whether the underlying value is a string
func (v *Value) IsString() bool {
	return v.getResolvedValue().Kind() == reflect.String
}

// IsBool checks whether the underlying value is a bool
func (v *Value) IsBool() bool {
	return v.getResolvedValue().Kind() == reflect.Bool
}

// IsFloat checks whether the underlying value is a float
func (v *Value) IsFloat() bool {
	kind := v.getResolvedValue().Kind()
	return kind == reflect.Float32 || kind == reflect.Float64
}

// IsInteger checks whether the underlying value is an integer
func (v *Value) IsInteger() bool {
	kind := v.getResolvedValue().Kind()
	return kind == reflect.Int ||
		kind == reflect.Int8 ||
		kind == reflect.Int16 ||
		kind == reflect.Int32 ||
		kind == reflect.Int64 ||
		kind == reflect.Uint ||
		kind == reflect.Uint8 ||
		kind == reflect.Uint16 ||
		kind == reflect.Uint32 ||
		kind == reflect.Uint64
}

// IsNumber checks whether the underlying value is either an integer
// or a float.
func (v *Value) IsNumber() bool {
	return v.IsInteger() || v.IsFloat()
}

// IsTime checks whether the underlying value is a time.Time.
func (v *Value) IsTime() bool {
	rv := v.getResolvedValue()
	return rv.IsValid() && rv.Type() == typeOfTime
}

// IsNil checks whether the underlying value is NIL
func (v *Value) IsNil() bool {
	// fmt.Printf("%+v\n", v.getResolvedValue().Type().String())
	return !v.getResolvedValue().IsValid()
}

// String returns a string for the underlying value. If this value is not
// of type string, pongo2 tries to convert it. Currently the following
// types for underlying values are supported:
//
//  1. string
//  2. int/uint (any size)
//  3. float (any precision)
//  4. bool
//  5. time.Time
//  6. String() will be called on the underlying value if provided
//
// NIL values will lead to an empty string. Unsupported types are leading
// to their respective type name.
func (v *Value) String() string {
	if v.IsNil() {
		return ""
	}

	ut := v.unpackedValue()
	if ut.IsValid() && ut.CanInterface() && ut.Type().NumMethod() > 0 && ut.Type().Implements(typeOfStringer) {
		return safeStringer(ut)
	}

	rv := v.getResolvedValue()
	switch rv.Kind() {
	case reflect.String:
		return rv.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.FormatUint(rv.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(rv.Float(), 'f', 6, 64)
	case reflect.Bool:
		if rv.Bool() {
			return "True"
		}
		return "False"
	default:
		logf("Value.String() not implemented for type: %s\n", rv.Kind().String())
		return rv.String()
	}
}

// safeStringer calls ut.Interface().(fmt.Stringer).String(), guarding against
// the Go runtime wrapper panic when a struct (or pointer to struct) embeds a
// nil pointer or nil interface whose type promotes a String() method.
func safeStringer(ut reflect.Value) (out string) {
	sv := ut
	for depth := 0; depth < maxDerefDepth && sv.IsValid(); depth++ {
		if sv.Kind() == reflect.Pointer || sv.Kind() == reflect.Interface {
			if sv.IsNil() {
				break
			}
			sv = sv.Elem()
			continue
		}
		break
	}
	if sv.IsValid() && sv.Kind() == reflect.Struct && hasNilEmbeddedValueStringer(sv, 0) {
		defer func() {
			if recover() != nil {
				out = ""
			}
		}()
	}
	return ut.Interface().(fmt.Stringer).String()
}

// hasNilEmbeddedValueStringer reports whether struct value v has a nil
// anonymous pointer or interface field (directly or through nested embedded
// structs, including typed nil pointers inside embedded interfaces) whose type
// implements fmt.Stringer.
func hasNilEmbeddedValueStringer(v reflect.Value, depth int) bool {
	if depth >= maxDerefDepth || v.Kind() != reflect.Struct {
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
				if sf.Type.Elem().Implements(typeOfStringer) {
					return true
				}
				continue
			}
			if fv.Elem().Kind() == reflect.Struct && hasNilEmbeddedValueStringer(fv.Elem(), depth+1) {
				return true
			}
		case reflect.Interface:
			if fv.IsNil() {
				if sf.Type.Implements(typeOfStringer) {
					return true
				}
				continue
			}
			ev := fv.Elem()
			for d := depth + 1; d < maxDerefDepth && ev.IsValid() && (ev.Kind() == reflect.Pointer || ev.Kind() == reflect.Interface); d++ {
				if ev.IsNil() {
					if ev.Type().Implements(typeOfStringer) {
						return true
					}
					ev = reflect.Value{}
					break
				}
				ev = ev.Elem()
			}
			if ev.IsValid() && ev.Kind() == reflect.Struct && hasNilEmbeddedValueStringer(ev, depth+1) {
				return true
			}
		case reflect.Struct:
			if hasNilEmbeddedValueStringer(fv, depth+1) {
				return true
			}
		default:
			// Non-struct, non-pointer, non-interface anonymous fields cannot be nil.
		}
	}
	return false
}

// floatToInt converts f to int, returning 0 for NaN/Inf and clamping
// out-of-range magnitudes instead of triggering architecture-dependent overflow.
func floatToInt(f float64) int {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	if f >= float64(math.MaxInt) {
		return math.MaxInt
	}
	if f <= float64(math.MinInt) {
		return math.MinInt
	}
	return int(f)
}

// Integer returns the underlying value as an integer (converts the underlying
// value, if necessary). If it's not possible to convert the underlying value,
// it will return 0.
func (v *Value) Integer() int {
	rv := v.getResolvedValue()
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return int(rv.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		u := rv.Uint()
		if u > math.MaxInt {
			return math.MaxInt
		}
		return int(u)
	case reflect.Float32, reflect.Float64:
		return floatToInt(rv.Float())
	case reflect.String:
		s := rv.String()
		if i, err := strconv.ParseInt(s, 10, 64); err == nil {
			return int(i)
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0
		}
		return floatToInt(f)
	default:
		logf("Value.Integer() not available for type: %s\n", rv.Kind().String())
		return 0
	}
}

// Float returns the underlying value as a float (converts the underlying
// value, if necessary). If it's not possible to convert the underlying value,
// it will return 0.0.
func (v *Value) Float() float64 {
	rv := v.getResolvedValue()
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(rv.Uint())
	case reflect.Float32, reflect.Float64:
		return rv.Float()
	case reflect.String:
		// Try to convert from string to float64 (base 10)
		f, err := strconv.ParseFloat(rv.String(), 64)
		if err != nil {
			return 0.0
		}
		return f
	default:
		logf("Value.Float() not available for type: %s\n", rv.Kind().String())
		return 0.0
	}
}

// Bool returns the underlying value as bool. If the value is not bool, false
// will always be returned. If you're looking for true/false-evaluation of the
// underlying value, have a look on the IsTrue()-function.
func (v *Value) Bool() bool {
	rv := v.getResolvedValue()
	switch rv.Kind() {
	case reflect.Bool:
		return rv.Bool()
	default:
		logf("Value.Bool() not available for type: %s\n", rv.Kind().String())
		return false
	}
}

// Time returns the underlying value as time.Time.
// If the underlying value is not a time.Time, it returns the zero value of time.Time.
func (v *Value) Time() time.Time {
	rv := v.getResolvedValue()
	if rv.IsValid() && rv.Type() == typeOfTime && rv.CanInterface() {
		return rv.Interface().(time.Time)
	}
	return time.Time{}
}

// IsTrue tries to evaluate the underlying value the Pythonic-way:
//
// Returns TRUE in one the following cases:
//
//   - int != 0
//   - uint != 0
//   - float != 0.0
//   - len(array/chan/map/slice/string) > 0
//   - bool == true
//   - underlying value is a struct
//
// Otherwise returns always FALSE.
func (v *Value) IsTrue() bool {
	rv := v.getResolvedValue()
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int() != 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return rv.Uint() != 0
	case reflect.Float32, reflect.Float64:
		return rv.Float() != 0
	case reflect.Array, reflect.Chan, reflect.Map, reflect.Slice, reflect.String:
		return rv.Len() > 0
	case reflect.Bool:
		return rv.Bool()
	case reflect.Struct:
		return true // struct instance is always true
	default:
		logf("Value.IsTrue() not available for type: %s\n", rv.Kind().String())
		return false
	}
}

// Negate tries to negate the underlying value. It's mainly used for
// the NOT-operator and in conjunction with a call to
// return_value.IsTrue() afterwards.
//
// Example:
//
//	AsValue(1).Negate().IsTrue() == false
func (v *Value) Negate() *Value {
	rv := v.getResolvedValue()
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if v.Integer() != 0 {
			return asIntValue(0)
		}
		return asIntValue(1)
	case reflect.Float32, reflect.Float64:
		if v.Float() != 0.0 {
			return AsValue(float64(0.0))
		}
		return AsValue(float64(1.0))
	case reflect.Array, reflect.Chan, reflect.Map, reflect.Slice, reflect.String:
		return asBoolValue(rv.Len() == 0)
	case reflect.Bool:
		return asBoolValue(!rv.Bool())
	case reflect.Struct:
		return valueFalse
	default:
		logf("Value.IsTrue() not available for type: %s\n", rv.Kind().String())
		return valueTrue
	}
}

// Len returns the length for an array, chan, map, slice or string.
// Otherwise it will return 0.
func (v *Value) Len() int {
	rv := v.getResolvedValue()
	switch rv.Kind() {
	case reflect.Array, reflect.Chan, reflect.Map, reflect.Slice:
		return rv.Len()
	case reflect.String:
		return utf8.RuneCountInString(rv.String())
	default:
		logf("Value.Len() not available for type: %s\n", rv.Kind().String())
		return 0
	}
}

// Slice slices an array, slice or string. Otherwise it will
// return nil.
func (v *Value) Slice(i, j int) *Value {
	rv := v.getResolvedValue()
	switch rv.Kind() {
	case reflect.Array, reflect.Slice:
		length := rv.Len()
		i = max(i, 0)
		j = max(j, i)
		j = min(j, length)
		i = min(i, j)
		if rv.Kind() == reflect.Array && !rv.CanAddr() {
			// reflect can only slice addressable arrays, so slice a copy.
			cp := reflect.New(rv.Type()).Elem()
			cp.Set(rv)
			rv = cp
		}
		return AsValue(rv.Slice(i, j).Interface())
	case reflect.String:
		return AsValue(sliceRunes(rv.String(), i, j))
	default:
		logf("Value.Slice() not available for type: %s\n", rv.Kind().String())
		return valueNil
	}
}

// sliceRunes returns the rune range [i, j), clamped to the input.
func sliceRunes(s string, i, j int) string {
	i = max(i, 0)
	if j <= i {
		return ""
	}

	start, end := len(s), len(s)
	index := 0
	for offset := range s {
		if index == j {
			end = offset
			break
		}
		if index == i {
			start = offset
		}
		index++
	}

	selected := s[start:end]
	if !utf8.ValidString(selected) {
		// Keep the same replacement-rune behavior as converting the full input.
		return string([]rune(selected))
	}
	// A small result should not hold the entire input in memory.
	return strings.Clone(selected)
}

// Index gets the i-th item of an array, slice or string. Otherwise
// it will return NIL.
func (v *Value) Index(i int) *Value {
	rv := v.getResolvedValue()
	switch rv.Kind() {
	case reflect.Array, reflect.Slice:
		if i < 0 || i >= rv.Len() {
			return valueNil
		}
		item := valueFromReflect(rv.Index(i))
		return &item
	case reflect.String:
		r, ok := runeAt(rv.String(), i)
		if !ok {
			return valueEmpty
		}
		return AsValue(string(r))
	default:
		logf("Value.Index() not available for type: %s\n", rv.Kind().String())
		return valueNil
	}
}

// runeAt returns the character at index i of s, if there is one.
func runeAt(s string, i int) (rune, bool) {
	if i < 0 || i >= len(s) {
		return 0, false
	}
	for _, r := range s {
		if i == 0 {
			return r, true
		}
		i--
	}
	return 0, false
}

// Contains checks whether the underlying value (which must be of type struct, map,
// string, array or slice) contains of another Value (e. g. used to check
// whether a struct contains of a specific field or a map contains a specific key).
//
// Example:
//
//	AsValue("Hello, World!").Contains(AsValue("World")) == true
func (v *Value) Contains(other *Value) bool {
	baseValue := v.getResolvedValue()
	switch baseValue.Kind() {
	case reflect.Struct:
		return exportedFieldByName(baseValue, other.String()).IsValid()
	case reflect.Map:
		// We can't check against invalid or unhashable types.
		if !other.val.IsValid() {
			return false
		}
		otherResolved := other.getResolvedValue()
		if !otherResolved.IsValid() || !otherResolved.Comparable() {
			return false
		}
		// Match assignable keys (including interface map keys), defined string
		// keys, and range-checked integer keys across widths/signedness.
		mapKey, ok := convertMapKey(otherResolved, baseValue.Type().Key())
		if !ok {
			return false
		}

		mapValue := baseValue.MapIndex(mapKey)
		return mapValue.IsValid()
	case reflect.String:
		// Nothing is not a substring, although it converts to "".
		return !other.IsNil() && strings.Contains(baseValue.String(), other.String())

	case reflect.Slice, reflect.Array:
		for i := 0; i < baseValue.Len(); i++ {
			itemVal := valueFromReflect(baseValue.Index(i))
			if other.EqualValueTo(&itemVal) {
				return true
			}
		}
		return false

	default:
		logf("Value.Contains() not available for type: %s\n", baseValue.Kind().String())
		return false
	}
}

// CanSlice checks whether the underlying value is of type array, slice or string.
// You normally would use CanSlice() before using the Slice() operation.
func (v *Value) CanSlice() bool {
	switch v.getResolvedValue().Kind() {
	case reflect.Array, reflect.Slice, reflect.String:
		return true
	default:
		return false
	}
}

// IsSliceOrArray returns true if the value is a slice or array (not a string)
func (v *Value) IsSliceOrArray() bool {
	switch v.getResolvedValue().Kind() {
	case reflect.Array, reflect.Slice:
		return true
	default:
		return false
	}
}

// IsMap checks whether the underlying value is a map
func (v *Value) IsMap() bool {
	return v.getResolvedValue().Kind() == reflect.Map
}

// IsStruct checks whether the underlying value is a struct
func (v *Value) IsStruct() bool {
	return v.getResolvedValue().Kind() == reflect.Struct
}

// exportedFieldByName returns the struct field called name, or an invalid value
// if it is missing, unexported or behind a nil embedded pointer.
func exportedFieldByName(v reflect.Value, name string) reflect.Value {
	sf, ok := v.Type().FieldByName(name)
	if !ok {
		return reflect.Value{}
	}
	f, err := v.FieldByIndexErr(sf.Index)
	if err != nil || !f.CanInterface() {
		return reflect.Value{}
	}
	return f
}

// GetItem retrieves a value from a map by key or a field from a struct by name.
// For maps, it attempts to convert the key to the map's key type.
// For structs, it uses the key's string representation as the field name.
// Returns nil Value if the key/field doesn't exist or the type doesn't support item access.
func (v *Value) GetItem(key *Value) *Value {
	if key.IsNil() {
		return valueNil
	}

	rv := v.getResolvedValue()
	switch rv.Kind() {
	case reflect.Map:
		keyStr := key.String()
		mapKeyType := rv.Type().Key()

		// Try to get the map value using appropriate key type
		var mapKey reflect.Value
		switch mapKeyType.Kind() {
		case reflect.String:
			mapKey = reflect.ValueOf(keyStr).Convert(mapKeyType)
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			n, ok := exactInt64(key)
			if !ok || reflect.Zero(mapKeyType).OverflowInt(n) {
				return valueNil
			}
			mapKey = reflect.ValueOf(n).Convert(mapKeyType)
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			u, ok := exactUint64(key)
			if !ok || reflect.Zero(mapKeyType).OverflowUint(u) {
				return valueNil
			}
			mapKey = reflect.ValueOf(u).Convert(mapKeyType)
		default:
			// Try direct conversion if the key type matches and is hashable.
			keyResolved := key.getResolvedValue()
			if !keyResolved.IsValid() || !keyResolved.Comparable() || !keyResolved.Type().ConvertibleTo(mapKeyType) {
				return valueNil
			}
			mapKey = keyResolved.Convert(mapKeyType)
			if !mapKey.Comparable() {
				return valueNil
			}
		}

		val := rv.MapIndex(mapKey)
		if val.IsValid() {
			item := valueFromReflect(val)
			return &item
		}
		return valueNil

	case reflect.Struct:
		field := exportedFieldByName(rv, key.String())
		if field.IsValid() {
			item := valueFromReflect(field)
			return &item
		}
		return valueNil

	default:
		return valueNil
	}
}

// Iterate iterates over a map, array, slice or a string. It calls the
// function's first argument for every value with the following arguments:
//
//	idx      current 0-index
//	count    total amount of items
//	key      *Value for the key or item
//	value    *Value (only for maps, the respective value for a specific key)
//
// If the underlying value has no items or is not one of the types above,
// the empty function (function's second argument) will be called; it may be nil.
func (v *Value) Iterate(fn func(idx, count int, key, value *Value) bool, empty func()) {
	v.IterateOrder(fn, empty, false, false)
}

const iterateChunkSize = 64

// IterateOrder behaves like Value.Iterate, but can iterate through an array/slice/string in reverse. Does
// not affect the iteration through a map because maps don't have any particular order.
// However, you can force an order using the `sorted` keyword (and even use `reversed sorted`).
func (v *Value) IterateOrder(fn func(idx, count int, key, value *Value) bool, empty func(), reverse bool, sorted bool) {
	if empty == nil {
		empty = func() {}
	}
	rv := v.getResolvedValue()
	switch rv.Kind() {
	case reflect.Map:
		iterateMap(rv, fn, empty, reverse, sorted)
		return
	case reflect.Array, reflect.Slice:
		iterateSlice(rv, fn, empty, reverse, sorted)
		return
	case reflect.String:
		iterateString(rv.String(), fn, empty, reverse, sorted)
		return
	default:
		logf("Value.Iterate() not available for type: %s\n", rv.Kind().String())
	}
	empty()
}

func iterateMap(rv reflect.Value, fn func(idx, count int, key, value *Value) bool, empty func(), reverse, sorted bool) {
	keyLen := rv.Len()
	if keyLen == 0 {
		empty()
		return
	}
	if !sorted {
		iter := rv.MapRange()
		var chunk []Value
		offset := 0
		for idx := 0; iter.Next(); idx++ {
			if offset == len(chunk) {
				chunk = make([]Value, min(keyLen-idx, iterateChunkSize)*2)
				offset = 0
			}
			chunk[offset] = valueFromReflect(iter.Key())
			chunk[offset+1] = valueFromReflect(iter.Value())
			kPtr, vPtr := &chunk[offset], &chunk[offset+1]
			offset += 2
			if !fn(idx, keyLen, kPtr, vPtr) {
				return
			}
		}
		return
	}
	keys := sortedKeys(rv.MapKeys())
	if reverse {
		sort.Sort(sort.Reverse(keys))
	} else {
		sort.Sort(keys)
	}
	var chunk []Value
	offset := 0
	for idx, key := range keys {
		if offset == len(chunk) {
			chunk = make([]Value, min(keyLen-idx, iterateChunkSize)*2)
			offset = 0
		}
		chunk[offset] = valueFromReflect(key)
		chunk[offset+1] = valueFromReflect(rv.MapIndex(key))
		kPtr, vPtr := &chunk[offset], &chunk[offset+1]
		offset += 2
		if !fn(idx, keyLen, kPtr, vPtr) {
			return
		}
	}
}

func iterateSlice(rv reflect.Value, fn func(idx, count int, key, value *Value) bool, empty func(), reverse, sorted bool) {
	itemCount := rv.Len()
	if itemCount == 0 {
		empty()
		return
	}
	if !sorted {
		var chunk []Value
		offset := 0
		for i := range itemCount {
			if offset == len(chunk) {
				chunk = make([]Value, min(itemCount-i, iterateChunkSize))
				offset = 0
			}
			srcIdx := i
			if reverse {
				srcIdx = itemCount - 1 - i
			}
			chunk[offset] = valueFromReflect(rv.Index(srcIdx))
			ptr := &chunk[offset]
			offset++
			if !fn(i, itemCount, ptr, nil) {
				return
			}
		}
		return
	}
	vals := make([]Value, itemCount)
	items := make(valuesList, itemCount)
	for i := range itemCount {
		vals[i] = valueFromReflect(rv.Index(i))
		items[i] = &vals[i]
	}
	if reverse {
		sort.Sort(sort.Reverse(items))
	} else {
		sort.Sort(items)
	}
	for idx, item := range items {
		if !fn(idx, itemCount, item, nil) {
			return
		}
	}
}

func iterateString(s string, fn func(idx, count int, key, value *Value) bool, empty func(), reverse, sorted bool) {
	if s == "" {
		empty()
		return
	}
	if !sorted {
		charCount := utf8.RuneCountInString(s)
		var chunk []Value
		offset := 0
		if !reverse {
			pos := 0
			for i := range charCount {
				if offset == len(chunk) {
					chunk = make([]Value, min(charCount-i, iterateChunkSize))
					offset = 0
				}
				r, size := utf8.DecodeRuneInString(s[pos:])
				pos += size
				chunk[offset] = Value{val: reflect.ValueOf(string(r))}
				ptr := &chunk[offset]
				offset++
				if !fn(i, charCount, ptr, nil) {
					return
				}
			}
			return
		}
		pos := len(s)
		for i := range charCount {
			if offset == len(chunk) {
				chunk = make([]Value, min(charCount-i, iterateChunkSize))
				offset = 0
			}
			r, size := utf8.DecodeLastRuneInString(s[:pos])
			pos -= size
			chunk[offset] = Value{val: reflect.ValueOf(string(r))}
			ptr := &chunk[offset]
			offset++
			if !fn(i, charCount, ptr, nil) {
				return
			}
		}
		return
	}
	rs := []rune(s)
	charCount := len(rs)
	sort.SliceStable(rs, func(i, j int) bool {
		return rs[i] < rs[j]
	})
	if reverse {
		for i, j := 0, charCount-1; i < j; i, j = i+1, j-1 {
			rs[i], rs[j] = rs[j], rs[i]
		}
	}
	var chunk []Value
	offset := 0
	for i := range charCount {
		if offset == len(chunk) {
			chunk = make([]Value, min(charCount-i, iterateChunkSize))
			offset = 0
		}
		chunk[offset] = Value{val: reflect.ValueOf(string(rs[i]))}
		ptr := &chunk[offset]
		offset++
		if !fn(i, charCount, ptr, nil) {
			return
		}
	}
}

// Interface gives you access to the underlying value.
func (v *Value) Interface() any {
	rv := v.val
	if rv.IsValid() && rv.Type() == typeOfTagCycleValuePtr {
		rv = unwrapCycle(rv)
	}
	if rv.IsValid() {
		return rv.Interface()
	}
	return nil
}

// isSignedKind reports whether k is a signed integer reflect.Kind.
func isSignedKind(k reflect.Kind) bool {
	switch k {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return true
	default:
		return false
	}
}

// isUnsignedKind reports whether k is an unsigned integer reflect.Kind.
func isUnsignedKind(k reflect.Kind) bool {
	switch k {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return true
	default:
		return false
	}
}

// exactInt64 extracts an exact int64 from an integer or base-10 integer string.
func exactInt64(v *Value) (int64, bool) {
	rv := v.getResolvedValue()
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		u := rv.Uint()
		if u > math.MaxInt64 {
			return 0, false
		}
		return int64(u), true
	case reflect.String:
		n, err := strconv.ParseInt(rv.String(), 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

// exactUint64 extracts an exact uint64 from a non-negative integer or base-10
// unsigned integer string.
func exactUint64(v *Value) (uint64, bool) {
	rv := v.getResolvedValue()
	switch rv.Kind() {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return rv.Uint(), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n := rv.Int()
		if n < 0 {
			return 0, false
		}
		return uint64(n), true
	case reflect.String:
		u, err := strconv.ParseUint(rv.String(), 10, 64)
		return u, err == nil
	default:
		return 0, false
	}
}

// convertMapKey converts a comparable keyVal to a map's keyType if it is
// assignable, a defined string, or an integer that fits in keyType without
// overflow or sign loss.
func convertMapKey(keyVal reflect.Value, keyType reflect.Type) (reflect.Value, bool) {
	if !keyVal.IsValid() || !keyVal.Comparable() {
		return reflect.Value{}, false
	}
	if keyVal.Type().AssignableTo(keyType) {
		return keyVal, true
	}
	switch keyType.Kind() {
	case reflect.String:
		if keyVal.Kind() == reflect.String {
			return keyVal.Convert(keyType), true
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if isSignedKind(keyVal.Kind()) {
			n := keyVal.Int()
			if !reflect.Zero(keyType).OverflowInt(n) {
				return reflect.ValueOf(n).Convert(keyType), true
			}
		} else if isUnsignedKind(keyVal.Kind()) {
			u := keyVal.Uint()
			if u <= math.MaxInt64 && !reflect.Zero(keyType).OverflowInt(int64(u)) {
				return reflect.ValueOf(int64(u)).Convert(keyType), true
			}
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if isUnsignedKind(keyVal.Kind()) {
			u := keyVal.Uint()
			if !reflect.Zero(keyType).OverflowUint(u) {
				return reflect.ValueOf(u).Convert(keyType), true
			}
		} else if isSignedKind(keyVal.Kind()) {
			n := keyVal.Int()
			if n >= 0 && !reflect.Zero(keyType).OverflowUint(uint64(n)) {
				return reflect.ValueOf(uint64(n)).Convert(keyType), true
			}
		}
	default:
		// Non-string, non-integer keys require direct assignability (handled above).
	}
	return reflect.Value{}, false
}

// compareIntegers compares two integer reflect.Values accurately across signed
// and unsigned kinds without precision loss or clamping.
func compareIntegers(a, b reflect.Value) int {
	aUnsigned := isUnsignedKind(a.Kind())
	bUnsigned := isUnsignedKind(b.Kind())
	switch {
	case !aUnsigned && !bUnsigned:
		ai, bi := a.Int(), b.Int()
		if ai < bi {
			return -1
		}
		if ai > bi {
			return 1
		}
		return 0
	case aUnsigned && bUnsigned:
		au, bu := a.Uint(), b.Uint()
		if au < bu {
			return -1
		}
		if au > bu {
			return 1
		}
		return 0
	case aUnsigned:
		bi := b.Int()
		if bi < 0 {
			return 1
		}
		au, bu := a.Uint(), uint64(bi)
		if au < bu {
			return -1
		}
		if au > bu {
			return 1
		}
		return 0
	default:
		ai := a.Int()
		if ai < 0 {
			return -1
		}
		au, bu := uint64(ai), b.Uint()
		if au < bu {
			return -1
		}
		if au > bu {
			return 1
		}
		return 0
	}
}

// EqualValueTo checks whether two values are containing the same value or object (if comparable).
func (v *Value) EqualValueTo(other *Value) bool {
	// Handle numeric comparison: float vs int should compare by value (e.g., 8.0 == 8)
	// Also handles uint vs int comparison (see issue #64)
	if v.IsNumber() && other.IsNumber() {
		// If either is a float, compare as floats
		if v.IsFloat() || other.IsFloat() {
			return v.Float() == other.Float()
		}
		// Both are integers (includes uint vs int)
		return compareIntegers(v.getResolvedValue(), other.getResolvedValue()) == 0
	}
	if v.IsTime() && other.IsTime() {
		return v.Time().Equal(other.Time())
	}
	// Handle nil/undefined and typed nil values (see issue #341).
	vNil, oNil := v.IsNil(), other.IsNil()
	if vNil && oNil {
		return true
	}
	if vNil || oNil {
		return false
	}
	rv1 := v.getResolvedValue()
	rv2 := other.getResolvedValue()
	if rv1.Kind() == reflect.String && rv2.Kind() == reflect.String {
		return rv1.String() == rv2.String()
	}
	if rv1.Kind() == reflect.Bool && rv2.Kind() == reflect.Bool {
		return rv1.Bool() == rv2.Bool()
	}
	return rv1.CanInterface() && rv2.CanInterface() &&
		rv1.Comparable() && rv2.Comparable() &&
		rv1.Interface() == rv2.Interface()
}

// compareValuesLess defines a strict weak ordering for template sorting:
// numbers precede times, which precede all others; integers compare accurately,
// NaN precedes finite floats, times compare chronologically, and others compare
// lexicographically by string representation.
func compareValuesLess(vi, vj *Value) bool {
	ni, nj := vi.IsNumber(), vj.IsNumber()
	if ni != nj {
		return ni
	}
	if ni && nj {
		if vi.IsInteger() && vj.IsInteger() {
			return compareIntegers(vi.getResolvedValue(), vj.getResolvedValue()) < 0
		}
		fi, fj := vi.Float(), vj.Float()
		if math.IsNaN(fi) {
			return !math.IsNaN(fj)
		}
		if math.IsNaN(fj) {
			return false
		}
		return fi < fj
	}
	ti, tj := vi.IsTime(), vj.IsTime()
	if ti != tj {
		return ti
	}
	if ti && tj {
		return vi.Time().Before(vj.Time())
	}
	return vi.String() < vj.String()
}

type sortedKeys []reflect.Value

func (sk sortedKeys) Len() int {
	return len(sk)
}

func (sk sortedKeys) Less(i, j int) bool {
	return compareValuesLess(&Value{val: sk[i]}, &Value{val: sk[j]})
}

func (sk sortedKeys) Swap(i, j int) {
	sk[i], sk[j] = sk[j], sk[i]
}

type valuesList []*Value

func (vl valuesList) Len() int {
	return len(vl)
}

func (vl valuesList) Less(i, j int) bool {
	return compareValuesLess(vl[i], vl[j])
}

func (vl valuesList) Swap(i, j int) {
	vl[i], vl[j] = vl[j], vl[i]
}

// writeEscapedHTML writes s to writer with HTML metacharacters escaped,
// matching htmlEscapeReplacer without intermediate string allocations.
func writeEscapedHTML(writer TemplateWriter, s string) error {
	last := 0
	for i := 0; i < len(s); i++ {
		var esc string
		switch s[i] {
		case '&':
			esc = "&amp;"
		case '>':
			esc = "&gt;"
		case '<':
			esc = "&lt;"
		case '"':
			esc = "&quot;"
		case '\'':
			esc = "&#39;"
		default:
			continue
		}
		if i > last {
			if _, err := writer.WriteString(s[last:i]); err != nil {
				return err
			}
		}
		if _, err := writer.WriteString(esc); err != nil {
			return err
		}
		last = i + 1
	}
	if last < len(s) {
		_, err := writer.WriteString(s[last:])
		return err
	}
	return nil
}

// writeValue renders v directly to writer, applying HTML escaping when autoescape
// is active and v is not marked safe.
func writeValue(ctx *ExecutionContext, writer TemplateWriter, v Value) error {
	needsEscape := ctx.Autoescape && !v.isMarkedSafe()
	if needsEscape {
		if customEscape := ctx.template.set.getCustomEscape(); customEscape != nil {
			vc := v
			escaped, err := customEscape(&vc, valueNil)
			if err != nil {
				return err
			}
			if escaped == nil {
				return nil
			}
			_, err = writer.WriteString(escaped.String())
			return err
		}
	}

	ut := v.unpackedValue()
	if !ut.IsValid() {
		return nil
	}
	if ut.Type().NumMethod() == 0 || !ut.Type().Implements(typeOfStringer) {
		rv := v.getResolvedValue()
		switch rv.Kind() {
		case reflect.String:
			s := rv.String()
			if s == "" {
				return nil
			}
			if needsEscape {
				return writeEscapedHTML(writer, s)
			}
			_, err := writer.WriteString(s)
			return err
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			b := strconv.AppendInt(ctx.numBuf[:0], rv.Int(), 10)
			_, err := writer.Write(b)
			return err
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			b := strconv.AppendUint(ctx.numBuf[:0], rv.Uint(), 10)
			_, err := writer.Write(b)
			return err
		case reflect.Bool:
			if rv.Bool() {
				_, err := writer.WriteString("True")
				return err
			}
			_, err := writer.WriteString("False")
			return err
		case reflect.Float32, reflect.Float64:
			b := strconv.AppendFloat(ctx.numBuf[:0], rv.Float(), 'f', 6, 64)
			_, err := writer.Write(b)
			return err
		default:
			// Nil pointers and unsupported types fall through to v.String().
		}
	}

	s := v.String()
	if s == "" {
		return nil
	}
	if needsEscape {
		return writeEscapedHTML(writer, s)
	}
	_, err := writer.WriteString(s)
	return err
}

func writeStringValue(ctx *ExecutionContext, writer TemplateWriter, s string, safe bool) error {
	needsEscape := ctx.Autoescape && !safe
	if needsEscape {
		if customEscape := ctx.template.set.getCustomEscape(); customEscape != nil {
			escaped, err := customEscape(AsValue(s), valueNil)
			if err != nil {
				return err
			}
			if escaped == nil {
				return nil
			}
			_, err = writer.WriteString(escaped.String())
			return err
		}
	}
	if s == "" {
		return nil
	}
	if needsEscape {
		return writeEscapedHTML(writer, s)
	}
	_, err := writer.WriteString(s)
	return err
}
