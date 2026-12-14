package pongo2_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
	"unicode/utf8"

	"github.com/flosch/pongo2/v8"
)

func TestIssue151(t *testing.T) {
	tpl, err := pongo2.FromString("{{ mydict.51232_3 }}{{ 12345_123}}{{ 995189baz }}")
	if err != nil {
		t.Fatal(err)
	}

	str, err := tpl.Execute(pongo2.Context{
		"mydict": map[string]string{
			"51232_3": "foo",
		},
		"12345_123": "bar",
		"995189baz": "baz",
	})
	if err != nil {
		t.Fatal(err)
	}

	if str != "foobarbaz" {
		t.Fatalf("Expected output 'foobarbaz', but got '%s'.", str)
	}
}

func TestIssue185(t *testing.T) {
	// A newline inside a tag/variable is a lexer error. The message should
	// quote the offending tag so it can be found in a large template.
	tests := []struct {
		name     string
		template string
		expected string
	}{
		{
			name:     "variable",
			template: "test\r\n{{test\n}}",
			expected: `"{{test\n}}"`,
		},
		{
			name:     "tag",
			template: "test\r\n{% if x\n %}yes{% endif %}",
			expected: `"{% if x\n %}"`,
		},
		{
			name:     "unterminated variable",
			template: "abc{{ foo\n",
			expected: `"{{ foo\n"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := pongo2.FromString(tt.template)
			if err == nil {
				t.Fatal("expected a parse error but got none")
			}

			errMsg := err.Error()
			if !strings.Contains(errMsg, tt.expected) {
				t.Errorf("error message should contain the offending tag %s, got %q", tt.expected, errMsg)
			}
		})
	}
}

func TestIssue297(t *testing.T) {
	// wordwrap wraps at character width (matching Django's behavior),
	// not at word count.
	tpl, err := pongo2.FromString("Testing: {{ input|wordwrap:20 }}!")
	if err != nil {
		t.Fatal(err)
	}

	str, err := tpl.Execute(pongo2.Context{"input": "one two three four five six"})
	if err != nil {
		t.Fatal(err)
	}

	expected := "Testing: one two three four\nfive six!"
	if str != expected {
		t.Fatalf("Expected `%s`, but got `%s`.", expected, str)
	}
}

func TestIssue289(t *testing.T) {
	// Test negative integer in filter argument
	tpl, err := pongo2.FromString("{{ variable|add:-1 }}")
	if err != nil {
		t.Fatal(err)
	}
	str, err := tpl.Execute(pongo2.Context{"variable": 5})
	if err != nil {
		t.Fatal(err)
	}
	if str != "4" {
		t.Fatalf("Expected '4', but got '%s'.", str)
	}

	// Test negative float in filter argument
	tpl, err = pongo2.FromString("{{ variable|add:-1.5 }}")
	if err != nil {
		t.Fatal(err)
	}
	str, err = tpl.Execute(pongo2.Context{"variable": 5.0})
	if err != nil {
		t.Fatal(err)
	}
	if str != "3.500000" {
		t.Fatalf("Expected '3.500000', but got '%s'.", str)
	}
}

func TestIssue338(t *testing.T) {
	// Test that include with 'with' clause works inside a for loop
	// that iterates over a map with a single variable.
	// Bug: {% for key in map %} was setting Private[""] = value for maps,
	// which caused errors when include copied the context.
	// See: https://github.com/flosch/pongo2/issues/338

	memFS := fstest.MapFS{
		"main.tpl": &fstest.MapFile{
			Data: []byte(`{% for key in mymap %}{% include "field.html" with name=key id="test" %}{% endfor %}`),
		},
		"field.html": &fstest.MapFile{
			Data: []byte(`<label for="{{ id }}">{{ name }}</label>`),
		},
	}

	loader := pongo2.NewFSLoader(memFS)
	set := pongo2.NewSet("test", loader)

	tpl, err := set.FromFile("main.tpl")
	if err != nil {
		t.Fatalf("failed to load template: %v", err)
	}

	ctx := pongo2.Context{
		"mymap": map[string]string{
			"a": "1",
			"b": "2",
		},
	}

	result, err := tpl.Execute(ctx)
	if err != nil {
		t.Fatalf("failed to execute template: %v", err)
	}

	// Should render the label twice with keys from the map
	// Map iteration order is not guaranteed, so check for both possible outputs
	expected1 := `<label for="test">a</label><label for="test">b</label>`
	expected2 := `<label for="test">b</label><label for="test">a</label>`
	if result != expected1 && result != expected2 {
		t.Errorf("expected %q or %q, got %q", expected1, expected2, result)
	}
}

func TestIssue343(t *testing.T) {
	// Test \n escape sequence (newline) - the main issue
	tpl, err := pongo2.FromString(`{% for val in my_string|split:"\n" %}[{{ val }}]{% endfor %}`)
	if err != nil {
		t.Fatal(err)
	}
	str, err := tpl.Execute(pongo2.Context{"my_string": "Line 1\nLine 2\nLine 3"})
	if err != nil {
		t.Fatal(err)
	}
	if str != "[Line 1][Line 2][Line 3]" {
		t.Fatalf(`Expected "[Line 1][Line 2][Line 3]", but got %q`, str)
	}

	// Test \t escape sequence (tab)
	tpl, err = pongo2.FromString(`{% for val in my_string|split:"\t" %}[{{ val }}]{% endfor %}`)
	if err != nil {
		t.Fatal(err)
	}
	str, err = tpl.Execute(pongo2.Context{"my_string": "A\tB\tC"})
	if err != nil {
		t.Fatal(err)
	}
	if str != "[A][B][C]" {
		t.Fatalf(`Expected "[A][B][C]", but got %q`, str)
	}

	// Test \r escape sequence (carriage return)
	tpl, err = pongo2.FromString(`{% for val in my_string|split:"\r" %}[{{ val }}]{% endfor %}`)
	if err != nil {
		t.Fatal(err)
	}
	str, err = tpl.Execute(pongo2.Context{"my_string": "X\rY\rZ"})
	if err != nil {
		t.Fatal(err)
	}
	if str != "[X][Y][Z]" {
		t.Fatalf(`Expected "[X][Y][Z]", but got %q`, str)
	}

	// Test \' escape sequence in single-quoted strings
	// Use |safe to prevent autoescape from converting ' to &#39;
	tpl, err = pongo2.FromString(`{{ 'it\'s working'|safe }}`)
	if err != nil {
		t.Fatal(err)
	}
	str, err = tpl.Execute(nil)
	if err != nil {
		t.Fatal(err)
	}
	if str != "it's working" {
		t.Fatalf(`Expected "it's working", but got %q`, str)
	}

	// Test \\n produces literal backslash+n, not newline
	tpl, err = pongo2.FromString(`{{ "hello\\nworld" }}`)
	if err != nil {
		t.Fatal(err)
	}
	str, err = tpl.Execute(nil)
	if err != nil {
		t.Fatal(err)
	}
	if str != "hello\\nworld" {
		t.Fatalf(`Expected "hello\\nworld" (literal backslash-n), but got %q`, str)
	}

	// Test existing escape sequences still work: \"
	// Use |safe to prevent autoescape from converting " to &quot;
	tpl, err = pongo2.FromString(`{{ "say \"hello\""|safe }}`)
	if err != nil {
		t.Fatal(err)
	}
	str, err = tpl.Execute(nil)
	if err != nil {
		t.Fatal(err)
	}
	if str != `say "hello"` {
		t.Fatalf(`Expected 'say "hello"', but got %q`, str)
	}

	// Test existing escape sequences still work: \\
	tpl, err = pongo2.FromString(`{{ "back\\slash" }}`)
	if err != nil {
		t.Fatal(err)
	}
	str, err = tpl.Execute(nil)
	if err != nil {
		t.Fatal(err)
	}
	if str != "back\\slash" {
		t.Fatalf(`Expected "back\\slash", but got %q`, str)
	}
}

func TestIssue341(t *testing.T) {
	// Test that comparing two undefined/missing variables returns True
	// Bug: {{ _missing == null }} returned False on master but True in v6.0.0
	// Both _missing and null are undefined, so they should be equal.
	// See: https://github.com/flosch/pongo2/issues/341

	tests := []struct {
		name     string
		template string
		context  pongo2.Context
		expected string
	}{
		{
			name:     "two missing variables are equal",
			template: "{{ _missing == _also_missing }}",
			context:  pongo2.Context{},
			expected: "True",
		},
		{
			name:     "missing variable equals undefined literal",
			template: "{{ _missing == null }}",
			context:  pongo2.Context{},
			expected: "True",
		},
		{
			name:     "missing variable not equal to defined value",
			template: "{{ _missing == defined }}",
			context:  pongo2.Context{"defined": "value"},
			expected: "False",
		},
		{
			name:     "missing variable not equal to empty string",
			template: "{{ _missing == '' }}",
			context:  pongo2.Context{},
			expected: "False",
		},
		{
			name:     "missing variable not equal to zero",
			template: "{{ _missing == 0 }}",
			context:  pongo2.Context{},
			expected: "False",
		},
		{
			name:     "nil context value equals missing variable",
			template: "{{ nil_value == _missing }}",
			context:  pongo2.Context{"nil_value": nil},
			expected: "True",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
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

func TestIssue322(t *testing.T) {
	// Test for data race in FromFile when called concurrently.
	// The race was on firstTemplateCreated field being written without synchronization.
	// See: https://github.com/flosch/pongo2/issues/322

	memFS := fstest.MapFS{
		"index.html": &fstest.MapFile{
			Data: []byte(`<h1>{{ status }}</h1>`),
		},
	}

	loader := pongo2.NewFSLoader(memFS)
	set := pongo2.NewSet("test", loader)

	const numGoroutines = 100
	var wg sync.WaitGroup
	wg.Add(numGoroutines)

	for range numGoroutines {
		go func() {
			defer wg.Done()
			tpl, err := set.FromFile("index.html")
			if err != nil {
				t.Errorf("FromFile failed: %v", err)
				return
			}
			_, err = tpl.Execute(pongo2.Context{"status": "Hello World"})
			if err != nil {
				t.Errorf("Execute failed: %v", err)
			}
		}()
	}

	wg.Wait()
}

func TestIssue209(t *testing.T) {
	// Test that "not X in Y" is correctly parsed as "not (X in Y)"
	// Bug: "not X in Y" was being parsed as "(not X) in Y" due to
	// incorrect operator precedence. The "not" operator should have
	// lower precedence than "in".
	// See: https://github.com/flosch/pongo2/issues/209

	tests := []struct {
		name     string
		template string
		context  pongo2.Context
		expected string
	}{
		{
			name:     "not in - element exists",
			template: `{% if not "Hello" in text %}is not{% else %}is{% endif %}`,
			context:  pongo2.Context{"text": "<h2>Hello!</h2><p>Welcome"},
			expected: "is",
		},
		{
			name:     "not in - element does not exist",
			template: `{% if not "World" in text %}is not{% else %}is{% endif %}`,
			context:  pongo2.Context{"text": "<h2>Hello!</h2><p>Welcome"},
			expected: "is not",
		},
		{
			name:     "not in with list - element exists",
			template: `{% if not 2 in numbers %}not found{% else %}found{% endif %}`,
			context:  pongo2.Context{"numbers": []int{1, 2, 3}},
			expected: "found",
		},
		{
			name:     "not in with list - element does not exist",
			template: `{% if not 5 in numbers %}not found{% else %}found{% endif %}`,
			context:  pongo2.Context{"numbers": []int{1, 2, 3}},
			expected: "not found",
		},
		{
			name:     "not in with map - key exists",
			template: `{% if not "foo" in mymap %}not found{% else %}found{% endif %}`,
			context:  pongo2.Context{"mymap": map[string]int{"foo": 1, "bar": 2}},
			expected: "found",
		},
		{
			name:     "not in with map - key does not exist",
			template: `{% if not "baz" in mymap %}not found{% else %}found{% endif %}`,
			context:  pongo2.Context{"mymap": map[string]int{"foo": 1, "bar": 2}},
			expected: "not found",
		},
		{
			name:     "double negation - not not in",                               //nolint:dupword // the repeated "not" is the case under test
			template: `{% if not not "Hello" in text %}yes{% else %}no{% endif %}`, //nolint:dupword // the repeated "not" is the case under test
			context:  pongo2.Context{"text": "Hello World"},
			expected: "yes",
		},
		{
			name:     "not in combined with and",
			template: `{% if flag and not "x" in text %}yes{% else %}no{% endif %}`,
			context:  pongo2.Context{"flag": true, "text": "abc"},
			expected: "yes",
		},
		{
			name:     "not in combined with or",
			template: `{% if not "x" in text or flag %}yes{% else %}no{% endif %}`,
			context:  pongo2.Context{"flag": false, "text": "abc"},
			expected: "yes",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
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

func TestIssue237(t *testing.T) {
	// Test that ifchanged with else clause works correctly when content doesn't change.
	// Bug: ifchanged without watched expressions would panic or not render else block
	// when the content doesn't change.
	// See: https://github.com/flosch/pongo2/issues/237

	tests := []struct {
		name     string
		template string
		context  pongo2.Context
		expected string
	}{
		{
			name:     "content-based ifchanged with else - content changes",
			template: `{% for item in items %}{% ifchanged %}{{ item }}{% else %}*{% endifchanged %}{% endfor %}`,
			context:  pongo2.Context{"items": []string{"a", "b", "b", "c"}},
			expected: "ab*c",
		},
		{
			name:     "content-based ifchanged with else - all same",
			template: `{% for item in items %}{% ifchanged %}{{ item }}{% else %}*{% endifchanged %}{% endfor %}`,
			context:  pongo2.Context{"items": []string{"a", "a", "a"}},
			expected: "a**",
		},
		{
			name:     "content-based ifchanged without else",
			template: `{% for item in items %}{% ifchanged %}[{{ item }}]{% endifchanged %}{% endfor %}`,
			context:  pongo2.Context{"items": []string{"a", "a", "b", "b", "c"}},
			expected: "[a][b][c]",
		},
		{
			name:     "expression-based ifchanged with else",
			template: `{% for item in items %}{% ifchanged item %}{{ item }}{% else %}*{% endifchanged %}{% endfor %}`,
			context:  pongo2.Context{"items": []string{"a", "a", "b", "c", "c"}},
			expected: "a*bc*",
		},
		{
			name:     "expression-based ifchanged without else",
			template: `{% for item in items %}{% ifchanged item %}[{{ item }}]{% endifchanged %}{% endfor %}`,
			context:  pongo2.Context{"items": []string{"a", "a", "b", "b"}},
			expected: "[a][b]",
		},
		{
			name:     "nested loop with content-based ifchanged and else",
			template: `{% for outer in outers %}{% for inner in inners %}{% ifchanged %}{{ outer }}-{{ inner }}{% else %}*{% endifchanged %}{% endfor %}{% endfor %}`,
			context: pongo2.Context{
				"outers": []string{"A", "B"},
				"inners": []string{"1", "1", "2"},
			},
			expected: "A-1*A-2B-1*B-2",
		},
		{
			name:     "nested loop with expression-based ifchanged without else",
			template: `{% for outer in outers %}{% for inner in inners %}{% ifchanged inner %}[{{ outer }}-{{ inner }}]{% endifchanged %}{% endfor %}{% endfor %}`,
			context: pongo2.Context{
				"outers": []string{"A", "B"},
				"inners": []string{"1", "1", "2"},
			},
			expected: "[A-1][A-2][B-1][B-2]",
		},
		{
			name:     "nested loop with content-based ifchanged without else - original issue scenario",
			template: `{% for outer in outers %}{% for inner in inners %}{% ifchanged %}{{ inner }}{% endifchanged %}{% endfor %}{% endfor %}`,
			context: pongo2.Context{
				"outers": []string{"A", "B"},
				"inners": []string{"x", "x", "y"},
			},
			expected: "xyxy",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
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

func TestBugStringByteIndexing(t *testing.T) {
	// Bug: String indexing used byte offset instead of rune offset.
	// For multi-byte UTF-8 characters (e.g., Chinese, emoji), accessing
	// string[1] would return a garbled byte instead of the second character.
	// This affects both integer index access (e.g., "var.0") and subscript
	// access (e.g., "var[idx]").

	tests := []struct {
		name     string
		template string
		context  pongo2.Context
		expected string
	}{
		{
			name:     "ASCII string index 0",
			template: `{{ s.0 }}`,
			context:  pongo2.Context{"s": "hello"},
			expected: "h",
		},
		{
			name:     "ASCII string index 1",
			template: `{{ s.1 }}`,
			context:  pongo2.Context{"s": "hello"},
			expected: "e",
		},
		{
			name:     "multi-byte string index 0",
			template: `{{ s.0 }}`,
			context:  pongo2.Context{"s": "日本語"},
			expected: "日",
		},
		{
			name:     "multi-byte string index 1",
			template: `{{ s.1 }}`,
			context:  pongo2.Context{"s": "日本語"},
			expected: "本",
		},
		{
			name:     "multi-byte string index 2",
			template: `{{ s.2 }}`,
			context:  pongo2.Context{"s": "日本語"},
			expected: "語",
		},
		{
			name:     "mixed ASCII and multi-byte index",
			template: `{{ s.1 }}`,
			context:  pongo2.Context{"s": "aüc"},
			expected: "ü",
		},
		{
			name:     "subscript access multi-byte string",
			template: `{{ s[idx] }}`,
			context:  pongo2.Context{"s": "日本語", "idx": 2},
			expected: "語",
		},
		{
			name:     "out of bounds returns empty for multi-byte",
			template: `{{ s.3 }}`,
			context:  pongo2.Context{"s": "日本語"},
			expected: "",
		},
		{
			name:     "emoji string indexing",
			template: `{{ s.1 }}`,
			context:  pongo2.Context{"s": "A😀B"},
			expected: "😀",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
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

func TestBugLjustRjustErrorMessage(t *testing.T) {
	// Bug: ljust and rjust used %c format verb instead of %d in error messages.
	// With maxCharPadding=10000, %c would render U+2710 (✐) instead of "10000".

	tests := []struct {
		name            string
		template        string
		expectedContain string
	}{
		{
			name:            "ljust error contains number not unicode",
			template:        `{{ "x"|ljust:20000 }}`,
			expectedContain: "10000",
		},
		{
			name:            "rjust error contains number not unicode",
			template:        `{{ "x"|rjust:20000 }}`,
			expectedContain: "10000",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}

			_, err = tpl.Execute(nil)
			if err == nil {
				t.Fatal("expected an error but got none")
			}

			errMsg := err.Error()
			if !strings.Contains(errMsg, tt.expectedContain) {
				t.Errorf("error message should contain %q, got %q", tt.expectedContain, errMsg)
			}
		})
	}
}

func TestBugAutoescapeNotRestoredOnError(t *testing.T) {
	// Bug: tagAutoescapeNode.Execute did not restore ctx.Autoescape when
	// wrapper.Execute returned an error. The fix uses defer to ensure
	// the autoescape state is always restored.

	tpl, err := pongo2.FromString(`{% autoescape off %}{{ safe }}{% endautoescape %}{{ unsafe }}`)
	if err != nil {
		t.Fatalf("failed to parse template: %v", err)
	}

	result, err := tpl.Execute(pongo2.Context{
		"safe":   "<b>bold</b>",
		"unsafe": "<script>xss</script>",
	})
	if err != nil {
		t.Fatalf("failed to execute template: %v", err)
	}

	expected := "<b>bold</b>&lt;script&gt;xss&lt;/script&gt;"
	if result != expected {
		t.Errorf("expected %q, got %q", expected, result)
	}

	// Nested autoescape blocks restore correctly.
	tpl2, err := pongo2.FromString(`{% autoescape off %}{% autoescape on %}{{ inner }}{% endautoescape %}{{ outer }}{% endautoescape %}`)
	if err != nil {
		t.Fatalf("failed to parse template: %v", err)
	}

	result2, err := tpl2.Execute(pongo2.Context{
		"inner": "<i>inner</i>",
		"outer": "<b>outer</b>",
	})
	if err != nil {
		t.Fatalf("failed to execute template: %v", err)
	}

	expected2 := "&lt;i&gt;inner&lt;/i&gt;<b>outer</b>"
	if result2 != expected2 {
		t.Errorf("expected %q, got %q", expected2, result2)
	}
}

func TestBugLexerColumnMultiByteUTF8(t *testing.T) {
	// Bug: The lexer incremented col by byte width instead of 1 for each rune.
	// For multi-byte UTF-8 characters, error column numbers would be wrong.

	tests := []struct {
		name        string
		template    string
		expectedCol string
	}{
		{
			name:        "error column with only ASCII (baseline)",
			template:    "abc{{ invalid_syntax( }}",
			expectedCol: "Col 23",
		},
		{
			name:        "error column after multi-byte chars",
			template:    "日本語{{ invalid_syntax( }}",
			expectedCol: "Col 23",
		},
		{
			name:        "error column after mixed ASCII and multi-byte",
			template:    "aüc{{ invalid_syntax( }}",
			expectedCol: "Col 23",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := pongo2.FromString(tt.template)
			if err == nil {
				t.Fatal("expected a parse error but got none")
			}

			errMsg := err.Error()
			if !strings.Contains(errMsg, tt.expectedCol) {
				t.Errorf("error message should contain %q, got %q", tt.expectedCol, errMsg)
			}
		})
	}
}

func TestBugNegateFloatReturns1Point1(t *testing.T) {
	// Bug: Negate() returned float64(1.1) instead of float64(1.0) when
	// negating a zero float value. This was a typo in the source code.

	tpl, err := pongo2.FromString(`{% if not zero_float %}yes{% else %}no{% endif %}`)
	if err != nil {
		t.Fatalf("failed to parse template: %v", err)
	}

	result, err := tpl.Execute(pongo2.Context{"zero_float": 0.0})
	if err != nil {
		t.Fatalf("failed to execute template: %v", err)
	}

	if result != "yes" {
		t.Errorf("expected %q, got %q", "yes", result)
	}

	tpl2, err := pongo2.FromString(`{{ zero_float|default:"fallback" }}`)
	if err != nil {
		t.Fatalf("failed to parse template: %v", err)
	}

	result2, err := tpl2.Execute(pongo2.Context{"zero_float": 0.0})
	if err != nil {
		t.Fatalf("failed to execute template: %v", err)
	}

	if result2 != "fallback" {
		t.Errorf("expected %q, got %q", "fallback", result2)
	}

	// Test that negated non-zero float gives 0.0
	v := pongo2.AsValue(3.14)
	negated := v.Negate()
	if negated.Float() != 0.0 {
		t.Errorf("Negate() of non-zero float should be 0.0, got %v", negated.Float())
	}

	// Test that negated zero float gives 1.0 (not 1.1)
	v2 := pongo2.AsValue(0.0)
	negated2 := v2.Negate()
	if negated2.Float() != 1.0 {
		t.Errorf("Negate() of zero float should be 1.0, got %v", negated2.Float())
	}
}

func TestBugWidthratioDoubleRounding(t *testing.T) {
	// Bug: widthratio used Ceil(x + 0.5) which double-rounds.
	// For exact integer results like 50/100*200 = 100.0,
	// Ceil(100.0 + 0.5) = 101 instead of the correct 100.

	tests := []struct {
		name     string
		template string
		expected string
	}{
		{
			name:     "exact integer result not inflated",
			template: `{% widthratio 50 100 200 %}`,
			expected: "100",
		},
		{
			name:     "exact integer result 75/100*400",
			template: `{% widthratio 75 100 400 %}`,
			expected: "300",
		},
		{
			name:     "fractional result rounds correctly",
			template: `{% widthratio 175 200 100 %}`,
			expected: "88",
		},
		{
			name:     "small fraction rounds down",
			template: `{% widthratio 1 3 100 %}`,
			expected: "33",
		},
		{
			name:     "zero value",
			template: `{% widthratio 0 100 200 %}`,
			expected: "0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}

			result, err := tpl.Execute(nil)
			if err != nil {
				t.Fatalf("failed to execute template: %v", err)
			}

			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestBugIfnotequalErrorMessage(t *testing.T) {
	// Bug: ifnotequal's error message incorrectly says "ifequal" instead of "ifnotequal".

	_, err := pongo2.FromString(`{% ifnotequal a b c %}{% endifnotequal %}`)
	if err == nil {
		t.Fatal("expected an error but got none")
	}

	errMsg := err.Error()
	if !strings.Contains(errMsg, "ifnotequal") {
		t.Errorf("error message should mention 'ifnotequal', got %q", errMsg)
	}
}

func TestBugCycleSharedState(t *testing.T) {
	// Bug: tagCycleNode.idx was stored on the AST node, which is shared
	// across all concurrent executions of the same parsed template.
	// This caused two problems:
	// 1. Data race: concurrent idx++ without synchronization
	// 2. Semantic bug: one execution's cycle position affected another,
	//    producing wrong output (e.g., "bcabca" instead of "abcabc")
	//
	// Each template execution must have independent cycle state.

	tpl, err := pongo2.FromString(`{% for i in items %}{% cycle "a" "b" "c" %}{% endfor %}`)
	if err != nil {
		t.Fatalf("failed to parse template: %v", err)
	}

	ctx := pongo2.Context{"items": []int{1, 2, 3, 4, 5, 6}}
	const expected = "abcabc"

	// First: verify sequential executions produce consistent results.
	// With shared state on the node, the second execution would start
	// where the first left off (idx=6), producing wrong output.
	for i := range 5 {
		result, err := tpl.Execute(ctx)
		if err != nil {
			t.Fatalf("execution %d: unexpected error: %v", i, err)
		}
		if result != expected {
			t.Errorf("execution %d: got %q, want %q", i, result, expected)
		}
	}

	// Second: verify concurrent executions are also correct.
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := tpl.Execute(ctx)
			if err != nil {
				t.Errorf("concurrent: unexpected error: %v", err)
				return
			}
			if result != expected {
				t.Errorf("concurrent: got %q, want %q", result, expected)
			}
		}()
	}
	wg.Wait()
}

func TestBugIfchangedSharedState(t *testing.T) {
	// Bug: tagIfchangedNode.lastValues and lastContent were stored on the
	// AST node, which is shared across all concurrent executions.
	// This caused two problems:
	// 1. Data race: concurrent writes to lastValues/lastContent
	// 2. Semantic bug: ifchanged compares against state from a DIFFERENT
	//    execution, so the first item might be suppressed if a previous
	//    execution ended with the same value.
	//
	// Each template execution must have independent ifchanged state.

	tpl, err := pongo2.FromString(`{% for item in items %}{% ifchanged %}{{ item }}{% endifchanged %}{% endfor %}`)
	if err != nil {
		t.Fatalf("failed to parse template: %v", err)
	}

	ctx := pongo2.Context{"items": []string{"a", "a", "b", "b", "c"}}
	const expected = "abc"

	// First: verify sequential executions produce consistent results.
	// With shared state, the second execution starts with lastContent="c"
	// from the first execution, so "a" would be correctly shown (different
	// from "c"), but the pattern breaks in more complex scenarios.
	// Use a case where it definitely breaks: items starting with the same
	// value the previous execution ended with.
	tplSameEnd, err := pongo2.FromString(`{% for item in items %}{% ifchanged %}{{ item }}{% endifchanged %}{% endfor %}`)
	if err != nil {
		t.Fatalf("failed to parse template: %v", err)
	}

	// Items end with "x", so next execution starting with "x" would skip it
	ctxEndsX := pongo2.Context{"items": []string{"a", "b", "x"}}
	ctxStartsX := pongo2.Context{"items": []string{"x", "y", "z"}}

	// First execution ends with lastContent="x"
	result1, err := tplSameEnd.Execute(ctxEndsX)
	if err != nil {
		t.Fatalf("execution 1: unexpected error: %v", err)
	}
	if result1 != "abx" {
		t.Errorf("execution 1: got %q, want %q", result1, "abx")
	}

	// Second execution should output "x" even though previous ended with "x"
	result2, err := tplSameEnd.Execute(ctxStartsX)
	if err != nil {
		t.Fatalf("execution 2: unexpected error: %v", err)
	}
	if result2 != "xyz" {
		t.Errorf("execution 2: got %q, want %q (ifchanged state leaked from previous execution)", result2, "xyz")
	}

	// Also verify concurrent executions produce correct results.
	var wg2 sync.WaitGroup
	for range 20 {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			result, err := tpl.Execute(ctx)
			if err != nil {
				t.Errorf("concurrent: unexpected error: %v", err)
				return
			}
			if result != expected {
				t.Errorf("concurrent: got %q, want %q", result, expected)
			}
		}()
	}
	wg2.Wait()
}

func TestBugWidthratioDivisionByZero(t *testing.T) {
	// Bug: widthratio does not check for division by zero when max=0.
	// Django returns "0" in this case.

	tests := []struct {
		name     string
		template string
		expected string
	}{
		{
			name:     "max is zero literal",
			template: `{% widthratio 50 0 200 %}`,
			expected: "0",
		},
		{
			name:     "max is zero variable",
			template: `{% widthratio value max_value width %}`,
			expected: "0",
		},
		{
			name:     "all zeros",
			template: `{% widthratio 0 0 0 %}`,
			expected: "0",
		},
		{
			name:     "max zero with as variable",
			template: `{% widthratio 50 0 200 as result %}{{ result }}`,
			expected: "0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}

			ctx := pongo2.Context{"value": 50, "max_value": 0, "width": 200}
			result, err := tpl.Execute(ctx)
			if err != nil {
				t.Fatalf("failed to execute template: %v", err)
			}

			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestWidthratioBankersRounding(t *testing.T) {
	tests := []struct {
		name     string
		template string
		context  pongo2.Context
		expected string
	}{
		{
			name:     "half rounds to even (12.5 -> 12)",
			template: "{% widthratio 1 4 50 %}",
			expected: "12",
		},
		{
			name:     "half rounds to even (87.5 -> 88)",
			template: "{% widthratio 175 200 100 %}",
			expected: "88",
		},
		{
			name:     "half rounds to even (0.5 -> 0)",
			template: "{% widthratio 1 200 100 %}",
			expected: "0",
		},
		{
			name:     "half rounds to even (2.5 -> 2)",
			template: "{% widthratio 1 20 50 %}",
			expected: "2",
		},
		{
			name:     "non-half rounds normally (33.33 -> 33)",
			template: "{% widthratio 1 3 100 %}",
			expected: "33",
		},
		{
			name:     "exact value (50.0 -> 50)",
			template: "{% widthratio 50 100 100 %}",
			expected: "50",
		},
		{
			name:     "zero max_value returns 0",
			template: "{% widthratio 50 0 100 %}",
			expected: "0",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}
			ctx := tt.context
			if ctx == nil {
				ctx = pongo2.Context{}
			}
			result, err := tpl.Execute(ctx)
			if err != nil {
				t.Fatalf("failed to execute template: %v", err)
			}
			if result != tt.expected {
				t.Errorf("%s\ngot:  %q\nwant: %q", tt.template, result, tt.expected)
			}
		})
	}
}

func TestBugTruncatecharsHTMLByteVsRuneComparison(t *testing.T) {
	// Bug: truncatechars_html's finalize function checks `textcounter < len(value)`
	// where textcounter counts runes but len(value) counts bytes. For multi-byte
	// UTF-8 strings, the byte length is always greater than the rune count, causing
	// the ellipsis to be added incorrectly when the full text fits within the limit.

	tests := []struct {
		name     string
		template string
		expected string
	}{
		{
			name:     "multi-byte chars exactly at limit should not add ellipsis",
			template: `{{ "你好世界"|safe|truncatechars_html:4 }}`,
			expected: "你好世界", // 4 chars, limit 4, no truncation needed
		},
		{
			name:     "multi-byte chars over limit adds ellipsis",
			template: `{{ "你好世界天"|safe|truncatechars_html:4 }}`,
			expected: "你好世…", // 5 chars, limit 4 -> 3 chars + ellipsis
		},
		{
			name:     "ASCII exactly at limit no ellipsis",
			template: `{{ "abcd"|safe|truncatechars_html:4 }}`,
			expected: "abcd",
		},
		{
			name:     "multi-byte in HTML at limit",
			template: `{{ "<p>你好世界</p>"|safe|truncatechars_html:4 }}`,
			expected: "<p>你好世界</p>", // 4 text chars, limit 4, HTML tags don't count
		},
		// Unusual / edge cases with bare angle brackets and malformed HTML
		{
			name:     "bare less-than treated as tag opener",
			template: `{{ "a < b"|safe|truncatechars_html:5 }}`,
			expected: "a < b", // '<' starts a "tag", ' b' becomes tag content; only 2 text runes ("a" and " "), fits in limit
		},
		{
			name:     "bare greater-than counted as text",
			template: `{{ "a > b > c"|safe|truncatechars_html:3 }}`,
			expected: "a …", // countHTMLTextRunes counts 7 text runes (> doesn't start/end tags outside a tag), truncation at 2 chars + ellipsis
		},
		{
			name:     "only less-than sign",
			template: `{{ "<"|safe|truncatechars_html:5 }}`,
			expected: "<", // '<' starts tag, no text runes -> no truncation
		},
		{
			name:     "only greater-than sign",
			template: `{{ ">"|safe|truncatechars_html:5 }}`,
			expected: ">", // '>' is counted by countHTMLTextRunes as ending tag state (but we're not in tag) -> 0 text runes? Let's check
		},
		{
			name:     "unclosed tag at end no truncation",
			template: `{{ "hello<br"|safe|truncatechars_html:5 }}`,
			expected: "hello<br", // 5 text chars "hello" fits limit; early return preserves raw string including unclosed tag
		},
		{
			name:     "self-closing tag not counted",
			template: `{{ "<br/>hello"|safe|truncatechars_html:5 }}`,
			expected: "<br/>hello", // 5 text runes, limit 5 -> no truncation
		},
		{
			name:     "nested tags with truncation",
			template: `{{ "<div><p>hello world</p></div>"|safe|truncatechars_html:7 }}`,
			expected: "<div><p>hello …</p></div>", // 11 text chars, limit 7 -> 6 chars + ellipsis
		},
		{
			name:     "empty string",
			template: `{{ ""|safe|truncatechars_html:5 }}`,
			expected: "", // no text at all
		},
		{
			name:     "only tags no text",
			template: `{{ "<p><br/></p>"|safe|truncatechars_html:5 }}`,
			expected: "<p><br/></p>", // 0 text runes, fits in limit
		},
		{
			name:     "limit zero",
			template: `{{ "hello"|safe|truncatechars_html:0 }}`,
			expected: "…", // over limit, 0-1 = max(0) -> immediate ellipsis
		},
		{
			name:     "limit one with text",
			template: `{{ "hi"|safe|truncatechars_html:1 }}`,
			expected: "…", // 2 text runes > 1, reserve 1 for ellipsis -> 0 chars + ellipsis
		},
		{
			name:     "consecutive angle brackets",
			template: `{{ "<<>>abc"|safe|truncatechars_html:10 }}`,
			expected: "<<>>abc", // fits in limit
		},
		{
			name:     "greater-than before less-than no truncation",
			template: `{{ "a>b<c"|safe|truncatechars_html:10 }}`,
			expected: "a>b<c", // 2 text runes ("a", "b") fits limit; early return preserves raw string
		},
		{
			name:     "unclosed tag with truncation",
			template: `{{ "hello world<br"|safe|truncatechars_html:5 }}`,
			expected: "hell…", // 11 text runes > 5; truncate at 4 + ellipsis; trailing <br without > is consumed but not pushed to stack
		},
		{
			name:     "bare less-than with truncation",
			template: `{{ "abcde < fgh"|safe|truncatechars_html:4 }}`,
			expected: "abc…", // '<' starts tag so only "abcde " is 6 text runes by countHTMLTextRunes; truncate at 3 + ellipsis
		},
		{
			name:     "bare greater-than with truncation",
			template: `{{ "a>bcdefgh"|safe|truncatechars_html:4 }}`,
			expected: "a>b…", // helper treats '>' as text when not in tag; 9 text runes > 4; truncate at 3 + ellipsis
		},
		{
			name:     "multiple unclosed tags with truncation",
			template: `{{ "<b><i>hello world</i></b>"|safe|truncatechars_html:8 }}`,
			expected: "<b><i>hello w…</i></b>", // 11 text chars, limit 8 -> 7 + ellipsis
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}
			result, err := tpl.Execute(nil)
			if err != nil {
				t.Fatalf("failed to execute template: %v", err)
			}
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestBugSlugifyAccentedCharacters(t *testing.T) {
	// Bug: slugify strips all non-ASCII characters without first normalizing
	// via NFKD. Django's slugify normalizes accented characters to their base
	// form (e.g., é → e) before stripping remaining non-ASCII. This means
	// pongo2 produces "hllo" for "Héllo" instead of Django's "hello".

	tests := []struct {
		name     string
		template string
		expected string
	}{
		{
			name:     "accented e is normalized to e",
			template: `{{ "Héllo Wörld"|slugify }}`,
			expected: "hello-world",
		},
		{
			name:     "German umlauts",
			template: `{{ "Über uns"|slugify }}`,
			expected: "uber-uns",
		},
		{
			name:     "French accents",
			template: `{{ "Café résumé"|slugify }}`,
			expected: "cafe-resume",
		},
		{
			name:     "pure ASCII unchanged",
			template: `{{ "Hello World"|slugify }}`,
			expected: "hello-world",
		},
		{
			name:     "CJK characters still stripped",
			template: `{{ "hello 世界"|slugify }}`,
			expected: "hello",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}
			result, err := tpl.Execute(nil)
			if err != nil {
				t.Fatalf("failed to execute template: %v", err)
			}
			if result != tt.expected {
				t.Errorf("expected %q, got %q", tt.expected, result)
			}
		})
	}
}

func TestBugDictsortNumericFieldStringSorted(t *testing.T) {
	// dictsort on a numeric field should sort numerically, not lexicographically.
	// With string sorting, "5" > "30" because '5' > '3', giving wrong order.
	tests := []struct {
		name     string
		template string
		context  pongo2.Context
		expected string
	}{
		{
			name:     "single-digit vs multi-digit numeric sorting",
			template: `{% for item in items|dictsort:"age" %}{{ item.age }}{% if not forloop.Last %},{% endif %}{% endfor %}`,
			context: pongo2.Context{
				"items": []map[string]any{
					{"name": "Charlie", "age": 30},
					{"name": "Alice", "age": 5},
					{"name": "Bob", "age": 25},
				},
			},
			expected: "5,25,30",
		},
		{
			name:     "dictsortreversed with numeric field",
			template: `{% for item in items|dictsortreversed:"age" %}{{ item.age }}{% if not forloop.Last %},{% endif %}{% endfor %}`,
			context: pongo2.Context{
				"items": []map[string]any{
					{"name": "Alice", "age": 5},
					{"name": "Bob", "age": 25},
					{"name": "Charlie", "age": 30},
				},
			},
			expected: "30,25,5",
		},
		{
			name:     "float values sorted numerically",
			template: `{% for item in items|dictsort:"score" %}{{ item.score }}{% if not forloop.Last %},{% endif %}{% endfor %}`,
			context: pongo2.Context{
				"items": []map[string]any{
					{"name": "A", "score": 9.5},
					{"name": "B", "score": 10.1},
					{"name": "C", "score": 2.3},
				},
			},
			expected: "2.300000,9.500000,10.100000",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("template parse error: %v", err)
			}
			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("template execute error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

type trackingReadCloser struct {
	io.Reader
	closed atomic.Bool
}

func (t *trackingReadCloser) Close() error {
	t.closed.Store(true)
	return nil
}

// closerTrackingLoader is a TemplateLoader that returns trackingReadCloser
// so we can verify Close is called after reading.
type closerTrackingLoader struct {
	readers []*trackingReadCloser
}

func (l *closerTrackingLoader) Abs(base, name string) string {
	return name
}

func (l *closerTrackingLoader) Get(path string) (io.Reader, error) {
	rc := &trackingReadCloser{
		Reader: strings.NewReader("Hello {{ name }}"),
	}
	l.readers = append(l.readers, rc)
	return rc, nil
}

func TestBugFromFileReaderNotClosed(t *testing.T) {
	// TemplateSet.FromFile should close the io.Reader returned by the loader
	// if it implements io.Closer. This prevents resource leaks with loaders
	// that return file handles (e.g. FSLoader).
	loader := &closerTrackingLoader{}
	set := pongo2.NewSet("test-close", loader)

	_, err := set.FromFile("test.html")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(loader.readers) == 0 {
		t.Fatal("expected at least one reader to be created")
	}

	for i, rc := range loader.readers {
		if !rc.closed.Load() {
			t.Errorf("reader %d was not closed after FromFile", i)
		}
	}
}

// recursiveIncludeLoader serves templates that include themselves or each other,
// used to test that recursive includes fall back to lazy evaluation instead of
// causing infinite recursion at parse time.
type recursiveIncludeLoader struct {
	templates map[string]string
}

func (l *recursiveIncludeLoader) Abs(base, name string) string {
	return name
}

func (l *recursiveIncludeLoader) Get(path string) (io.Reader, error) {
	content, ok := l.templates[path]
	if !ok {
		return nil, fmt.Errorf("template %q not found", path)
	}
	return strings.NewReader(content), nil
}

func TestBugRecursiveIncludeInfiniteLoop(t *testing.T) {
	// Bug: When template A includes itself (or A includes B which includes A),
	// the parser would recurse infinitely at parse time because FromFile
	// called itself through the include tag parser. The fix detects templates
	// currently being parsed and falls back to lazy evaluation for the
	// recursive include.

	t.Run("direct self-inclusion parses without hanging", func(t *testing.T) {
		loader := &recursiveIncludeLoader{templates: map[string]string{
			"self.html": `{% if stop %}done{% else %}{% include "self.html" with stop=1 %}{% endif %}`,
		}}
		set := pongo2.NewSet("test-self", loader)

		tpl, err := set.FromFile("self.html")
		if err != nil {
			t.Fatalf("failed to parse self-including template: %v", err)
		}

		result, err := tpl.Execute(pongo2.Context{})
		if err != nil {
			t.Fatalf("failed to execute: %v", err)
		}
		if result != "done" {
			t.Errorf("expected %q, got %q", "done", result)
		}
	})

	t.Run("indirect recursion A includes B includes A", func(t *testing.T) {
		loader := &recursiveIncludeLoader{templates: map[string]string{
			"a.html": `A{% if not stop %}{% include "b.html" with stop=1 %}{% endif %}`,
			"b.html": `B{% if not stop %}{% include "a.html" with stop=1 %}{% endif %}`,
		}}
		set := pongo2.NewSet("test-indirect", loader)

		tpl, err := set.FromFile("a.html")
		if err != nil {
			t.Fatalf("failed to parse: %v", err)
		}

		result, err := tpl.Execute(pongo2.Context{})
		if err != nil {
			t.Fatalf("failed to execute: %v", err)
		}
		if result != "AB" {
			t.Errorf("expected %q, got %q", "AB", result)
		}
	})

	t.Run("recursive include with if_exists", func(t *testing.T) {
		loader := &recursiveIncludeLoader{templates: map[string]string{
			"page.html": `{% if not done %}content{% include "page.html" if_exists with done=1 %}{% else %}end{% endif %}`,
		}}
		set := pongo2.NewSet("test-if-exists", loader)

		tpl, err := set.FromFile("page.html")
		if err != nil {
			t.Fatalf("failed to parse: %v", err)
		}

		result, err := tpl.Execute(pongo2.Context{})
		if err != nil {
			t.Fatalf("failed to execute: %v", err)
		}
		if result != "contentend" {
			t.Errorf("expected %q, got %q", "contentend", result)
		}
	})
}

func TestBugGetdigitNonDigitCharacters(t *testing.T) {
	// Bug: get_digit subtracts 48 (ASCII '0') from a character without checking
	// if it's a digit. For inputs like "-123", position 4 accesses the '-' char
	// producing an incorrect result (-3 instead of returning the original value).
	// Django converts to int first, avoiding this issue.

	tests := []struct {
		name     string
		template string
		context  pongo2.Context
		expected string
	}{
		{
			name:     "negative number digit beyond digits",
			template: `{{ val|get_digit:4 }}`,
			context:  pongo2.Context{"val": "-123"},
			expected: "-123", // should return original - position exceeds digit count
		},
		{
			name:     "negative number valid digit",
			template: `{{ val|get_digit:1 }}`,
			context:  pongo2.Context{"val": "-123"},
			expected: "3",
		},
		{
			name:     "float string",
			template: `{{ val|get_digit:1 }}`,
			context:  pongo2.Context{"val": "12.5"},
			expected: "12.5", // Django returns original for non-integer strings
		},
		{
			name:     "integer input",
			template: `{{ val|get_digit:2 }}`,
			context:  pongo2.Context{"val": 12345},
			expected: "4",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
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

func TestBugPluralizeFloatTruncation(t *testing.T) {
	// Bug: pluralize filter uses Integer() which truncates floats like 1.5 to 1,
	// incorrectly treating them as singular. Django uses float comparison against 1.

	tests := []struct {
		name     string
		template string
		context  pongo2.Context
		expected string
	}{
		{
			name:     "float 1.5 should pluralize",
			template: `{{ val|pluralize }}`,
			context:  pongo2.Context{"val": 1.5},
			expected: "s",
		},
		{
			name:     "float 1.0 should be singular",
			template: `{{ val|pluralize }}`,
			context:  pongo2.Context{"val": 1.0},
			expected: "",
		},
		{
			name:     "float 0.5 should pluralize",
			template: `{{ val|pluralize }}`,
			context:  pongo2.Context{"val": 0.5},
			expected: "s",
		},
		{
			name:     "int 1 should be singular",
			template: `{{ val|pluralize }}`,
			context:  pongo2.Context{"val": 1},
			expected: "",
		},
		{
			name:     "int 2 should pluralize",
			template: `{{ val|pluralize }}`,
			context:  pongo2.Context{"val": 2},
			expected: "s",
		},
		{
			name:     "float 1.5 with custom suffix",
			template: `{{ val|pluralize:"y,ies" }}`,
			context:  pongo2.Context{"val": 1.5},
			expected: "ies",
		},
		{
			name:     "float 1.0 with custom suffix",
			template: `{{ val|pluralize:"y,ies" }}`,
			context:  pongo2.Context{"val": 1.0},
			expected: "y",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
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

func TestBugUrlizetruncByteVsRuneLength(t *testing.T) {
	// Bug: urlizetrunc uses len() (byte length) and byte slicing to truncate
	// URLs, which can split multi-byte UTF-8 characters. Should use rune-based
	// operations like other truncation filters.

	t.Run("unicode url truncation uses rune length", func(t *testing.T) {
		result, err := pongo2.ApplyFilter("urlizetrunc", pongo2.AsValue("http://www.例え.com/path"), pongo2.AsValue(15))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		output := result.String()
		// The title text should have valid UTF-8, not broken multi-byte chars
		if !utf8.ValidString(output) {
			t.Errorf("output contains invalid UTF-8: %q", output)
		}
		// The title should contain "例え" (both chars), not just "例" (truncated mid-rune)
		if !strings.Contains(output, "例え") {
			t.Errorf("expected output to contain '例え', got %q", output)
		}
	})
}

func TestBugYesnoNilWithTwoArgs(t *testing.T) {
	// Bug: yesno with 2 custom args ("yeah,nope") should map nil to "nope"
	// (same as false), but pongo2 returns "maybe" (the default).
	// Django: None with 2 args converts None to False.

	tests := []struct {
		name     string
		template string
		context  pongo2.Context
		expected string
	}{
		{
			name:     "nil with two args maps to no",
			template: `{{ val|yesno:"yeah,nope" }}`,
			context:  pongo2.Context{"val": nil},
			expected: "nope",
		},
		{
			name:     "nil with three args maps to maybe",
			template: `{{ val|yesno:"yeah,nope,dunno" }}`,
			context:  pongo2.Context{"val": nil},
			expected: "dunno",
		},
		{
			name:     "nil with no args maps to maybe",
			template: `{{ val|yesno }}`,
			context:  pongo2.Context{"val": nil},
			expected: "maybe",
		},
		{
			name:     "true with two args",
			template: `{{ val|yesno:"yeah,nope" }}`,
			context:  pongo2.Context{"val": true},
			expected: "yeah",
		},
		{
			name:     "false with two args",
			template: `{{ val|yesno:"yeah,nope" }}`,
			context:  pongo2.Context{"val": false},
			expected: "nope",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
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

func TestBugLinebreaksbrWindowsNewlines(t *testing.T) {
	// Bug: linebreaksbr only replaces \n, not \r\n (Windows) or \r (old Mac).
	// Django normalizes all newline types before processing.

	tests := []struct {
		name     string
		template string
		context  pongo2.Context
		expected string
	}{
		{
			name:     "windows line endings",
			template: `{% autoescape off %}{{ text|linebreaksbr }}{% endautoescape %}`,
			context:  pongo2.Context{"text": "line1\r\nline2\r\nline3"},
			expected: "line1<br />line2<br />line3",
		},
		{
			name:     "old mac line endings",
			template: `{% autoescape off %}{{ text|linebreaksbr }}{% endautoescape %}`,
			context:  pongo2.Context{"text": "line1\rline2\rline3"},
			expected: "line1<br />line2<br />line3",
		},
		{
			name:     "unix line endings still work",
			template: `{% autoescape off %}{{ text|linebreaksbr }}{% endautoescape %}`,
			context:  pongo2.Context{"text": "line1\nline2\nline3"},
			expected: "line1<br />line2<br />line3",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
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

func TestBugLinebreaksWindowsNewlines(t *testing.T) {
	// Bug: linebreaks filter only splits on \n, not \r\n or \r.

	tests := []struct {
		name     string
		template string
		context  pongo2.Context
		expected string
	}{
		{
			name:     "windows double newline creates paragraphs",
			template: `{% autoescape off %}{{ text|linebreaks }}{% endautoescape %}`,
			context:  pongo2.Context{"text": "para1\r\n\r\npara2"},
			expected: "<p>para1</p>\n\n<p>para2</p>",
		},
		{
			name:     "windows single newline creates br",
			template: `{% autoescape off %}{{ text|linebreaks }}{% endautoescape %}`,
			context:  pongo2.Context{"text": "line1\r\nline2"},
			expected: "<p>line1<br />line2</p>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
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

func TestBugLinenumbersWindowsNewlines(t *testing.T) {
	// Bug: linenumbers splits on \n only, not handling \r\n or \r.

	tpl, err := pongo2.FromString(`{% autoescape off %}{{ text|linenumbers }}{% endautoescape %}`)
	if err != nil {
		t.Fatalf("failed to parse template: %v", err)
	}

	result, err := tpl.Execute(pongo2.Context{"text": "line1\r\nline2\r\nline3"})
	if err != nil {
		t.Fatalf("failed to execute template: %v", err)
	}

	expected := "1. line1\n2. line2\n3. line3"
	if result != expected {
		t.Errorf("expected %q, got %q", expected, result)
	}
}

func TestBugTruncatewordsEllipsis(t *testing.T) {
	// Django uses unicode ellipsis (…) not three dots (...)
	tests := []struct {
		name     string
		template string
		context  pongo2.Context
		expected string
	}{
		{
			name:     "truncatewords uses unicode ellipsis",
			template: `{{ text|truncatewords:2 }}`,
			context:  pongo2.Context{"text": "Hello beautiful world"},
			expected: "Hello beautiful \u2026",
		},
		{
			name:     "truncatewords no truncation no ellipsis",
			template: `{{ text|truncatewords:5 }}`,
			context:  pongo2.Context{"text": "Hello world"},
			expected: "Hello world",
		},
		{
			name:     "truncatewords_html uses unicode ellipsis",
			template: `{{ text|safe|truncatewords_html:2 }}`,
			context:  pongo2.Context{"text": "<p>Hello beautiful world</p>"},
			expected: "<p>Hello beautiful \u2026</p>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("execute error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestBugJSONScriptIDEscaping(t *testing.T) {
	// json_script element_id must be fully HTML-escaped, not just double quotes
	tests := []struct {
		name     string
		template string
		context  pongo2.Context
		expected string
	}{
		{
			name:     "angle brackets in id",
			template: `{{ val|json_script:id }}`,
			context:  pongo2.Context{"val": "safe", "id": "test<script>"},
			expected: `<script id="test&lt;script&gt;" type="application/json">"safe"</script>`,
		},
		{
			name:     "ampersand in id",
			template: `{{ val|json_script:id }}`,
			context:  pongo2.Context{"val": "safe", "id": "test&foo"},
			expected: `<script id="test&amp;foo" type="application/json">"safe"</script>`,
		},
		{
			name:     "single quote in id",
			template: `{{ val|json_script:id }}`,
			context:  pongo2.Context{"val": "safe", "id": "test'foo"},
			expected: `<script id="test&#39;foo" type="application/json">"safe"</script>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("execute error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestBugFilterDoubleEscaping(t *testing.T) {
	// Filters that produce HTML output must return AsSafeValue to prevent
	// double-escaping when autoescape is enabled (the default).
	tests := []struct {
		name     string
		template string
		context  pongo2.Context
		expected string
	}{
		{
			name:     "escape filter not double-escaped",
			template: `{{ val|escape }}`,
			context:  pongo2.Context{"val": "<b>test</b>"},
			expected: "&lt;b&gt;test&lt;/b&gt;",
		},
		{
			name:     "escapejs filter not double-escaped",
			template: `{{ val|escapejs }}`,
			context:  pongo2.Context{"val": `he said "hello"`},
			expected: `he said \u0022hello\u0022`,
		},
		{
			name:     "linebreaks filter not double-escaped",
			template: `{{ val|linebreaks }}`,
			context:  pongo2.Context{"val": "hello\nworld"},
			expected: "<p>hello<br />world</p>",
		},
		{
			name:     "linebreaksbr filter not double-escaped",
			template: `{{ val|linebreaksbr }}`,
			context:  pongo2.Context{"val": "hello\nworld"},
			expected: "hello<br />world",
		},
		{
			name:     "urlize filter not double-escaped",
			template: `{{ val|urlize }}`,
			context:  pongo2.Context{"val": "Visit http://example.com"},
			expected: `Visit <a href="http://example.com" rel="nofollow">http://example.com</a>`,
		},
		{
			name:     "urlizetrunc filter not double-escaped",
			template: `{{ val|urlizetrunc:15 }}`,
			context:  pongo2.Context{"val": "Visit http://example.com"},
			expected: `Visit <a href="http://example.com" rel="nofollow">http://example…</a>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("execute error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestBugIncludeOnlyWithoutWith(t *testing.T) {
	// Django supports {% include "file" only %} without "with" keyword.
	// This should include the template with an empty context (no parent variables).
	fs := fstest.MapFS{
		"child.html": &fstest.MapFile{Data: []byte("val={{ val }}")},
	}
	set := pongo2.NewSet("test", pongo2.NewFSLoader(fs))

	tpl, err := set.FromString(`{% include "child.html" only %}`)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}

	result, err := tpl.Execute(pongo2.Context{"val": "hello"})
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}

	// With "only", the parent context variable "val" should NOT be passed
	if result != "val=" {
		t.Errorf("got %q, want %q (parent context should be excluded with 'only')", result, "val=")
	}
}

func TestBugIncludeLazyParseErrorToken(t *testing.T) {
	// When {% include expression %} has a parse error, the error should
	// not panic due to nil token. Using an invalid expression to trigger this.
	fs := fstest.MapFS{
		"test.html": &fstest.MapFile{Data: []byte("test")},
	}
	set := pongo2.NewSet("test", pongo2.NewFSLoader(fs))

	// This should produce a parse error, not a panic
	_, err := set.FromString(`{% include |invalid %}`)
	if err == nil {
		t.Fatal("expected parse error for invalid include expression")
	}
}

func TestBugTrimBlocksRaceCondition(t *testing.T) {
	// TrimBlocks/LStripBlocks token modification must be safe under
	// concurrent execution. Previously, tokens were mutated without
	// synchronization, causing a data race.
	tpl, err := pongo2.FromString("{% if true %}\nhello\n{% endif %}\n")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	tpl.Options.TrimBlocks = true
	tpl.Options.LStripBlocks = true

	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := tpl.Execute(pongo2.Context{})
			if err != nil {
				t.Errorf("execute error: %v", err)
				return
			}
			if !strings.Contains(result, "hello") {
				t.Errorf("unexpected result: %q", result)
			}
		}()
	}
	wg.Wait()
}

func TestBugTimesinceDjangoCompat(t *testing.T) {
	// Bug: timesince/timeuntil used fixed approximations (365 days/year, 30 days/month)
	// instead of calendar-based arithmetic, didn't enforce adjacency rule, and
	// didn't handle wrong-direction dates (future for timesince, past for timeuntil).

	tests := []struct {
		name     string
		template string
		context  pongo2.Context
		expected string
	}{
		{
			name:     "timesince with future date returns 0 minutes",
			template: `{{ d|timesince:now }}`,
			context: pongo2.Context{
				"d":   time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
				"now": time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
			},
			expected: "0 minutes",
		},
		{
			name:     "timeuntil with past date returns 0 minutes",
			template: `{{ d|timeuntil:now }}`,
			context: pongo2.Context{
				"d":   time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC),
				"now": time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
			},
			expected: "0 minutes",
		},
		{
			name:     "adjacency rule: 2 weeks without hours",
			template: `{{ d|timesince:now }}`,
			context: pongo2.Context{
				"d":   time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC),
				"now": time.Date(2024, 1, 15, 15, 0, 0, 0, time.UTC),
			},
			expected: "2 weeks",
		},
		{
			name:     "adjacency rule: 1 year without days",
			template: `{{ d|timesince:now }}`,
			context: pongo2.Context{
				"d":   time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC),
				"now": time.Date(2024, 1, 6, 0, 0, 0, 0, time.UTC),
			},
			expected: "1 year",
		},
		{
			name:     "calendar-based months: Feb 10 to Mar 10",
			template: `{{ d|timesince:now }}`,
			context: pongo2.Context{
				"d":   time.Date(2013, 2, 10, 0, 0, 0, 0, time.UTC),
				"now": time.Date(2014, 3, 10, 0, 0, 0, 0, time.UTC),
			},
			expected: "1 year, 1 month",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}
			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("failed to execute template: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestSlugifyPreservesUnderscores(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"Hello_World", "hello_world"},
		{"hello_world_test", "hello_world_test"},
		{"a_b_c", "a_b_c"},
		{"under_score", "under_score"},
		{"_leading", "leading"},
		{"trailing_", "trailing"},
		{"__double__", "double"},
	}

	for _, tt := range tests {
		tpl, err := pongo2.FromString(`{{ val|slugify }}`)
		if err != nil {
			t.Fatalf("failed to parse template: %v", err)
		}
		result, err := tpl.Execute(pongo2.Context{"val": tt.input})
		if err != nil {
			t.Fatalf("failed to execute template: %v", err)
		}
		if result != tt.expected {
			t.Errorf("slugify(%q) = %q, want %q", tt.input, result, tt.expected)
		}
	}
}

func TestTitleFilterDjangoCompat(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"hello world", "Hello World"},
		{"HELLO WORLD", "Hello World"},
		{"it's a test", "It's A Test"},
		{"they're awesome", "They're Awesome"},
		{"hello-world", "Hello-World"},
		{"hello_world", "Hello_World"},
		{"123abc", "123abc"},
		{"1st place", "1st Place"},
		{"  hello  world  ", "  Hello  World  "},
	}

	for _, tt := range tests {
		tpl, err := pongo2.FromString(`{% autoescape off %}{{ val|title }}{% endautoescape %}`)
		if err != nil {
			t.Fatalf("failed to parse template: %v", err)
		}
		result, err := tpl.Execute(pongo2.Context{"val": tt.input})
		if err != nil {
			t.Fatalf("failed to execute template: %v", err)
		}
		if result != tt.expected {
			t.Errorf("title(%q) = %q, want %q", tt.input, result, tt.expected)
		}
	}
}

func TestUnorderedListDjangoCompat(t *testing.T) {
	tests := []struct {
		name     string
		input    any
		expected string
	}{
		{
			name:     "flat list",
			input:    []string{"Item 1", "Item 2", "Item 3"},
			expected: "\t<li>Item 1</li>\n\t<li>Item 2</li>\n\t<li>Item 3</li>",
		},
		{
			name:     "single item",
			input:    []string{"Solo"},
			expected: "\t<li>Solo</li>",
		},
		{
			name:     "empty list",
			input:    []string{},
			expected: "",
		},
		{
			name:  "nested list",
			input: []any{"States", []any{"Kansas", []any{"Lawrence", "Topeka"}, "Illinois"}},
			expected: "\t<li>States\n" +
				"\t<ul>\n" +
				"\t\t<li>Kansas\n" +
				"\t\t<ul>\n" +
				"\t\t\t<li>Lawrence</li>\n" +
				"\t\t\t<li>Topeka</li>\n" +
				"\t\t</ul>\n" +
				"\t\t</li>\n" +
				"\t\t<li>Illinois</li>\n" +
				"\t</ul>\n" +
				"\t</li>",
		},
		{
			name:     "escaping",
			input:    []string{"<script>", "normal", "a&b"},
			expected: "\t<li>&lt;script&gt;</li>\n\t<li>normal</li>\n\t<li>a&amp;b</li>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(`{{ items|unordered_list }}`)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}
			result, err := tpl.Execute(pongo2.Context{"items": tt.input})
			if err != nil {
				t.Fatalf("failed to execute template: %v", err)
			}
			if result != tt.expected {
				t.Errorf("unordered_list(%v)\ngot:  %q\nwant: %q", tt.input, result, tt.expected)
			}
		})
	}
}

func TestMacroDefaultValueConsistency(t *testing.T) {
	tests := []struct {
		name     string
		template string
		expected string
	}{
		{
			name:     "default value used",
			template: `{% macro greet(name="World") %}Hello, {{ name }}!{% endmacro %}{{ greet() }}`,
			expected: "Hello, World!",
		},
		{
			name:     "positional overrides default",
			template: `{% macro greet(name="World") %}Hello, {{ name }}!{% endmacro %}{{ greet("Go") }}`,
			expected: "Hello, Go!",
		},
		{
			name:     "multiple defaults mixed with positional",
			template: `{% macro test(a, b="B", c="C") %}{{ a }}-{{ b }}-{{ c }}{% endmacro %}{{ test("A") }}`,
			expected: "A-B-C",
		},
		{
			name:     "all positional override defaults",
			template: `{% macro test(a="X", b="Y") %}{{ a }}-{{ b }}{% endmacro %}{{ test("1", "2") }}`,
			expected: "1-2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("failed to parse template: %v", err)
			}
			result, err := tpl.Execute(pongo2.Context{})
			if err != nil {
				t.Fatalf("failed to execute template: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestCenterPaddingMatchesPython(t *testing.T) {
	tests := []struct {
		input    string
		width    int
		expected string
	}{
		// Both margin and width odd → extra space on LEFT
		{"test", 19, "        test       "},
		{"ab", 5, "  ab "},
		// Margin odd, width even → extra space on RIGHT
		{"test2", 20, "       test2        "},
		{"x", 4, " x  "},
		// Even margin → symmetric
		{"test", 20, "        test        "},
		{"test2", 19, "       test2       "},
	}

	for _, tt := range tests {
		tpl, err := pongo2.FromString(fmt.Sprintf(`{{ val|center:%d }}`, tt.width))
		if err != nil {
			t.Fatalf("failed to parse template: %v", err)
		}
		result, err := tpl.Execute(pongo2.Context{"val": tt.input})
		if err != nil {
			t.Fatalf("failed to execute template: %v", err)
		}
		if result != tt.expected {
			t.Errorf("center(%q, %d) = %q, want %q", tt.input, tt.width, result, tt.expected)
		}
	}
}

// TestBugExecuteBlocksWrongTemplateCheck tests that ExecuteBlocks() properly
// finds blocks defined in parent templates when the child doesn't override them.
// Bug: ExecuteBlocks() checked tpl.blocks instead of parent.blocks when walking
// the inheritance chain, causing blocks only defined in parent templates to be
// silently omitted from the result.
//
// The bug manifests when requesting blocks that exist ONLY in a parent template
// and the child template has NO overlapping blocks in the request list.
func TestBugExecuteBlocksWrongTemplateCheck(t *testing.T) {
	memFS := fstest.MapFS{
		"base.tpl": &fstest.MapFile{
			Data: []byte(`{% block header %}Base Header{% endblock %}{% block sidebar %}Base Sidebar{% endblock %}{% block content %}Base Content{% endblock %}`),
		},
		"child.tpl": &fstest.MapFile{
			Data: []byte(`{% extends "base.tpl" %}{% block content %}Child Content{% endblock %}`),
		},
	}

	loader := pongo2.NewFSLoader(memFS)
	set := pongo2.NewSet("test", loader)

	tpl, err := set.FromFile("child.tpl")
	if err != nil {
		t.Fatalf("Failed to parse template: %v", err)
	}

	// Request only blocks that exist in the PARENT but NOT in the child.
	// The child only overrides "content", so "header" and "sidebar" are
	// only in base.tpl. The bug causes these to be silently omitted.
	blocks, err := tpl.ExecuteBlocks(pongo2.Context{}, []string{"header", "sidebar"})
	if err != nil {
		t.Fatalf("Failed to execute blocks: %v", err)
	}

	if header, ok := blocks["header"]; !ok {
		t.Error("Expected 'header' block in result, but it was not found (bug: wrong template checked in ExecuteBlocks)")
	} else if header != "Base Header" {
		t.Errorf("header block: got %q, want %q", header, "Base Header")
	}

	if sidebar, ok := blocks["sidebar"]; !ok {
		t.Error("Expected 'sidebar' block in result, but it was not found (bug: wrong template checked in ExecuteBlocks)")
	} else if sidebar != "Base Sidebar" {
		t.Errorf("sidebar block: got %q, want %q", sidebar, "Base Sidebar")
	}
}

// TestBugSharedContextNilPanic tests that the Shared context is properly
// initialized and can be written to without panicking.
// Bug: newExecutionContext() didn't initialize the Shared field, leaving it nil.
// Writing to ctx.Shared panics with "assignment to entry in nil map".
func TestBugSharedContextNilPanic(t *testing.T) {
	set := pongo2.NewSet("test_shared", &pongo2.DummyLoader{})
	if err := set.RegisterTag("test_shared_write", func(doc *pongo2.Parser, start *pongo2.Token, arguments *pongo2.Parser) (pongo2.INodeTag, error) {
		return &testSharedWriteTag{}, nil
	}); err != nil {
		t.Fatalf("Failed to register tag: %v", err)
	}

	tpl, err := set.FromString("{% test_shared_write %}")
	if err != nil {
		t.Fatalf("Failed to parse template: %v", err)
	}

	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("Writing to Shared context panicked: %v (bug: Shared not initialized)", r)
			}
		}()
		_, err = tpl.Execute(pongo2.Context{})
		if err != nil {
			t.Fatalf("Failed to execute template: %v", err)
		}
	}()
}

type testSharedWriteTag struct{}

func (t *testSharedWriteTag) Execute(ctx *pongo2.ExecutionContext, writer pongo2.TemplateWriter) error {
	ctx.Shared["test_key"] = "test_value"
	return nil
}

// TestBugResolveSubscriptPointerKey tests that map subscript access works
// correctly when the key variable is a pointer type.
// Bug: resolveSubscript() used sv.val.Type() (which may be a pointer type)
// instead of the dereferenced type, causing map lookups with pointer keys
// to silently return empty string.
func TestBugResolveSubscriptPointerKey(t *testing.T) {
	set := pongo2.NewSet("test", &pongo2.DummyLoader{})

	key := "hello"
	tpl, err := set.FromString("{{ m[k] }}")
	if err != nil {
		t.Fatalf("Failed to parse template: %v", err)
	}

	result, err := tpl.Execute(pongo2.Context{
		"m": map[string]int{"hello": 42},
		"k": &key,
	})
	if err != nil {
		t.Fatalf("Failed to execute template: %v", err)
	}

	if result != "42" {
		t.Errorf("Map subscript with pointer key: got %q, want %q (bug: pointer type not dereferenced)", result, "42")
	}
}

// TestBugAndOrPrecedence tests that 'and' has higher precedence than 'or',
// matching Python/Django behavior.
func TestBugAndOrPrecedence(t *testing.T) {
	tests := []struct {
		name     string
		template string
		expected string
	}{
		{
			name:     "false and true or true",
			template: `{% if false and true or true %}yes{% else %}no{% endif %}`,
			expected: "yes", // Python: (false and true) or true = true
		},
		{
			name:     "true or false and false",
			template: `{% if true or false and false %}yes{% else %}no{% endif %}`,
			expected: "yes", // Python: true or (false and false) = true
		},
		{
			name:     "false or true and true",
			template: `{% if false or true and true %}yes{% else %}no{% endif %}`,
			expected: "yes", // Python: false or (true and true) = true
		},
		{
			name:     "false or false and true",
			template: `{% if false or false and true %}yes{% else %}no{% endif %}`,
			expected: "no", // Python: false or (false and true) = false
		},
		{
			name:     "true and false or true and true",
			template: `{% if true and false or true and true %}yes{% else %}no{% endif %}`,
			expected: "yes", // Python: (true and false) or (true and true) = true
		},
		{
			name:     "false and false or false and false",
			template: `{% if false and false or false and false %}yes{% else %}no{% endif %}`,
			expected: "no", // Python: (false and false) or (false and false) = false
		},
		{
			name:     "chained or - left to right",
			template: `{{ false or false or true }}`,
			expected: "True",
		},
		{
			name:     "chained and - left to right",
			template: `{{ true and true and false }}`,
			expected: "False",
		},
		{
			name:     "symbolic operators",
			template: `{% if false && true || true %}yes{% else %}no{% endif %}`,
			expected: "yes",
		},
		{
			name:     "and short-circuits on false value",
			template: `{{ 0 and 42 }}`,
			expected: "0", // Python: 0 and 42 = 0
		},
		{
			name:     "or short-circuits on true value",
			template: `{{ 42 or 0 }}`,
			expected: "42", // Python: 42 or 0 = 42
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			result, err := tpl.Execute(nil)
			if err != nil {
				t.Fatalf("execute error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestIssue389SliceArray tests that the slice filter works on array values.
// Bug: Value.Slice called reflect.Value.Slice on an unaddressable array,
// which panics with "slice of unaddressable array".
func TestIssue389SliceArray(t *testing.T) {
	arr := [4]int{1, 2, 3, 4}
	tests := []struct {
		name     string
		items    any
		param    string
		expected string
	}{
		{name: "array", items: arr, param: "1:3", expected: "2,3"},
		{name: "array open end", items: arr, param: "2:", expected: "3,4"},
		{name: "array negative", items: arr, param: "-3:-1", expected: "2,3"},
		{name: "pointer to array", items: &arr, param: "1:3", expected: "2,3"},
		{name: "slice", items: arr[:], param: "1:3", expected: "2,3"},
	}

	set := pongo2.NewSet("test", &pongo2.DummyLoader{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := set.FromString(`{{ items|slice:p|join:"," }}`)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			result, err := tpl.Execute(pongo2.Context{"items": tt.items, "p": tt.param})
			if err != nil {
				t.Fatalf("execute error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestIssue386TrimBlocksRepeatedRender tests that rendering the same template
// repeatedly with TrimBlocks/LStripBlocks yields identical output.
// Bug: whitespace trimming mutated the shared tokens on every execution, so
// each render removed one more newline after a block tag.
func TestIssue386TrimBlocksRepeatedRender(t *testing.T) {
	set := pongo2.NewSet("issue386", &pongo2.DummyLoader{})
	set.Options.TrimBlocks = true
	set.Options.LStripBlocks = true

	tpl, err := set.FromString("a\n{% if x %}\nb\n{% endif %}\n\nc\n")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}

	const want = "a\nb\n\nc\n"
	for i := 1; i <= 3; i++ {
		got, err := tpl.Execute(pongo2.Context{"x": true})
		if err != nil {
			t.Fatalf("render %d: execute error: %v", i, err)
		}
		if got != want {
			t.Errorf("render %d: got %q, want %q", i, got, want)
		}
	}
}

// TestIssue386TrimBlocksExtendsStableAcrossExecuteBlocks tests that a child
// template renders the same before and after ExecuteBlocks, with the parent's
// content trimmed as well.
// Bug: trimming was applied only to the executed template, so the parent was
// untrimmed in a full render until ExecuteBlocks executed it directly.
func TestIssue386TrimBlocksExtendsStableAcrossExecuteBlocks(t *testing.T) {
	memFS := fstest.MapFS{
		"base.tpl": &fstest.MapFile{
			Data: []byte("a\n{% block h %}H{% endblock %}\n\n{% block b %}\nX\n{% endblock %}\n\nc\n"),
		},
		"child.tpl": &fstest.MapFile{
			Data: []byte(`{% extends "base.tpl" %}{% block b %}` + "\ny\n{% endblock %}"),
		},
	}
	set := pongo2.NewSet("issue386", pongo2.NewFSLoader(memFS))
	set.Options.TrimBlocks = true
	set.Options.LStripBlocks = true

	tpl, err := set.FromFile("child.tpl")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}

	const want = "a\nH\ny\n\nc\n"
	before, err := tpl.Execute(nil)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if before != want {
		t.Errorf("before ExecuteBlocks: got %q, want %q", before, want)
	}

	if _, err := tpl.ExecuteBlocks(nil, []string{"h"}); err != nil {
		t.Fatalf("ExecuteBlocks error: %v", err)
	}

	after, err := tpl.Execute(nil)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if after != want {
		t.Errorf("after ExecuteBlocks: got %q, want %q", after, want)
	}
}

// testStringer is a non-string value whose String() returns untrusted content.
type testStringer struct{ body string }

// String returns the wrapped body unmodified.
func (s testStringer) String() string { return s.body }

// testIntStringer is an int-kinded value whose String() returns markup.
type testIntStringer int

// String returns a fixed markup string regardless of the underlying int.
func (testIntStringer) String() string { return "<b>admin</b>" }

// TestBugAutoescapeStringer tests that values implementing fmt.Stringer whose
// Go kind is not string are HTML-escaped when autoescape is enabled.
// Bug: escaping was gated on Value.IsString(), but output used Value.String(),
// which honors fmt.Stringer, so Stringer output was written unescaped (XSS).
func TestBugAutoescapeStringer(t *testing.T) {
	const payload = `<script>alert("x")</script>`
	const escaped = `&lt;script&gt;alert(&quot;x&quot;)&lt;/script&gt;`

	tests := []struct {
		name     string
		template string
		ctx      pongo2.Context
		expected string
	}{
		{
			name:     "plain string",
			template: `{{ x }}`,
			ctx:      pongo2.Context{"x": payload},
			expected: escaped,
		},
		{
			name:     "struct stringer",
			template: `{{ x }}`,
			ctx:      pongo2.Context{"x": testStringer{payload}},
			expected: escaped,
		},
		{
			name:     "pointer stringer",
			template: `{{ x }}`,
			ctx:      pongo2.Context{"x": &testStringer{payload}},
			expected: escaped,
		},
		{
			name:     "int-kinded stringer",
			template: `{{ x }}`,
			ctx:      pongo2.Context{"x": testIntStringer(1)},
			expected: "&lt;b&gt;admin&lt;/b&gt;",
		},
		{
			name:     "bytes.Buffer",
			template: `{{ x }}`,
			ctx:      pongo2.Context{"x": bytes.NewBufferString(payload)},
			expected: escaped,
		},
		{
			name:     "strings.Builder",
			template: `{{ x }}`,
			ctx: pongo2.Context{"x": func() *strings.Builder {
				var b strings.Builder
				b.WriteString(payload)
				return &b
			}()},
			expected: escaped,
		},
		{
			name:     "stringer with safe filter",
			template: `{{ x|safe }}`,
			ctx:      pongo2.Context{"x": testStringer{payload}},
			expected: payload,
		},
		{
			name:     "stringer with autoescape off",
			template: `{% autoescape off %}{{ x }}{% endautoescape %}`,
			ctx:      pongo2.Context{"x": testStringer{payload}},
			expected: payload,
		},
		{
			name:     "stringer with escape filter is not double-escaped",
			template: `{{ x|escape }}`,
			ctx:      pongo2.Context{"x": testStringer{payload}},
			expected: escaped,
		},
		{
			name:     "integer output unchanged",
			template: `{{ x }}`,
			ctx:      pongo2.Context{"x": 42},
			expected: "42",
		},
		{
			name:     "cycle with stringer",
			template: `{% for n in seq %}{% cycle x %}{% endfor %}`,
			ctx:      pongo2.Context{"seq": []int{1}, "x": testStringer{payload}},
			expected: escaped,
		},
		{
			name:     "cycle reference with stringer",
			template: `{% cycle "a" x as c %}{% cycle c %}`,
			ctx:      pongo2.Context{"x": testStringer{payload}},
			expected: "a" + escaped,
		},
		{
			name:     "cycle with stringer and safe filter",
			template: `{% for n in seq %}{% cycle x|safe %}{% endfor %}`,
			ctx:      pongo2.Context{"seq": []int{1}, "x": testStringer{payload}},
			expected: payload,
		},
		{
			name:     "cycle alias is escaped",
			template: `{% cycle x as c silent %}{{ c }}`,
			ctx:      pongo2.Context{"x": payload},
			expected: escaped,
		},
		{
			name:     "cycle alias keeps safe filter",
			template: `{% cycle x|safe as c silent %}{{ c }}`,
			ctx:      pongo2.Context{"x": payload},
			expected: payload,
		},
		{
			name:     "cycle alias with escape filter is not double-escaped",
			template: `{% cycle x|escape as c silent %}{{ c }}`,
			ctx:      pongo2.Context{"x": payload},
			expected: escaped,
		},
		{
			name:     "cycle with escape filter is not double-escaped",
			template: `{% for n in seq %}{% cycle x|escape %}{% endfor %}`,
			ctx:      pongo2.Context{"seq": []int{1}, "x": payload},
			expected: escaped,
		},
		{
			name:     "unsafe value in map[string]any is escaped",
			template: `{{ m.k }}`,
			ctx:      pongo2.Context{"m": map[string]any{"k": pongo2.AsValue(payload)}},
			expected: escaped,
		},
		{
			name:     "safe value in map[string]any is not escaped",
			template: `{{ m.k }}`,
			ctx:      pongo2.Context{"m": map[string]any{"k": pongo2.AsSafeValue(payload)}},
			expected: payload,
		},
		{
			name:     "nested safe value is not escaped",
			template: `{{ x }}`,
			ctx:      pongo2.Context{"x": pongo2.AsValue(pongo2.AsSafeValue(payload))},
			expected: payload,
		},
		{
			name:     "safeseq items are not escaped",
			template: `{% for i in l|safeseq %}{{ i }}{% endfor %}`,
			ctx:      pongo2.Context{"l": []string{payload}},
			expected: payload,
		},
		{
			name:     "safeseq items in cycle are not escaped",
			template: `{% for i in l|safeseq %}{% cycle i %}{% endfor %}`,
			ctx:      pongo2.Context{"l": []string{payload}},
			expected: payload,
		},
		{
			name:     "function returning safe value as any is not escaped",
			template: `{{ f() }}`,
			ctx:      pongo2.Context{"f": func() any { return pongo2.AsSafeValue(payload) }},
			expected: payload,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			result, err := tpl.Execute(tt.ctx)
			if err != nil {
				t.Fatalf("execute error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestBugSelfReferencingCycleValue tests that a cycle value which (indirectly)
// refers to itself neither hangs nor crashes when it is rendered.
// Bug: isMarkedSafe followed the wrapper chain without a bound (endless loop)
// and tagCycleValue.String() recursed until the stack overflowed.
func TestBugSelfReferencingCycleValue(t *testing.T) {
	tests := []struct {
		name     string
		template string
		expected string
	}{
		{
			name:     "silent cycle output via alias",
			template: `{% cycle "a" w as c silent %}{% for w in [c] %}{% cycle c %}{% endfor %}{{ c }}`,
			expected: "",
		},
		{
			name:     "cycle output via reference",
			template: `{% cycle "a" w as c %}{% for w in [c] %}{% cycle c %}{% endfor %}`,
			expected: "a",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}

			done := make(chan string, 1)
			go func() {
				result, err := tpl.Execute(nil)
				if err != nil {
					t.Errorf("execute error: %v", err)
				}
				done <- result
			}()

			select {
			case result := <-done:
				if result != tt.expected {
					t.Errorf("got %q, want %q", result, tt.expected)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("rendering a self-referencing cycle value did not terminate")
			}
		})
	}
}

// TestBugSafeFilterLostOnAssignment tests that a value marked with the safe
// filter stays safe when it is stored in a variable and output later.
// Bug: the safe filter returned its input unmarked and safety was only tracked
// via FilterApplied on the expression, so {% set %}, {% with %} and macro
// arguments (including defaults) escaped values the template had explicitly marked safe.
func TestBugSafeFilterLostOnAssignment(t *testing.T) {
	tests := []struct {
		name     string
		template string
		expected string
	}{
		{
			name:     "set",
			template: `{% set x = "<b>"|safe %}{{ x }}`,
			expected: "<b>",
		},
		{
			name:     "with new style",
			template: `{% with x="<b>"|safe %}{{ x }}{% endwith %}`,
			expected: "<b>",
		},
		{
			name:     "with old style",
			template: `{% with "<b>"|safe as x %}{{ x }}{% endwith %}`,
			expected: "<b>",
		},
		{
			name:     "macro argument",
			template: `{% macro m(x) %}{{ x }}{% endmacro %}{{ m("<b>"|safe) }}`,
			expected: "<b>",
		},
		{
			name:     "macro default argument",
			template: `{% macro m(x="<b>"|safe) %}{{ x }}{% endmacro %}{{ m() }}`,
			expected: "<b>",
		},
		{
			name:     "macro argument without safe is still escaped",
			template: `{% macro m(x) %}{{ x }}{% endmacro %}{{ m("<b>") }}`,
			expected: "&lt;b&gt;",
		},
		{
			name:     "set without safe is still escaped",
			template: `{% set x = "<b>" %}{{ x }}`,
			expected: "&lt;b&gt;",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			result, err := tpl.Execute(nil)
			if err != nil {
				t.Fatalf("execute error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestBugFirstofSafeValues tests that {% firstof %} does not escape values that
// are already marked safe.
// Bug: firstof escaped every value under autoescape unless the safe filter was
// applied directly, so escaped (|escape), safeseq and AsSafeValue values were
// double-escaped, unlike Django's render_value_in_context.
func TestBugFirstofSafeValues(t *testing.T) {
	tests := []struct {
		name     string
		template string
		ctx      pongo2.Context
		expected string
	}{
		{
			name:     "escape filter is not double-escaped",
			template: `{% firstof x|escape %}`,
			ctx:      pongo2.Context{"x": "<b>"},
			expected: "&lt;b&gt;",
		},
		{
			name:     "AsSafeValue is not escaped",
			template: `{% firstof x %}`,
			ctx:      pongo2.Context{"x": pongo2.AsSafeValue("<b>")},
			expected: "<b>",
		},
		{
			name:     "safeseq item is not escaped",
			template: `{% for i in l|safeseq %}{% firstof i %}{% endfor %}`,
			ctx:      pongo2.Context{"l": []string{"<b>"}},
			expected: "<b>",
		},
		{
			name:     "safe value stored via set is not escaped",
			template: `{% set x = y|safe %}{% firstof x %}`,
			ctx:      pongo2.Context{"y": "<b>"},
			expected: "<b>",
		},
		{
			name:     "plain value is escaped",
			template: `{% firstof x %}`,
			ctx:      pongo2.Context{"x": "<b>"},
			expected: "&lt;b&gt;",
		},
		{
			name:     "stringer is escaped",
			template: `{% firstof x %}`,
			ctx:      pongo2.Context{"x": testStringer{"<b>"}},
			expected: "&lt;b&gt;",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			result, err := tpl.Execute(tt.ctx)
			if err != nil {
				t.Fatalf("execute error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestBugEscapeseqDoubleEscape tests that items produced by escapeseq are not
// escaped a second time by autoescape.
// Bug: escapeseq returned plain strings, so the documented usage
// {% for item in items|escapeseq %}{{ item }}{% endfor %} double-escaped.
func TestBugEscapeseqDoubleEscape(t *testing.T) {
	tests := []struct {
		name     string
		template string
		expected string
	}{
		{
			name:     "loop item",
			template: `{% for i in l|escapeseq %}{{ i }}{% endfor %}`,
			expected: "&lt;b&gt;&amp;",
		},
		{
			name:     "loop item with safe",
			template: `{% for i in l|escapeseq %}{{ i|safe }}{% endfor %}`,
			expected: "&lt;b&gt;&amp;",
		},
		{
			name:     "join with autoescape off",
			template: `{% autoescape off %}{{ l|escapeseq|join:"," }}{% endautoescape %}`,
			expected: "&lt;b&gt;,&amp;",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			result, err := tpl.Execute(pongo2.Context{"l": []string{"<b>", "&"}})
			if err != nil {
				t.Fatalf("execute error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestBugJoinEscapesOnlyUnsafeItems tests that join escapes only the separator
// and the items not marked safe under autoescape, like Django, and nothing
// while autoescape is off.
// Bug: join escaped its whole result, so {{ l|escapeseq|join:", " }}
// double-escaped and {{ l|safeseq|join:", " }} escaped safe items.
func TestBugJoinEscapesOnlyUnsafeItems(t *testing.T) {
	tests := []struct {
		name     string
		template string
		expected string
	}{
		{name: "unsafe items", template: `{{ l|join:", " }}`, expected: "&lt;b&gt;, &amp;"},
		{name: "escapeseq", template: `{{ l|escapeseq|join:", " }}`, expected: "&lt;b&gt;, &amp;"},
		{name: "safeseq", template: `{{ l|safeseq|join:", " }}`, expected: "<b>, &"},
		{name: "safe and unsafe items", template: `{{ mixed|join:", " }}`, expected: "<i>x</i>, &lt;y&gt;"},
		{name: "list literal", template: `{{ [x, "y"]|join:", " }}`, expected: "&lt;x&gt;, y"},
		{name: "unsafe separator", template: `{{ l|safeseq|join:sep }}`, expected: "<b>&lt;br&gt;&"},
		{name: "safe separator", template: `{{ l|join:safesep }}`, expected: "&lt;b&gt;<br>&amp;"},
		{name: "unsafe string", template: `{{ x|join:"&" }}`, expected: "&lt;&amp;x&amp;&gt;"},
		{name: "safe string", template: `{{ x|safe|join:"," }}`, expected: "<,x,>"},
		{name: "autoescape off", template: `{% autoescape off %}{{ l|join:sep }}{% endautoescape %}`, expected: "<b><br>&"},
		{name: "filter tag", template: `{% filter join:"," %}<b>{% endfilter %}`, expected: "<,b,>"},
		{name: "filter tag with autoescape off", template: `{% autoescape off %}{% filter join:"<" %}ab{% endfilter %}{% endautoescape %}`, expected: "a<b"},
	}
	ctx := pongo2.Context{
		"l":       []string{"<b>", "&"},
		"mixed":   []any{pongo2.AsSafeValue("<i>x</i>"), "<y>"},
		"x":       "<x>",
		"sep":     "<br>",
		"safesep": pongo2.AsSafeValue("<br>"),
	}

	// A value size limit makes templates skip the filter fast paths.
	limited := pongo2.NewSet("join-limited", &pongo2.DummyLoader{})
	if err := limited.SetLimits(pongo2.Limits{MaxValueBytes: 1 << 20}); err != nil {
		t.Fatalf("SetLimits: %v", err)
	}
	sets := map[string]*pongo2.TemplateSet{
		"fast path": pongo2.NewSet("join-fast", &pongo2.DummyLoader{}),
		"limited":   limited,
	}

	for setName, set := range sets {
		for _, tt := range tests {
			t.Run(setName+"/"+tt.name, func(t *testing.T) {
				tpl, err := set.FromString(tt.template)
				if err != nil {
					t.Fatalf("parse error: %v", err)
				}
				result, err := tpl.Execute(ctx)
				if err != nil {
					t.Fatalf("execute error: %v", err)
				}
				if result != tt.expected {
					t.Errorf("got %q, want %q", result, tt.expected)
				}
			})
		}
	}

	t.Run("replaced join with autoescape off", func(t *testing.T) {
		set := pongo2.NewSet("join-replaced", &pongo2.DummyLoader{})
		if err := set.ReplaceFilter("join", func(in, param *pongo2.Value) (*pongo2.Value, error) {
			return pongo2.AsValue("custom"), nil
		}); err != nil {
			t.Fatalf("ReplaceFilter: %v", err)
		}
		tpl, err := set.FromString(`{% autoescape off %}{{ l|join:"," }}|{% filter join:"," %}ab{% endfilter %}{% endautoescape %}`)
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		result, err := tpl.Execute(ctx)
		if err != nil {
			t.Fatalf("execute error: %v", err)
		}
		if result != "custom|custom" {
			t.Errorf("got %q, want %q", result, "custom|custom")
		}
	})
}

// TestBugListLiteralItemsAreEscaped tests that items taken out of a list
// literal are escaped unless they are marked safe themselves.
// Bug: list literals were marked safe as a whole, so filters that keep the
// safe marking of their input, such as last, random and slice, rendered
// untrusted items unescaped (XSS).
func TestBugListLiteralItemsAreEscaped(t *testing.T) {
	tests := []struct {
		name     string
		template string
		expected string
	}{
		{name: "last", template: `{{ [x]|last }}`, expected: "&lt;b&gt;"},
		{name: "random", template: `{{ [x]|random }}`, expected: "&lt;b&gt;"},
		{name: "slice", template: `{{ [x]|slice:":1"|last }}`, expected: "&lt;b&gt;"},
		{name: "default", template: `{{ [x]|default:"z"|last }}`, expected: "&lt;b&gt;"},
		{name: "with", template: `{% with l=[x] %}{{ l|last }}{% endwith %}`, expected: "&lt;b&gt;"},
		{name: "set", template: `{% set l = [x] %}{{ l|last }}`, expected: "&lt;b&gt;"},
		{name: "macro argument", template: `{% macro m(l) %}{{ l|last }}{% endmacro %}{{ m([x]) }}`, expected: "&lt;b&gt;"},
		{name: "item marked safe", template: `{{ [x|safe]|last }}`, expected: "<b>"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			result, err := tpl.Execute(pongo2.Context{"x": "<b>"})
			if err != nil {
				t.Fatalf("execute error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestBugUnorderedListEscapesOnlyUnsafeItems tests that unordered_list escapes
// only the items not marked safe under autoescape, like Django, and nothing
// while autoescape is off.
// Bug: unordered_list escaped every item, so items of safeseq were escaped
// and items of escapeseq escaped twice, even with autoescape off.
func TestBugUnorderedListEscapesOnlyUnsafeItems(t *testing.T) {
	tests := []struct {
		name     string
		template string
		expected string
	}{
		{name: "unsafe items", template: `{{ l|unordered_list }}`, expected: "\t<li>&lt;b&gt;</li>\n\t<li>a&amp;b</li>"},
		{name: "safeseq", template: `{{ l|safeseq|unordered_list }}`, expected: "\t<li><b></li>\n\t<li>a&b</li>"},
		{name: "escapeseq", template: `{{ l|escapeseq|unordered_list }}`, expected: "\t<li>&lt;b&gt;</li>\n\t<li>a&amp;b</li>"},
		{name: "safe and unsafe items", template: `{{ [x|safe, x]|unordered_list }}`, expected: "\t<li><b></li>\n\t<li>&lt;b&gt;</li>"},
		{name: "nested safe item", template: `{{ ["a", [x|safe]]|unordered_list }}`, expected: "\t<li>a\n\t<ul>\n\t\t<li><b></li>\n\t</ul>\n\t</li>"},
		{name: "autoescape off", template: `{% autoescape off %}{{ l|unordered_list }}{% endautoescape %}`, expected: "\t<li><b></li>\n\t<li>a&b</li>"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			result, err := tpl.Execute(pongo2.Context{"l": []string{"<b>", "a&b"}, "x": "<b>"})
			if err != nil {
				t.Fatalf("execute error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestBugWrappedListItemsKeepTheirType tests that items held as *Value, as
// list literals hold them, behave like the values they wrap.
// Bug: type checks stopped at the *Value wrapper, so `in` and == never
// matched such items, nested list literals were no lists for filters, and
// numbers, maps and times in list literals were neither numbers, maps nor
// times.
func TestBugWrappedListItemsKeepTheirType(t *testing.T) {
	tests := []struct {
		name     string
		template string
		expected string
	}{
		{name: "in string list", template: `{% if "a" in ["a", "b"] %}yes{% else %}no{% endif %}`, expected: "yes"},
		{name: "in number list", template: `{% if 2 in [1, 2] %}yes{% else %}no{% endif %}`, expected: "yes"},
		{name: "in variable list", template: `{% if x in [x] %}yes{% else %}no{% endif %}`, expected: "yes"},
		{name: "not in list", template: `{% if "c" in ["a", "b"] %}yes{% else %}no{% endif %}`, expected: "no"},
		{name: "in Go slice of safe values", template: `{% if "a" in safeitems %}yes{% else %}no{% endif %}`, expected: "yes"},
		{name: "equal item", template: `{% if [x]|first == x %}yes{% else %}no{% endif %}`, expected: "yes"},
		{name: "nested last", template: `{{ [[x]]|last|last }}`, expected: "&lt;b&gt;"},
		{name: "nested last keeps safe item", template: `{{ [[x|safe]]|last|last }}`, expected: "<b>"},
		{name: "nested length", template: `{{ [["a", "b"]]|first|length }}`, expected: "2"},
		{name: "nested join", template: `{{ [["a", "b"]]|first|join:"," }}`, expected: "a,b"},
		{name: "number arithmetic", template: `{{ ([1]|first) + 1 }}`, expected: "2"},
		{name: "sorted numbers", template: `{% for n in [3, 10, 2] sorted %}{{ n }},{% endfor %}`, expected: "2,3,10,"},
		{name: "dictsort maps", template: `{% for m in [m2, m1]|dictsort:"k" %}{{ m.k }}{% endfor %}`, expected: "12"},
		{name: "date", template: `{{ [day]|first|date:"2006-01-02" }}`, expected: "2026-12-14"},
		{name: "nil item", template: `{{ [nil]|first|default:"empty" }}`, expected: "empty"},
	}
	ctx := pongo2.Context{
		"x":         "<b>",
		"m1":        map[string]int{"k": 1},
		"m2":        map[string]int{"k": 2},
		"safeitems": []any{pongo2.AsSafeValue("a")},
		"day":       time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC),
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.template)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			result, err := tpl.Execute(ctx)
			if err != nil {
				t.Fatalf("execute error: %v", err)
			}
			if result != tt.expected {
				t.Errorf("got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestBugSafeFilterChainLikeDjango tests that autoescaping depends on whether
// the final value is marked safe, like Django: filters keep the safe marking
// only if Django declares them is_safe=True (or they return their input);
// stringformat never does, since its format ends up in the output, and join
// escapes its separator itself under autoescape, so |safe after it is too late.
// Bug: |safe anywhere in a filter chain disabled escaping for the whole
// expression, so {{ x|safe|upper }} or a custom filter after |safe rendered
// unescaped although Django escapes it; later, upper kept the marking only
// when MaxValueBytes forced the general filter path.
func TestBugSafeFilterChainLikeDjango(t *testing.T) {
	tests := []struct {
		name     string
		template string
		expected string
	}{
		{name: "is_safe=False filter after safe", template: `{{ x|safe|upper }}`, expected: "&lt;B&gt;A&lt;/B&gt;"},
		{name: "safe after filter", template: `{{ x|upper|safe }}`, expected: "<B>A</B>"},
		{name: "is_safe=True lower", template: `{{ x|safe|lower }}`, expected: "<b>a</b>"},
		{name: "is_safe=True capfirst", template: `{{ x|safe|capfirst }}`, expected: "<b>a</b>"},
		{name: "is_safe=True truncatechars", template: `{{ x|safe|truncatechars:20 }}`, expected: "<b>a</b>"},
		{name: "is_safe=True filter on unsafe input", template: `{{ x|lower }}`, expected: "&lt;b&gt;a&lt;/b&gt;"},
		{name: "default returning safe input", template: `{{ x|safe|default:"z" }}`, expected: "<b>a</b>"},
		{name: "cut keeps safe", template: `{{ x|safe|cut:"a" }}`, expected: "<b></b>"},
		{name: "cut of semicolon drops safe", template: `{{ x|safe|cut:";" }}`, expected: "&lt;b&gt;a&lt;/b&gt;"},
		{name: "custom filter after safe", template: `{{ x|safe|bang }}`, expected: "&lt;b&gt;a&lt;/b&gt;!"},
		{name: "replaced builtin does not inherit is_safe", template: `{{ x|safe|title }}`, expected: "&lt;b&gt;a&lt;/b&gt;?"},
		{name: "cycle", template: `{% for n in seq %}{% cycle x|safe|upper %}{% endfor %}`, expected: "&lt;B&gt;A&lt;/B&gt;"},
		{name: "cycle alias", template: `{% cycle x|safe|upper as c silent %}{{ c }}`, expected: "&lt;B&gt;A&lt;/B&gt;"},
		{name: "firstof", template: `{% firstof x|safe|upper %}`, expected: "&lt;B&gt;A&lt;/B&gt;"},
		{name: "concatenation of safe values", template: `{{ x|safe + y|safe }}`, expected: "<b>a</b><i>"},
		{name: "concatenation with unsafe value", template: `{{ x|safe + y }}`, expected: "&lt;b&gt;a&lt;/b&gt;&lt;i&gt;"},
		{name: "join does not keep safe with unsafe separator", template: `{{ l|safe|join:y }}`, expected: "a&lt;i&gt;b"},
		{name: "join escapes its separator before a later safe", template: `{{ l|join:y|safe }}`, expected: "a&lt;i&gt;b"},
		{name: "stringformat does not keep safe with unsafe format", template: `{{ x|safe|stringformat:f }}`, expected: "&lt;b&gt;a&lt;/b&gt;&lt;i&gt;"},
	}

	// MaxValueBytes skips the builtin fast paths, which must agree with the
	// general filter path.
	for _, limits := range []pongo2.Limits{{}, {MaxValueBytes: 1 << 20}} {
		set := pongo2.NewSet("safe-chain", &pongo2.DummyLoader{})
		if err := set.SetLimits(limits); err != nil {
			t.Fatalf("set limits: %v", err)
		}
		if err := set.RegisterFilter("bang", func(in, param *pongo2.Value) (*pongo2.Value, error) {
			return pongo2.AsValue(in.String() + "!"), nil
		}); err != nil {
			t.Fatalf("register filter: %v", err)
		}
		if err := set.ReplaceFilter("title", func(in, param *pongo2.Value) (*pongo2.Value, error) {
			return pongo2.AsValue(in.String() + "?"), nil
		}); err != nil {
			t.Fatalf("replace filter: %v", err)
		}

		for _, tt := range tests {
			t.Run(fmt.Sprintf("%s/MaxValueBytes=%d", tt.name, limits.MaxValueBytes), func(t *testing.T) {
				tpl, err := set.FromString(tt.template)
				if err != nil {
					t.Fatalf("parse error: %v", err)
				}
				result, err := tpl.Execute(pongo2.Context{"x": "<b>a</b>", "y": "<i>", "l": []string{"a", "b"}, "f": "%s<i>", "seq": []int{1}})
				if err != nil {
					t.Fatalf("execute error: %v", err)
				}
				if result != tt.expected {
					t.Errorf("got %q, want %q", result, tt.expected)
				}
			})
		}
	}
}

// TestBugTrimBlocksImportedMacro tests that TrimBlocks/LStripBlocks also apply
// to the body of a macro imported from another template.
// Bug: the imported template is never executed itself, so its tokens were
// never trimmed and imported macros kept the whitespace around block tags.
func TestBugTrimBlocksImportedMacro(t *testing.T) {
	memFS := fstest.MapFS{
		"macros.tpl": &fstest.MapFile{
			Data: []byte("{% macro m() export %}\nM\n  {% endmacro %}"),
		},
		"user.tpl": &fstest.MapFile{
			Data: []byte(`{% import "macros.tpl" m %}[{{ m() }}]`),
		},
	}
	set := pongo2.NewSet("import-trim", pongo2.NewFSLoader(memFS))
	set.Options.TrimBlocks = true
	set.Options.LStripBlocks = true

	tpl, err := set.FromFile("user.tpl")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}

	const want = "[M\n]"
	for i := 1; i <= 2; i++ {
		got, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("render %d: execute error: %v", i, err)
		}
		if got != want {
			t.Errorf("render %d: got %q, want %q", i, got, want)
		}
	}
}

// TestIssue373 checks that FSLoader resolves slash-separated fs.FS paths on every OS.
func TestIssue373(t *testing.T) {
	memFS := fstest.MapFS{
		"templates/index.tpl":           &fstest.MapFile{Data: []byte(`{% include "partials/header.tpl" %}body`)},
		"templates/partials/header.tpl": &fstest.MapFile{Data: []byte("header|")},
	}
	loader := pongo2.NewFSLoader(memFS)

	if got, want := loader.Abs("templates/index.tpl", "partials/header.tpl"), "templates/partials/header.tpl"; got != want {
		t.Errorf("Abs = %q, want %q", got, want)
	}

	tpl, err := pongo2.NewSet("issue373", loader).FromFile("templates/index.tpl")
	if err != nil {
		t.Fatalf("FromFile: %v", err)
	}
	got, err := tpl.Execute(nil)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if want := "header|body"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// baseDirLoader resolves names below a fixed base directory, like a
// LocalFilesystemLoader, but finds no templates.
type baseDirLoader struct {
	DummyLoader
	baseDir string
}

// Abs joins a relative name onto the loader's base directory.
func (l *baseDirLoader) Abs(base, name string) string {
	if path.IsAbs(name) {
		return name
	}
	return path.Join(l.baseDir, name)
}

// TestIssue313 checks that FromCache lets every loader resolve the requested
// name itself instead of only the name the first loader resolved.
// See: https://github.com/flosch/pongo2/issues/313
func TestIssue313(t *testing.T) {
	memFS := fstest.MapFS{
		"page.tpl": &fstest.MapFile{Data: []byte("hello {{ name }}")},
	}
	set := pongo2.NewSet("issue313", &baseDirLoader{baseDir: "/templates"}, pongo2.NewFSLoader(memFS))

	first, err := set.FromCache("page.tpl")
	if err != nil {
		t.Fatalf("FromCache: %v", err)
	}
	got, err := first.Execute(pongo2.Context{"name": "world"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if want := "hello world"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	second, err := set.FromCache("page.tpl")
	if err != nil {
		t.Fatalf("FromCache (cached): %v", err)
	}
	if second != first {
		t.Error("second FromCache call did not return the cached template")
	}

	set.CleanCache("page.tpl")
	third, err := set.FromCache("page.tpl")
	if err != nil {
		t.Fatalf("FromCache (after CleanCache): %v", err)
	}
	if third == first {
		t.Error("CleanCache did not evict the cached template")
	}

	// The first loader resolves both names to /templates/page.tpl, but no
	// loader can load this one, so the cached page.tpl must not be served.
	if _, err := set.FromCache("/templates/page.tpl"); err == nil {
		t.Error("FromCache served a template cached under another name")
	}

	// Spellings that every loader resolves alike share one cache entry, so
	// arbitrary spellings of one file cannot grow the cache without bound.
	alias, err := set.FromCache("./page.tpl")
	if err != nil {
		t.Fatalf("FromCache (alias): %v", err)
	}
	if alias != third {
		t.Error("FromCache cached ./page.tpl separately from page.tpl")
	}

	set.CleanCache("./page.tpl")
	fourth, err := set.FromCache("page.tpl")
	if err != nil {
		t.Fatalf("FromCache (after CleanCache by alias): %v", err)
	}
	if fourth == third {
		t.Error("CleanCache by alias did not evict the cached template")
	}
}

// TestIssue313Tags checks that include, extends, import and ssi let every
// loader resolve the referenced template, not only the first one.
// See: https://github.com/flosch/pongo2/issues/313
func TestIssue313Tags(t *testing.T) {
	memFS := fstest.MapFS{
		"part.tpl":         &fstest.MapFile{Data: []byte("part")},
		"include.tpl":      &fstest.MapFile{Data: []byte(`[{% include "part.tpl" %}]`)},
		"include_lazy.tpl": &fstest.MapFile{Data: []byte(`[{% include name %}]`)},
		"base.tpl":         &fstest.MapFile{Data: []byte(`<{% block body %}base{% endblock %}>`)},
		"extends.tpl":      &fstest.MapFile{Data: []byte(`{% extends "base.tpl" %}{% block body %}child{% endblock %}`)},
		"macros.tpl":       &fstest.MapFile{Data: []byte(`{% macro greet(n) export %}hi {{ n }}{% endmacro %}`)},
		"import.tpl":       &fstest.MapFile{Data: []byte(`{% import "macros.tpl" greet %}{{ greet("x") }}`)},
		"ssi.tpl":          &fstest.MapFile{Data: []byte(`[{% ssi "part.tpl" parsed %}]`)},
		"self.tpl":         &fstest.MapFile{Data: []byte(`{% if stop %}done{% else %}{% include "self.tpl" with stop=1 %}{% endif %}`)},
		"sub/inner.tpl":    &fstest.MapFile{Data: []byte("inner")},
		"sub/include.tpl":  &fstest.MapFile{Data: []byte(`[{% include "inner.tpl" %}]`)},
	}
	set := pongo2.NewSet("issue313-tags", &baseDirLoader{baseDir: "/templates"}, pongo2.NewFSLoader(memFS))

	tests := []struct {
		name string
		file string
		want string
	}{
		{"include", "include.tpl", "[part]"},
		{"lazy include", "include_lazy.tpl", "[part]"},
		{"extends", "extends.tpl", "<child>"},
		{"import", "import.tpl", "hi x"},
		{"ssi parsed", "ssi.tpl", "[part]"},
		{"recursive include", "self.tpl", "done"},
		{"include relative to subdirectory", "sub/include.tpl", "[inner]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := set.FromFile(tt.file)
			if err != nil {
				t.Fatalf("FromFile: %v", err)
			}
			got, err := tpl.Execute(pongo2.Context{"name": "part.tpl"})
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// TestTemplateCyclesAreRejected ensures cyclic extends, import and parsed ssi
// tags return an error at parse time instead of recursing until the stack
// overflows, which crashes the whole process.
func TestTemplateCyclesAreRejected(t *testing.T) {
	cases := map[string]map[string]string{
		"self extends":    {"a.html": `{% extends "a.html" %}`},
		"extends cycle":   {"a.html": `{% extends "b.html" %}`, "b.html": `{% extends "a.html" %}`},
		"self import":     {"a.html": `{% import "a.html" m %}{% macro m() export %}m{% endmacro %}`},
		"import cycle":    {"a.html": `{% import "b.html" m %}{% macro n() export %}n{% endmacro %}`, "b.html": `{% import "a.html" n %}{% macro m() export %}m{% endmacro %}`},
		"self ssi parsed": {"a.html": `{% ssi "a.html" parsed %}`},
		"mixed cycle":     {"a.html": `{% extends "b.html" %}`, "b.html": `{% ssi "a.html" parsed %}`},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			fsys := fstest.MapFS{}
			for fn, src := range files {
				fsys[fn] = &fstest.MapFile{Data: []byte(src)}
			}
			set := pongo2.NewSet(name, pongo2.NewFSLoader(fsys))
			_, err := set.FromFile("a.html")
			if err == nil || !strings.Contains(err.Error(), "cycle") {
				t.Errorf("FromFile error = %v, want a cycle error", err)
			}
		})
	}
}

// renderDepthChain returns nested nodes {"name": ..., "children": [...]} that
// are depth levels deep.
func renderDepthChain(depth int) map[string]any {
	node := map[string]any{"name": "leaf", "children": []any{}}
	for i := 0; i < depth; i++ {
		node = map[string]any{"name": "n", "children": []any{node}}
	}
	return node
}

// TestRenderDepthIsLimited ensures recursive includes and recursive imported
// macros stop with an error instead of overflowing the stack, which crashes
// the whole process, while legitimate recursion still works.
func TestRenderDepthIsLimited(t *testing.T) {
	fsys := fstest.MapFS{
		"self.html":   {Data: []byte(`x{% include "self.html" %}`)},
		"tree.html":   {Data: []byte(`{{ node.name }}{% for c in node.children %}{% include "tree.html" with node=c %}{% endfor %}`)},
		"macros.html": {Data: []byte(`{% macro m(n) export %}{% if n %}{{ m(n) }}{% endif %}{% endmacro %}`)},
		"import.html": {Data: []byte(`{% import "macros.html" m %}{{ m(deep) }}`)},
	}
	set := pongo2.NewSet("render-depth", pongo2.NewFSLoader(fsys))

	cases := []struct {
		name, file string
		ctx        pongo2.Context
	}{
		{"self include", "self.html", nil},
		{"include over deep data", "tree.html", pongo2.Context{"node": renderDepthChain(100000)}},
		{"recursive imported macro", "import.html", pongo2.Context{"deep": true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tpl, err := set.FromFile(tc.file)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			_, err = tpl.Execute(tc.ctx)
			if err == nil || !strings.Contains(err.Error(), "maximum") {
				t.Errorf("Execute error = %v, want a depth limit error", err)
			}
		})
	}

	t.Run("shallow recursion still works", func(t *testing.T) {
		tpl, err := set.FromFile("tree.html")
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		out, err := tpl.Execute(pongo2.Context{"node": renderDepthChain(3)})
		if err != nil || out != "nnnleaf" {
			t.Errorf("got %q, %v; want %q", out, err, "nnnleaf")
		}
	})
}

func TestReplaceFilterEscapeAndSafe(t *testing.T) {
	t.Run("custom escape filter is honored across variable, firstof, and cycle", func(t *testing.T) {
		set := pongo2.NewSet("custom-escape", &pongo2.DummyLoader{})
		if err := set.ReplaceFilter("escape", func(in, param *pongo2.Value) (*pongo2.Value, error) {
			return pongo2.AsSafeValue("[ESC:" + in.String() + "]"), nil
		}); err != nil {
			t.Fatalf("ReplaceFilter(escape): %v", err)
		}

		tpl, err := set.FromString(`{{ a }}|{{ b|safe }}|{% firstof "" a %}|{% cycle a %}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		got, err := tpl.Execute(pongo2.Context{"a": "<b>", "b": "<i>"})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if want := "[ESC:<b>]|<i>|[ESC:<b>]|[ESC:<b>]"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("custom safe filter bypasses inline safe shortcut", func(t *testing.T) {
		set := pongo2.NewSet("custom-safe", &pongo2.DummyLoader{})
		if err := set.ReplaceFilter("safe", func(in, param *pongo2.Value) (*pongo2.Value, error) {
			return pongo2.AsSafeValue("[SAFE:" + in.String() + "]"), nil
		}); err != nil {
			t.Fatalf("ReplaceFilter(safe): %v", err)
		}

		tpl, err := set.FromString(`{{ a|safe }}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		got, err := tpl.Execute(pongo2.Context{"a": "<b>"})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if want := "[SAFE:<b>]"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

func TestPolymorphicVariableLookupAndNilEmbeddedPointer(t *testing.T) {
	type innerNamed struct {
		Name string
	}
	type structA struct {
		Name string
	}
	type structB struct {
		Other int
		Name  string
	}
	type outerEmbedded struct {
		*innerNamed
	}

	set := pongo2.NewSet("poly-lookup", &pongo2.DummyLoader{})
	tpl, err := set.FromString(`{% for item in items %}[{{ item.Name }}]{% endfor %}`)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	items := []any{
		structA{Name: "A"},
		structB{Name: "B"},
		&structA{Name: "PA"},
		(*structA)(nil),
		map[string]any{"Name": "M"},
		outerEmbedded{innerNamed: nil},
		outerEmbedded{innerNamed: &innerNamed{Name: "EMB"}},
		structA{Name: "A2"},
	}

	for range 3 {
		got, err := tpl.Execute(pongo2.Context{"items": items})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if want := "[A][B][PA][][M][][EMB][A2]"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

type testSharedCounterTag struct {
	emit bool
}

func (t *testSharedCounterTag) Execute(ctx *pongo2.ExecutionContext, writer pongo2.TemplateWriter) error {
	if t.emit {
		n, _ := ctx.Shared["count"].(int)
		if _, err := fmt.Fprintf(writer, "%d", n); err != nil {
			return fmt.Errorf("write count: %w", err)
		}
		return nil
	}
	n, _ := ctx.Shared["count"].(int)
	ctx.Shared["count"] = n + 1
	return nil
}

func TestIfchangedAndSharedContextWithPooledExecution(t *testing.T) {
	set := pongo2.NewSet("pooled-exec", &pongo2.DummyLoader{})
	if err := set.RegisterTag("inc_shared", func(doc *pongo2.Parser, start *pongo2.Token, arguments *pongo2.Parser) (pongo2.INodeTag, error) {
		return &testSharedCounterTag{emit: false}, nil
	}); err != nil {
		t.Fatalf("RegisterTag(inc_shared): %v", err)
	}
	if err := set.RegisterTag("get_shared", func(doc *pongo2.Parser, start *pongo2.Token, arguments *pongo2.Parser) (pongo2.INodeTag, error) {
		return &testSharedCounterTag{emit: true}, nil
	}); err != nil {
		t.Fatalf("RegisterTag(get_shared): %v", err)
	}

	tpl, err := set.FromString(
		`{% for item in items %}{% ifchanged item %}[{{ item }}]{% endifchanged %}{% inc_shared %}{% endfor %}` +
			`{% with x=1 %}{% inc_shared %}{% endwith %}:{% get_shared %}`,
	)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	cases := []struct {
		items []string
		want  string
	}{
		{[]string{"a", "a", "b", "b", "a"}, "[a][b][a]:6"},
		{[]string{"x", "y"}, "[x][y]:3"},
		{[]string{"a", "b", "b"}, "[a][b]:4"},
	}
	for _, tc := range cases {
		got, err := tpl.Execute(pongo2.Context{"items": tc.items})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if got != tc.want {
			t.Errorf("items=%v: got %q, want %q", tc.items, got, tc.want)
		}
	}
}

func TestFilterStriptagsEdgeCases(t *testing.T) {
	set := pongo2.NewSet("striptags-edge", &pongo2.DummyLoader{})
	tpl, err := set.FromString(`{{ val|striptags }}`)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	cases := []struct {
		name string
		in   any
		want string
	}{
		{"plain trimmed", "hello world", "hello world"},
		{"plain with spaces", "  hello world  ", "hello world"},
		{"simple tags", "<p>Hello <b>World</b>!</p>", "Hello World!"},
		{"quoted angle bracket", `<a title="1>2">ok</a>`, "ok"},
		{"unclosed quote", `<a title="foo>bar`, "bar"},
		{"nested obfuscated", "<<script>script>x", "x"},
		{"null byte inside tag", "<\x00script>x</script>", "x"},
		{"null byte without tags", "0\x00", "0"},
		{"safe plain string stays safe", pongo2.AsSafeValue("a & b"), "a & b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tpl.Execute(pongo2.Context{"val": tc.in})
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBuiltinFilterFastPathsAndReplacements(t *testing.T) {
	t.Run("replaced fast-path filters execute custom function in output, conditionals, and chains", func(t *testing.T) {
		for _, name := range []string{"e", "upper", "lower", "yesno", "pluralize", "striptags", "default"} {
			t.Run(name, func(t *testing.T) {
				set := pongo2.NewSet("replace-"+name, &pongo2.DummyLoader{})
				tag := "[" + name + "]"
				if err := set.ReplaceFilter(name, func(in, param *pongo2.Value) (*pongo2.Value, error) {
					return pongo2.AsSafeValue(tag + ":" + in.String()), nil
				}); err != nil {
					t.Fatalf("ReplaceFilter(%s): %v", name, err)
				}

				tpl, err := set.FromString(fmt.Sprintf(
					`{{ v|%s }}|{{ v|%s|add:"!" }}|{%% if v|%s == %q %%}MATCH{%% endif %%}`,
					name, name, name, tag+":raw",
				))
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				got, err := tpl.Execute(pongo2.Context{"v": "raw"})
				if err != nil {
					t.Fatalf("Execute: %v", err)
				}
				want := fmt.Sprintf("%s:raw|%s:raw!|MATCH", tag, tag)
				if got != want {
					t.Errorf("got %q, want %q", got, want)
				}
			})
		}
	})

	t.Run("safety propagation and escaping across fast-path filters", func(t *testing.T) {
		set := pongo2.NewSet("filter-safety", &pongo2.DummyLoader{})
		tpl, err := set.FromString(
			`{{ safe_html|striptags|lower }}|{{ safe_html|striptags|upper }}|{{ unsafe_html|escape }}|{{ safe_html|escape }}`,
		)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		got, err := tpl.Execute(pongo2.Context{
			"safe_html":   pongo2.AsSafeValue("<p>A &amp; B</p>"),
			"unsafe_html": "<script>",
		})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		want := `a &amp; b|A &amp;AMP; B|&lt;script&gt;|&lt;p&gt;A &amp;amp; B&lt;/p&gt;`
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

// subscriptChainUser is a struct fixture for TestBugChainedSubscripts.
type subscriptChainUser struct {
	Name string
	Tags []string
}

// Greet returns a greeting for the user, so a method can be called after a subscript.
func (u subscriptChainUser) Greet(greeting string) string {
	return greeting + ", " + u.Name
}

// TestBugChainedSubscripts ensures that a subscript may be followed by
// further subscripts, dot lookups and calls, like a[0][1] or m["k"].x[1].
// Bug: the parser ended the variable after the first subscript, so such
// templates failed to compile with "'}}' expected".
func TestBugChainedSubscripts(t *testing.T) {
	ctx := pongo2.Context{
		"grid":     [][]int{{1, 2}, {3, 4}},
		"cube":     [][][]string{{{"a", "b"}, {"c", "d"}}},
		"idx":      []int{1, 0},
		"rows":     []map[string]any{{"b": "x"}},
		"m":        map[string]any{"k": map[string]any{"x": []string{"p", "q"}}},
		"users":    []subscriptChainUser{{Name: "Ann", Tags: []string{"go", "web"}}},
		"ptrs":     []*subscriptChainUser{{Name: "Bob"}, nil},
		"words":    []string{"héllo"},
		"fns":      []func(int) int{func(i int) int { return i * 2 }},
		"ops":      map[string]any{"inc": func(i int) int { return i + 1 }},
		"matrix":   func() [][]int { return [][]int{{5, 6}, {7, 8}} },
		"html":     [][]string{{"<b>"}},
		"safevals": map[string]any{"k": []*pongo2.Value{pongo2.AsSafeValue("<i>")}},
	}
	tests := []struct {
		name, tpl, want string
	}{
		{"subscript after subscript", `{{ grid[1][0] }}`, "3"},
		{"three subscripts", `{{ cube[0][1][0] }}`, "c"},
		{"nested subscript expressions", `{{ grid[idx[0]][idx[1]] }}`, "3"},
		{"map key after subscript", `{{ rows[0].b }}`, "x"},
		{"mixed map chain", `{{ m["k"].x[1] }}`, "q"},
		{"dot path then two subscripts", `{{ m.k["x"][0] }}`, "p"},
		{"struct field after subscript", `{{ users[0].Name }}`, "Ann"},
		{"subscript after field after subscript", `{{ users[0].Tags[1] }}`, "web"},
		{"struct field by subscript", `{{ users[0]["Name"] }}`, "Ann"},
		{"pointer element field", `{{ ptrs[0].Name }}`, "Bob"},
		{"method call after subscript", `{{ ptrs[0].Greet("Hi") }}`, "Hi, Bob"},
		{"rune of string element", `{{ words[0][1] }}`, "é"},
		{"call subscripted func", `{{ fns[0](4) }}`, "8"},
		{"call func from map subscript", `{{ ops["inc"](4) }}`, "5"},
		{"subscripts after call", `{{ matrix()[1][0] }}`, "7"},
		{"filter after chain", `{{ grid[0][1]|add:10 }}`, "12"},
		{"chain in if tag", `{% if grid[1][1] == 4 %}yes{% endif %}`, "yes"},
		{"chains in array literal", `{% for v in [grid[0][0], grid[1][1]] %}{{ v }}{% endfor %}`, "14"},
		{"autoescaped chain", `{{ html[0][0] }}`, "&lt;b&gt;"},
		{"safe filter on chain", `{{ html[0][0]|safe }}`, "<b>"},
		{"safe value in chain", `{{ safevals["k"][0] }}`, "<i>"},
		{"outer index out of range", `{{ grid[5][0] }}`, ""},
		{"inner index out of range", `{{ grid[0][5] }}`, ""},
		{"negative index", `{{ grid[-1][0] }}`, ""},
		{"missing variable", `{{ missing[0][1] }}`, ""},
		{"missing map key mid-chain", `{{ m["nope"].x[0] }}`, ""},
		{"missing map key then subscript", `{{ rows[0]["nope"][0] }}`, ""},
		{"nil pointer element", `{{ ptrs[1].Name }}`, ""},
	}

	set := pongo2.NewSet("chained-subscripts", &pongo2.DummyLoader{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := set.FromString(tt.tpl)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			got, err := tpl.Execute(ctx)
			if err != nil {
				t.Fatalf("execute error: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}

	errTests := []struct {
		name, tpl, wantErr string
	}{
		{"field on int after subscripts", `{{ grid[0][1].x }}`, "can't access a field by name on type int"},
		{"index on int after subscripts", `{{ grid[0][1][0] }}`, "can't access an index on type int"},
	}
	for _, tt := range errTests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := set.FromString(tt.tpl)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			_, err = tpl.Execute(ctx)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("Execute error = %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}

// TestBugRawLineInFSSubdirectories checks that Error.RawLine finds the failing
// line of templates loaded from a subdirectory of an fs.FS: the error's
// filename is already the loader's resolved name and must not be resolved
// again relative to the template's own directory.
func TestBugRawLineInFSSubdirectories(t *testing.T) {
	memFS := fstest.MapFS{
		"templates/compile.tpl":       &fstest.MapFile{Data: []byte("first\n{{ \"unterminated }}\nlast")},
		"templates/page.tpl":          &fstest.MapFile{Data: []byte("page\n{% include \"partials/part.tpl\" %}")},
		"templates/partials/part.tpl": &fstest.MapFile{Data: []byte("part\n{% if %}{% endif %}")},
		"layouts/base.tpl":            &fstest.MapFile{Data: []byte("header\n{{ 1/0 }}\n{% block content %}{% endblock %}")},
		"pages/child.tpl":             &fstest.MapFile{Data: []byte(`{% extends "../layouts/base.tpl" %}{% block content %}child{% endblock %}`)},
		// Decoys at the paths a second resolution relative to the template would read.
		"templates/templates/compile.tpl":                &fstest.MapFile{Data: []byte("decoy 1\ndecoy 2")},
		"templates/partials/templates/partials/part.tpl": &fstest.MapFile{Data: []byte("decoy 1\ndecoy 2")},
		"pages/layouts/base.tpl":                         &fstest.MapFile{Data: []byte("decoy 1\ndecoy 2")},
	}

	tests := []struct {
		name         string
		file         string
		wantFilename string
		wantLine     string
	}{
		{"compile error", "templates/compile.tpl", "templates/compile.tpl", `{{ "unterminated }}`},
		{"error in included template", "templates/page.tpl", "templates/partials/part.tpl", "{% if %}{% endif %}"},
		{"execution error in base template", "pages/child.tpl", "layouts/base.tpl", "{{ 1/0 }}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			set := pongo2.NewSet("rawline-"+tt.name, pongo2.NewFSLoader(memFS))
			tpl, err := set.FromFile(tt.file)
			if err == nil {
				_, err = tpl.Execute(nil)
			}
			var e *pongo2.Error
			if !errors.As(err, &e) {
				t.Fatalf("got error %v, want a *pongo2.Error", err)
			}
			if e.Filename != tt.wantFilename {
				t.Fatalf("Filename = %q, want %q", e.Filename, tt.wantFilename)
			}
			line, available, rawErr := e.RawLine()
			if rawErr != nil || !available || line != tt.wantLine {
				t.Errorf("RawLine = %q, %v, %v; want %q, true, <nil>", line, available, rawErr, tt.wantLine)
			}
		})
	}
}

// TestBugDynamicIncludeResolvesAgainstIncludingTemplate checks that a dynamic
// {% include %} resolves its filename relative to the template containing the
// tag, like a static include does, also when its block is rendered by a base
// template or its macro is imported from another directory.
func TestBugDynamicIncludeResolvesAgainstIncludingTemplate(t *testing.T) {
	files := map[string]string{
		"layouts/base.tpl":     `static={% include "part.tpl" %} dynamic={% include name %}`,
		"layouts/blocks.tpl":   `<{% block content %}{% endblock %}>`,
		"layouts/optional.tpl": `[{% include name if_exists %}]`,
		"layouts/part.tpl":     "layout part",
		"macros/m.tpl":         `{% macro show(n) export %}{% include n %}{% endmacro %}`,
		"macros/part.tpl":      "macro part",
		"pages/blockchild.tpl": `{% extends "../layouts/blocks.tpl" %}{% block content %}{% include name %}{% endblock %}`,
		"pages/child.tpl":      `{% extends "../layouts/base.tpl" %}`,
		"pages/macro.tpl":      `{% import "../macros/m.tpl" show %}{{ show(name) }}`,
		"pages/only-page.tpl":  "page only",
		"pages/optional.tpl":   `{% extends "../layouts/optional.tpl" %}`,
		"pages/own.tpl":        `{% include name %}`,
		"pages/part.tpl":       "page part",
	}
	memFS := fstest.MapFS{}
	for name, src := range files {
		memFS[name] = &fstest.MapFile{Data: []byte(src)}
	}

	tests := []struct {
		name    string
		file    string
		include string
		want    string
	}{
		{"base template rendered via child", "pages/child.tpl", "part.tpl", "static=layout part dynamic=layout part"},
		{"child block rendered by base template", "pages/blockchild.tpl", "part.tpl", "<page part>"},
		{"template rendered itself", "pages/own.tpl", "part.tpl", "page part"},
		{"imported macro", "pages/macro.tpl", "part.tpl", "macro part"},
		{"if_exists in base template ignores the child's directory", "pages/optional.tpl", "only-page.tpl", "[]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			set := pongo2.NewSet("dynamic-include-"+tt.name, pongo2.NewFSLoader(memFS))
			tpl, err := set.FromFile(tt.file)
			if err != nil {
				t.Fatalf("FromFile: %v", err)
			}
			got, err := tpl.Execute(pongo2.Context{"name": tt.include})
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestIssue146IterateWithoutEmptyCallback(t *testing.T) {
	tests := []struct {
		name string
		in   any
	}{
		{"nil", nil},
		{"empty slice", []int{}},
		{"nil slice", []string(nil)},
		{"empty map", map[string]int{}},
		{"empty string", ""},
		{"not iterable", 42},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			pongo2.AsValue(tt.in).IterateOrder(func(int, int, *pongo2.Value, *pongo2.Value) bool {
				calls++
				return true
			}, nil, false, true)
			if calls != 0 {
				t.Errorf("fn called %d times, want 0", calls)
			}
		})
	}
}

func TestIssue262LexicalStringComparison(t *testing.T) {
	tests := []struct {
		tpl  string
		ctx  pongo2.Context
		want string
	}{
		{`{{ "abc" < "abd" }}`, nil, "True"},
		{`{{ "b" > "a" }}`, nil, "True"},
		{`{{ "a" >= "a" }}|{{ "a" <= "b" }}`, nil, "True|True"},
		{`{{ "abd" <= "abc" }}`, nil, "False"},
		{`{{ "10" < "9" }}`, nil, "True"},
		{`{{ "ä" > "z" }}`, nil, "True"},
		{`{{ a < b }}`, pongo2.Context{"a": "apple", "b": pongo2.AsSafeValue("banana")}, "True"},
		{`{{ 10 > 9 }}|{{ "10"|integer > 9 }}`, nil, "True|True"},
		// Like Django, a string never orders against a non-string.
		{`{% if "5" < 9 %}T{% else %}F{% endif %}`, nil, "F"},
		{`{% if 9 > "5" %}T{% else %}F{% endif %}`, nil, "F"},
		{`{% if not "5" < 9 %}T{% else %}F{% endif %}`, nil, "T"},
		{`{% if "a" >= nothing %}T{% else %}F{% endif %}`, nil, "F"},
		{`{% if s < "c" %}T{% else %}F{% endif %}`, pongo2.Context{"s": pongo2.AsSafeValue("b")}, "T"},
		{`{{ "5" == 5 }} {{ "5" != 5 }}`, nil, "False True"},
	}
	for _, tt := range tests {
		t.Run(tt.tpl, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.tpl)
			if err != nil {
				t.Fatal(err)
			}
			got, err := tpl.Execute(tt.ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestIssue256FilterOnParenthesizedExpression(t *testing.T) {
	tests := []struct {
		tpl  string
		want string
	}{
		{`{{ ('http://' + ns + '-repo.' + ns + ':3004')|upper }}`, "HTTP://NS-REPO.NS:3004"},
		{`{{ (1 + 2)|add:3 }}`, "6"},
		{`{{ (1 + 2)|add:3 * 2 }}`, "12"},
		{`{{ (ns + tag)|lower }}`, "ns&lt;b&gt;"},
		{`{{ (tag)|safe }}`, "<B>"},
		{`{{ ((ns)|upper + "x")|length }}`, "3"},
		{`{% if (list)|length > 1 %}yes{% endif %}`, "yes"},
		{`{{ (false) || true }}`, "True"},
	}
	ctx := pongo2.Context{"ns": "ns", "tag": "<B>", "list": []int{1, 2}}
	for _, tt := range tests {
		t.Run(tt.tpl, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.tpl)
			if err != nil {
				t.Fatal(err)
			}
			got, err := tpl.Execute(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}

	t.Run("banned filter", func(t *testing.T) {
		set := pongo2.NewSet("issue-256-ban", pongo2.NewFSLoader(fstest.MapFS{}))
		if err := set.BanFilter("upper"); err != nil {
			t.Fatal(err)
		}
		_, err := set.FromString(`{{ ("a")|upper }}`)
		if err == nil || !strings.Contains(err.Error(), "sandbox restriction") {
			t.Fatalf("got error %v, want a sandbox restriction error", err)
		}
	})
}

func TestIssue143MacrosOutsideBlocksOfChildTemplates(t *testing.T) {
	memFS := fstest.MapFS{
		"base.html":   {Data: []byte(`{% macro hi(n) %}base {{ n }}{% endmacro %}[{% block content %}{% endblock %}|{% block other %}{{ hi("B") }}{% endblock %}]`)},
		"util.html":   {Data: []byte(`{% macro t(n) export %}Hello {{ n }}{% endmacro %}`)},
		"macro.html":  {Data: []byte(`{% extends "base.html" %}{% macro t(n) %}Hello {{ n }}{% endmacro %}{% block content %}{{ t("Max") }}{% endblock %}`)},
		"import.html": {Data: []byte(`{% extends "base.html" %}{% import "util.html" t %}{% block content %}{{ t("Max") }}{% endblock %}`)},
		"middle.html": {Data: []byte(`{% extends "base.html" %}{% macro m() %}middle{% endmacro %}{% macro o() %}middle-o{% endmacro %}`)},
		"chain.html":  {Data: []byte(`{% extends "middle.html" %}{% macro o() %}child-o{% endmacro %}{% block content %}{{ m() }} {{ o() }}{% endblock %}`)},
		"plain.html":  {Data: []byte(`{% extends "base.html" %}<ignored>{% block content %}c{% endblock %}`)},
	}
	tests := []struct {
		file string
		want string
	}{
		{"macro.html", "[Hello Max|base B]"},
		{"import.html", "[Hello Max|base B]"},
		{"chain.html", "[middle child-o|base B]"},
		{"plain.html", "[c|base B]"},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			set := pongo2.NewSet("issue-143-"+tt.file, pongo2.NewFSLoader(memFS))
			tpl, err := set.FromFile(tt.file)
			if err != nil {
				t.Fatal(err)
			}
			got, err := tpl.Execute(nil)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}

	t.Run("ExecuteBlocks", func(t *testing.T) {
		set := pongo2.NewSet("issue-143-blocks", pongo2.NewFSLoader(memFS))
		tpl, err := set.FromFile("chain.html")
		if err != nil {
			t.Fatal(err)
		}
		got, err := tpl.ExecuteBlocks(nil, []string{"content", "other"})
		if err != nil {
			t.Fatal(err)
		}
		if got["content"] != "middle child-o" || got["other"] != "base B" {
			t.Errorf("got %q", got)
		}
	})
}

// TestIssue342AddLikeDjango checks the add filter against outputs of Django
// 4.2, except that a float operand makes a float sum instead of truncating.
func TestIssue342AddLikeDjango(t *testing.T) {
	tests := []struct {
		tpl  string
		ctx  pongo2.Context
		want string
	}{
		{`{{ 5|add:2 }}`, nil, "7"},
		{`{{ 5|add:"test" }}`, nil, ""},
		{`{{ "hello "|add:"john doe" }}`, nil, "hello john doe"},
		{`{{ "10"|add:5 }}`, nil, "15"},
		{`{{ "10"|add:" 5 " }}`, nil, "15"},
		{`{{ 5|add:"-3" }}`, nil, "2"},
		{`{{ "1.5"|add:1 }}`, nil, ""},
		{`{{ "10"|add:"x" }}`, nil, "10x"},
		{`{{ "1"|add:"2" }}`, nil, "3"},
		{`{{ 3.5|add:2.1 }}`, nil, "5.600000"},
		{`{{ f|add:2.1 }}`, pongo2.Context{"f": -3.5}, "-1.400000"},
		{`{{ f|add:g }}`, pongo2.Context{"f": 0.9, "g": 0.9}, "1.800000"},
		{`{{ 3.5|add:"2" }}`, nil, "5.500000"},
		{`{{ b|add:0.5 }}`, pongo2.Context{"b": true}, "1.500000"},
		{`{{ 3.5|add:"2.1" }}`, nil, ""},
		{`{{ 3.5|add:"x" }}`, nil, ""},
		{`{{ b|add:1 }}`, pongo2.Context{"b": true}, "2"},
		{`{{ l1|add:l2|join:"," }}`, pongo2.Context{"l1": []int{1, 2}, "l2": []string{"a"}}, "1,2,a"},
		{`{{ "+7"|add:"1_000" }}`, nil, "1007"},
		{`{{ "1__0"|add:"1" }}`, nil, "1__01"},
		{`{{ d|add:1 }}`, pongo2.Context{"d": map[string]int{"a": 1}}, ""},
		{`{{ nothing|add:nothing }}`, nil, ""},
		{`{{ s|add:u }}`, pongo2.Context{"s": pongo2.AsSafeValue("<b>"), "u": "<b>"}, "&lt;b&gt;&lt;b&gt;"},
		{`{{ s|add:s }}`, pongo2.Context{"s": pongo2.AsSafeValue("<b>")}, "<b><b>"},
	}
	for _, tt := range tests {
		t.Run(tt.tpl, func(t *testing.T) {
			tpl, err := pongo2.FromString(tt.tpl)
			if err != nil {
				t.Fatal(err)
			}
			got, err := tpl.Execute(tt.ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestIssue330ImportedMacrosCallTheirSiblings(t *testing.T) {
	memFS := fstest.MapFS{
		"macros.j2": {Data: []byte(`{% macro child() %}Child{% endmacro %}` +
			`{% macro main() export %}Main calls {{ child() }}{% endmacro %}`)},
		"form.j2": {Data: []byte(`{% macro form_field(name, label="L") export %}[{{ name }}|{{ label }}]{% endmacro %}` +
			`{% macro text_input(name) export %}some {{ form_field(name, "x") }}{% endmacro %}`)},
		"chain.j2": {Data: []byte(`{% macro c() %}C{% endmacro %}{% macro b() %}B{{ c() }}{% endmacro %}` +
			`{% macro a() export %}A{{ b() }}{% endmacro %}`)},
		"helper.j2": {Data: []byte(`{% macro h() export %}H{% endmacro %}`)},
		"nested.j2": {Data: []byte(`{% import "helper.j2" h %}{% macro n() export %}N{{ h() }}{% endmacro %}`)},
		"tree.j2":   {Data: []byte(`{% macro tree(n) export %}{{ n.ID }}{% for c in n.Children %}({{ tree(c) }}){% endfor %}{% endmacro %}`)},
		"args.j2":   {Data: []byte(`{% macro child() %}macro{% endmacro %}{% macro main(child) export %}{{ child }}{% endmacro %}`)},
		"base.j2":   {Data: []byte(`[{% block content %}{% endblock %}]`)},

		"test1.j2":       {Data: []byte(`{% import "macros.j2" main %}{{ main() }}`)},
		"form_page.j2":   {Data: []byte(`{% import "form.j2" text_input %}{{ text_input("n") }}`)},
		"chain_page.j2":  {Data: []byte(`{% import "chain.j2" a %}{{ a() }}`)},
		"nested_page.j2": {Data: []byte(`{% import "nested.j2" n %}{{ n() }}`)},
		"tree_page.j2":   {Data: []byte(`{% import "tree.j2" tree as t %}{{ t(root) }}`)},
		"args_page.j2":   {Data: []byte(`{% import "args.j2" main %}{{ main("arg") }}`)},
		"own_page.j2":    {Data: []byte(`{% macro child() %}caller{% endmacro %}{% import "macros.j2" main %}{{ main() }} {{ child() }}`)},
		"child_page.j2":  {Data: []byte(`{% extends "base.j2" %}{% import "macros.j2" main %}{% block content %}{{ main() }}{% endblock %}`)},
	}
	tests := []struct {
		file string
		want string
	}{
		{"test1.j2", "Main calls Child"},
		{"form_page.j2", "some [n|x]"},
		{"chain_page.j2", "ABC"},
		{"nested_page.j2", "NH"},
		{"tree_page.j2", "1(2(3))(4)"},
		{"args_page.j2", "arg"},
		{"own_page.j2", "Main calls Child caller"},
		{"child_page.j2", "[Main calls Child]"},
	}
	ctx := pongo2.Context{"root": &issue330Node{ID: 1, Children: []*issue330Node{
		{ID: 2, Children: []*issue330Node{{ID: 3}}}, {ID: 4},
	}}}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			set := pongo2.NewSet("issue-330-"+tt.file, pongo2.NewFSLoader(memFS))
			tpl, err := set.FromFile(tt.file)
			if err != nil {
				t.Fatal(err)
			}
			got, err := tpl.Execute(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// issue330Node is a tree node for the recursive macro test of issue 330.
type issue330Node struct {
	ID       int
	Children []*issue330Node
}

// TestIssue260NamedMacroArguments checks calling macros with name=value
// arguments, like in Jinja2.
func TestIssue260NamedMacroArguments(t *testing.T) {
	memFS := fstest.MapFS{
		"lib.j2": {Data: []byte(`{% macro field(name, type="text") %}<{{ type }}:{{ name }}>{% endmacro %}` +
			`{% macro input(name, type="text", label="") export %}{{ label }}{{ field(type=type, name=name) }}{% endmacro %}`)},
		"tree.j2": {Data: []byte(`{% macro tree(items, level=0) %}{% for item in items %}` +
			`{{ level }}{{ item.Name }}{% if item.Children %}({{ tree(item.Children, level=level+1) }}){% endif %}` +
			`{% endfor %}{% endmacro %}{{ tree(menu) }}`)},
		"page.j2":  {Data: []byte(`{% import "lib.j2" input %}{{ input("pw", label="L", type="password") }}`)},
		"value.j2": {Data: []byte(`{{ fn(1, a=2) }}`)},
	}
	type node struct {
		Name     string
		Children []node
	}
	set := pongo2.NewSet("issue260", pongo2.NewFSLoader(memFS))
	tests := []struct {
		name string
		ctx  pongo2.Context
		want string
	}{
		{"page.j2", nil, "L<password:pw>"},
		{"tree.j2", pongo2.Context{"menu": []node{{Name: "a", Children: []node{{Name: "b"}}}, {Name: "c"}}}, "0a(1b)0c"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := set.FromFile(tt.name)
			if err != nil {
				t.Fatal(err)
			}
			got, err := tpl.Execute(tt.ctx)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}

	t.Run("value function", func(t *testing.T) {
		tpl, err := set.FromFile("value.j2")
		if err != nil {
			t.Fatal(err)
		}
		fn := func(args ...*pongo2.Value) (*pongo2.Value, error) { return pongo2.AsValue(len(args)), nil }
		_, err = tpl.Execute(pongo2.Context{"fn": fn})
		if err == nil || !strings.Contains(err.Error(), "'fn' does not accept named arguments") {
			t.Fatalf("got error %v, want one about named arguments", err)
		}
	})
}

// TestIssue265TimeFiltersParseStrings checks that the time filters accept
// RFC 3339 and YYYY-MM-DD strings, such as times decoded from JSON.
func TestIssue265TimeFiltersParseStrings(t *testing.T) {
	memFS := fstest.MapFS{
		"post.j2": {Data: []byte(`{{ post.created|date:"2006-01-02 15:04 -07:00" }}|` +
			`{{ post.birthday|date:"Jan 2, 2006" }}|{{ post.created|timesince:post.updated }}|` +
			`{{ post.updated|timeuntil:post.created }}|{{ post.created|timesince:"2021-06-20" }}`)},
		"bad.j2": {Data: []byte(`{{ value|date:"2006" }}`)},
	}
	var post map[string]any
	err := json.Unmarshal([]byte(`{"created": "2021-06-15T09:05:36.123+02:00",
		"updated": "2021-06-17T11:05:36Z", "birthday": "1990-05-01"}`), &post)
	if err != nil {
		t.Fatal(err)
	}
	set := pongo2.NewSet("issue265", pongo2.NewFSLoader(memFS))
	tpl, err := set.FromFile("post.j2")
	if err != nil {
		t.Fatal(err)
	}
	got, err := tpl.Execute(pongo2.Context{"post": post})
	if err != nil {
		t.Fatal(err)
	}
	// The offset counts: 07:05:36.123Z to 11:05:36Z is just under 4 hours.
	want := "2021-06-15 09:05 +02:00|May 1, 1990|2 days, 3 hours|2 days, 3 hours|4 days, 16 hours"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	bad, err := set.FromFile("bad.j2")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{"15.06.2021", "2021-06-15 09:05:36", 12345} {
		_, err := bad.Execute(pongo2.Context{"value": value})
		if err == nil || !strings.Contains(err.Error(), "RFC 3339") {
			t.Errorf("date(%v): got error %v, want one naming the accepted formats", value, err)
		}
	}
}

// TestIssue286UrlencodeLikeDjango checks that urlencode escapes like Django's
// urlencode, with %20 for spaces and an argument for safe characters, but
// escapes "/" by default.
func TestIssue286UrlencodeLikeDjango(t *testing.T) {
	memFS := fstest.MapFS{
		"default.j2": {Data: []byte(`{{ v|urlencode }}`)},
		"safe.j2":    {Data: []byte(`{{ v|urlencode:s }}`)},
		"link.j2":    {Data: []byte(`<a href="/{{ v|urlencode }}">`)},
	}
	set := pongo2.NewSet("issue286", pongo2.NewFSLoader(memFS))
	tests := []struct {
		file string
		v    string
		s    string
		want string
	}{
		{"default.j2", "hello world", "", "hello%20world"},
		{"default.j2", "a&b=c+d", "", "a%26b%3Dc%2Bd"},
		{"default.j2", "a/b", "", "a%2Fb"},
		{"default.j2", "-._~ä€", "", "-._~%C3%A4%E2%82%AC"},
		{"safe.j2", "/path?a=b", "/", "/path%3Fa%3Db"},
		{"safe.j2", "a/b c", "", "a%2Fb%20c"},
		{"safe.j2", "a/ä:b", "ä/", "a/%C3%A4%3Ab"},
		{"safe.j2", "a&b", "&", "a&amp;b"},
		{"link.j2", "/evil.com", "", `<a href="/%2Fevil.com">`},
	}
	for _, tt := range tests {
		t.Run(tt.file+" "+tt.v, func(t *testing.T) {
			tpl, err := set.FromFile(tt.file)
			if err != nil {
				t.Fatal(err)
			}
			got, err := tpl.Execute(pongo2.Context{"v": tt.v, "s": tt.s})
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
