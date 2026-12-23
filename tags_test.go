package pongo2

import (
	"errors"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

func TestReplaceTag(t *testing.T) {
	t.Run("non-existent tag", func(t *testing.T) {
		err := ReplaceTag("nonexistent_tag_xyz", func(doc *Parser, start *Token, arguments *Parser) (INodeTag, error) {
			return nil, nil
		})
		if err == nil {
			t.Error("ReplaceTag should return error for non-existent tag")
		}
	})

	t.Run("existing tag", func(t *testing.T) {
		originalTag := builtinTags["comment"]
		defer func() { builtinTags["comment"] = originalTag }()

		newParser := func(doc *Parser, start *Token, arguments *Parser) (INodeTag, error) {
			return originalTag.parser(doc, start, arguments)
		}

		err := ReplaceTag("comment", newParser)
		if err != nil {
			t.Errorf("ReplaceTag failed for existing tag: %v", err)
		}
	})
}

func TestTagIfEqual(t *testing.T) {
	tests := []struct {
		name     string
		template string
		context  Context
		expected string
	}{
		{
			name:     "equal strings",
			template: "{% ifequal a b %}equal{% endifequal %}",
			context:  Context{"a": "test", "b": "test"},
			expected: "equal",
		},
		{
			name:     "not equal strings",
			template: "{% ifequal a b %}equal{% endifequal %}",
			context:  Context{"a": "test", "b": "other"},
			expected: "",
		},
		{
			name:     "equal integers",
			template: "{% ifequal a b %}equal{% endifequal %}",
			context:  Context{"a": 42, "b": 42},
			expected: "equal",
		},
		{
			name:     "not equal integers",
			template: "{% ifequal a b %}equal{% endifequal %}",
			context:  Context{"a": 42, "b": 43},
			expected: "",
		},
		{
			name:     "with else - equal",
			template: "{% ifequal a b %}equal{% else %}not equal{% endifequal %}",
			context:  Context{"a": "same", "b": "same"},
			expected: "equal",
		},
		{
			name:     "with else - not equal",
			template: "{% ifequal a b %}equal{% else %}not equal{% endifequal %}",
			context:  Context{"a": "same", "b": "different"},
			expected: "not equal",
		},
		{
			name:     "literal strings equal",
			template: `{% ifequal "hello" "hello" %}equal{% endifequal %}`,
			context:  Context{},
			expected: "equal",
		},
		{
			name:     "literal strings not equal",
			template: `{% ifequal "hello" "world" %}equal{% endifequal %}`,
			context:  Context{},
			expected: "",
		},
		{
			name:     "literal integers",
			template: "{% ifequal 5 5 %}equal{% endifequal %}",
			context:  Context{},
			expected: "equal",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("Failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("Failed to execute template: %v", err)
			}

			if result != tt.expected {
				t.Errorf("Got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestTagIfNotEqual(t *testing.T) {
	tests := []struct {
		name     string
		template string
		context  Context
		expected string
	}{
		{
			name:     "not equal strings",
			template: "{% ifnotequal a b %}not equal{% endifnotequal %}",
			context:  Context{"a": "test", "b": "other"},
			expected: "not equal",
		},
		{
			name:     "equal strings",
			template: "{% ifnotequal a b %}not equal{% endifnotequal %}",
			context:  Context{"a": "test", "b": "test"},
			expected: "",
		},
		{
			name:     "not equal integers",
			template: "{% ifnotequal a b %}not equal{% endifnotequal %}",
			context:  Context{"a": 42, "b": 43},
			expected: "not equal",
		},
		{
			name:     "equal integers",
			template: "{% ifnotequal a b %}not equal{% endifnotequal %}",
			context:  Context{"a": 42, "b": 42},
			expected: "",
		},
		{
			name:     "with else - not equal",
			template: "{% ifnotequal a b %}not equal{% else %}equal{% endifnotequal %}",
			context:  Context{"a": "same", "b": "different"},
			expected: "not equal",
		},
		{
			name:     "with else - equal",
			template: "{% ifnotequal a b %}not equal{% else %}equal{% endifnotequal %}",
			context:  Context{"a": "same", "b": "same"},
			expected: "equal",
		},
		{
			name:     "literal strings not equal",
			template: `{% ifnotequal "hello" "world" %}not equal{% endifnotequal %}`,
			context:  Context{},
			expected: "not equal",
		},
		{
			name:     "literal strings equal",
			template: `{% ifnotequal "hello" "hello" %}not equal{% endifnotequal %}`,
			context:  Context{},
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("Failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("Failed to execute template: %v", err)
			}

			if result != tt.expected {
				t.Errorf("Got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestTagLorem(t *testing.T) {
	tests := []struct {
		name     string
		template string
	}{
		{"default lorem", "{% lorem %}"},
		{"lorem with count", "{% lorem 3 %}"},
		{"lorem words", "{% lorem 5 w %}"},
		{"lorem paragraphs", "{% lorem 2 p %}"},
		{"lorem random", "{% lorem 3 w random %}"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("Failed to parse template: %v", err)
			}

			result, err := tpl.Execute(Context{})
			if err != nil {
				t.Fatalf("Failed to execute template: %v", err)
			}

			if len(result) == 0 {
				t.Error("Lorem should produce output")
			}
		})
	}
}

func TestTagWidthratio(t *testing.T) {
	tests := []struct {
		name     string
		template string
		context  Context
		expected string
	}{
		{
			name:     "simple ratio",
			template: "{% widthratio 50 100 200 %}",
			context:  Context{},
			expected: "100",
		},
		{
			name:     "with variables",
			template: "{% widthratio value max_value width %}",
			context:  Context{"value": 50, "max_value": 100, "width": 200},
			expected: "100",
		},
		{
			name:     "exact ratio",
			template: "{% widthratio 25 100 200 %}",
			context:  Context{},
			expected: "50",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("Failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("Failed to execute template: %v", err)
			}

			if result != tt.expected {
				t.Errorf("Got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestTagTemplatetag(t *testing.T) {
	tests := []struct {
		name     string
		template string
		expected string
	}{
		{"openblock", "{% templatetag openblock %}", "{%"},
		{"closeblock", "{% templatetag closeblock %}", "%}"},
		{"openvariable", "{% templatetag openvariable %}", "{{"},
		{"closevariable", "{% templatetag closevariable %}", "}}"},
		{"openbrace", "{% templatetag openbrace %}", "{"},
		{"closebrace", "{% templatetag closebrace %}", "}"},
		{"opencomment", "{% templatetag opencomment %}", "{#"},
		{"closecomment", "{% templatetag closecomment %}", "#}"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("Failed to parse template: %v", err)
			}

			result, err := tpl.Execute(Context{})
			if err != nil {
				t.Fatalf("Failed to execute template: %v", err)
			}

			if result != tt.expected {
				t.Errorf("Got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestTagSet(t *testing.T) {
	tests := []struct {
		name     string
		template string
		context  Context
		expected string
	}{
		{
			name:     "set simple value",
			template: "{% set myvar = 42 %}{{ myvar }}",
			context:  Context{},
			expected: "42",
		},
		{
			name:     "set string value",
			template: `{% set myvar = "hello" %}{{ myvar }}`,
			context:  Context{},
			expected: "hello",
		},
		{
			name:     "set from context",
			template: "{% set myvar = other %}{{ myvar }}",
			context:  Context{"other": "value"},
			expected: "value",
		},
		{
			name:     "set expression",
			template: "{% set result = 10 + 5 %}{{ result }}",
			context:  Context{},
			expected: "15",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("Failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("Failed to execute template: %v", err)
			}

			if result != tt.expected {
				t.Errorf("Got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestTagWith(t *testing.T) {
	tests := []struct {
		name     string
		template string
		context  Context
		expected string
	}{
		{
			name:     "with simple",
			template: "{% with a=1 %}{{ a }}{% endwith %}",
			context:  Context{},
			expected: "1",
		},
		{
			name:     "with multiple",
			template: "{% with a=1 b=2 %}{{ a }}-{{ b }}{% endwith %}",
			context:  Context{},
			expected: "1-2",
		},
		{
			name:     "with from context",
			template: "{% with local=global %}{{ local }}{% endwith %}",
			context:  Context{"global": "value"},
			expected: "value",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("Failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("Failed to execute template: %v", err)
			}

			if result != tt.expected {
				t.Errorf("Got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestTagSpaceless(t *testing.T) {
	tests := []struct {
		name     string
		template string
		expected string
	}{
		{
			name:     "remove spaces between tags",
			template: "{% spaceless %}<p>  </p>{% endspaceless %}",
			expected: "<p></p>",
		},
		{
			name:     "preserve content spaces",
			template: "{% spaceless %}<p>hello world</p>{% endspaceless %}",
			expected: "<p>hello world</p>",
		},
		{
			name:     "multiple tags",
			template: "{% spaceless %}<div>   <p>  </p>   </div>{% endspaceless %}",
			expected: "<div><p></p></div>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("Failed to parse template: %v", err)
			}

			result, err := tpl.Execute(Context{})
			if err != nil {
				t.Fatalf("Failed to execute template: %v", err)
			}

			if result != tt.expected {
				t.Errorf("Got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestTagCycle(t *testing.T) {
	tests := []struct {
		name     string
		template string
		expected string
	}{
		{
			name:     "simple cycle",
			template: "{% for i in items %}{% cycle 'a' 'b' %}{% endfor %}",
			expected: "abab",
		},
		{
			name:     "cycle with as silent",
			template: "{% for i in items %}{% cycle 'x' 'y' as myvar silent %}{{ myvar }}{% endfor %}",
			expected: "xyxy",
		},
	}

	ctx := Context{"items": []int{1, 2, 3, 4}}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("Failed to parse template: %v", err)
			}

			result, err := tpl.Execute(ctx)
			if err != nil {
				t.Fatalf("Failed to execute template: %v", err)
			}

			if result != tt.expected {
				t.Errorf("Got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestTagAutoescape(t *testing.T) {
	tests := []struct {
		name     string
		template string
		context  Context
		expected string
	}{
		{
			name:     "autoescape on",
			template: "{% autoescape on %}{{ content }}{% endautoescape %}",
			context:  Context{"content": "<script>alert('xss')</script>"},
			expected: "&lt;script&gt;alert(&#39;xss&#39;)&lt;/script&gt;",
		},
		{
			name:     "autoescape off",
			template: "{% autoescape off %}{{ content }}{% endautoescape %}",
			context:  Context{"content": "<b>bold</b>"},
			expected: "<b>bold</b>",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("Failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("Failed to execute template: %v", err)
			}

			if result != tt.expected {
				t.Errorf("Got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestTagFirstof(t *testing.T) {
	tests := []struct {
		name     string
		template string
		context  Context
		expected string
	}{
		{
			name:     "first truthy",
			template: "{% firstof a b c %}",
			context:  Context{"a": "", "b": "second", "c": "third"},
			expected: "second",
		},
		{
			name:     "all truthy",
			template: "{% firstof a b c %}",
			context:  Context{"a": "first", "b": "second", "c": "third"},
			expected: "first",
		},
		{
			name:     "with fallback",
			template: `{% firstof a b "fallback" %}`,
			context:  Context{"a": "", "b": ""},
			expected: "fallback",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("Failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("Failed to execute template: %v", err)
			}

			if result != tt.expected {
				t.Errorf("Got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestTagIfchanged(t *testing.T) {
	tests := []struct {
		name     string
		template string
		context  Context
		expected string
	}{
		{
			name:     "simple ifchanged",
			template: "{% for item in items %}{% ifchanged %}{{ item }}{% endifchanged %}{% endfor %}",
			context:  Context{"items": []string{"a", "a", "b", "b", "c"}},
			expected: "abc",
		},
		{
			name:     "ifchanged with variable",
			template: "{% for item in items %}{% ifchanged item %}{{ item }}{% endifchanged %}{% endfor %}",
			context:  Context{"items": []string{"a", "a", "b", "b", "c"}},
			expected: "abc",
		},
		{
			name:     "ifchanged with else",
			template: "{% for item in items %}{% ifchanged item %}{{ item }}{% else %}.{% endifchanged %}{% endfor %}",
			context:  Context{"items": []string{"a", "a", "b"}},
			expected: "a.b",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("Failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("Failed to execute template: %v", err)
			}

			if result != tt.expected {
				t.Errorf("Got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestForLoopVariables(t *testing.T) {
	tests := []struct {
		name     string
		template string
		context  Context
		expected string
	}{
		{
			name:     "forloop.counter",
			template: "{% for i in items %}{{ forloop.Counter }}{% endfor %}",
			context:  Context{"items": []int{1, 2, 3}},
			expected: "123",
		},
		{
			name:     "forloop.counter0",
			template: "{% for i in items %}{{ forloop.Counter0 }}{% endfor %}",
			context:  Context{"items": []int{1, 2, 3}},
			expected: "012",
		},
		{
			name:     "forloop.first",
			template: "{% for i in items %}{% if forloop.First %}F{% endif %}{% endfor %}",
			context:  Context{"items": []int{1, 2, 3}},
			expected: "F",
		},
		{
			name:     "forloop.last",
			template: "{% for i in items %}{% if forloop.Last %}L{% endif %}{% endfor %}",
			context:  Context{"items": []int{1, 2, 3}},
			expected: "L",
		},
		{
			name:     "for with empty",
			template: "{% for i in items %}{{ i }}{% empty %}empty{% endfor %}",
			context:  Context{"items": []int{}},
			expected: "empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("Failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("Failed to execute template: %v", err)
			}

			if result != tt.expected {
				t.Errorf("Got %q, want %q", result, tt.expected)
			}
		})
	}
}

func TestComplexExpressions(t *testing.T) {
	tests := []struct {
		name     string
		template string
		context  Context
		expected string
	}{
		{
			name:     "arithmetic",
			template: "{{ 10 + 5 * 2 }}",
			context:  Context{},
			expected: "20",
		},
		{
			name:     "comparison",
			template: "{% if 5 > 3 %}yes{% endif %}",
			context:  Context{},
			expected: "yes",
		},
		{
			name:     "boolean and",
			template: "{% if a and b %}yes{% endif %}",
			context:  Context{"a": true, "b": true},
			expected: "yes",
		},
		{
			name:     "boolean or",
			template: "{% if a or b %}yes{% endif %}",
			context:  Context{"a": false, "b": true},
			expected: "yes",
		},
		{
			name:     "not operator",
			template: "{% if not a %}yes{% endif %}",
			context:  Context{"a": false},
			expected: "yes",
		},
		{
			name:     "in operator",
			template: "{% if 2 in items %}yes{% endif %}",
			context:  Context{"items": []int{1, 2, 3}},
			expected: "yes",
		},
		{
			name:     "parentheses",
			template: "{{ (2 + 3) * 4 }}",
			context:  Context{},
			expected: "20",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("Failed to parse template: %v", err)
			}

			result, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("Failed to execute template: %v", err)
			}

			if result != tt.expected {
				t.Errorf("Got %q, want %q", result, tt.expected)
			}
		})
	}
}

// TestTagFilterEmpty tests that an empty filter tag returns an error.
// Django requires at least one filter in the filter tag.
// This is a regression test for Django compatibility.
func TestTagFilterEmpty(t *testing.T) {
	_, err := FromString("{% filter %}hello{% endfilter %}")
	if err == nil {
		t.Error("Empty filter tag should return a parse error, but got nil")
	}
}

// TestTagFirstofEmpty tests that an empty firstof tag returns an error.
// Django requires at least one argument in the firstof tag.
// This is a regression test for Django compatibility.
func TestTagFirstofEmpty(t *testing.T) {
	_, err := FromString("{% firstof %}")
	if err == nil {
		t.Error("Empty firstof tag should return a parse error, but got nil")
	}
}

func TestTagSSI(t *testing.T) {
	t.Run("FSLoader plaintext", func(t *testing.T) {
		// Create an in-memory filesystem with templates
		memFS := fstest.MapFS{
			"main.tpl": &fstest.MapFile{
				Data: []byte(`{% ssi "include.txt" %}`),
			},
			"include.txt": &fstest.MapFile{
				Data: []byte("Hello from virtual file!"),
			},
		}

		loader := NewFSLoader(memFS)
		set := NewSet("test", loader)

		tpl, err := set.FromFile("main.tpl")
		if err != nil {
			t.Fatalf("Failed to load template: %v", err)
		}

		result, err := tpl.Execute(Context{})
		if err != nil {
			t.Fatalf("Failed to execute template: %v", err)
		}

		expected := "Hello from virtual file!"
		if result != expected {
			t.Errorf("Got %q, want %q", result, expected)
		}
	})

	t.Run("FSLoader parsed", func(t *testing.T) {
		// Create an in-memory filesystem with templates
		memFS := fstest.MapFS{
			"main.tpl": &fstest.MapFile{
				Data: []byte(`{% ssi "include.tpl" parsed %}`),
			},
			"include.tpl": &fstest.MapFile{
				Data: []byte("Hello {{ name }}!"),
			},
		}

		loader := NewFSLoader(memFS)
		set := NewSet("test", loader)

		tpl, err := set.FromFile("main.tpl")
		if err != nil {
			t.Fatalf("Failed to load template: %v", err)
		}

		result, err := tpl.Execute(Context{"name": "World"})
		if err != nil {
			t.Fatalf("Failed to execute template: %v", err)
		}

		expected := "Hello World!"
		if result != expected {
			t.Errorf("Got %q, want %q", result, expected)
		}
	})
}

// errWriter is an io.Writer whose writes always fail with err.
type errWriter struct{ err error }

// Write fails with the writer's error.
func (w errWriter) Write([]byte) (int, error) { return 0, w.err }

// TestIncludeWriterErrorWrappedOnce checks that a failed write of an included
// template names the output step once and still wraps the writer's error.
func TestIncludeWriterErrorWrappedOnce(t *testing.T) {
	memFS := fstest.MapFS{
		"main.tpl": &fstest.MapFile{Data: []byte(`{% include "part.tpl" %}`)},
		"part.tpl": &fstest.MapFile{Data: []byte("part")},
	}
	set := NewSet("include-write-error", NewFSLoader(memFS))
	tpl, err := set.FromFile("main.tpl")
	if err != nil {
		t.Fatalf("FromFile: %v", err)
	}

	errBroken := errors.New("broken pipe")
	err = tpl.ExecuteWriterUnbuffered(nil, errWriter{err: errBroken})
	if !errors.Is(err, errBroken) {
		t.Fatalf("got %v, want an error wrapping %v", err, errBroken)
	}
	if n := strings.Count(err.Error(), "write template output"); n != 1 {
		t.Errorf("error %q names the output step %d times, want once", err, n)
	}
}

func TestTagForEdgeCases(t *testing.T) {
	tests := []struct {
		name     string
		template string
		context  Context
		expected string
	}{
		{
			name:     "set forloop before for does not panic",
			template: `{% set forloop = 1 %}{% for x in [1, 2] %}{{ forloop.Counter }}:{{ x }};{% endfor %}`,
			expected: "1:1;2:2;",
		},
		{
			name:     "widthratio as forloop before for does not panic",
			template: `{% widthratio 1 2 100 as forloop %}{% for x in [1] %}{{ x }}{% endfor %}`,
			expected: "1",
		},
		{
			name:     "cycle as forloop before for does not panic",
			template: `{% cycle "a" "b" as forloop silent %}{% for x in [1] %}{{ x }}{% endfor %}`,
			expected: "1",
		},
		{
			name:     "loop var named forloop in nested loop does not panic",
			template: `{% for forloop in [1] %}{% for y in [2] %}{{ y }}{% endfor %}{% endfor %}`,
			expected: "2",
		},
		{
			name:     "inner iterable sees outer forloop",
			template: `{% for x in [0, 1] %}{% for y in rows[forloop.Counter0] %}{{ y }}{% endfor %},{% endfor %}`,
			context:  Context{"rows": [][]string{{"a"}, {"b"}}},
			expected: "a,b,",
		},
		{
			name:     "empty block sees outer forloop",
			template: `{% for row in rows %}{% for x in row %}{{ x }}{% empty %}{{ forloop.Counter }}{% endfor %},{% endfor %}`,
			context:  Context{"rows": [][]string{{}, {}}},
			expected: "1,2,",
		},
		{
			name:     "two-variable loop over slice does not leak outer variable",
			template: `{% set v = "outer" %}{% for k, v in ["a", "b"] %}{{ k }}={{ v }};{% endfor %}`,
			expected: "a=;b=;",
		},
		{
			name:     "sorted reversed modifier order",
			template: `{% for x in [2, 3, 1] sorted reversed %}{{ x }}{% endfor %}`,
			expected: "321",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.template)
			if err != nil {
				t.Fatalf("FromString(%q): %v", tt.template, err)
			}
			out, err := tpl.Execute(tt.context)
			if err != nil {
				t.Fatalf("Execute(%q): %v", tt.template, err)
			}
			if out != tt.expected {
				t.Errorf("got %q, want %q", out, tt.expected)
			}
		})
	}
}

func TestFilterTagAutoescapeAndValidation(t *testing.T) {
	xss := `<script>alert(1)</script>`
	escapedXSS := `&lt;script&gt;alert(1)&lt;/script&gt;`

	t.Run("filter tag escapes unsafe filter output", func(t *testing.T) {
		tpl, err := FromString(`{% filter add:u %}Hello {% endfilter %}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		out, err := tpl.Execute(Context{"u": xss})
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if out != "Hello "+escapedXSS {
			t.Errorf("got %q, want %q", out, "Hello "+escapedXSS)
		}
	})

	t.Run("filter tag upper preserves safe rendered body", func(t *testing.T) {
		tpl, err := FromString(`{% filter upper %}<b>hi</b>{% endfilter %}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if out != "<B>HI</B>" {
			t.Errorf("got %q, want %q", out, "<B>HI</B>")
		}
	})

	t.Run("filter tag replaced upper does not keep safe body", func(t *testing.T) {
		set := NewSet("filter-replaced-upper", &DummyLoader{})
		if err := set.ReplaceFilter("upper", func(in, _ *Value) (*Value, error) {
			return AsValue(in.String() + "<i>"), nil
		}); err != nil {
			t.Fatal(err)
		}
		tpl, err := set.FromString(`{% filter upper %}<b>{% endfilter %}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if out != "&lt;b&gt;&lt;i&gt;" {
			t.Errorf("got %q, want %q", out, "&lt;b&gt;&lt;i&gt;")
		}
	})

	t.Run("filter tag respects autoescape off for autoescaping filters", func(t *testing.T) {
		tpl, err := FromString(`{% autoescape off %}{% filter upper|linebreaksbr %}<b>hello</b>{% endfilter %}{% endautoescape %}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if out != "<B>HELLO</B>" {
			t.Errorf("got %q, want %q", out, "<B>HELLO</B>")
		}
	})

	t.Run("filter tag handles nil return from custom filter", func(t *testing.T) {
		set := NewSet("filter-nil", &DummyLoader{})
		if err := set.RegisterFilter("nilret", func(_, _ *Value) (*Value, error) { return nil, nil }); err != nil {
			t.Fatal(err)
		}
		tpl, err := set.FromString(`{% filter nilret %}hi{% endfilter %}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil || out != "" {
			t.Errorf("got %q, %v; want empty", out, err)
		}
	})

	t.Run("filter tag parser validation", func(t *testing.T) {
		bad := []string{
			`{% filter upper| %}hi{% endfilter %}`,
			`{% if false %}{% filter nonexistent_xyz %}hi{% endfilter %}{% endif %}`,
			`{% filter upper %}hi{% endfilter garbage %}`,
		}
		for _, src := range bad {
			if _, err := FromString(src); err == nil {
				t.Errorf("FromString(%q): expected parse error, got nil", src)
			}
		}
	})
}

func TestMacroBlockIncludeAutoescape(t *testing.T) {
	xss := `<script>alert(1)</script>`
	escapedXSS := `&lt;script&gt;alert(1)&lt;/script&gt;`

	t.Run("macro respects autoescape on inside for loop", func(t *testing.T) {
		set := NewSet("macro-ae", &DummyLoader{})
		set.SetAutoescape(false)
		tpl, err := set.FromString(`{% macro echo(x) %}{{ x }}{% endmacro %}{% for item in items %}{% autoescape on %}{{ echo(item) }}{% endautoescape %}{% endfor %}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		out, err := tpl.Execute(Context{"items": []string{xss}})
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if out != escapedXSS {
			t.Errorf("got %q, want %q", out, escapedXSS)
		}
	})

	t.Run("macro rendered under autoescape off is not marked safe", func(t *testing.T) {
		tpl, err := FromString(`{% macro echo(x) %}{{ x }}{% endmacro %}{% autoescape off %}{% set s = echo(u) %}{% endautoescape %}{{ s }}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		out, err := tpl.Execute(Context{"u": xss})
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if out != escapedXSS {
			t.Errorf("got %q, want %q", out, escapedXSS)
		}
	})

	t.Run("block.Super rendered under autoescape off is not marked safe", func(t *testing.T) {
		memFS := fstest.MapFS{
			"base.html":  {Data: []byte(`{% block c %}{{ u }}{% endblock %}`)},
			"child.html": {Data: []byte(`{% extends "base.html" %}{% block c %}{% autoescape off %}{% set s = block.Super %}{% endautoescape %}{{ s }}{% endblock %}`)},
		}
		set := NewSet("super-ae", NewFSLoader(memFS))
		tpl, err := set.FromFile("child.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		out, err := tpl.Execute(Context{"u": xss})
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if out != escapedXSS {
			t.Errorf("got %q, want %q", out, escapedXSS)
		}
	})

	t.Run("macro default args lazy, sibling scope, and duplicate param rejected", func(t *testing.T) {
		tpl, err := FromString(`{% macro div(a, b=1/0) %}{{ a }}/{{ b }}{% endmacro %}{{ div(10, 2) }}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil || out != "10/2" {
			t.Errorf("lazy default: got %q, %v; want %q", out, err, "10/2")
		}

		memFS := fstest.MapFS{
			"lib.html":  {Data: []byte(`{% macro def() %}DEF{% endmacro %}{% macro btn(label=def()) export %}{{ label }}{% endmacro %}`)},
			"main.html": {Data: []byte(`{% import "lib.html" btn %}{{ btn() }}`)},
		}
		set := NewSet("macro-def", NewFSLoader(memFS))
		tpl2, err := set.FromFile("main.html")
		if err != nil {
			t.Fatalf("parse import: %v", err)
		}
		out2, err := tpl2.Execute(nil)
		if err != nil || out2 != "DEF" {
			t.Errorf("imported default sibling macro: got %q, %v; want %q", out2, err, "DEF")
		}

		if _, err := FromString(`{% macro dup(a="x", a) %}{{ a }}{% endmacro %}`); err == nil {
			t.Error("expected parse error for duplicate macro parameter name")
		}
	})

	t.Run("include inherits active autoescape state", func(t *testing.T) {
		memFS := fstest.MapFS{
			"on.html":      {Data: []byte(`{% autoescape on %}{% include "partial.html" %}{% endautoescape %}`)},
			"off.html":     {Data: []byte(`{% autoescape off %}{% include "partial.html" %}{% endautoescape %}`)},
			"partial.html": {Data: []byte(`{{ u }}`)},
		}

		setOff := NewSet("inc-ae-off", NewFSLoader(memFS))
		setOff.SetAutoescape(false)
		tplOn, err := setOff.FromFile("on.html")
		if err != nil {
			t.Fatalf("parse on.html: %v", err)
		}
		if out, err := tplOn.Execute(Context{"u": xss}); err != nil || out != escapedXSS {
			t.Errorf("include under autoescape on: got %q, %v; want %q", out, err, escapedXSS)
		}

		setOn := NewSet("inc-ae-on", NewFSLoader(memFS))
		tplOff, err := setOn.FromFile("off.html")
		if err != nil {
			t.Fatalf("parse off.html: %v", err)
		}
		if out, err := tplOff.Execute(Context{"u": xss}); err != nil || out != xss {
			t.Errorf("include under autoescape off: got %q, %v; want %q", out, err, xss)
		}
	})
}

func TestTagIfAndIncludeFixes(t *testing.T) {
	t.Run("if rejects elif and duplicate else after else", func(t *testing.T) {
		bad := []string{
			`{% if false %}A{% else %}B{% elif false %}C{% endif %}`,
			`{% if false %}A{% else %}B{% elif true %}C{% endif %}`,
			`{% if false %}A{% else %}B{% else %}C{% endif %}`,
		}
		for _, src := range bad {
			if _, err := FromString(src); err == nil {
				t.Errorf("FromString(%q): expected parse error, got nil", src)
			}
		}
	})

	t.Run("include dynamic expression starting with string, if_exists nested error, macro clash, and validation", func(t *testing.T) {
		fs := fstest.MapFS{
			"partials/card.html": {Data: []byte("CARD")},
			"existing.html":      {Data: []byte(`{% extends "missing_base.html" %}`)},
			"lib.html":           {Data: []byte(`{% macro m() export %}X{% endmacro %}hello`)},
			"main_import.html":   {Data: []byte(`{% import "lib.html" m %}{% include "lib.html" %}`)},
			"ok.html":            {Data: []byte(`ok`)},
		}
		set := NewSet("inc-fixes", NewFSLoader(fs))

		tpl, err := set.FromString(`{% include "partials/"|add:name|add:".html" %}`)
		if err != nil {
			t.Fatalf("dynamic string-prefix include parse: %v", err)
		}
		if out, err := tpl.Execute(Context{"name": "card"}); err != nil || out != "CARD" {
			t.Errorf("dynamic include: got %q, %v; want %q", out, err, "CARD")
		}

		// if_exists must not swallow missing extends inside an existing template
		if _, err := set.FromString(`{% include "existing.html" if_exists %}`); err == nil {
			t.Error("static include if_exists swallowed nested missing extends error")
		}
		tplLazy, err := set.FromString(`{% include target if_exists %}`)
		if err != nil {
			t.Fatalf("lazy include parse: %v", err)
		}
		if _, err := tplLazy.Execute(Context{"target": "existing.html"}); err == nil {
			t.Error("lazy include if_exists swallowed nested missing extends error")
		}

		// import + include same template with exported macro must not clash
		tplImp, err := set.FromFile("main_import.html")
		if err != nil {
			t.Fatalf("FromFile main_import: %v", err)
		}
		if out, err := tplImp.Execute(nil); err != nil || out != "hello" {
			t.Errorf("import+include: got %q, %v; want %q", out, err, "hello")
		}

		// parser validation: missing if_exists still validates trailing args, dangling with, duplicate only
		for _, src := range []string{
			`{% include "missing.html" if_exists with x=1 $$$ %}`,
			`{% include "ok.html" with %}`,
			`{% include "ok.html" with x=1 only only %}`, //nolint:dupword // intentionally testing duplicate "only" rejection
		} {
			if _, err := set.FromString(src); err == nil {
				t.Errorf("FromString(%q): expected parse error", src)
			}
		}
	})
}

func TestTagIfchangedAndCycleFixes(t *testing.T) {
	t.Run("ifchanged empty first iteration and nested loop reset", func(t *testing.T) {
		tpl, err := FromString(`{% for item in items %}{% ifchanged %}{{ item }}{% else %}SAME{% endifchanged %}{% endfor %}`)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := tpl.Execute(Context{"items": []string{"", "", "a"}}); err != nil || out != "SAMEa" {
			t.Errorf("empty first iter: got %q, %v; want %q", out, err, "SAMEa")
		}

		tpl2, err := FromString(`{% for g in groups %}[{% for x in g %}{% ifchanged x %}{{ x }}{% endifchanged %}{% endfor %}]{% endfor %}`)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := tpl2.Execute(Context{"groups": [][]string{{"a", "b"}, {"b", "c"}}}); err != nil || out != "[ab][bc]" {
			t.Errorf("nested loop reset: got %q, %v; want %q", out, err, "[ab][bc]")
		}
	})

	t.Run("cycle multi-arg, as/silent, self-named, and across include", func(t *testing.T) {
		cases := []struct {
			tpl, want string
			ctx       Context
		}{
			{`{% cycle 'a' 'b' as c silent %}{% cycle c 'x' %}`, "a", nil},
			{`{% cycle 'a' 'b' as c %}{% cycle c as d silent %}[{{ d }}]`, "a[a]", nil},
			{`{% for i in [1, 2, 3, 4, 5] %}{% cycle x 'b' 'c' as x %}{% endfor %}`, "abccb", Context{"x": "a"}},
		}
		for _, tc := range cases {
			tpl, err := FromString(tc.tpl)
			if err != nil {
				t.Fatalf("parse %q: %v", tc.tpl, err)
			}
			if out, err := tpl.Execute(tc.ctx); err != nil || out != tc.want {
				t.Errorf("cycle %q: got %q, %v; want %q", tc.tpl, out, err, tc.want)
			}
		}

		fs := fstest.MapFS{
			"main.html": {Data: []byte(`{% cycle 'a' 'b' as c %}{% include "sub.html" %}{% cycle c %}`)},
			"sub.html":  {Data: []byte(`{% cycle c %}`)},
		}
		tplInc, err := NewSet("cycle-inc", NewFSLoader(fs)).FromFile("main.html")
		if err != nil {
			t.Fatal(err)
		}
		if out, err := tplInc.Execute(nil); err != nil || out != "aba" {
			t.Errorf("cycle across include: got %q, %v; want %q", out, err, "aba")
		}
	})
}

func TestTagWidthratioLoremSpacelessFixes(t *testing.T) {
	t.Run("widthratio guards NaN and Inf", func(t *testing.T) {
		for _, tplSrc := range []string{
			`{% widthratio "NaN" 100 100 %}`,
			`{% widthratio "Inf" 100 100 %}`,
			`{% widthratio 100 "NaN" 100 %}`,
		} {
			tpl, err := FromString(tplSrc)
			if err != nil {
				t.Fatal(err)
			}
			out, err := tpl.Execute(nil)
			if err != nil || out != "0" {
				t.Errorf("%q: got %q, %v; want %q", tplSrc, out, err, "0")
			}
		}
	})

	t.Run("lorem random syntax, count overflow, and MaxSteps enforcement", func(t *testing.T) {
		for _, src := range []string{`{% lorem random %}`, `{% lorem 3 random %}`} {
			tpl, err := FromString(src)
			if err != nil {
				t.Fatalf("parse %q: %v", src, err)
			}
			if out, err := tpl.Execute(nil); err != nil || out == "" {
				t.Errorf("%q: got %q, %v", src, out, err)
			}
		}

		tplBig, err := FromString(`{% lorem ` + strings.Repeat("9", 310) + ` %}`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tplBig.Execute(nil); err == nil {
			t.Error("expected max count error for overflowing lorem count")
		}

		set := NewSet("lorem-steps", &DummyLoader{})
		if err := set.SetLimits(Limits{MaxSteps: 10}); err != nil {
			t.Fatal(err)
		}
		tplSteps, err := set.FromString(`{% lorem 1000 w %}`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tplSteps.Execute(nil); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("lorem MaxSteps: got %v, want render limit exceeded", err)
		}
	})

	t.Run("spaceless multiline and quoted gt, plus endtag arg validation", func(t *testing.T) {
		tpl1, err := FromString("{% spaceless %}<div\n class=\"a\">  <span>hi</span></div>{% endspaceless %}")
		if err != nil {
			t.Fatal(err)
		}
		if out, err := tpl1.Execute(nil); err != nil || out != "<div\n class=\"a\"><span>hi</span></div>" {
			t.Errorf("multiline spaceless: got %q, %v", out, err)
		}

		tpl2, err := FromString(`{% spaceless %}<div title="a>b">  <span>hi</span></div>{% endspaceless %}`)
		if err != nil {
			t.Fatal(err)
		}
		if out, err := tpl2.Execute(nil); err != nil || out != `<div title="a>b"><span>hi</span></div>` {
			t.Errorf("quoted gt spaceless: got %q, %v", out, err)
		}

		for _, bad := range []string{
			`{% spaceless %}x{% endspaceless garbage %}`,
			`{% autoescape on %}x{% endautoescape garbage %}`,
		} {
			if _, err := FromString(bad); err == nil {
				t.Errorf("FromString(%q): expected parse error for endtag args", bad)
			}
		}
	})
}

// TestForloopParentloopAcrossInclude ensures an inner for-loop inside an
// included template links forloop.Parentloop to the enclosing outer loop.
func TestForloopParentloopAcrossInclude(t *testing.T) {
	t.Parallel()
	memFS := fstest.MapFS{
		"main.html":  {Data: []byte(`{% for o in outer %}{% include "inner.html" %}{% endfor %}`)},
		"inner.html": {Data: []byte(`{% for i in inner %}[{{ forloop.Parentloop.Counter }}-{{ forloop.Counter }}]{% endfor %}`)},
	}
	tpl, err := NewSet("for-parentloop-inc", NewFSLoader(memFS)).FromFile("main.html")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got, err := tpl.Execute(Context{"outer": []int{1, 2}, "inner": []string{"a", "b"}})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	want := "[1-1][1-2][2-1][2-2]"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestIfchangedAcrossInclude ensures {% ifchanged %} keeps its state across
// iterations when placed inside an {% include %} within a {% for %} loop.
func TestIfchangedAcrossInclude(t *testing.T) {
	t.Parallel()
	memFS := fstest.MapFS{
		"main_expr.html": {Data: []byte(`{% for g in groups %}[{% for x in g %}{% include "row_expr.html" %}{% endfor %}]{% endfor %}`)},
		"row_expr.html":  {Data: []byte(`{% ifchanged x %}{{ x }}{% endifchanged %}`)},
		"main_body.html": {Data: []byte(`{% for x in items %}{% include "row_body.html" %}{% endfor %}`)},
		"row_body.html":  {Data: []byte(`{% ifchanged %}[{{ x }}]{% endifchanged %}`)},
	}
	set := NewSet("ifchanged-inc", NewFSLoader(memFS))

	tplExpr, err := set.FromFile("main_expr.html")
	if err != nil {
		t.Fatalf("parse expr: %v", err)
	}
	gotExpr, err := tplExpr.Execute(Context{"groups": [][]string{{"a", "a", "b"}, {"b", "b", "c"}}})
	if err != nil {
		t.Fatalf("execute expr: %v", err)
	}
	if gotExpr != "[ab][bc]" {
		t.Errorf("watched expr across include: got %q, want %q", gotExpr, "[ab][bc]")
	}

	tplBody, err := set.FromFile("main_body.html")
	if err != nil {
		t.Fatalf("parse body: %v", err)
	}
	gotBody, err := tplBody.Execute(Context{"items": []string{"a", "a", "b", "b"}})
	if err != nil {
		t.Fatalf("execute body: %v", err)
	}
	if gotBody != "[a][b]" {
		t.Errorf("rendered body across include: got %q, want %q", gotBody, "[a][b]")
	}
}

// TestCycleSelfReferencingAdvance ensures advancing a self-referencing named
// cycle via single-argument {% cycle name %} unwraps *tagCycleValue instead of
// creating a cycle whose String() collapses to "".
func TestCycleSelfReferencingAdvance(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		tpl  string
		ctx  Context
		want string
	}{
		{
			name: "visible",
			tpl:  `{% cycle x 'b' as x %}-{% cycle x %}-{% cycle x %}-{{ x }}`,
			ctx:  Context{"x": "a"},
			want: "a-b-b-b",
		},
		{
			name: "three values",
			tpl:  `{% cycle x 'b' 'c' as x %}-{% cycle x %}-{% cycle x %}-{% cycle x %}-{{ x }}`,
			ctx:  Context{"x": "a"},
			want: "a-b-c-c-c",
		},
		{
			name: "silent",
			tpl:  `{% cycle x 'b' as x silent %}{% cycle x %}{% cycle x %}{{ x }}`,
			ctx:  Context{"x": "a"},
			want: "b",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tpl, err := FromString(tc.tpl)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			got, err := tpl.Execute(tc.ctx)
			if err != nil {
				t.Fatalf("execute: %v", err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestIncludeWithVariableNamedOnly verifies that {% include ... with only=... %}
// treats `only=` as a variable assignment rather than the `only` context-isolation
// modifier, while still honoring a trailing bare `only`.
func TestIncludeWithVariableNamedOnly(t *testing.T) {
	t.Parallel()
	memFS := fstest.MapFS{
		"part.html": {Data: []byte(`[only={{ only }}|a={{ a }}|outer={{ outer }}]`)},
	}
	set := NewSet("include-only-var", NewFSLoader(memFS))

	cases := []struct {
		name string
		tpl  string
		want string
	}{
		{
			name: "only as sole with pair",
			tpl:  `{% include "part.html" with only=true %}`,
			want: `[only=True|a=|outer=yes]`,
		},
		{
			name: "only after another with pair",
			tpl:  `{% include "part.html" with a=1 only="v" %}`,
			want: `[only=v|a=1|outer=yes]`,
		},
		{
			name: "only variable combined with only modifier",
			tpl:  `{% include "part.html" with only="v" a=2 only %}`,
			want: `[only=v|a=2|outer=]`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tpl, err := set.FromString(tc.tpl)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			got, err := tpl.Execute(Context{"outer": "yes"})
			if err != nil {
				t.Fatalf("execute: %v", err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}

	if _, err := set.FromString(`{% include "part.html" with only %}`); err == nil {
		t.Error("expected parse error for 'with only' without key=value pairs")
	}
}

// TestSSIParsedNoSpuriousMacroClash verifies that {% ssi "..." parsed %} does
// not fail with a macro clash when the caller has already imported or defined a
// macro with the same name as an exported macro in the included template.
func TestSSIParsedNoSpuriousMacroClash(t *testing.T) {
	t.Parallel()
	memFS := fstest.MapFS{
		"lib.html":  {Data: []byte(`{% macro m() export %}M{% endmacro %}lib:{{ m() }}`)},
		"main.html": {Data: []byte(`{% import "lib.html" m %}{{ m() }}|{% ssi "lib.html" parsed %}`)},
	}
	tpl, err := NewSet("ssi-macro-clash", NewFSLoader(memFS)).FromFile("main.html")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got, err := tpl.Execute(nil)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if got != "M|lib:M" {
		t.Errorf("got %q, want %q", got, "M|lib:M")
	}
}

// TestImportedMacroDefinitionsAvailableInInclude ensures top-level macros and
// imports in an imported macro library stay in scope for templates rendered via
// {% include %} or {% ssi ... parsed %} inside an exported macro.
func TestImportedMacroDefinitionsAvailableInInclude(t *testing.T) {
	t.Parallel()
	memFS := fstest.MapFS{
		"other.html": {Data: []byte(`{% macro ext(v) export %}E:{{ v }}{% endmacro %}`)},
		"sub.html":   {Data: []byte(`{{ helper(x) }}/{{ ext(x) }}`)},
		"lib.html": {Data: []byte(
			`{% import "other.html" ext %}` +
				`{% macro helper(v) %}H:{{ v }}{% endmacro %}` +
				`{% macro static_inc(x) export %}{% include "sub.html" %}{% endmacro %}` +
				`{% macro dyn_inc(x, tpl) export %}{% include tpl %}{% endmacro %}` +
				`{% macro ssi_inc(x) export %}{% ssi "sub.html" parsed %}{% endmacro %}`,
		)},
		"main.html": {Data: []byte(
			`{% import "lib.html" static_inc, dyn_inc, ssi_inc %}` +
				`[{{ static_inc("a") }}][{{ dyn_inc("b", "sub.html") }}][{{ ssi_inc("c") }}]`,
		)},
	}
	tpl, err := NewSet("macro-inc-defs", NewFSLoader(memFS)).FromFile("main.html")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got, err := tpl.Execute(nil)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	want := "[H:a/E:a][H:b/E:b][H:c/E:c]"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestSpacelessHTMLComments ensures quotes and '>' inside HTML comments do not
// throw off tag scanning in {% spaceless %}.
func TestSpacelessHTMLComments(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "apostrophe in comment",
			body: `<!-- don't --> <p>a</p> <p>b</p>`,
			want: `<!-- don't --><p>a</p><p>b</p>`,
		},
		{
			name: "double quote and angle bracket in comment",
			body: `<!-- a "quote" > b --> <span>x</span> <span>y</span>`,
			want: `<!-- a "quote" > b --><span>x</span><span>y</span>`,
		},
		{
			name: "abrupt closing comments",
			body: `<!--> <p>a</p> <!---> <p>b</p>`,
			want: `<!--><p>a</p><!---><p>b</p>`,
		},
		{
			name: "unclosed comment",
			body: `<p>a</p> <!-- unclosed ' <p>b</p>`,
			want: `<p>a</p><!-- unclosed ' <p>b</p>`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tpl, err := FromString(`{% spaceless %}` + tc.body + `{% endspaceless %}`)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			got, err := tpl.Execute(nil)
			if err != nil {
				t.Fatalf("execute: %v", err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestImportTagRejectsTrailingComma ensures {% import "lib" m, %} fails at
// parse time instead of silently accepting a dangling comma.
func TestImportTagRejectsTrailingComma(t *testing.T) {
	t.Parallel()
	memFS := fstest.MapFS{
		"lib.html": {Data: []byte(`{% macro m() export %}M{% endmacro %}{% macro n() export %}N{% endmacro %}`)},
	}
	set := NewSet("import-trailing-comma", NewFSLoader(memFS))

	for _, bad := range []string{
		`{% import "lib.html" m, %}`,
		`{% import "lib.html" m as x, %}`,
		`{% import "lib.html" m, n, %}`,
	} {
		if _, err := set.FromString(bad); err == nil {
			t.Errorf("FromString(%q): expected parse error for trailing comma, got nil", bad)
		}
	}
}

func TestIncludeAndSSIDoNotLeakBlockSuper(t *testing.T) {
	t.Parallel()
	memFS := fstest.MapFS{
		"base.html":         {Data: []byte(`{% block outer %}BASE[{% block inner %}BASE_INNER{% endblock %}]{% endblock %}`)},
		"child_inc.html":    {Data: []byte(`{% extends "base.html" %}{% block outer %}{% include "inc.html" %}{% endblock %}{% block inner %}CHILD_INNER{% endblock %}`)},
		"child_ssi.html":    {Data: []byte(`{% extends "base.html" %}{% block outer %}{% ssi "inc.html" parsed %}{% endblock %}{% block inner %}CHILD_INNER{% endblock %}`)},
		"child_with.html":   {Data: []byte(`{% extends "base.html" %}{% block outer %}{% include "inc_explicit.html" with b=block only %}{% endblock %}{% block inner %}CHILD_INNER{% endblock %}`)},
		"inc.html":          {Data: []byte(`{% if false %}{% block inner %}HIJACKED{% endblock %}{% endif %}{{ block.Super }}`)},
		"inc_explicit.html": {Data: []byte(`{% if false %}{% block inner %}HIJACKED_ONLY{% endblock %}{% endif %}{{ b.Super }}`)},
	}

	set := NewSet("block-super-iso", NewFSLoader(memFS))
	if err := set.BanMethodCalls(); err != nil {
		t.Fatalf("BanMethodCalls: %v", err)
	}

	cases := []struct {
		file string
		want string
	}{
		{"child_inc.html", ""},
		{"child_ssi.html", ""},
		{"child_with.html", "BASE[CHILD_INNER]"},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			t.Parallel()
			tpl, err := set.FromFile(tc.file)
			if err != nil {
				t.Fatalf("FromFile(%s): %v", tc.file, err)
			}
			got, err := tpl.Execute(nil)
			if err != nil {
				t.Fatalf("Execute(%s): %v", tc.file, err)
			}
			if got != tc.want {
				t.Errorf("Execute(%s) = %q, want %q", tc.file, got, tc.want)
			}
		})
	}
}

type stashPrivateNode struct {
	name string
	save func(any)
}

func (n *stashPrivateNode) Execute(ctx *ExecutionContext, _ TemplateWriter) error {
	if n.save != nil {
		n.save(ctx.Private[n.name])
	} else {
		ctx.Shared["stashed_"+n.name] = ctx.Private[n.name]
	}
	return nil
}

type restorePrivateNode struct {
	name string
	load func() any
}

func (n *restorePrivateNode) Execute(ctx *ExecutionContext, _ TemplateWriter) error {
	if n.load != nil {
		ctx.Private[n.name] = n.load()
	} else {
		ctx.Private[n.name] = ctx.Shared["stashed_"+n.name]
	}
	return nil
}

func TestMacroRetainedPastScopeExitDoesNotPanicOrAliasPool(t *testing.T) {
	t.Run("retained macro called after with exits does not panic", func(t *testing.T) {
		set := NewSet("macro-retain-same", DefaultLoader)
		if err := set.RegisterTag("stash_private", func(_ *Parser, _ *Token, args *Parser) (INodeTag, error) {
			tok := args.MatchType(TokenString)
			return &stashPrivateNode{name: tok.Val}, nil
		}); err != nil {
			t.Fatalf("RegisterTag stash_private: %v", err)
		}
		if err := set.RegisterTag("restore_private", func(_ *Parser, _ *Token, args *Parser) (INodeTag, error) {
			tok := args.MatchType(TokenString)
			return &restorePrivateNode{name: tok.Val}, nil
		}); err != nil {
			t.Fatalf("RegisterTag restore_private: %v", err)
		}

		tpl, err := set.FromString(`{% with secret="scoped" %}{% macro leak() %}{{ secret }}{% endmacro %}{% stash_private "leak" %}{% endwith %}{% restore_private "leak" %}{{ leak() }}`)
		if err != nil {
			t.Fatalf("FromString: %v", err)
		}
		got, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if got != "scoped" {
			t.Errorf("got %q, want %q", got, "scoped")
		}
	})

	t.Run("retained macro called in another render does not alias pooled context", func(t *testing.T) {
		var saved any
		set := NewSet("macro-retain-cross", DefaultLoader)
		if err := set.RegisterTag("stash_ext", func(_ *Parser, _ *Token, args *Parser) (INodeTag, error) {
			tok := args.MatchType(TokenString)
			return &stashPrivateNode{name: tok.Val, save: func(v any) { saved = v }}, nil
		}); err != nil {
			t.Fatalf("RegisterTag stash_ext: %v", err)
		}
		if err := set.RegisterTag("restore_ext", func(_ *Parser, _ *Token, args *Parser) (INodeTag, error) {
			tok := args.MatchType(TokenString)
			return &restorePrivateNode{name: tok.Val, load: func() any { return saved }}, nil
		}); err != nil {
			t.Fatalf("RegisterTag restore_ext: %v", err)
		}

		tplA, err := set.FromString(`{% with secret="SECRET_A" %}{% macro m() %}{{ secret }}{% endmacro %}{% stash_ext "m" %}{% endwith %}`)
		if err != nil {
			t.Fatalf("FromString A: %v", err)
		}
		if _, err := tplA.Execute(nil); err != nil {
			t.Fatalf("Execute A: %v", err)
		}

		tplB, err := set.FromString(`{% with secret="SECRET_B" %}{% restore_ext "m" %}{{ m() }}{% endwith %}`)
		if err != nil {
			t.Fatalf("FromString B: %v", err)
		}
		got, err := tplB.Execute(nil)
		if err != nil {
			t.Fatalf("Execute B: %v", err)
		}
		if got != "SECRET_A" {
			t.Errorf("got %q, want %q (pooled ExecutionContext aliasing)", got, "SECRET_A")
		}
	})
}

// TestNestedIfchangedMemory verifies that nested ifchanged tags don't keep a
// copy of the content per level.
func TestNestedIfchangedMemory(t *testing.T) {
	const depth, size = 200, 100_000
	tpl, err := FromString(strings.Repeat("{% ifchanged %}", depth) + "{{ s }}{{ held() }}" + strings.Repeat("{% endifchanged %}", depth) + "{{ held() }}")
	if err != nil {
		t.Fatal(err)
	}
	var heap []uint64
	held := func() string {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		heap = append(heap, m.HeapAlloc)
		return ""
	}
	if _, err := tpl.Execute(Context{"s": strings.Repeat("x", size), "held": held}); err != nil {
		t.Fatal(err)
	}
	if limit := heap[0] + depth*size/4; heap[1] > limit {
		t.Errorf("%d nested tags grow the heap from %d to %d bytes for %d bytes of content", depth, heap[0], heap[1], size)
	}
}

// TestCycleVariableIsValue verifies that the variable of a named cycle can be
// used like the value it currently has.
func TestCycleVariableIsValue(t *testing.T) {
	type user struct{ Name string }
	ctx := Context{
		"users": []*user{{"ann"}, {"bob"}},
		"quote": func(s string) string { return "'" + s + "'" },
		"names": map[string]string{"a": "x"},
	}
	for src, want := range map[string]string{
		`{% for i in "abc" %}{% cycle 'odd' 'even' as c silent %}{% if c == 'odd' %}O{% else %}E{% endif %}{% endfor %}`:                   "OEO",
		`{% for i in "abc" %}{% cycle 1 2 as c silent %}{{ c + 1 }}{{ c|add:1 }}{{ c in [1] }},{% endfor %}`:                               "22True,33False,22True,",
		`{% for i in "ab" %}{% cycle users.0 users.1 as c silent %}{{ c.Name }}{{ quote(c.Name)|safe }}{% endfor %}`:                       "ann'ann'bob'bob'",
		`{% cycle "a" as c silent %}{{ quote(c)|safe }}{{ names[c] }}{{ c[0] }}{{ c|length }}{% for x in c %}{{ x }}{% endfor %}`:          "'a'xa1a",
		`{% cycle "a" as c silent %}{{ [c]|json_script }}`:                                                                                 `<script type="application/json">["a"]</script>`,
		`{% cycle "" undef "x" as c silent %}{% if c %}T{% endif %}{% cycle c %}{% if c %}T{% endif %}{% cycle c %}{% if c %}T{% endif %}`: "T",
		`{% cycle 1 2 2 as c silent %}{% for i in "abcde" %}{% cycle c %}{% ifchanged c %}{{ c }}{% endifchanged %}{% endfor %}`:           "212",
		// Advancing still works through other names of the cycle.
		`{% cycle 1 2 as c silent %}{% with d=c %}{% cycle d %}{{ d }}{{ c }}{% endwith %}`: "22",
		`{% cycle "<b>" "<i>"|safe as c silent %}{{ c }}{% cycle c %}{{ c }}`:               "&lt;b&gt;<i>",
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

// TestExportedMacroAcrossIncludes verifies that an exported macro doesn't clash
// with the same macro of a template that includes it indirectly.
func TestExportedMacroAcrossIncludes(t *testing.T) {
	set := NewSet("macros", NewFSLoader(fstest.MapFS{
		"main.html":  {Data: []byte(`{% macro m() export %}main{% endmacro %}{{ m() }},{% include "b.html" %},{{ m() }}`)},
		"b.html":     {Data: []byte(`{{ m() }},{% include "c.html" %},{{ m() }}`)},
		"c.html":     {Data: []byte(`{% macro m() export %}c{% endmacro %}{{ m() }}`)},
		"clash.html": {Data: []byte(`{% include "c.html" with m=1 %}`)},
	}))
	tpl, err := set.FromFile("main.html")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := tpl.Execute(nil); err != nil || got != "main,main,c,main,main" {
		t.Errorf("Execute() = %q, %v", got, err)
	}
	if tpl, err = set.FromFile("clash.html"); err != nil {
		t.Fatal(err)
	}
	if _, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "clashes with macro") {
		t.Errorf("a variable named like a macro must still clash, got %v", err)
	}
}

// TestBlockInImportedMacro verifies that a block in an imported macro is the
// one of the template that defines the macro.
func TestBlockInImportedMacro(t *testing.T) {
	set := NewSet("macros", NewFSLoader(fstest.MapFS{
		"lib.html":    {Data: []byte(`{% macro m() export %}[{% block x %}lib{% endblock %}]{% endmacro %}{% macro n() export %}{{ m() }}{% endmacro %}`)},
		"outer.html":  {Data: []byte(`{% import "lib.html" n %}{% macro o() export %}{{ n() }}{% endmacro %}`)},
		"none.html":   {Data: []byte(`{% import "lib.html" m, n %}{{ m() }}{{ n() }}`)},
		"same.html":   {Data: []byte(`{% import "lib.html" m %}{% block x %}own{% endblock %}{{ m() }}`)},
		"nested.html": {Data: []byte(`{% import "outer.html" o %}{% block x %}own{% endblock %}{{ o() }}`)},
		"base.html":   {Data: []byte(`{% macro l() %}({% block x %}base{% endblock %}){% endmacro %}{{ l() }}`)},
		"child.html":  {Data: []byte(`{% extends "base.html" %}{% block x %}child+{{ block.Super }}{% endblock %}`)},
	}))
	for name, want := range map[string]string{
		"none.html": "[lib][lib]", "same.html": "own[lib]", "nested.html": "own[lib]", "child.html": "(child+base)",
	} {
		tpl, err := set.FromFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := tpl.Execute(nil); err != nil || got != want {
			t.Errorf("%s = %q (%v), want %q", name, got, err, want)
		}
	}
}

// sharedCounterNode is a tag that counts its executions in ctx.Shared.
type sharedCounterNode struct{}

// Execute increments the counter and writes it.
func (sharedCounterNode) Execute(ctx *ExecutionContext, w TemplateWriter) error {
	n, _ := ctx.Shared["n"].(int)
	ctx.Shared["n"] = n + 1
	_, err := w.WriteString(strconv.Itoa(n + 1))
	return err
}

// TestSharedContextAcrossIncludes verifies that ctx.Shared is shared by all
// templates of a render, but not by several renders.
func TestSharedContextAcrossIncludes(t *testing.T) {
	set := NewSet("shared", NewFSLoader(fstest.MapFS{
		"main.html":  {Data: []byte(`{% cnt %}{% include "two.html" %}{% cnt %}{% include name only %}{% ssi "two.html" parsed %}{% cnt %}`)},
		"two.html":   {Data: []byte(`[{% cnt %}{% cnt %}]`)},
		"block.html": {Data: []byte(`{% block a %}{% cnt %}{% include "two.html" %}{% endblock %}{% block b %}{% cnt %}{% endblock %}`)},
	}))
	if err := set.RegisterTag("cnt", func(*Parser, *Token, *Parser) (INodeTag, error) { return sharedCounterNode{}, nil }); err != nil {
		t.Fatal(err)
	}
	tpl, err := set.FromFile("main.html")
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if got, err := tpl.Execute(Context{"name": "two.html"}); err != nil || got != "1[23]4[56][78]9" {
			t.Errorf("Execute() = %q, %v", got, err)
		}
	}
	if tpl, err = set.FromFile("block.html"); err != nil {
		t.Fatal(err)
	}
	if got, err := tpl.ExecuteBlocks(nil, []string{"a", "b"}); err != nil || got["a"] != "1[23]" || got["b"] != "4" {
		t.Errorf("ExecuteBlocks() = %q, %v", got, err)
	}
}
