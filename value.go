package pongo2

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
)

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
	return &Value{
		val: reflect.ValueOf(i),
	}
}

// AsSafeValue works like AsValue, but does not apply the 'escape' filter.
func AsSafeValue(i any) *Value {
	return &Value{
		val:  reflect.ValueOf(i),
		safe: true,
	}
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
		if !v.val.IsValid() || !v.val.CanInterface() {
			return false
		}
		switch inner := v.val.Interface().(type) {
		case *Value:
			v = inner
		case *tagCycleValue:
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

func (v *Value) getResolvedValue() reflect.Value {
	rv := v.val
	// Unwrap pointers and interfaces to get to the underlying value
	for rv.IsValid() && (rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface) {
		rv = rv.Elem()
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
	_, ok := v.Interface().(time.Time)
	return ok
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

	if t, ok := v.Interface().(fmt.Stringer); ok {
		return t.String()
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
		return fmt.Sprintf("%f", rv.Float())
	case reflect.Bool:
		if v.Bool() {
			return "True"
		}
		return "False"
	default:
		logf("Value.String() not implemented for type: %s\n", rv.Kind().String())
		return rv.String()
	}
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
		return int(rv.Float())
	case reflect.String:
		// Try to convert from string to int (base 10)
		f, err := strconv.ParseFloat(rv.String(), 64)
		if err != nil {
			return 0
		}
		return int(f)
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
	tm, ok := v.Interface().(time.Time)
	if ok {
		return tm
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
			return AsValue(0)
		}
		return AsValue(1)
	case reflect.Float32, reflect.Float64:
		if v.Float() != 0.0 {
			return AsValue(float64(0.0))
		}
		return AsValue(float64(1.0))
	case reflect.Array, reflect.Chan, reflect.Map, reflect.Slice, reflect.String:
		return AsValue(rv.Len() == 0)
	case reflect.Bool:
		return AsValue(!rv.Bool())
	case reflect.Struct:
		return AsValue(false)
	default:
		logf("Value.IsTrue() not available for type: %s\n", rv.Kind().String())
		return AsValue(true)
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
		runes := []rune(rv.String())
		return len(runes)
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
		runes := []rune(rv.String())
		length := len(runes)
		i = max(i, 0)
		j = max(j, i)
		j = min(j, length)
		i = min(i, j)
		return AsValue(string(runes[i:j]))
	default:
		logf("Value.Slice() not available for type: %s\n", rv.Kind().String())
		return AsValue(nil)
	}
}

// Index gets the i-th item of an array, slice or string. Otherwise
// it will return NIL.
func (v *Value) Index(i int) *Value {
	rv := v.getResolvedValue()
	switch rv.Kind() {
	case reflect.Array, reflect.Slice:
		if i < 0 || i >= rv.Len() {
			return AsValue(nil)
		}
		return AsValue(rv.Index(i).Interface())
	case reflect.String:
		runes := []rune(rv.String())
		if i < 0 || i >= len(runes) {
			return AsValue("")
		}
		return AsValue(string(runes[i]))
	default:
		logf("Value.Index() not available for type: %s\n", rv.Kind().String())
		return AsValue(nil)
	}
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
		// We can't check against invalid types
		if !other.val.IsValid() {
			return false
		}
		otherResolved := other.getResolvedValue()
		// Ensure that map key type is equal to the resolved other type.
		if baseValue.Type().Key() != otherResolved.Type() {
			return false
		}

		mapValue := baseValue.MapIndex(otherResolved)
		return mapValue.IsValid()
	case reflect.String:
		return strings.Contains(baseValue.String(), other.String())

	case reflect.Slice, reflect.Array:
		for i := 0; i < baseValue.Len(); i++ {
			item := baseValue.Index(i)
			if other.EqualValueTo(AsValue(item.Interface())) {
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
		return AsValue(nil)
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
			mapKey = reflect.ValueOf(keyStr)
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			mapKey = reflect.ValueOf(key.Integer()).Convert(mapKeyType)
		default:
			// Try direct conversion if the key type matches
			keyResolved := key.getResolvedValue()
			if keyResolved.IsValid() && keyResolved.Type().ConvertibleTo(mapKeyType) {
				mapKey = keyResolved.Convert(mapKeyType)
			} else {
				return AsValue(nil)
			}
		}

		val := rv.MapIndex(mapKey)
		if val.IsValid() {
			return &Value{val: val}
		}
		return AsValue(nil)

	case reflect.Struct:
		field := exportedFieldByName(rv, key.String())
		if field.IsValid() {
			return &Value{val: field}
		}
		return AsValue(nil)

	default:
		return AsValue(nil)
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
// the empty function (function's second argument) will be called.
func (v *Value) Iterate(fn func(idx, count int, key, value *Value) bool, empty func()) {
	v.IterateOrder(fn, empty, false, false)
}

// IterateOrder behaves like Value.Iterate, but can iterate through an array/slice/string in reverse. Does
// not affect the iteration through a map because maps don't have any particular order.
// However, you can force an order using the `sorted` keyword (and even use `reversed sorted`).
func (v *Value) IterateOrder(fn func(idx, count int, key, value *Value) bool, empty func(), reverse bool, sorted bool) {
	rv := v.getResolvedValue()
	switch rv.Kind() {
	case reflect.Map:
		keys := sortedKeys(rv.MapKeys())
		if sorted {
			if reverse {
				sort.Sort(sort.Reverse(keys))
			} else {
				sort.Sort(keys)
			}
		}
		keyLen := len(keys)
		for idx, key := range keys {
			value := rv.MapIndex(key)
			if !fn(idx, keyLen, &Value{val: key}, &Value{val: value}) {
				return
			}
		}
		if keyLen == 0 {
			empty()
		}
		return // done
	case reflect.Array, reflect.Slice:
		var items valuesList

		itemCount := rv.Len()
		for i := range itemCount {
			items = append(items, &Value{val: rv.Index(i)})
		}

		if sorted {
			if reverse {
				sort.Sort(sort.Reverse(items))
			} else {
				sort.Sort(items)
			}
		} else {
			if reverse {
				for i := 0; i < itemCount/2; i++ {
					items[i], items[itemCount-1-i] = items[itemCount-1-i], items[i]
				}
			}
		}

		if len(items) > 0 {
			for idx, item := range items {
				if !fn(idx, itemCount, item, nil) {
					return
				}
			}
		} else {
			empty()
		}
		return // done
	case reflect.String:
		rs := []rune(rv.String())
		charCount := len(rs)

		if charCount > 0 {
			if sorted {
				sort.SliceStable(rs, func(i, j int) bool {
					return rs[i] < rs[j]
				})
			}

			if reverse {
				for i, j := 0, charCount-1; i < j; i, j = i+1, j-1 {
					rs[i], rs[j] = rs[j], rs[i]
				}
			}

			for i := range charCount {
				if !fn(i, charCount, &Value{val: reflect.ValueOf(string(rs[i]))}, nil) {
					return
				}
			}
		} else {
			empty()
		}
		return // done
	default:
		logf("Value.Iterate() not available for type: %s\n", rv.Kind().String())
	}
	empty()
}

// Interface gives you access to the underlying value.
func (v *Value) Interface() any {
	if v.val.IsValid() {
		return v.val.Interface()
	}
	return nil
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
		return v.Integer() == other.Integer()
	}
	if v.IsTime() && other.IsTime() {
		return v.Time().Equal(other.Time())
	}
	// Handle nil/undefined values (see issue #341)
	// Two nil values are considered equal
	if !v.val.IsValid() && !other.val.IsValid() {
		return true
	}
	// One nil and one non-nil are not equal
	if !v.val.IsValid() || !other.val.IsValid() {
		return false
	}
	// Note: reflect.Value.Equal() and Value.Comparable() (Go 1.20+) were considered
	// but benchmarking showed they are slower. Type().Comparable() and
	// Interface() == Interface() is faster due to Go's interface comparison optimization.
	return v.val.CanInterface() && other.val.CanInterface() &&
		v.val.Type().Comparable() && other.val.Type().Comparable() &&
		v.Interface() == other.Interface()
}

type sortedKeys []reflect.Value

func (sk sortedKeys) Len() int {
	return len(sk)
}

func (sk sortedKeys) Less(i, j int) bool {
	vi := &Value{val: sk[i]}
	vj := &Value{val: sk[j]}
	switch {
	case vi.IsNumber() && vj.IsNumber():
		return vi.Float() < vj.Float()
	default:
		return vi.String() < vj.String()
	}
}

func (sk sortedKeys) Swap(i, j int) {
	sk[i], sk[j] = sk[j], sk[i]
}

type valuesList []*Value

func (vl valuesList) Len() int {
	return len(vl)
}

func (vl valuesList) Less(i, j int) bool {
	vi := vl[i]
	vj := vl[j]
	switch {
	case vi.IsNumber() && vj.IsNumber():
		return vi.Float() < vj.Float()
	default:
		return vi.String() < vj.String()
	}
}

func (vl valuesList) Swap(i, j int) {
	vl[i], vl[j] = vl[j], vl[i]
}
