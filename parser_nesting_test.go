package pongo2

import (
	"strings"
	"testing"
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
}
