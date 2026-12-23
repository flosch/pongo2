package pongo2

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestResolveArrayDefinition tests the resolveArrayDefinition helper.
func TestResolveArrayDefinition(t *testing.T) {
	// Test array definitions work correctly with filters
	// Arrays in pongo2 return []*Value which is used internally
	tests := []struct {
		name     string
		template string
		context  Context
		expected string
	}{
		{
			name:     "array length",
			template: "{{ [1, 2, 3]|length }}",
			context:  nil,
			expected: "3",
		},
		{
			name:     "array first",
			template: "{{ [1, 2, 3]|first }}",
			context:  nil,
			expected: "1",
		},
		{
			name:     "array last",
			template: "{{ [1, 2, 3]|last }}",
			context:  nil,
			expected: "3",
		},
		{
			name:     "array with variables length",
			template: "{{ [x, y, z]|length }}",
			context:  Context{"x": 1, "y": 2, "z": 3},
			expected: "3",
		},
		{
			name:     "empty array length",
			template: "{{ []|length }}",
			context:  nil,
			expected: "0",
		},
		{
			name:     "array in for loop",
			template: "{% for i in [1, 2, 3] %}{{ i }}{% endfor %}",
			context:  nil,
			expected: "123",
		},
	}

	set := NewSet("test", &DummyLoader{})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := set.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("failed to execute template: %v", err)
			}
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

// TestLookupInitialValue tests the lookupInitialValue helper.
func TestLookupInitialValue(t *testing.T) {
	tests := []struct {
		name     string
		template string
		context  Context
		expected string
	}{
		{
			name:     "lookup from public context",
			template: "{{ foo }}",
			context:  Context{"foo": "bar"},
			expected: "bar",
		},
		{
			name:     "lookup nonexistent returns empty",
			template: "{{ nonexistent }}",
			context:  Context{},
			expected: "",
		},
		{
			name:     "lookup nil value",
			template: "{{ nilval }}",
			context:  Context{"nilval": nil},
			expected: "",
		},
	}

	set := NewSet("test", &DummyLoader{})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := set.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("failed to execute template: %v", err)
			}
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

// TestResolveNextPart tests the resolveNextPart helper via templates.
func TestResolveNextPart(t *testing.T) {
	type Nested struct {
		Value string
	}
	type TestStruct struct {
		Name   string
		Nested Nested
	}

	tests := []struct {
		name     string
		template string
		context  Context
		expected string
	}{
		{
			name:     "field access on struct",
			template: "{{ s.Name }}",
			context:  Context{"s": TestStruct{Name: "hello"}},
			expected: "hello",
		},
		{
			name:     "nested field access",
			template: "{{ s.Nested.Value }}",
			context:  Context{"s": TestStruct{Nested: Nested{Value: "nested"}}},
			expected: "nested",
		},
		{
			name:     "map key access",
			template: "{{ m.key }}",
			context:  Context{"m": map[string]int{"key": 42}},
			expected: "42",
		},
		{
			name:     "pointer dereference",
			template: "{{ p.Name }}",
			context:  Context{"p": &TestStruct{Name: "pointer"}},
			expected: "pointer",
		},
		{
			name:     "nil pointer returns empty",
			template: "{{ p.Name }}",
			context:  Context{"p": (*TestStruct)(nil)},
			expected: "",
		},
	}

	set := NewSet("test", &DummyLoader{})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := set.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("failed to execute template: %v", err)
			}
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

// TestResolveIntIndex tests the resolveIntIndex helper via templates.
func TestResolveIntIndex(t *testing.T) {
	tests := []struct {
		name        string
		template    string
		context     Context
		expected    string
		expectError bool
	}{
		{
			name:     "array index",
			template: "{{ items.0 }}",
			context:  Context{"items": []string{"first", "second"}},
			expected: "first",
		},
		{
			name:     "array last index",
			template: "{{ items.1 }}",
			context:  Context{"items": []string{"first", "second"}},
			expected: "second",
		},
		{
			name:     "string index",
			template: "{{ s.0 }}",
			context:  Context{"s": "hello"},
			expected: "h", // character at index (Django-compatible)
		},
		{
			name:     "out of bounds returns empty",
			template: "{{ items.10 }}",
			context:  Context{"items": []string{"only"}},
			expected: "",
		},
	}

	set := NewSet("test", &DummyLoader{})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := set.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if tt.expectError {
				if err == nil {
					t.Error("expected error, got none")
				}
			} else {
				if err != nil {
					t.Fatalf("failed to execute template: %v", err)
				}
				if result != tt.expected {
					t.Errorf("expected %q, got %q", tt.expected, result)
				}
			}
		})
	}
}

// TestResolveIdentifier tests the resolveIdentifier helper via templates.
func TestResolveIdentifier(t *testing.T) {
	type TestStruct struct {
		Public  string
		private string //nolint:unused // testing unexported field behavior
	}

	tests := []struct {
		name        string
		template    string
		context     Context
		expected    string
		expectError bool
	}{
		{
			name:     "struct field",
			template: "{{ s.Public }}",
			context:  Context{"s": TestStruct{Public: "visible"}},
			expected: "visible",
		},
		{
			name:     "map string key",
			template: "{{ m.foo }}",
			context:  Context{"m": map[string]string{"foo": "bar"}},
			expected: "bar",
		},
		{
			name:     "nonexistent field returns empty",
			template: "{{ s.NonExistent }}",
			context:  Context{"s": TestStruct{Public: "visible"}},
			expected: "",
		},
		{
			name:     "nonexistent map key returns empty",
			template: "{{ m.missing }}",
			context:  Context{"m": map[string]string{}},
			expected: "",
		},
	}

	set := NewSet("test", &DummyLoader{})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := set.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if tt.expectError {
				if err == nil {
					t.Error("expected error, got none")
				}
			} else {
				if err != nil {
					t.Fatalf("failed to execute template: %v", err)
				}
				if result != tt.expected {
					t.Errorf("expected %q, got %q", tt.expected, result)
				}
			}
		})
	}
}

// TestResolveSubscript tests the resolveSubscript helper via templates.
func TestResolveSubscript(t *testing.T) {
	tests := []struct {
		name        string
		template    string
		context     Context
		expected    string
		expectError bool
	}{
		{
			name:     "array subscript with literal",
			template: "{{ items[0] }}",
			context:  Context{"items": []string{"first", "second"}},
			expected: "first",
		},
		{
			name:     "array subscript with variable",
			template: "{{ items[idx] }}",
			context:  Context{"items": []string{"first", "second"}, "idx": 1},
			expected: "second",
		},
		{
			name:     "map subscript with string",
			template: `{{ m["key"] }}`,
			context:  Context{"m": map[string]int{"key": 42}},
			expected: "42",
		},
		{
			name:     "map subscript with variable",
			template: "{{ m[k] }}",
			context:  Context{"m": map[string]int{"foo": 1}, "k": "foo"},
			expected: "1",
		},
		{
			name:     "map subscript with int key",
			template: "{{ m[1] }}",
			context:  Context{"m": map[int]string{1: "one"}},
			expected: "one",
		},
		{
			name:     "struct subscript with string",
			template: `{{ s["Name"] }}`,
			context:  Context{"s": struct{ Name string }{Name: "test"}},
			expected: "test",
		},
		{
			name:     "string subscript",
			template: "{{ s[0] }}",
			context:  Context{"s": "hello"},
			expected: "h", // character at index (Django-compatible)
		},
		{
			name:     "string subscript with variable",
			template: "{{ s[idx] }}",
			context:  Context{"s": "world", "idx": 4},
			expected: "d",
		},
		{
			name:     "string subscript out of bounds",
			template: "{{ s[100] }}",
			context:  Context{"s": "hi"},
			expected: "",
		},
		{
			name:     "out of bounds returns empty",
			template: "{{ items[100] }}",
			context:  Context{"items": []string{"only"}},
			expected: "",
		},
		{
			name:     "nil subscript on map returns empty",
			template: "{{ m[nil] }}",
			context:  Context{"m": map[string]int{"a": 1}},
			expected: "",
		},
	}

	set := NewSet("test", &DummyLoader{})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := set.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if tt.expectError {
				if err == nil {
					t.Error("expected error, got none")
				}
			} else {
				if err != nil {
					t.Fatalf("failed to execute template: %v", err)
				}
				if result != tt.expected {
					t.Errorf("expected %q, got %q", tt.expected, result)
				}
			}
		})
	}
}

// TestHandleFunctionCall tests the handleFunctionCall helper via templates.
func TestHandleFunctionCall(t *testing.T) {
	tests := []struct {
		name        string
		template    string
		context     Context
		expected    string
		expectError bool
	}{
		{
			name:     "simple function call",
			template: "{{ fn() }}",
			context:  Context{"fn": func() string { return "called" }},
			expected: "called",
		},
		{
			name:     "function with argument",
			template: "{{ add(1, 2) }}",
			context:  Context{"add": func(a, b int) int { return a + b }},
			expected: "3",
		},
		{
			name:     "function with Value argument",
			template: "{{ fn(x) }}",
			context: Context{
				"fn": func(v *Value) string { return v.String() },
				"x":  "hello",
			},
			expected: "hello",
		},
		{
			name:     "function returning Value",
			template: "{{ fn() }}",
			context: Context{
				"fn": func() *Value { return AsSafeValue("safe") },
			},
			expected: "safe",
		},
		{
			name:     "function with error return",
			template: "{{ fn() }}",
			context: Context{
				"fn": func() (string, error) { return "result", nil },
			},
			expected: "result",
		},
		{
			name:     "variadic function",
			template: "{{ sum(1, 2, 3, 4) }}",
			context: Context{
				"sum": func(nums ...int) int {
					total := 0
					for _, n := range nums {
						total += n
					}
					return total
				},
			},
			expected: "10",
		},
		{
			name:     "method call with length filter",
			template: "{{ items|length }}",
			context:  Context{"items": []int{1, 2, 3, 4, 5}},
			expected: "5",
		},
		{
			name:        "call non-function returns error",
			template:    "{{ notfunc() }}",
			context:     Context{"notfunc": "string"},
			expectError: true,
		},
	}

	set := NewSet("test", &DummyLoader{})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := set.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if tt.expectError {
				if err == nil {
					t.Error("expected error, got none")
				}
			} else {
				if err != nil {
					t.Fatalf("failed to execute template: %v", err)
				}
				if result != tt.expected {
					t.Errorf("expected %q, got %q", tt.expected, result)
				}
			}
		})
	}
}

// TestUnpackValue tests the unpackValue helper directly.
func TestUnpackValue(t *testing.T) {
	vr := &variableResolver{}

	t.Run("non-Value passthrough", func(t *testing.T) {
		input := reflect.ValueOf(42)
		result, isSafe := vr.unpackValue(input, false)
		if !reflect.DeepEqual(input.Interface(), result.Interface()) {
			t.Errorf("expected %v, got %v", input, result)
		}
		if isSafe {
			t.Error("expected isSafe to be false")
		}
	})

	t.Run("preserves isSafe when not unpacking", func(t *testing.T) {
		input := reflect.ValueOf("string")
		result, isSafe := vr.unpackValue(input, true)
		if !reflect.DeepEqual(input.Interface(), result.Interface()) {
			t.Errorf("expected %v, got %v", input, result)
		}
		if !isSafe {
			t.Error("expected isSafe to be true")
		}
	})

	t.Run("unpacks Value", func(t *testing.T) {
		val := AsValue("inner")
		input := reflect.ValueOf(val)
		result, isSafe := vr.unpackValue(input, false)
		if result.Interface() != val.val.Interface() {
			t.Errorf("expected %v, got %v", val.val, result)
		}
		if isSafe {
			t.Error("expected isSafe to be false")
		}
	})

	t.Run("unpacks safe Value", func(t *testing.T) {
		val := AsSafeValue("safe inner")
		input := reflect.ValueOf(val)
		result, isSafe := vr.unpackValue(input, false)
		if result.Interface() != val.val.Interface() {
			t.Errorf("expected %v, got %v", val.val, result)
		}
		if !isSafe {
			t.Error("expected isSafe to be true")
		}
	})
}

// TestResolvePartByTypeErrors tests error conditions for resolvePartByType.
func TestResolvePartByTypeErrors(t *testing.T) {
	tests := []struct {
		name        string
		template    string
		context     Context
		expectError bool
		errContains string
	}{
		{
			name:        "int index on non-indexable",
			template:    "{{ x.0 }}",
			context:     Context{"x": 42},
			expectError: true,
			errContains: "can't access an index on type",
		},
		{
			name:        "field on non-struct non-map",
			template:    "{{ x.field }}",
			context:     Context{"x": 42},
			expectError: true,
			errContains: "can't access a field by name on type",
		},
		{
			name:        "subscript on non-indexable",
			template:    "{{ x[0] }}",
			context:     Context{"x": 42},
			expectError: true,
			errContains: "can't access an index on type",
		},
	}

	set := NewSet("test", &DummyLoader{})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := set.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}

			_, err = tpl.Execute(tt.context)
			if tt.expectError {
				if err == nil {
					t.Error("expected error, got none")
				} else if !strings.Contains(err.Error(), tt.errContains) {
					t.Errorf("expected error containing %q, got %q", tt.errContains, err.Error())
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// TestComplexVariableResolution tests complex variable resolution scenarios.
func TestComplexVariableResolution(t *testing.T) {
	type Inner struct {
		Values []int
	}
	type Outer struct {
		Inner Inner
		Map   map[string]*Inner
	}

	tests := []struct {
		name     string
		template string
		context  Context
		expected string
	}{
		{
			name:     "deeply nested access",
			template: "{{ o.Inner.Values.0 }}",
			context: Context{
				"o": Outer{Inner: Inner{Values: []int{10, 20, 30}}},
			},
			expected: "10",
		},
		{
			name:     "map to struct to array",
			template: "{{ o.Map.key.Values.1 }}",
			context: Context{
				"o": Outer{Map: map[string]*Inner{
					"key": {Values: []int{100, 200}},
				}},
			},
			expected: "200",
		},
		{
			name:     "chain of method calls",
			template: "{{ s.Upper.Len }}",
			context: Context{
				"s": stringWithMethods("hello"),
			},
			expected: "5",
		},
		{
			name:     "subscript with expression",
			template: "{{ items[idx + 1] }}",
			context:  Context{"items": []string{"a", "b", "c"}, "idx": 0},
			expected: "b",
		},
	}

	set := NewSet("test", &DummyLoader{})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := set.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("failed to execute template: %v", err)
			}
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

// stringWithMethods is a helper type for testing method chains.
type stringWithMethods string

func (s stringWithMethods) Upper() stringWithMethods {
	result := make([]byte, len(s))
	for i, c := range []byte(s) {
		if c >= 'a' && c <= 'z' {
			result[i] = c - 32
		} else {
			result[i] = c
		}
	}
	return stringWithMethods(result)
}

func (s stringWithMethods) Len() int {
	return len(s)
}

// hiddenFieldUser has an unexported field that templates must not read.
type hiddenFieldUser struct {
	Name   string
	secret string
}

// hiddenFieldInner is embedded through a pointer that may be nil.
type hiddenFieldInner struct{ X string }

// hiddenFieldOuter promotes X through a nil-able embedded pointer.
type hiddenFieldOuter struct{ *hiddenFieldInner }

// TestUnexportedFieldsAreHidden ensures templates cannot read unexported
// struct fields by any access path, and that such accesses do not panic.
func TestUnexportedFieldsAreHidden(t *testing.T) {
	u := hiddenFieldUser{Name: "alice", secret: "hunter2"}
	runFilterEscapingCases(t, []filterEscapingCase{
		{"exported field", "{{ d.Name }}", u, "alice"},
		{"direct output", "{{ d.secret }}", u, ""},
		{"slice", "{{ d.secret|slice:':100' }}", u, ""},
		{"for loop", "{% for c in d.secret %}{{ c }}{% endfor %}", u, ""},
		{"index", "{{ d.secret.0 }}", u, ""},
		{"subscript", "{{ d['secret'] }}", u, ""},
		{"via pointer", "{{ d.secret|slice:':100' }}", &u, ""},
		{"in operator", "{{ 'secret' in d }}", u, "False"},
		{"dictsort", "{% for x in d|dictsort:'secret' %}{{ x.Name }}{% endfor %}", []hiddenFieldUser{u}, "alice"},
		{"nil embedded pointer", "{{ d.X }}", hiddenFieldOuter{}, ""},
	})
}

// TestStringformatHidesUnexportedFields ensures stringformat cannot print the
// unexported fields of a struct through fmt verbs such as %+v or %#v.
func TestStringformatHidesUnexportedFields(t *testing.T) {
	u := hiddenFieldUser{Name: "alice", secret: "hunter2"}
	for _, verb := range []string{"%v", "%+v", "%#v", "%d", "%s"} {
		for _, d := range []any{u, &u, []hiddenFieldUser{u}, map[string]any{"u": u}} {
			out, err := filterStringformat(AsValue(d), AsValue(verb))
			if err != nil {
				t.Fatalf("stringformat:%q on %T: %v", verb, d, err)
			}
			if strings.Contains(out.String(), "hunter2") {
				t.Errorf("stringformat:%q on %T leaks the unexported field: %q", verb, d, out.String())
			}
		}
	}
}

// TestFunctionCallArgumentsDoNotPanic ensures data that does not fit a
// function's parameter types yields a result or an error instead of a panic.
func TestFunctionCallArgumentsDoNotPanic(t *testing.T) {
	ctx := Context{
		"stringer": func(s fmt.Stringer) string {
			if s == nil {
				return "nil"
			}
			return s.String()
		},
		"stringers": func(s ...fmt.Stringer) int { return len(s) },
		"anything":  func(a any) string { return fmt.Sprint(a == nil) },
		"nilValue":  func() *Value { return nil },
	}
	cases := []struct {
		tpl, expected string
		wantErr       bool
	}{
		{tpl: "{{ stringer(missing) }}", expected: "nil"},
		{tpl: "{{ stringers(missing) }}", expected: "1"},
		{tpl: "{{ anything(missing) }}", expected: "true"},
		{tpl: "{{ nilValue() }}", expected: ""},
		{tpl: "{{ stringer(42) }}", wantErr: true},
		{tpl: "{{ stringers(1, 2) }}", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.tpl, func(t *testing.T) {
			tpl, err := NewSet("fn-args", &DummyLoader{}).FromString(tc.tpl)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			out, err := tpl.Execute(ctx)
			if tc.wantErr {
				if err == nil {
					t.Errorf("got %q, want an error", out)
				}
				return
			}
			if err != nil || out != tc.expected {
				t.Errorf("got %q, %v; want %q", out, err, tc.expected)
			}
		})
	}
}

type testValReceiverStruct struct{ V int }

func (s testValReceiverStruct) ValMethod() int { return s.V }

type testPtrReceiverStruct struct{ V int }

func (s *testPtrReceiverStruct) PtrMethod() string {
	if s == nil {
		return "nil-ok"
	}
	return "non-nil"
}

type testEmbedNilPtrOverride struct{ *testValReceiverStruct }

func (testEmbedNilPtrOverride) ValMethod() int { return 99 }

// TestPromotedMethodNilEmbeddedReceiver ensures calling promoted methods on
// structs or pointers with nil embedded pointers or interfaces returns empty
// instead of panicking, while pointer-receiver and overridden methods keep working.
func TestPromotedMethodNilEmbeddedReceiver(t *testing.T) {
	t.Parallel()
	type embedValPtr struct{ *testValReceiverStruct }
	type embedPtrRecv struct{ *testPtrReceiverStruct }
	type embedIface struct{ fmt.Stringer }

	ctx := Context{
		"valPtr":              embedValPtr{},
		"ptrValPtr":           &embedValPtr{},
		"iface":               embedIface{},
		"ptrIface":            &embedIface{},
		"typedNilIface":       embedIface{Stringer: (*time.Time)(nil)},
		"ptrTypedNilIface":    &embedIface{Stringer: (*time.Time)(nil)},
		"nestedTypedNilIface": embedIface{Stringer: &embedIface{Stringer: (*time.Time)(nil)}},
		"ptrRecv":             embedPtrRecv{},
		"ptrPtrRecv":          &embedPtrRecv{},
		"override":            testEmbedNilPtrOverride{},
		"ptrOverride":         &testEmbedNilPtrOverride{},
	}

	for _, tc := range []struct {
		name string
		tpl  string
		want string
	}{
		{"struct nil embedded ptr value method", "{{ valPtr.ValMethod }}", ""},
		{"ptr to struct nil embedded ptr value method", "{{ ptrValPtr.ValMethod() }}", ""},
		{"struct nil embedded interface method", "{{ iface.String }}", ""},
		{"ptr to struct nil embedded interface method", "{{ ptrIface.String() }}", ""},
		{"struct embedded interface holding typed nil ptr", "{{ typedNilIface.String }}", ""},
		{"ptr to struct embedded interface holding typed nil ptr", "{{ ptrTypedNilIface.String() }}", ""},
		{"nested embedded interface holding typed nil ptr", "{{ nestedTypedNilIface.String() }}", ""},
		{"struct nil embedded ptr pointer method", "{{ ptrRecv.PtrMethod }}", "nil-ok"},
		{"ptr to struct nil embedded ptr pointer method", "{{ ptrPtrRecv.PtrMethod() }}", "nil-ok"},
		{"outer override shadows nil embedded ptr method", "{{ override.ValMethod }}|{{ ptrOverride.ValMethod() }}", "99|99"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tpl, err := NewSet("promoted-nil", &DummyLoader{}).FromString(tc.tpl)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			// Execute twice to cover both uncached and cached ident lookup paths.
			for range 2 {
				got, err := tpl.Execute(ctx)
				if err != nil {
					t.Fatalf("execute error: %v", err)
				}
				if got != tc.want {
					t.Errorf("got %q, want %q", got, tc.want)
				}
			}
		})
	}
}

func TestVariableSafetyAndEdgeCases(t *testing.T) {
	type MyKey string

	ctx := Context{
		"nilFunc":      (func() string)(nil),
		"nilValueFunc": (func(...*Value) (*Value, error))(nil),
		"intMap":       map[int]string{1: "one"},
		"namedMap":     map[MyKey]string{"foo": "bar"},
		"anyMap":       map[any]any{"a": 1},
		"nilValStruct": (*testValReceiverStruct)(nil),
		"nilPtrStruct": (*testPtrReceiverStruct)(nil),
		"makeAdder": func(a int) func(int) int {
			return func(b int) int { return a + b }
		},
		"addTwo": func(a, b int) int { return a + b },
		"acceptPtr": func(p *testValReceiverStruct) string {
			if p == nil {
				return "got-nil"
			}
			return "got-ptr"
		},
	}

	cases := []struct {
		name     string
		tpl      string
		expected string
		wantErr  bool
	}{
		{name: "nil func does not panic", tpl: "{{ nilFunc }}", expected: ""},
		{name: "nil func call does not panic", tpl: "{{ nilFunc() }}", expected: ""},
		{name: "nil Value func call does not panic", tpl: "{{ nilValueFunc() }}", expected: ""},
		{name: "ident access on int map does not panic", tpl: "{{ intMap.foo }}", expected: ""},
		{name: "ident access on named string map works", tpl: "{{ namedMap.foo }}", expected: "bar"},
		{name: "unhashable subscript on any map does not panic", tpl: "{{ anyMap[[1, 2]] }}", expected: ""},
		{name: "value-receiver method on nil ptr does not panic", tpl: "{{ nilValStruct.ValMethod }}", expected: ""},
		{name: "pointer-receiver method on nil ptr still works", tpl: "{{ nilPtrStruct.PtrMethod }}", expected: "nil-ok"},
		{name: "empty array literal is not nil", tpl: `{{ []|default_if_none:"nil"|length }}|{{ []|add:[1, 2]|length }}`, expected: `0|2`},
		{name: "chained function call", tpl: "{{ makeAdder(10)(5) }}", expected: "15"},
		{name: "chained call on non-func errors instead of merging args", tpl: "{{ addTwo(1)(2) }}", wantErr: true},
		{name: "typed nil pointer argument accepted", tpl: "{{ acceptPtr(nilValStruct) }}", expected: "got-nil"},
		{name: "min int64 negative literal parses", tpl: "{{ 0|add:-9223372036854775808 }}", expected: "-9223372036854775808"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tpl, err := NewSet("var-edge", &DummyLoader{}).FromString(tc.tpl)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			out, err := tpl.Execute(ctx)
			if tc.wantErr {
				if err == nil {
					t.Errorf("got %q, want error", out)
				}
				return
			}
			if err != nil {
				t.Fatalf("execute error: %v", err)
			}
			if out != tc.expected {
				t.Errorf("got %q, want %q", out, tc.expected)
			}
		})
	}
}

func TestNestedValueUnwrapAndSafePropagation(t *testing.T) {
	xss := `<script>alert(1)</script>`
	escapedXSS := `&lt;script&gt;alert(1)&lt;/script&gt;`

	ctx := Context{
		"u":         xss,
		"safeMap":   AsSafeValue(map[string]string{"bio": xss}),
		"safeStr":   AsSafeValue("<b>ok</b>"),
		"retFalse":  func() any { return AsValue(false) },
		"retSafe":   func() any { return AsSafeValue("<b>ok</b>") },
		"dictItems": []map[string]string{{"name": "b"}, {"name": "a"}},
	}

	cases := []struct {
		name     string
		tpl      string
		expected string
	}{
		{name: "in operator on in-template int list", tpl: `{% if 1 in [1, 2, 3] %}yes{% else %}no{% endif %}`, expected: "yes"},
		{name: "in operator on in-template string list", tpl: `{% if "a" in ["a", "b"] %}yes{% else %}no{% endif %}`, expected: "yes"},
		{name: "first on false list literal is falsy", tpl: `{% if [false]|first %}T{% else %}F{% endif %}`, expected: "F"},
		{name: "first on int list supports arithmetic", tpl: `{{ [10, 2]|first + 5 }}`, expected: "15"},
		{name: "first on int list supports equality", tpl: `{% if [10, 2]|first == 10 %}eq{% else %}neq{% endif %}`, expected: "eq"},
		{name: "nested list literal first|first", tpl: `{{ [[1, 2]]|first|first }}`, expected: "1"},
		{name: "sorted in-template int list sorts numerically", tpl: `{% for x in [10, 2, 1] sorted %}{{ x }},{% endfor %}`, expected: "1,2,10,"},
		{name: "add on list literals unwraps element truthiness", tpl: `{% set a = [false]|add:[true] %}{% if a.0 %}T{% else %}F{% endif %}`, expected: "F"},
		{name: "func returning any wrapping *Value unwraps", tpl: `{% if retFalse() %}T{% else %}F{% endif %}|{{ retSafe() }}`, expected: "F|<b>ok</b>"},
		{name: "random on list literal keeps untrusted item escaped", tpl: `{{ [u]|random }}`, expected: escapedXSS},
		{name: "last on list literal keeps untrusted item escaped", tpl: `{{ [u]|last }}`, expected: escapedXSS},
		{name: "AsSafeValue map does not leak safe to fields", tpl: `{{ safeMap.bio }}`, expected: escapedXSS},
		{name: "AsSafeValue string does not leak safe to indexed char", tpl: `{{ safeStr.0 }}|{{ safeStr[0] }}`, expected: `&lt;|&lt;`},
		{name: "unordered_list works on nested list literals", tpl: `{{ ["States", ["Kansas", "Illinois"]]|unordered_list }}`, expected: "\t<li>States\n\t<ul>\n\t\t<li>Kansas</li>\n\t\t<li>Illinois</li>\n\t</ul>\n\t</li>"},
		{name: "random|pluralize on list literal works", tpl: `{{ [2]|random|pluralize }}`, expected: "s"},
		{name: "random|yesno on false list literal returns no", tpl: `{{ [false]|random|yesno }}`, expected: "no"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tpl, err := NewSet("nested-val", &DummyLoader{}).FromString(tc.tpl)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			out, err := tpl.Execute(ctx)
			if err != nil {
				t.Fatalf("execute error: %v", err)
			}
			if out != tc.expected {
				t.Errorf("got %q, want %q", out, tc.expected)
			}
		})
	}
}

// TestSubscriptAndContainsIntegerMapKeys ensures map subscripts and "in" safely
// convert integer keys across integer widths/signedness without wraparound.
func TestSubscriptAndContainsIntegerMapKeys(t *testing.T) {
	t.Parallel()
	type customID int32

	ctx := Context{
		"mi64": map[int64]string{1: "one", -5: "neg"},
		"mu64": map[uint64]string{1: "one", math.MaxUint64: "max"},
		"mu8":  map[uint8]string{1: "one"},
		"mid":  map[customID]string{7: "seven"},
	}

	tpl, err := NewSet("int-map-keys", &DummyLoader{}).FromString(
		`{{ mi64[1] }}|{{ mi64[-5] }}|{{ mu64[1] }}|{{ mu64[-1] }}|{{ mu8[1] }}|{{ mu8[257] }}|{{ mu8[-1] }}|{{ mid[7] }}|{{ 1 in mi64 }}|{{ 1 in mu64 }}|{{ 257 in mu8 }}|{{ -1 in mu64 }}`,
	)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got, err := tpl.Execute(ctx)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	want := "one|neg|one||one|||seven|True|True|False|False"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestPongo2MetaAndContextUpdateImmutable ensures templates cannot invoke
// Context.Update on engine-provided pongo2 metadata or nested Context/*Context
// maps in Globals or Public context.
func TestPongo2MetaAndContextUpdateImmutable(t *testing.T) {
	t.Cleanup(func() {
		clear(pongo2MetaContext)
		pongo2MetaContext["version"] = Version
	})

	setA := NewSet("ctx-update-a", &DummyLoader{})
	setB := NewSet("ctx-update-b", &DummyLoader{})
	if err := setB.BanMethodCalls(); err != nil {
		t.Fatalf("BanMethodCalls: %v", err)
	}

	nested := Context{"mode": "safe"}
	nestedPtr := &Context{"mode": "safe"}
	withKey := Context{"Update": "literal-value"}
	patch := Context{"version": "POISONED", "mode": "mutated", "leaked": "secret"}

	// Metadata reads continue to work.
	tplVer, err := setB.FromString(`{{ pongo2.version }}|{{ pongo2["version"] }}|{{ withKey.Update }}`)
	if err != nil {
		t.Fatalf("parse version: %v", err)
	}
	got, err := tplVer.Execute(Context{"withKey": withKey})
	if err != nil {
		t.Fatalf("execute version: %v", err)
	}
	if want := Version + "|" + Version + "|literal-value"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	// Attempt to mutate pongo2MetaContext, nested Context, and *Context via Update().
	for _, tc := range []struct {
		name string
		tpl  string
	}{
		{"pongo2.Update", `{{ pongo2.Update(patch) }}`},
		{"nested Context.Update", `{{ nested.Update(patch) }}`},
		{"nested *Context.Update", `{{ nestedPtr.Update(patch) }}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tpl, err := setA.FromString(tc.tpl)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			out, err := tpl.Execute(Context{
				"nested":    nested,
				"nestedPtr": nestedPtr,
				"patch":     patch,
			})
			if err != nil {
				t.Fatalf("%s unexpected error: %v", tc.name, err)
			}
			if out != "" {
				t.Errorf("%s got %q, want empty string", tc.name, out)
			}
		})
	}

	if nested["mode"] != "safe" {
		t.Errorf("nested Context mutated in place: %v", nested)
	}
	if (*nestedPtr)["mode"] != "safe" {
		t.Errorf("nested *Context mutated in place: %v", *nestedPtr)
	}

	// Isolated setB must still see unmodified pongo2 metadata.
	tplCheck, err := setB.FromString(`{{ pongo2.version }}|{{ pongo2.leaked }}`)
	if err != nil {
		t.Fatalf("parse check: %v", err)
	}
	got, err = tplCheck.Execute(nil)
	if err != nil {
		t.Fatalf("execute check: %v", err)
	}
	if want := Version + "|"; got != want {
		t.Errorf("setB saw poisoned pongo2MetaContext: got %q, want %q", got, want)
	}

	// Concurrent pongo2.Update(pongo2) and pongo2.version must not race.
	tplMut, err := setA.FromString(`{{ pongo2.Update(pongo2) }}`)
	if err != nil {
		t.Fatalf("parse mut: %v", err)
	}
	tplRead, err := setB.FromString(`{{ pongo2.version }}`)
	if err != nil {
		t.Fatalf("parse read: %v", err)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 50 {
			_, _ = tplMut.Execute(nil)
		}
	}()
	go func() {
		defer wg.Done()
		for range 50 {
			_, _ = tplRead.Execute(nil)
		}
	}()
	wg.Wait()
}

// TestSubscriptNeedsIndex verifies that only numbers select list items and
// characters.
func TestSubscriptNeedsIndex(t *testing.T) {
	ctx := Context{"l": []string{"a", "b"}, "s": "xy", "one": "1", "f": 1.0, "nothing": nil}
	for src, want := range map[string]string{
		"{{ l[undef] }}|{{ l[nothing] }}|{{ s[undef] }}": "||",
		`{{ l["foo"] }}|{{ s["foo"] }}|{{ l[""] }}`:      "||",
		"{{ l[l] }}|{{ l[true] }}":                       "|",
		"{{ l[0] }}{{ l[1] }}{{ s[1] }}{{ l[2] }}":       "aby",
		"{{ l[one] }}{{ l[f] }}{{ l[-1] }}":              "bb",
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

// promotedInner has a method that needs a non-nil receiver.
type promotedInner struct{ N string }

// Name returns the field, so it panics for a nil receiver.
func (p *promotedInner) Name() string { return p.N }

// promotedOuter embeds a struct by value behind another field.
type promotedOuter struct {
	A int
	promotedInner
}

// promotedOverride handles a nil receiver itself.
type promotedOverride struct{ promotedOuter }

// Name returns a name for nil as well.
func (p *promotedOverride) Name() string {
	if p == nil {
		return "nobody"
	}
	return p.N
}

// TestPromotedMethodOfNilPointer verifies that calling a method promoted from
// an embedded struct through a nil pointer renders nothing instead of panicking.
func TestPromotedMethodOfNilPointer(t *testing.T) {
	tpl, err := FromString("[{{ o.Name }}{{ o.Name() }}]")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		o    any
		want string
	}{
		{(*promotedOuter)(nil), "[]"},
		{&promotedOuter{promotedInner: promotedInner{"x"}}, "[xx]"},
		{(*promotedOuter)(nil), "[]"}, // with the method in the lookup cache
		{(*promotedOverride)(nil), "[nobodynobody]"},
	} {
		if got, err := tpl.Execute(Context{"o": tt.o}); err != nil || got != tt.want {
			t.Errorf("%T: got %q (%v), want %q", tt.o, got, err, tt.want)
		}
	}
}
