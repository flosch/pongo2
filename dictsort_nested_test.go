package pongo2

import "testing"

// Django's dictsort resolves the argument as a template lookup, so a
// dotted key such as "author.age" sorts by the nested value and an
// integer argument sorts a list of lists by that index.
func TestDictsortNestedKey(t *testing.T) {
	books := []map[string]any{
		{"title": "1984", "author": map[string]any{"name": "George", "age": 45}},
		{"title": "Timequake", "author": map[string]any{"name": "Kurt", "age": 75}},
		{"title": "Alice", "author": map[string]any{"name": "Lewis", "age": 33}},
	}

	tests := []struct {
		name string
		tpl  string
		ctx  Context
		want string
	}{
		{
			name: "nested map key",
			tpl:  `{% for book in books|dictsort:"author.age" %}{{ book.title }};{% endfor %}`,
			ctx:  Context{"books": books},
			want: "Alice;1984;Timequake;",
		},
		{
			name: "nested map key reversed",
			tpl:  `{% for book in books|dictsortreversed:"author.age" %}{{ book.title }};{% endfor %}`,
			ctx:  Context{"books": books},
			want: "Timequake;1984;Alice;",
		},
		{
			name: "list index",
			tpl:  `{% for row in rows|dictsort:0 %}{{ row.1 }};{% endfor %}`,
			ctx: Context{"rows": []any{
				[]any{3, "c"},
				[]any{1, "a"},
				[]any{2, "b"},
			}},
			want: "a;b;c;",
		},
		{
			name: "nested struct field",
			tpl:  `{% for book in books|dictsort:"Author.Age" %}{{ book.Title }};{% endfor %}`,
			ctx: Context{"books": []struct {
				Title  string
				Author struct{ Age int }
			}{
				{Title: "1984", Author: struct{ Age int }{Age: 45}},
				{Title: "Alice", Author: struct{ Age int }{Age: 33}},
			}},
			want: "Alice;1984;",
		},
		{
			name: "missing nested key sorts last",
			tpl:  `{% for book in books|dictsort:"author.age" %}{{ book.title }};{% endfor %}`,
			ctx: Context{"books": []map[string]any{
				{"title": "1984", "author": map[string]any{"age": 45}},
				{"title": "Anonymous"},
				{"title": "Alice", "author": map[string]any{"age": 33}},
			}},
			want: "Alice;1984;Anonymous;",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, err := FromString(tt.tpl)
			if err != nil {
				t.Fatalf("FromString: %v", err)
			}
			out, err := tpl.Execute(tt.ctx)
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if out != tt.want {
				t.Errorf("got %q, want %q", out, tt.want)
			}
		})
	}
}
