package fix

import "testing"

// TestVerifyV8_ValidTemplates checks supported templates and syntax handled only by the migration parser.
func TestVerifyV8_ValidTemplates(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		src  string
	}{
		{
			name: "modern v8 expressions and blocks",
			src: `{% with total=(a + b)|integer %}
{% if 0 <= total < 10 and x not in items %}
  {{ (a + b)|upper|safe }}
{% endif %}
{% endwith %}`,
		},
		{
			name: "custom filters in variables and filter tags",
			src:  `{% filter custom_block_filter %}{{ val|my_custom_filter:"arg"|upper }}{% endfilter %}`,
		},
		{
			name: "extends, include, and ssi served by stub loader",
			src: `{% extends "layouts/base.html" %}
{% block content %}
  {% include "partials/header.html" with title="Hi" only %}
  {% ssi "static/footer.txt" %}
  {% ssi "partials/extra.html" parsed %}
{% endblock %}`,
		},
		{
			name: "multi-import of same file with aliases and normalized paths",
			src: `{% import "lib/macros.html" button as btn, badge %}
{% import "./lib/macros.html" modal, button %}
{{ btn("ok") }}{{ badge() }}{{ modal(1, title="hi") }}`,
		},
		{
			name: "unknown custom tags skip layer 2 gracefully",
			src:  `{% csrf_token %}{% custom_block %}{{ (a + b)|upper }}{% endcustom_block %}`,
		},
		{
			name: "plus markers skip layer 2 gracefully",
			src:  `{%+ if ok +%}hi{%+ endif +%}`,
		},
		{
			name: "include with only=true passes both parsers",
			src:  `{% include "f.html" with only=true %}`,
		},
		{
			name: "positive signed filter argument passes both parsers",
			src:  `{{ 5|add:+3 }}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := VerifyV8("test.html", []byte(tt.src)); err != nil {
				t.Errorf("VerifyV8 returned unexpected error: %v", err)
			}
		})
	}
}

// TestVerifyV8_RejectsInvalidTemplates checks that either parser can reject invalid syntax.
func TestVerifyV8_RejectsInvalidTemplates(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		src  string
	}{
		{
			name: "layer 1 rejects empty filter tag",
			src:  `{% filter %}hi{% endfilter %}`,
		},
		{
			name: "layer 1 rejects elif after else",
			src:  `{% if a %}1{% else %}2{% elif b %}3{% endif %}`,
		},
		{
			name: "layer 1 rejects trailing comma in import",
			src:  `{% import "lib.html" foo, %}`,
		},
		{
			name: "layer 1 rejects parenthesized filter argument",
			src:  `{{ items|join:("<br>"|safe) }}`,
		},
		{
			name: "layer 1 still rejects broken v8 syntax alongside unknown custom tag",
			src:  `{% csrf_token %}{% filter %}broken{% endfilter %}`,
		},
		{
			name: "layer 2 rejects nested extends tag disallowed by pongo2/v8",
			src:  `{% block content %}{% extends "base.html" %}{% endblock %}`,
		},
		{
			name: "signed filter arguments still allow layer 2 to reject nested extends",
			src:  `{{ 5|add:+3 }}{% block content %}{% extends "base.html" %}{% endblock %}`,
		},
		{
			name: "include binding named only still allows layer 2 to reject nested extends",
			src:  `{% include "part.html" with only=true %}{% block content %}{% extends "base.html" %}{% endblock %}`,
		},
		{
			name: "layer 1 rejects named verbatim unsupported in pongo2/v8",
			src:  `{% verbatim foo %}raw{% endverbatim foo %}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := VerifyV8("broken.html", []byte(tt.src)); err == nil {
				t.Errorf("VerifyV8(%q) succeeded, want error", tt.src)
			}
		})
	}
}
