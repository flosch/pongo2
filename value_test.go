package pongo2

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func TestValueIterate(t *testing.T) {
	t.Run("array iteration", func(t *testing.T) {
		arr := []int{1, 2, 3}
		v := AsValue(arr)

		var items []int
		v.Iterate(func(idx, count int, key, value *Value) bool {
			items = append(items, key.Integer())
			return true
		}, func() {
			t.Error("Empty function should not be called for non-empty array")
		})

		if len(items) != 3 {
			t.Errorf("Iterate got %d items, want 3", len(items))
		}
	})

	t.Run("empty array", func(t *testing.T) {
		emptyArr := []int{}
		v := AsValue(emptyArr)
		emptyCalled := false
		v.Iterate(func(idx, count int, key, value *Value) bool {
			t.Error("Iteration function should not be called for empty array")
			return true
		}, func() {
			emptyCalled = true
		})

		if !emptyCalled {
			t.Error("Empty function should be called for empty array")
		}
	})
}

func TestValueSlice(t *testing.T) {
	t.Run("slice on array", func(t *testing.T) {
		arr := []int{1, 2, 3, 4, 5}
		v := AsValue(arr)
		sliced := v.Slice(1, 4)

		if sliced.Len() != 3 {
			t.Errorf("Slice len = %d, want 3", sliced.Len())
		}
	})

	t.Run("slice on string", func(t *testing.T) {
		str := "hello"
		v := AsValue(str)
		sliced := v.Slice(1, 3)

		if sliced.String() != "el" {
			t.Errorf("Slice string = %q, want %q", sliced.String(), "el")
		}
	})

	t.Run("slice on unsupported type returns nil", func(t *testing.T) {
		// Bug: Slice() returned AsValue([]int{}) for unsupported types
		// instead of nil, inconsistent with other error returns.
		num := 42
		v := AsValue(num)
		sliced := v.Slice(0, 1)

		if !sliced.IsNil() {
			t.Errorf("Slice on unsupported type should return nil, got %v", sliced.Interface())
		}
	})
}

func TestValueIndex(t *testing.T) {
	t.Run("index on array", func(t *testing.T) {
		arr := []string{"a", "b", "c"}
		v := AsValue(arr)

		item := v.Index(1)
		if item.String() != "b" {
			t.Errorf("Index(1) = %q, want %q", item.String(), "b")
		}
	})

	t.Run("out of bounds", func(t *testing.T) {
		arr := []string{"a", "b", "c"}
		v := AsValue(arr)

		item := v.Index(10)
		if !item.IsNil() {
			t.Error("Index out of bounds should return nil")
		}
	})

	t.Run("index on string", func(t *testing.T) {
		str := "hello"
		v := AsValue(str)
		item := v.Index(1)
		if item.String() != "e" {
			t.Errorf("String Index(1) = %q, want %q", item.String(), "e")
		}
	})

	t.Run("string index out of bounds", func(t *testing.T) {
		str := "hello"
		v := AsValue(str)
		item := v.Index(100)
		if item.String() != "" {
			t.Error("String Index out of bounds should return empty string")
		}
	})

	t.Run("index on unsupported type returns nil", func(t *testing.T) {
		// Bug: Index() returned AsValue([]int{}) for unsupported types
		// instead of nil, inconsistent with out-of-bounds behavior on slices.
		num := 42
		v := AsValue(num)
		result := v.Index(0)
		if !result.IsNil() {
			t.Errorf("Index on unsupported type should return nil, got %v", result.Interface())
		}
	})
}

func TestValueBoolEdgeCases(t *testing.T) {
	t.Run("Bool on non-bool type", func(t *testing.T) {
		v := AsValue(42)
		if v.Bool() != false {
			t.Error("Bool() on non-bool should return false")
		}
	})

	t.Run("Bool on true", func(t *testing.T) {
		v := AsValue(true)
		if v.Bool() != true {
			t.Error("Bool() on true should return true")
		}
	})

	t.Run("Bool on false", func(t *testing.T) {
		v := AsValue(false)
		if v.Bool() != false {
			t.Error("Bool() on false should return false")
		}
	})
}

func TestValueTime(t *testing.T) {
	v := AsValue("not a time")
	tm := v.Time()
	if !tm.IsZero() {
		t.Error("Time() on non-time value should return zero time")
	}
}

func TestValueContains(t *testing.T) {
	t.Run("struct contains field", func(t *testing.T) {
		type TestStruct struct {
			Name string
			Age  int
		}
		s := TestStruct{Name: "test", Age: 25}
		v := AsValue(s)

		if !v.Contains(AsValue("Name")) {
			t.Error("Contains should return true for existing field")
		}
		if v.Contains(AsValue("NonExistent")) {
			t.Error("Contains should return false for non-existing field")
		}
	})

	t.Run("map contains key", func(t *testing.T) {
		m := map[string]int{"a": 1, "b": 2}
		v := AsValue(m)

		if !v.Contains(AsValue("a")) {
			t.Error("Contains should return true for existing key")
		}
		if v.Contains(AsValue("z")) {
			t.Error("Contains should return false for non-existing key")
		}
	})

	t.Run("map with int keys", func(t *testing.T) {
		mi := map[int]string{1: "one", 2: "two"}
		v := AsValue(mi)

		if !v.Contains(AsValue(1)) {
			t.Error("Contains should return true for existing int key")
		}
	})

	t.Run("string contains", func(t *testing.T) {
		str := AsValue("hello world")
		if !str.Contains(AsValue("world")) {
			t.Error("Contains should return true for substring")
		}
		if str.Contains(AsValue("xyz")) {
			t.Error("Contains should return false for non-substring")
		}
		if str.Contains(AsValue(nil)) || str.Contains(AsValue((*string)(nil))) {
			t.Error("Contains should return false for nil in a string")
		}
		if !str.Contains(AsValue("")) {
			t.Error("Contains should return true for the empty string")
		}
	})

	t.Run("slice contains", func(t *testing.T) {
		slice := AsValue([]int{1, 2, 3})
		if !slice.Contains(AsValue(2)) {
			t.Error("Contains should return true for element in slice")
		}
		if slice.Contains(AsValue(5)) {
			t.Error("Contains should return false for element not in slice")
		}
	})

	t.Run("invalid value", func(t *testing.T) {
		m := map[string]int{"a": 1}
		v := AsValue(m)
		if v.Contains(AsValue(nil)) {
			t.Error("Contains should return false for nil key")
		}
	})
}

func TestValueNegate(t *testing.T) {
	tests := []struct {
		value    any
		expected bool
	}{
		{1, false},
		{0, true},
		{1.5, false},
		{0.0, true},
		{[]int{1, 2}, false},
		{[]int{}, true},
		{"hello", false},
		{"", true},
		{true, false},
		{false, true},
	}

	for _, tt := range tests {
		v := AsValue(tt.value)
		negated := v.Negate()
		if negated.IsTrue() != tt.expected {
			t.Errorf("Negate(%v).IsTrue() = %v, want %v", tt.value, negated.IsTrue(), tt.expected)
		}
	}
}

func TestValueIsSliceOrArray(t *testing.T) {
	tests := []struct {
		name     string
		input    any
		expected bool
	}{
		// Slices
		{"string slice", []string{"a", "b", "c"}, true},
		{"int slice", []int{1, 2, 3}, true},
		{"empty slice", []string{}, true},
		{"interface slice", []any{"a", 1, true}, true},
		{"byte slice", []byte{1, 2, 3}, true},

		// Arrays
		{"string array", [3]string{"a", "b", "c"}, true},
		{"int array", [3]int{1, 2, 3}, true},
		{"empty array", [0]int{}, true},

		// Pointers to slices/arrays
		{"pointer to slice", &[]string{"a", "b"}, true},
		{"pointer to array", &[2]int{1, 2}, true},

		// Non-slice/array types
		{"string", "not a slice", false},
		{"empty string", "", false},
		{"integer", 42, false},
		{"float", 3.14, false},
		{"bool", true, false},
		{"nil", nil, false},
		{"map", map[string]int{"a": 1}, false},
		{"struct", struct{ Name string }{"test"}, false},

		// Edge cases
		{"pointer to string", func() any { s := "test"; return &s }(), false},
		{"pointer to int", func() any { i := 42; return &i }(), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := AsValue(tt.input)
			result := v.IsSliceOrArray()
			if result != tt.expected {
				t.Errorf("IsSliceOrArray() = %v, want %v for input %T(%v)", result, tt.expected, tt.input, tt.input)
			}
		})
	}
}

func TestValueIsMap(t *testing.T) {
	tests := []struct {
		name     string
		input    any
		expected bool
	}{
		// Maps
		{"string to int map", map[string]int{"a": 1}, true},
		{"int to string map", map[int]string{1: "one"}, true},
		{"empty map", map[string]int{}, true},
		{"interface map", map[string]any{"a": 1}, true},

		// Pointers to maps
		{"pointer to map", &map[string]int{"a": 1}, true},

		// Non-map types
		{"string", "not a map", false},
		{"integer", 42, false},
		{"slice", []int{1, 2, 3}, false},
		{"array", [3]int{1, 2, 3}, false},
		{"struct", struct{ Name string }{"test"}, false},
		{"nil", nil, false},
		{"bool", true, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := AsValue(tt.input)
			result := v.IsMap()
			if result != tt.expected {
				t.Errorf("IsMap() = %v, want %v for input %T(%v)", result, tt.expected, tt.input, tt.input)
			}
		})
	}
}

func TestValueIsStruct(t *testing.T) {
	type TestStruct struct {
		Name string
		Age  int
	}

	tests := []struct {
		name     string
		input    any
		expected bool
	}{
		// Structs
		{"named struct", TestStruct{Name: "test", Age: 25}, true},
		{"anonymous struct", struct{ Name string }{"test"}, true},
		{"empty struct", struct{}{}, true},

		// Pointers to structs
		{"pointer to struct", &TestStruct{Name: "test"}, true},

		// Non-struct types
		{"string", "not a struct", false},
		{"integer", 42, false},
		{"slice", []int{1, 2, 3}, false},
		{"map", map[string]int{"a": 1}, false},
		{"nil", nil, false},
		{"bool", true, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := AsValue(tt.input)
			result := v.IsStruct()
			if result != tt.expected {
				t.Errorf("IsStruct() = %v, want %v for input %T(%v)", result, tt.expected, tt.input, tt.input)
			}
		})
	}
}

func TestValueGetItem(t *testing.T) {
	type Person struct {
		Name string
		Age  int
	}

	t.Run("map with string key", func(t *testing.T) {
		m := map[string]int{"a": 1, "b": 2, "c": 3}
		v := AsValue(m)

		result := v.GetItem(AsValue("b"))
		if result.IsNil() {
			t.Error("GetItem should return a value for existing key")
		}
		if result.Integer() != 2 {
			t.Errorf("GetItem(\"b\") = %d, want 2", result.Integer())
		}
	})

	t.Run("map with non-existent key", func(t *testing.T) {
		m := map[string]int{"a": 1}
		v := AsValue(m)

		result := v.GetItem(AsValue("z"))
		if !result.IsNil() {
			t.Error("GetItem should return nil for non-existent key")
		}
	})

	t.Run("map with int key", func(t *testing.T) {
		m := map[int]string{1: "one", 2: "two", 3: "three"}
		v := AsValue(m)

		result := v.GetItem(AsValue(2))
		if result.IsNil() {
			t.Error("GetItem should return a value for existing int key")
		}
		if result.String() != "two" {
			t.Errorf("GetItem(2) = %q, want %q", result.String(), "two")
		}
	})

	t.Run("struct field access", func(t *testing.T) {
		p := Person{Name: "Alice", Age: 30}
		v := AsValue(p)

		nameResult := v.GetItem(AsValue("Name"))
		if nameResult.IsNil() {
			t.Error("GetItem should return value for existing field")
		}
		if nameResult.String() != "Alice" {
			t.Errorf("GetItem(\"Name\") = %q, want %q", nameResult.String(), "Alice")
		}

		ageResult := v.GetItem(AsValue("Age"))
		if ageResult.Integer() != 30 {
			t.Errorf("GetItem(\"Age\") = %d, want 30", ageResult.Integer())
		}
	})

	t.Run("struct non-existent field", func(t *testing.T) {
		p := Person{Name: "Alice", Age: 30}
		v := AsValue(p)

		result := v.GetItem(AsValue("NonExistent"))
		if !result.IsNil() {
			t.Error("GetItem should return nil for non-existent field")
		}
	})

	t.Run("pointer to struct", func(t *testing.T) {
		p := &Person{Name: "Bob", Age: 25}
		v := AsValue(p)

		result := v.GetItem(AsValue("Name"))
		if result.IsNil() {
			t.Error("GetItem should work with pointer to struct")
		}
		if result.String() != "Bob" {
			t.Errorf("GetItem(\"Name\") = %q, want %q", result.String(), "Bob")
		}
	})

	t.Run("pointer to map", func(t *testing.T) {
		m := &map[string]int{"x": 10}
		v := AsValue(m)

		result := v.GetItem(AsValue("x"))
		if result.IsNil() {
			t.Error("GetItem should work with pointer to map")
		}
		if result.Integer() != 10 {
			t.Errorf("GetItem(\"x\") = %d, want 10", result.Integer())
		}
	})

	t.Run("nil key", func(t *testing.T) {
		m := map[string]int{"a": 1}
		v := AsValue(m)

		result := v.GetItem(AsValue(nil))
		if !result.IsNil() {
			t.Error("GetItem with nil key should return nil")
		}
	})

	t.Run("unsupported type", func(t *testing.T) {
		v := AsValue("not a map or struct")
		result := v.GetItem(AsValue("key"))
		if !result.IsNil() {
			t.Error("GetItem on unsupported type should return nil")
		}
	})

	t.Run("slice type", func(t *testing.T) {
		v := AsValue([]int{1, 2, 3})
		result := v.GetItem(AsValue(0))
		if !result.IsNil() {
			t.Error("GetItem on slice should return nil (use Index instead)")
		}
	})

	t.Run("integer type", func(t *testing.T) {
		v := AsValue(42)
		result := v.GetItem(AsValue("key"))
		if !result.IsNil() {
			t.Error("GetItem on integer should return nil")
		}
	})

	t.Run("map with float64 key - convertible", func(t *testing.T) {
		m := map[float64]string{1.5: "one-half", 2.5: "two-half"}
		v := AsValue(m)

		// Float key access - should work with direct conversion
		result := v.GetItem(AsValue(1.5))
		if result.IsNil() {
			t.Error("GetItem should return value for existing float64 key")
		}
		if result.String() != "one-half" {
			t.Errorf("GetItem(1.5) = %q, want %q", result.String(), "one-half")
		}
	})

	t.Run("map with float64 key - non-existent", func(t *testing.T) {
		m := map[float64]string{1.5: "one-half"}
		v := AsValue(m)

		result := v.GetItem(AsValue(9.9))
		if !result.IsNil() {
			t.Error("GetItem should return nil for non-existent float64 key")
		}
	})

	t.Run("map with bool key - convertible", func(t *testing.T) {
		m := map[bool]string{true: "yes", false: "no"}
		v := AsValue(m)

		result := v.GetItem(AsValue(true))
		if result.IsNil() {
			t.Error("GetItem should return value for existing bool key")
		}
		if result.String() != "yes" {
			t.Errorf("GetItem(true) = %q, want %q", result.String(), "yes")
		}
	})

	t.Run("map with uint key", func(t *testing.T) {
		m := map[uint]string{1: "one", 2: "two"}
		v := AsValue(m)

		// uint keys are handled by the default case with direct conversion
		result := v.GetItem(AsValue(uint(1)))
		if result.IsNil() {
			t.Error("GetItem should return value for existing uint key")
		}
		if result.String() != "one" {
			t.Errorf("GetItem(uint(1)) = %q, want %q", result.String(), "one")
		}
	})

	t.Run("map with incompatible key type", func(t *testing.T) {
		// Create a map with a complex key type that can't be converted from string/int
		type customKey struct {
			id int
		}
		m := map[customKey]string{{id: 1}: "value"}
		v := AsValue(m)

		// String key can't be converted to customKey
		result := v.GetItem(AsValue("key"))
		if !result.IsNil() {
			t.Error("GetItem should return nil when key can't be converted")
		}
	})
}

func TestValueIntegerOverflow(t *testing.T) {
	t.Run("uint64 overflow clamps to MaxInt", func(t *testing.T) {
		// Value larger than MaxInt should be clamped
		var bigUint uint64 = 1<<63 + 100 // Larger than MaxInt64
		v := AsValue(bigUint)
		result := v.Integer()
		if result < 0 {
			t.Errorf("Integer() should not overflow to negative: got %d", result)
		}
	})

	t.Run("uint64 within range converts correctly", func(t *testing.T) {
		var smallUint uint64 = 12345
		v := AsValue(smallUint)
		result := v.Integer()
		if result != 12345 {
			t.Errorf("Integer() = %d, want 12345", result)
		}
	})

	t.Run("uint8 converts correctly", func(t *testing.T) {
		var u uint8 = 255
		v := AsValue(u)
		result := v.Integer()
		if result != 255 {
			t.Errorf("Integer() = %d, want 255", result)
		}
	})

	t.Run("uint32 converts correctly", func(t *testing.T) {
		var u uint32 = 4294967295 // MaxUint32
		v := AsValue(u)
		result := v.Integer()
		if result != 4294967295 {
			t.Errorf("Integer() = %d, want 4294967295", result)
		}
	})
}

func TestValueIterateOrder(t *testing.T) {
	t.Run("sorted iteration", func(t *testing.T) {
		arr := []int{3, 1, 2}
		v := AsValue(arr)

		var items []int
		v.IterateOrder(func(idx, count int, key, value *Value) bool {
			items = append(items, key.Integer())
			return true
		}, func() {}, false, true)

		if items[0] != 1 || items[1] != 2 || items[2] != 3 {
			t.Errorf("Sorted iteration order wrong: %v", items)
		}
	})

	t.Run("reverse iteration", func(t *testing.T) {
		arr := []int{3, 1, 2}
		v := AsValue(arr)

		var items []int
		v.IterateOrder(func(idx, count int, key, value *Value) bool {
			items = append(items, key.Integer())
			return true
		}, func() {}, true, false)

		if items[0] != 2 || items[1] != 1 || items[2] != 3 {
			t.Errorf("Reverse iteration order wrong: %v", items)
		}
	})

	t.Run("map sorted iteration", func(t *testing.T) {
		m := map[string]int{"c": 3, "a": 1, "b": 2}
		v := AsValue(m)

		var keys []string
		v.IterateOrder(func(idx, count int, key, value *Value) bool {
			keys = append(keys, key.String())
			return true
		}, func() {}, false, true)

		if keys[0] != "a" || keys[1] != "b" || keys[2] != "c" {
			t.Errorf("Map sorted iteration order wrong: %v", keys)
		}
	})

	t.Run("string sorted iteration", func(t *testing.T) {
		str := "cba"
		v := AsValue(str)

		var chars []string
		v.IterateOrder(func(idx, count int, key, value *Value) bool {
			chars = append(chars, key.String())
			return true
		}, func() {}, false, true)

		if chars[0] != "a" || chars[1] != "b" || chars[2] != "c" {
			t.Errorf("String sorted iteration order wrong: %v", chars)
		}
	})
}

// TestValueContainsMapKeys tests Contains with various map key types.
// This is a regression test for the bug where Contains only worked with
// string and int keys, failing silently for float64 and other types.
func TestValueContainsMapKeys(t *testing.T) {
	t.Run("map with float64 keys", func(t *testing.T) {
		m := map[float64]string{1.5: "one-half", 2.5: "two-half", 3.0: "three"}
		v := AsValue(m)

		// These should all return true
		if !v.Contains(AsValue(1.5)) {
			t.Error("Contains(1.5) should return true for existing float64 key")
		}
		if !v.Contains(AsValue(2.5)) {
			t.Error("Contains(2.5) should return true for existing float64 key")
		}
		if !v.Contains(AsValue(3.0)) {
			t.Error("Contains(3.0) should return true for existing float64 key")
		}

		// This should return false
		if v.Contains(AsValue(4.5)) {
			t.Error("Contains(4.5) should return false for non-existing key")
		}
	})

	t.Run("map with bool keys", func(t *testing.T) {
		m := map[bool]string{true: "yes", false: "no"}
		v := AsValue(m)

		if !v.Contains(AsValue(true)) {
			t.Error("Contains(true) should return true for existing bool key")
		}
		if !v.Contains(AsValue(false)) {
			t.Error("Contains(false) should return true for existing bool key")
		}
	})

	t.Run("in operator with float64 key in template", func(t *testing.T) {
		tpl, err := FromString(`{% if key in mymap %}found{% else %}not found{% endif %}`)
		if err != nil {
			t.Fatalf("Parse error: %v", err)
		}

		result, err := tpl.Execute(Context{
			"mymap": map[float64]string{1.5: "value", 2.5: "other"},
			"key":   1.5,
		})
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}
		if result != "found" {
			t.Errorf("'in' operator should find float64 key, got %q", result)
		}

		// Test with non-existing key
		result, err = tpl.Execute(Context{
			"mymap": map[float64]string{1.5: "value"},
			"key":   9.9,
		})
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}
		if result != "not found" {
			t.Errorf("'in' operator should not find non-existing key, got %q", result)
		}
	})

	t.Run("in operator with bool key in template", func(t *testing.T) {
		tpl, err := FromString(`{% if key in mymap %}found{% else %}not found{% endif %}`)
		if err != nil {
			t.Fatalf("Parse error: %v", err)
		}

		result, err := tpl.Execute(Context{
			"mymap": map[bool]string{true: "yes"},
			"key":   true,
		})
		if err != nil {
			t.Fatalf("Execute error: %v", err)
		}
		if result != "found" {
			t.Errorf("'in' operator should find bool key, got %q", result)
		}
	})
}

func TestBugContainsPointerKey(t *testing.T) {
	// Contains() should dereference pointer values before type-checking
	// against map key types.
	m := map[string]int{"hello": 42, "world": 99}
	s := "hello"
	ptr := &s

	mv := AsValue(m)
	kv := AsValue(ptr) // pointer to string

	if !mv.Contains(kv) {
		t.Error("Contains() should find key through pointer dereference")
	}

	// Also test via template
	tpl, err := FromString(`{% if key in mymap %}found{% else %}not found{% endif %}`)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	result, err := tpl.Execute(Context{"key": ptr, "mymap": m})
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result != "found" {
		t.Errorf("'in' operator should find pointer key, got %q", result)
	}
}

func TestBugIndexNegative(t *testing.T) {
	// Index() with negative index must not panic; it should return
	// nil for arrays/slices and empty string for strings.

	t.Run("slice negative index", func(t *testing.T) {
		v := AsValue([]int{10, 20, 30})
		result := v.Index(-1)
		if !result.IsNil() {
			t.Errorf("Index(-1) on slice should return nil, got %v", result.Interface())
		}
	})

	t.Run("array negative index", func(t *testing.T) {
		v := AsValue([3]int{10, 20, 30})
		result := v.Index(-1)
		if !result.IsNil() {
			t.Errorf("Index(-1) on array should return nil, got %v", result.Interface())
		}
	})

	t.Run("string negative index", func(t *testing.T) {
		v := AsValue("hello")
		result := v.Index(-1)
		if result.String() != "" {
			t.Errorf("Index(-1) on string should return empty, got %q", result.String())
		}
	})

	t.Run("string negative index multi-byte", func(t *testing.T) {
		v := AsValue("你好世界")
		result := v.Index(-1)
		if result.String() != "" {
			t.Errorf("Index(-1) on multi-byte string should return empty, got %q", result.String())
		}
	})
}

func TestBugSliceBounds(t *testing.T) {
	// Slice() with out-of-bounds indices must not panic;
	// it should clamp to valid bounds.

	t.Run("slice negative start", func(t *testing.T) {
		v := AsValue([]int{10, 20, 30})
		result := v.Slice(-1, 2)
		if result.Len() != 2 {
			t.Errorf("Slice(-1, 2) should clamp start to 0, got len %d", result.Len())
		}
	})

	t.Run("slice end beyond length", func(t *testing.T) {
		v := AsValue([]int{10, 20, 30})
		result := v.Slice(1, 100)
		if result.Len() != 2 {
			t.Errorf("Slice(1, 100) should clamp end to len, got len %d", result.Len())
		}
	})

	t.Run("slice both negative", func(t *testing.T) {
		v := AsValue([]int{10, 20, 30})
		result := v.Slice(-5, -2)
		if result.Len() != 0 {
			t.Errorf("Slice(-5, -2) should return empty, got len %d", result.Len())
		}
	})

	t.Run("string negative start", func(t *testing.T) {
		v := AsValue("hello")
		result := v.Slice(-1, 3)
		if result.String() != "hel" {
			t.Errorf("Slice(-1, 3) on string should clamp start, got %q", result.String())
		}
	})

	t.Run("string end beyond length", func(t *testing.T) {
		v := AsValue("hello")
		result := v.Slice(2, 100)
		if result.String() != "llo" {
			t.Errorf("Slice(2, 100) on string should clamp end, got %q", result.String())
		}
	})

	t.Run("string both out of bounds", func(t *testing.T) {
		v := AsValue("hello")
		result := v.Slice(-3, -1)
		if result.String() != "" {
			t.Errorf("Slice(-3, -1) on string should return empty, got %q", result.String())
		}
	})

	t.Run("multi-byte string clamp", func(t *testing.T) {
		v := AsValue("你好世界")
		result := v.Slice(1, 100)
		if result.String() != "好世界" {
			t.Errorf("Slice(1, 100) on multi-byte string should clamp, got %q", result.String())
		}
	})
}

func TestBugSortedKeysMixedIntFloat(t *testing.T) {
	// When sorting a slice with mixed int and float values, the comparator
	// should use numeric comparison, not fall back to string comparison
	// where "5" > "10" lexicographically.
	items := []any{10, 5.5, 3, 20.1, 1}

	tpl, err := FromString("{% for item in items sorted %}{{ item }},{% endfor %}")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	result, err := tpl.Execute(Context{"items": items})
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	expected := "1,3,5.500000,10,20.100000,"
	if result != expected {
		t.Errorf("got %q, want %q", result, expected)
	}
}

func TestValueSafetyAndComparisons(t *testing.T) {
	t.Run("EqualValueTo uncomparable dynamic field does not panic", func(t *testing.T) {
		type Box struct{ V any }
		a := AsValue(Box{V: []int{1}})
		b := AsValue(Box{V: []int{1}})
		if a.EqualValueTo(b) {
			t.Error("expected false for uncomparable dynamic struct values")
		}
		arrA := AsValue([1]any{[]int{1}})
		arrB := AsValue([1]any{[]int{1}})
		if arrA.EqualValueTo(arrB) {
			t.Error("expected false for uncomparable dynamic array values")
		}
	})

	t.Run("EqualValueTo uint64 beyond MaxInt and pointers", func(t *testing.T) {
		if AsValue(uint64(math.MaxUint64)).EqualValueTo(AsValue(int(math.MaxInt))) {
			t.Error("MaxUint64 must not equal MaxInt")
		}
		if AsValue(uint64(math.MaxUint64)).EqualValueTo(AsValue(uint64(math.MaxUint64 - 1))) {
			t.Error("distinct large uint64 values must not compare equal")
		}
		if !AsValue(uint64(42)).EqualValueTo(AsValue(42)) {
			t.Error("uint64(42) should equal int(42)")
		}
		if AsValue(uint64(1)).EqualValueTo(AsValue(-1)) {
			t.Error("uint64(1) must not equal -1")
		}
		s := "hello"
		if !AsValue(&s).EqualValueTo(AsValue("hello")) {
			t.Error("*string pointer should equal its dereferenced string")
		}
		var nilStr *string
		if !AsValue(nilStr).EqualValueTo(AsValue(nil)) {
			t.Error("typed nil pointer should equal nil")
		}
	})

	t.Run("IsTime and Time dereference pointer", func(t *testing.T) {
		now := time.Date(2025, 3, 4, 5, 6, 7, 0, time.UTC)
		v := AsValue(&now)
		if !v.IsTime() {
			t.Fatal("expected IsTime() true for *time.Time")
		}
		if !v.Time().Equal(now) {
			t.Errorf("Time() = %v, want %v", v.Time(), now)
		}
		if !v.EqualValueTo(AsValue(now)) {
			t.Error("*time.Time should equal time.Time")
		}
	})

	t.Run("Contains map with typed nil and unhashable struct key", func(t *testing.T) {
		m := AsValue(map[string]int{"a": 1})
		if m.Contains(AsValue((*string)(nil))) {
			t.Error("expected false for typed nil key")
		}
		type Key struct{ X any }
		km := AsValue(map[Key]int{{X: 1}: 1})
		if km.Contains(AsValue(Key{X: []int{1}})) {
			t.Error("expected false for unhashable struct key")
		}
	})

	t.Run("GetItem named string key, unhashable key, and int map keys", func(t *testing.T) {
		type Key string
		nm := AsValue(map[Key]int{"name": 7})
		if got := nm.GetItem(AsValue("name")).Integer(); got != 7 {
			t.Errorf("GetItem named string key = %d, want 7", got)
		}

		am := AsValue(map[any]int{"a": 1})
		if !am.GetItem(AsValue([]int{1})).IsNil() {
			t.Error("expected nil for unhashable key on map[any]int")
		}

		im := AsValue(map[int]string{0: "zero", 5: "five"})
		if !im.GetItem(AsValue("nonexistent")).IsNil() {
			t.Error("non-numeric string must not map to key 0 in map[int]string")
		}
		if got := im.GetItem(AsValue("5")).String(); got != "five" {
			t.Errorf("GetItem(\"5\") = %q, want \"five\"", got)
		}

		i8m := AsValue(map[int8]string{0: "zero"})
		if !i8m.GetItem(AsValue(256)).IsNil() {
			t.Error("out-of-range int 256 must not wrap to int8(0)")
		}
	})

	t.Run("getResolvedValue terminates on cyclic pointer", func(t *testing.T) {
		var x any
		x = &x
		v := AsValue(x)
		_ = v.String()
		_ = v.IsTrue()
		_ = v.Integer()
	})

	t.Run("Integer preserves 64-bit strings and rejects NaN/Inf", func(t *testing.T) {
		if got := AsValue("9007199254740993").Integer(); got != 9007199254740993 {
			t.Errorf("got %d, want 9007199254740993", got)
		}
		if got := AsValue("9223372036854775807").Integer(); got != math.MaxInt64 {
			t.Errorf("got %d, want %d", got, int64(math.MaxInt64))
		}
		if got := AsValue("NaN").Integer(); got != 0 {
			t.Errorf("Integer(\"NaN\") = %d, want 0", got)
		}
		if got := AsValue("Inf").Integer(); got != 0 {
			t.Errorf("Integer(\"Inf\") = %d, want 0", got)
		}
		if got := AsValue(math.NaN()).Integer(); got != 0 {
			t.Errorf("Integer(NaN) = %d, want 0", got)
		}
	})

	t.Run("sorted valuesList is transitive on mixed types and precise on int64", func(t *testing.T) {
		list := valuesList{AsValue(10), AsValue("2"), AsValue(3)}
		// Numbers sort before non-numbers, so no cycle 10 < "2" < 3 < 10.
		if !list.Less(2, 0) || !list.Less(0, 1) || !list.Less(2, 1) {
			t.Errorf("comparator not transitive: (3<10)=%v (10<\"2\")=%v (3<\"2\")=%v",
				list.Less(2, 0), list.Less(0, 1), list.Less(2, 1))
		}
		big := valuesList{AsValue(int64(1<<53 + 1)), AsValue(int64(1 << 53))}
		if !big.Less(1, 0) || big.Less(0, 1) {
			t.Error("int64 values above 2^53 lost precision during sort comparison")
		}
	})
}

// TestValueStringNilEmbeddedStringer ensures Value.String does not panic on nil
// embedded pointer or interface fmt.Stringer fields on struct values or pointers.
func TestValueStringNilEmbeddedStringer(t *testing.T) {
	t.Parallel()
	type outerPtr struct {
		*time.Time
	}
	type outerIface struct {
		fmt.Stringer
	}
	for _, tc := range []struct {
		name string
		val  any
	}{
		{"struct embedding nil pointer", outerPtr{}},
		{"pointer to struct embedding nil pointer", &outerPtr{}},
		{"struct embedding nil interface", outerIface{}},
		{"pointer to struct embedding nil interface", &outerIface{}},
		{"struct embedding interface with typed nil pointer", outerIface{Stringer: (*time.Time)(nil)}},
		{"pointer to struct embedding interface with typed nil pointer", &outerIface{Stringer: (*time.Time)(nil)}},
		{"nested interface holding struct with nil embedded pointer", outerIface{Stringer: &outerPtr{}}},
		{"nested interface holding struct with typed nil interface", outerIface{Stringer: &outerIface{Stringer: (*time.Time)(nil)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := AsValue(tc.val).String(); got != "" {
				t.Errorf("got %q, want empty string", got)
			}
		})
	}
}

// TestEqualValueToDefinedStringAndBool ensures == and != compare defined string
// and bool types (such as Go enum types) by their underlying values.
func TestEqualValueToDefinedStringAndBool(t *testing.T) {
	t.Parallel()
	type role string
	type flag bool

	tpl, err := NewSet("defined-eq", &DummyLoader{}).FromString(
		`{{ r == "admin" }}|{{ r != "guest" }}|{{ b == true }}|{{ b != false }}`,
	)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got, err := tpl.Execute(Context{"r": role("admin"), "b": flag(true)})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	want := "True|True|True|True"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestContainsInterfaceAndNamedStringMapKeys ensures the "in" operator and
// Value.Contains support map[any]T and map[NamedString]T keys, matching map indexing.
func TestContainsInterfaceAndNamedStringMapKeys(t *testing.T) {
	t.Parallel()
	type role string

	tpl, err := NewSet("contains-map", &DummyLoader{}).FromString(
		`{{ "a" in anyMap }}|{{ "z" in anyMap }}|{{ "a" in roleMap }}|{{ "z" in roleMap }}|{{ [1] in anyMap }}`,
	)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got, err := tpl.Execute(Context{
		"anyMap":  map[any]int{"a": 1},
		"roleMap": map[role]int{"a": 2},
	})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	want := "True|False|True|False|False"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestGetItemUnsignedMapKeyBounds ensures GetItem rejects out-of-range and
// negative keys for unsigned integer map keys instead of wrapping around, while
// accepting valid integer and decimal string keys.
func TestGetItemUnsignedMapKeyBounds(t *testing.T) {
	t.Parallel()
	u8 := AsValue(map[uint8]string{1: "one"})
	if got := u8.GetItem(AsValue(257)); !got.IsNil() {
		t.Errorf("map[uint8] GetItem(257) = %q, want nil", got.String())
	}
	if got := u8.GetItem(AsValue(-1)); !got.IsNil() {
		t.Errorf("map[uint8] GetItem(-1) = %q, want nil", got.String())
	}
	if got := u8.GetItem(AsValue(1)); got.String() != "one" {
		t.Errorf("map[uint8] GetItem(1) = %q, want %q", got.String(), "one")
	}
	if got := u8.GetItem(AsValue("1")); got.String() != "one" {
		t.Errorf("map[uint8] GetItem(\"1\") = %q, want %q", got.String(), "one")
	}

	u64 := AsValue(map[uint64]string{math.MaxUint64: "max"})
	if got := u64.GetItem(AsValue(-1)); !got.IsNil() {
		t.Errorf("map[uint64] GetItem(-1) = %q, want nil", got.String())
	}
	if got := u64.GetItem(AsValue(uint64(math.MaxUint64))); got.String() != "max" {
		t.Errorf("map[uint64] GetItem(MaxUint64) = %q, want %q", got.String(), "max")
	}
	if got := u64.GetItem(AsValue("18446744073709551615")); got.String() != "max" {
		t.Errorf("map[uint64] GetItem(\"18446744073709551615\") = %q, want %q", got.String(), "max")
	}
}

func TestCustomEscapeNilReturnDoesNotPanic(t *testing.T) {
	t.Parallel()
	set := NewSet("custom-escape-nil", DefaultLoader)
	err := set.ReplaceFilter("escape", func(in, _ *Value) (*Value, error) {
		if in.IsNil() || in.String() == "" {
			return nil, nil
		}
		return AsSafeValue("ESC:" + in.String()), nil
	})
	if err != nil {
		t.Fatalf("ReplaceFilter: %v", err)
	}

	cases := []struct {
		name string
		tpl  string
		ctx  Context
		want string
	}{
		{"writeValue nil", `{{ x }}`, Context{"x": nil}, ""},
		{"writeValue undefined", `{{ missing }}`, nil, ""},
		{"writeValue non-empty", `{{ x }}`, Context{"x": "ok"}, "ESC:ok"},
		{"writeStringValue empty", `{{ x|upper }}`, Context{"x": ""}, ""},
		{"writeStringValue non-empty", `{{ x|upper }}`, Context{"x": "ok"}, "ESC:OK"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tpl, err := set.FromString(tc.tpl)
			if err != nil {
				t.Fatalf("FromString: %v", err)
			}
			got, err := tpl.Execute(tc.ctx)
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestIntegerArithmeticBeyondInt verifies exact results for unsigned integers
// that an int can't hold.
func TestIntegerArithmeticBeyondInt(t *testing.T) {
	ctx := Context{"big": uint64(math.MaxUint64), "half": uint64(1) << 63, "small": uint8(200), "min": math.MinInt}
	for src, want := range map[string]string{
		"{{ big - 1 }}":       "18446744073709551614",
		"{{ half + 1 }}":      "9223372036854775809",
		"{{ 1 + half }}":      "9223372036854775809",
		"{{ half + min }}":    "0",
		"{{ half - half }}":   "0",
		"{{ big / 10 }}":      "1844674407370955161",
		"{{ big % 10 }}":      "5",
		"{{ 7 % big }}":       "7",
		"{{ half / -1 }}":     "-9223372036854775808",
		"{{ -half }}":         "-9223372036854775808",
		"{{ half * 1 }}":      "9223372036854775808",
		"{{ big + 1 > big }}": "False", // both are the same float
		"{{ small + 100 }}":   "300",
		"{{ -small }}":        "-200",
		"{{ 7 / 2 * -3 }}":    "-9",
	} {
		tpl, err := FromString(src)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := tpl.Execute(ctx); err != nil || got != want {
			t.Errorf("%s = %q (%v), want %q", src, got, err, want)
		}
	}
	tpl, err := FromString("{{ big / 0 }}")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tpl.Execute(ctx); err == nil {
		t.Error("big / 0 must fail")
	}
}

// TestSortTimesAcrossZones verifies that times are sorted by the moment.
func TestSortTimesAcrossZones(t *testing.T) {
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	early := base.In(time.FixedZone("east", 10*3600))
	late := base.Add(time.Hour).In(time.FixedZone("west", -10*3600))
	ctx := Context{
		"times": []time.Time{late, early},
		"rows":  []map[string]any{{"at": late, "n": "late"}, {"at": early, "n": "early"}},
		"mixed": []any{"text", late, 5, early},
	}
	for src, want := range map[string]string{
		`{% for x in times sorted %}{{ x|date:"15:04" }} {% endfor %}`:                                                           "22:00 03:00 ",
		`{% for x in times reversed sorted %}{{ x|date:"15:04" }} {% endfor %}`:                                                  "03:00 22:00 ",
		`{% for r in rows|dictsort:"at" %}{{ r.n }} {% endfor %}`:                                                                "early late ",
		`{% for x in mixed sorted %}{% if x == 5 or x == "text" %}{{ x }}{% else %}{{ x|date:"15:04" }}{% endif %} {% endfor %}`: "5 22:00 03:00 text ",
	} {
		tpl, err := FromString(src)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := tpl.Execute(ctx); err != nil || got != want {
			t.Errorf("%s = %q (%v), want %q", src, got, err, want)
		}
	}
}

func TestValueStringSliceBoundaries(t *testing.T) {
	tests := []struct {
		name          string
		input, output string
		start, end    int
	}{
		{"negative bounds", "aé日", "", -4, -1},
		{"single multibyte character", "aé日", "é", 1, 2},
		{"equal bounds", "aé日", "", 1, 1},
		{"reversed bounds", "aé日", "", 2, 1},
		{"end beyond the input", "aé日", "é日", 1, 10},
		{"start beyond the input", "aé日", "", 10, 20},
		{"empty input", "", "", 0, 1},
		{"replacement per invalid byte", "a\xff\xfeé", "\uFFFD\uFFFD", 1, 3},
		{"valid selection in otherwise invalid input", "\xffé日\xfe", "é日", 1, 3},
		{"original replacement character", "a\uFFFD日", "\uFFFD", 1, 2},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := AsValue(test.input).Slice(test.start, test.end).String()
			if got != test.output {
				t.Fatalf("got %q, want %q", got, test.output)
			}
		})
	}
}

func BenchmarkValueStringSlice(b *testing.B) {
	for _, test := range []struct {
		name       string
		input      string
		start, end int
	}{
		{"short ASCII", "abcdef", 1, 4},
		{"large prefix", strings.Repeat("abcé日", 4096), 10, 20},
		{"large suffix", strings.Repeat("abcé日", 4096), 20470, 20480},
		{"full Unicode", strings.Repeat("abcé日", 4096), 0, 20480},
	} {
		b.Run(test.name, func(b *testing.B) {
			value := AsValue(test.input)
			b.ReportAllocs()
			for b.Loop() {
				_ = value.Slice(test.start, test.end)
			}
		})
	}
}
