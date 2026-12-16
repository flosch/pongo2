package pongo2

import (
	"fmt"
	"io"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

// TestParserRejectsDeepNesting ensures deeply nested or chained templates
// fail to parse instead of recursing until the stack overflows, which crashes
// the whole process, while moderate nesting still parses.
func TestParserRejectsDeepNesting(t *testing.T) {
	const n = 5000
	deep := map[string]string{
		"parentheses":   "{{ " + strings.Repeat("(", n) + "1" + strings.Repeat(")", n) + " }}",
		"subscripts":    "{{ " + strings.Repeat("a[", n) + "0" + strings.Repeat("]", n) + " }}",
		"arrays":        "{{ " + strings.Repeat("[", n) + "1" + strings.Repeat("]", n) + " }}",
		"tags":          strings.Repeat("{% if 1 %}", n) + strings.Repeat("{% endif %}", n),
		"additions":     "{{ " + strings.Repeat("1+", n) + "1 }}",
		"products":      "{{ " + strings.Repeat("1*", n) + "1 }}",
		"powers":        "{{ " + strings.Repeat("1^", n) + "1 }}",
		"comparisons":   "{{ " + strings.Repeat("1==", n) + "1 }}",
		"negations":     "{{ " + strings.Repeat("not ", n) + "1 }}",
		"conjunctions":  "{{ " + strings.Repeat("1 and ", n) + "1 }}",
		"disjunctions":  "{{ " + strings.Repeat("1 or ", n) + "1 }}",
		"tag arguments": "{% if " + strings.Repeat("(", n) + "1" + strings.Repeat(")", n) + " %}{% endif %}",
	}
	set := NewSet("deep-nesting", &DummyLoader{})
	for name, src := range deep {
		t.Run(name, func(t *testing.T) {
			_, err := set.FromString(src)
			if err == nil || !strings.Contains(err.Error(), "nest") {
				t.Errorf("FromString error = %v, want a nesting error", err)
			}
		})
	}

	t.Run("moderate nesting parses", func(t *testing.T) {
		src := strings.Repeat("{% if 1 %}", 50) + "{{ " + strings.Repeat("(", 100) + "1" + strings.Repeat("+1)", 100) + " }}" + strings.Repeat("{% endif %}", 50)
		out, err := set.RenderTemplateString(src, nil)
		if err != nil || out != "101" {
			t.Errorf("got %q, %v; want %q", out, err, "101")
		}
	})

	t.Run("combined tag and argument nesting respects maxParseDepth", func(t *testing.T) {
		src := strings.Repeat("{% if 1 %}", 600) +
			"{% if " + strings.Repeat("(", 600) + "1" + strings.Repeat(")", 600) + " %}{% endif %}" +
			strings.Repeat("{% endif %}", 600)
		if _, err := set.FromString(src); err == nil || !strings.Contains(err.Error(), "nest") {
			t.Errorf("FromString error = %v, want a nesting error", err)
		}
	})
}

func TestTemplateLoadDepthAndDiamondDAG(t *testing.T) {
	t.Run("diamond include DAG parses linearly", func(t *testing.T) {
		const depth = 30
		fsys := fstest.MapFS{}
		for i := range depth {
			next := fmt.Sprintf("t%d.html", i+1)
			fsys[fmt.Sprintf("t%d.html", i)] = &fstest.MapFile{
				Data: []byte(fmt.Sprintf(`{%% include "%s" %%}{%% include "%s" %%}`, next, next)),
			}
		}
		fsys[fmt.Sprintf("t%d.html", depth)] = &fstest.MapFile{Data: []byte("x")}
		set := NewSet("diamond", NewFSLoader(fsys))
		if _, err := set.FromFile("t0.html"); err != nil {
			t.Fatalf("diamond DAG failed to parse: %v", err)
		}
	})

	t.Run("deep acyclic include chain hits maxLoadDepth", func(t *testing.T) {
		fsys := fstest.MapFS{}
		for i := range maxLoadDepth + 5 {
			fsys[fmt.Sprintf("f%d.html", i)] = &fstest.MapFile{
				Data: []byte(fmt.Sprintf(`{%% include "f%d.html" %%}`, i+1)),
			}
		}
		fsys[fmt.Sprintf("f%d.html", maxLoadDepth+5)] = &fstest.MapFile{Data: []byte("end")}
		set := NewSet("deep-load", NewFSLoader(fsys))
		if _, err := set.FromFile("f0.html"); err == nil || !strings.Contains(err.Error(), "load depth") {
			t.Errorf("got %v, want load depth error", err)
		}
	})

	t.Run("if_exists does not swallow permission errors", func(t *testing.T) {
		loader := &errLoader{err: &fs.PathError{Op: "open", Path: "secret.html", Err: fs.ErrPermission}}
		set := NewSet("perm-err", loader)
		if _, err := set.FromString(`{% include "secret.html" if_exists %}`); err == nil {
			t.Error("expected permission error, got nil")
		}
	})
}

type errLoader struct{ err error }

func (l *errLoader) Abs(_, name string) string       { return name }
func (l *errLoader) Get(_ string) (io.Reader, error) { return nil, l.err }

func TestUnifiedParseAndRenderStackDepth(t *testing.T) {
	t.Run("parse-time nested include chain respects maxParseDepth", func(t *testing.T) {
		fsys := fstest.MapFS{}
		for i := range 5 {
			inner := "ok"
			if i < 4 {
				inner = fmt.Sprintf(`{%% include "f%d.html" %%}`, i+1)
			}
			src := strings.Repeat("{% if 1 %}", 250) + inner + strings.Repeat("{% endif %}", 250)
			fsys[fmt.Sprintf("f%d.html", i)] = &fstest.MapFile{Data: []byte(src)}
		}
		set := NewSet("nested-parse-include", NewFSLoader(fsys))
		if _, err := set.FromFile("f0.html"); err == nil || !strings.Contains(err.Error(), "nest") {
			t.Errorf("got err=%v, want nesting error across included files", err)
		}
	})

	t.Run("render-time nested blocks inside recursive macro respect maxRenderDepth", func(t *testing.T) {
		src := `{% macro m(n) %}{% if n > 0 %}` +
			strings.Repeat("{% if 1 %}", 200) +
			`{{ m(n - 1) }}` +
			strings.Repeat("{% endif %}", 200) +
			`{% else %}done{% endif %}{% endmacro %}{{ m(6) }}`
		set := NewSet("nested-render-blocks", &DummyLoader{})
		tpl, err := set.FromString(src)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if out, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "recursion depth") {
			t.Errorf("got out=%q err=%v, want recursion depth error", out, err)
		}
	})

	t.Run("render-time nested expressions inside recursive macro respect maxRenderDepth", func(t *testing.T) {
		src := `{% macro m(n) %}{% if n > 0 %}{% set _ = ` +
			strings.Repeat("not ", 200) +
			`m(n - 1) %}{% else %}done{% endif %}{% endmacro %}{{ m(6) }}`
		set := NewSet("nested-render-exprs", &DummyLoader{})
		if err := set.SetLimits(Limits{MaxSteps: 50, MaxOutputBytes: 10, MaxValueBytes: 10}); err != nil {
			t.Fatalf("SetLimits: %v", err)
		}
		tpl, err := set.FromString(src)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if out, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "recursion depth") {
			t.Errorf("got out=%q err=%v, want recursion depth error", out, err)
		}
	})
}
