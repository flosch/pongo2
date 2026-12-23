package fix

import (
	"errors"
	"io"
	"path"
	"strings"
	"testing"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"

	"github.com/flosch/pongo2/v8"
)

func runEscapeFix(t *testing.T, src string, opts Options, mode Mode, prompt PromptFunc) Result {
	t.Helper()
	reg := NewRegistry(escapeRules()...)
	eng, err := NewEngine(reg, opts, mode, prompt)
	if err != nil {
		t.Fatalf("NewEngine error: %v", err)
	}
	res, err := eng.Process("test.html", []byte(src))
	if err != nil {
		t.Fatalf("Process(%q) error: %v", src, err)
	}
	return res
}

func selectChoiceKeyPrompt(key ChoiceKey) PromptFunc {
	return func(_ string, _ *syntax.Document, finding Finding) (Decision, error) {
		for _, ch := range finding.Choices {
			if ch.Key == key {
				return Decision{Kind: DecisionApply, Choice: ch}, nil
			}
		}
		return Decision{Kind: DecisionSkip}, nil
	}
}

// TestEscapeRules_RewritesAndIdempotency verifies compat, v8, and escape-all
// rewrites for all 10 escape rules, Layer-1/Layer-2 syntax verification, and
// second-pass idempotency across the complete escape rule pack.
func TestEscapeRules_RewritesAndIdempotency(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		input        string
		wantCompat   string
		wantV8       string
		wantEscAll   string // optional; tested via PromptFunc choosing ChoiceEscapeAll
		wantRuleID   string
		autoescapeOn bool
	}{
		// Rule 1: safe-not-last (FILT-01)
		{
			name:         "safe-not-last upper",
			input:        `{{ x|safe|upper }}`,
			wantCompat:   `{{ x|upper|safe }}`,
			wantV8:       `{{ x|upper }}`,
			wantRuleID:   "safe-not-last",
			autoescapeOn: true,
		},
		{
			name:         "safe-not-last add",
			input:        `{{ x|safe|add:"!" }}`,
			wantCompat:   `{{ x|add:"!"|safe }}`,
			wantV8:       `{{ x|add:"!" }}`,
			wantRuleID:   "safe-not-last",
			autoescapeOn: true,
		},
		{
			name:         "safe-not-last stringformat",
			input:        `{{ x|safe|stringformat:"[%s]" }}`,
			wantCompat:   `{{ x|stringformat:"[%s]"|safe }}`,
			wantV8:       `{{ x|stringformat:"[%s]" }}`,
			wantRuleID:   "safe-not-last",
			autoescapeOn: true,
		},
		{
			name:         "safe-not-last cut with semicolon",
			input:        `{{ x|safe|cut:";" }}`,
			wantCompat:   `{{ x|cut:";"|safe }}`,
			wantV8:       `{{ x|cut:";" }}`,
			wantRuleID:   "safe-not-last",
			autoescapeOn: true,
		},
		{
			name:         "safe-not-last cut with dynamic arg",
			input:        `{{ x|safe|cut:sep }}`,
			wantCompat:   `{{ x|cut:sep|safe }}`,
			wantV8:       `{{ x|cut:sep }}`,
			wantRuleID:   "safe-not-last",
			autoescapeOn: true,
		},
		{
			name:         "safe-not-last custom filter",
			input:        `{{ x|safe|mycustom }}`,
			wantCompat:   `{{ x|mycustom|safe }}`,
			wantV8:       `{{ x|mycustom }}`,
			wantRuleID:   "safe-not-last",
			autoescapeOn: true,
		},
		{
			name:         "safe-not-last firstof tag",
			input:        `{% firstof a|safe|upper b %}`,
			wantCompat:   `{% firstof a|upper|safe b %}`,
			wantV8:       `{% firstof a|upper b %}`,
			wantRuleID:   "safe-not-last",
			autoescapeOn: true,
		},
		{
			name:         "safe-not-last keeps inner safe before html-aware linebreaks",
			input:        `{{ x|safe|linebreaks|upper }}`,
			wantCompat:   `{{ x|safe|linebreaks|upper|safe }}`,
			wantV8:       `{{ x|linebreaks|upper }}`,
			wantRuleID:   "safe-not-last",
			autoescapeOn: true,
		},
		{
			name:         "safe-not-last keeps inner safe before html-aware urlize",
			input:        `{{ x|safe|urlize|upper }}`,
			wantCompat:   `{{ x|safe|urlize|upper|safe }}`,
			wantV8:       `{{ x|urlize|upper }}`,
			wantRuleID:   "safe-not-last",
			autoescapeOn: true,
		},
		{
			name:         "safe-not-last default with html fallback",
			input:        `{{ x|safe|default:"<b>none</b>" }}`,
			wantCompat:   `{{ x|default:"<b>none</b>"|safe }}`,
			wantV8:       `{{ x|safe|default:"<b>none</b>" }}`,
			wantEscAll:   `{{ x|default:"<b>none</b>" }}`,
			wantRuleID:   "safe-not-last",
			autoescapeOn: true,
		},
		{
			name:         "safe-not-last default_if_none with dynamic fallback",
			input:        `{{ x|safe|default_if_none:fb }}`,
			wantCompat:   `{{ x|default_if_none:fb|safe }}`,
			wantV8:       `{{ x|safe|default_if_none:fb }}`,
			wantEscAll:   `{{ x|default_if_none:fb }}`,
			wantRuleID:   "safe-not-last",
			autoescapeOn: true,
		},
		{
			name:         "safe-not-last inside autoescape on when default autoescape false",
			input:        `{% autoescape on %}{{ x|safe|upper }}{% endautoescape %}`,
			wantCompat:   `{% autoescape on %}{{ x|upper|safe }}{% endautoescape %}`,
			wantV8:       `{% autoescape on %}{{ x|upper }}{% endautoescape %}`,
			wantRuleID:   "safe-not-last",
			autoescapeOn: false,
		},

		// Rule: safe-binding (|safe had no effect outside of the output in v6)
		{
			name:         "safe-binding set",
			input:        `{% set s = x|safe %}{{ s }}`,
			wantCompat:   `{% set s = x %}{{ s }}`,
			wantV8:       `{% set s = x|safe %}{{ s }}`,
			wantRuleID:   "safe-binding",
			autoescapeOn: true,
		},
		{
			name:         "safe-binding set and field access",
			input:        `{% set u = user|safe %}{{ u.Bio }}`,
			wantCompat:   `{% set u = user %}{{ u.Bio }}`,
			wantV8:       `{% set u = user|safe %}{{ u.Bio }}`,
			wantRuleID:   "safe-binding",
			autoescapeOn: true,
		},
		{
			name:         "safe-binding set with later condition",
			input:        `{% set u = user|safe %}{% if u.Bio %}ok{% endif %}`,
			wantCompat:   `{% set u = user %}{% if u.Bio %}ok{% endif %}`,
			wantV8:       `{% set u = user|safe %}{% if u.Bio %}ok{% endif %}`,
			wantRuleID:   "safe-binding",
			autoescapeOn: true,
		},
		{
			name:         "safe-binding both with syntaxes",
			input:        `{% with a=x|safe %}{{ a }}{% endwith %}{% with x|lower|safe as b %}{{ b }}{% endwith %}`,
			wantCompat:   `{% with a=x %}{{ a }}{% endwith %}{% with x|lower as b %}{{ b }}{% endwith %}`,
			wantV8:       `{% with a=x|safe %}{{ a }}{% endwith %}{% with x|lower|safe as b %}{{ b }}{% endwith %}`,
			wantRuleID:   "safe-binding",
			autoescapeOn: true,
		},
		{
			name:         "safe-binding include with",
			input:        `{% include "a.html" with a=x|safe %}`,
			wantCompat:   `{% include "a.html" with a=x %}`,
			wantV8:       `{% include "a.html" with a=x|safe %}`,
			wantRuleID:   "safe-binding",
			autoescapeOn: true,
		},
		{
			name:         "safe-binding macro argument and default",
			input:        `{% macro m(a, b=x|safe) %}{{ a }}{{ b }}{% endmacro %}{{ m(x|safe) }}`,
			wantCompat:   `{% macro m(a, b=x) %}{{ a }}{{ b }}{% endmacro %}{{ m(x) }}`,
			wantV8:       `{% macro m(a, b=x|safe) %}{{ a }}{{ b }}{% endmacro %}{{ m(x|safe) }}`,
			wantRuleID:   "safe-binding",
			autoescapeOn: true,
		},
		{
			name:         "safe-binding several safe filters",
			input:        `{% set s = (x|safe)|safe|lower|safe %}{{ s }}`,
			wantCompat:   `{% set s = (x)|lower %}{{ s }}`,
			wantV8:       `{% set s = (x|safe)|safe|lower|safe %}{{ s }}`,
			wantRuleID:   "safe-binding",
			autoescapeOn: true,
		},
		{
			name:         "join-autoescape in with and macro default",
			input:        `{% with o=l|join:"<br>"|safe %}{{ o }}{% endwith %}{% macro m(x=l|join:"<br>"|safe) %}{{ x }}{% endmacro %}`,
			wantCompat:   `{% with o=l|join:"<br>" %}{{ o }}{% endwith %}{% macro m(x=l|join:"<br>") %}{{ x }}{% endmacro %}`,
			wantV8:       `{% with o=l|join:"<br>" %}{{ o }}{% endwith %}{% macro m(x=l|join:"<br>") %}{{ x }}{% endmacro %}`,
			wantRuleID:   "join-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "linebreaks-autoescape in set",
			input:        `{% set o = x|linebreaks|safe %}{{ o }}`,
			wantCompat:   `{% set o = x|safe|linebreaks|stringformat:"%s" %}{{ o }}`,
			wantV8:       `{% set o = x|linebreaks %}{{ o }}`,
			wantRuleID:   "linebreaks-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "escape-double-escape before other filters",
			input:        `{{ x|escape|default:y }} {{ x|escape|add:y|lower }}`,
			wantCompat:   `{{ x|escape|default:y|escape }} {{ x|escape|stringformat:"%s"|add:y|lower }}`,
			wantV8:       `{{ x|escape|default:y }} {{ x|escape|add:y|lower }}`,
			wantRuleID:   "escape-double-escape",
			autoescapeOn: true,
		},
		{
			name:         "safe-not-last before join",
			input:        `{{ l|safe|join:"&" }}`,
			wantCompat:   `{% autoescape off %}{{ l|join:"&" }}{% endautoescape %}`,
			wantV8:       `{{ l|join:"&" }}`,
			wantRuleID:   "safe-not-last",
			autoescapeOn: true,
		},

		// Rule 2: safe-container-traversal (VAR-04)
		{
			name:         "safe-container-traversal non-string int literal",
			input:        `{{ 1|safe }}`,
			wantCompat:   `{{ 1 }}`,
			wantV8:       `{{ 1 }}`,
			wantRuleID:   "safe-container-traversal",
			autoescapeOn: true,
		},
		{
			name:         "safe-container-traversal non-string float and bool literals",
			input:        `{{ 3.5|safe }} {{ true|safe }}`,
			wantCompat:   `{{ 3.5 }} {{ true }}`,
			wantV8:       `{{ 3.5 }} {{ true }}`,
			wantRuleID:   "safe-container-traversal",
			autoescapeOn: true,
		},
		{
			name:         "safe-container-traversal list literal with string elements",
			input:        `{% for s in ["<b>a</b>", "<i>b</i>"]|safe %}{{ s }}{% endfor %}`,
			wantCompat:   `{% for s in ["<b>a</b>"|safe, "<i>b</i>"|safe] %}{{ s }}{% endfor %}`,
			wantV8:       `{% for s in ["<b>a</b>", "<i>b</i>"] %}{{ s }}{% endfor %}`,
			wantRuleID:   "safe-container-traversal",
			autoescapeOn: true,
		},

		// Rule 3: join-autoescape (FILT-02)
		{
			name:         "join-autoescape html separator in variable node",
			input:        `{{ items|join:"<br>"|safe }}`,
			wantCompat:   `{% autoescape off %}{{ items|join:"<br>" }}{% endautoescape %}`,
			wantV8:       `{% with _sep="<br>"|safe %}{{ items|join:_sep }}{% endwith %}`,
			wantEscAll:   `{{ items|join:"<br>" }}`,
			wantRuleID:   "join-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "join-autoescape preserves single quotes",
			input:        `{{ items|join:'<br>'|safe }}`,
			wantCompat:   `{% autoescape off %}{{ items|join:'<br>' }}{% endautoescape %}`,
			wantV8:       `{% with _sep='<br>'|safe %}{{ items|join:_sep }}{% endwith %}`,
			wantRuleID:   "join-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "join-autoescape dynamic separator avoids _sep collision",
			input:        `{{ items|join:_sep|safe }}`,
			wantCompat:   `{% autoescape off %}{{ items|join:_sep }}{% endautoescape %}`,
			wantV8:       `{% with _pongo2_sep=_sep|safe %}{{ items|join:_pongo2_sep }}{% endwith %}`,
			wantRuleID:   "join-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "join-autoescape avoids collision with bound _sep and _pongo2_sep",
			input:        `{% with _sep="x" _pongo2_sep="y" %}{{ items|join:"<br>"|safe }}{% endwith %}`,
			wantCompat:   `{% with _sep="x" _pongo2_sep="y" %}{% autoescape off %}{{ items|join:"<br>" }}{% endautoescape %}{% endwith %}`,
			wantV8:       `{% with _sep="x" _pongo2_sep="y" %}{% with _pongo2_sep2="<br>"|safe %}{{ items|join:_pongo2_sep2 }}{% endwith %}{% endwith %}`,
			wantRuleID:   "join-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "join-autoescape inside set tag",
			input:        `{% set out = items|join:"<br>"|safe %}{{ out }}`,
			wantCompat:   `{% set out = items|join:"<br>" %}{{ out }}`,
			wantV8:       `{% set _sep = "<br>"|safe %}{% set out = items|join:_sep %}{{ out }}`,
			wantEscAll:   `{% set out = items|join:"<br>" %}{{ out }}`,
			wantRuleID:   "join-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "join-autoescape inside set tag avoids target var collision",
			input:        `{% set _sep = items|join:"<br>"|safe %}{{ _sep }}`,
			wantCompat:   `{% set _sep = items|join:"<br>" %}{{ _sep }}`,
			wantV8:       `{% set _pongo2_sep = "<br>"|safe %}{% set _sep = items|join:_pongo2_sep %}{{ _sep }}`,
			wantRuleID:   "join-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "join-autoescape plain separator without html metachars",
			input:        `{{ items|join:", "|safe }}`,
			wantCompat:   `{{ items|safeseq|join:", " }}`,
			wantV8:       `{{ items|join:", " }}`,
			wantRuleID:   "join-autoescape",
			autoescapeOn: true,
		},

		// Rule 4: linebreaks-autoescape (FILT-04)
		{
			name:         "linebreaks-autoescape linebreaks with trailing safe",
			input:        `{{ text|linebreaks|safe }}`,
			wantCompat:   `{{ text|safe|linebreaks }}`,
			wantV8:       `{{ text|linebreaks }}`,
			wantRuleID:   "linebreaks-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "linebreaks-autoescape linebreaksbr with trailing safe",
			input:        `{{ text|linebreaksbr|safe }}`,
			wantCompat:   `{{ text|safe|linebreaksbr }}`,
			wantV8:       `{{ text|linebreaksbr }}`,
			wantRuleID:   "linebreaks-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "linebreaks-autoescape bare linebreaks",
			input:        `{{ text|linebreaks }}`,
			wantCompat:   `{{ text|safe|linebreaks|escape }}`,
			wantV8:       `{{ text|linebreaks }}`,
			wantRuleID:   "linebreaks-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "linebreaks-autoescape bare linebreaksbr",
			input:        `{{ text|linebreaksbr }}`,
			wantCompat:   `{{ text|safe|linebreaksbr|escape }}`,
			wantV8:       `{{ text|linebreaksbr }}`,
			wantRuleID:   "linebreaks-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "linebreaks-autoescape composes with safe-not-last across passes",
			input:        `{{ text|linebreaks|safe|upper }}`,
			wantCompat:   `{{ text|safe|linebreaks|upper|safe }}`,
			wantV8:       `{{ text|linebreaks|upper }}`,
			wantRuleID:   "linebreaks-autoescape",
			autoescapeOn: true,
		},

		// Rule 5: urlize-autoescape (FILT-05)
		{
			name:         "urlize-autoescape urlize with trailing safe",
			input:        `{{ text|urlize|safe }}`,
			wantCompat:   `{{ text|safe|urlize }}`,
			wantV8:       `{{ text|urlize }}`,
			wantRuleID:   "urlize-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "urlize-autoescape urlizetrunc with trailing safe",
			input:        `{{ text|urlizetrunc:20|safe }}`,
			wantCompat:   `{{ text|safe|urlizetrunc:20 }}`,
			wantV8:       `{{ text|urlizetrunc:20 }}`,
			wantRuleID:   "urlize-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "urlize-autoescape bare urlize",
			input:        `{{ text|urlize }}`,
			wantCompat:   `{{ text|safe|urlize|escape }}`,
			wantV8:       `{{ text|urlize }}`,
			wantRuleID:   "urlize-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "urlize-autoescape bare urlizetrunc",
			input:        `{{ text|urlizetrunc:15 }}`,
			wantCompat:   `{{ text|safe|urlizetrunc:15|escape }}`,
			wantV8:       `{{ text|urlizetrunc:15 }}`,
			wantRuleID:   "urlize-autoescape",
			autoescapeOn: true,
		},

		// Rule 6: truncate-html-autoescape (FILT-06)
		{
			name:         "truncate-html-autoescape truncatechars_html",
			input:        `{{ body|truncatechars_html:25 }}`,
			wantCompat:   `{{ body|safe|truncatechars_html:25 }}`,
			wantV8:       `{{ body|truncatechars_html:25 }}`,
			wantRuleID:   "truncate-html-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "truncate-html-autoescape truncatewords_html",
			input:        `{{ body|truncatewords_html:10 }}`,
			wantCompat:   `{{ body|safe|truncatewords_html:10 }}`,
			wantV8:       `{{ body|truncatewords_html:10 }}`,
			wantRuleID:   "truncate-html-autoescape",
			autoescapeOn: true,
		},

		// Rule 7: escape-double-escape (FILT-12)
		{
			name:         "escape-double-escape escape|safe",
			input:        `{{ x|escape|safe }}`,
			wantCompat:   `{{ x|escape|safe }}`,
			wantV8:       `{{ x|escape }}`,
			wantRuleID:   "escape-double-escape",
			autoescapeOn: true,
		},
		{
			name:         "escape-double-escape e|safe",
			input:        `{{ x|e|safe }}`,
			wantCompat:   `{{ x|e|safe }}`,
			wantV8:       `{{ x|e }}`,
			wantRuleID:   "escape-double-escape",
			autoescapeOn: true,
		},
		{
			name:         "escape-double-escape bare escape",
			input:        `{{ x|escape }}`,
			wantCompat:   `{{ x|escape|escape }}`,
			wantV8:       `{{ x|escape }}`,
			wantRuleID:   "escape-double-escape",
			autoescapeOn: true,
		},
		{
			name:         "escape-double-escape bare e",
			input:        `{{ x|e }}`,
			wantCompat:   `{{ x|e|escape }}`,
			wantV8:       `{{ x|e }}`,
			wantRuleID:   "escape-double-escape",
			autoescapeOn: true,
		},

		// Rule 8: cycle-autoescape (TAG-09)
		{
			name:         "cycle-autoescape html literals",
			input:        `{% cycle "<b>a</b>" "<i>b</i>" %}`,
			wantCompat:   `{% cycle "<b>a</b>"|safe "<i>b</i>"|safe %}`,
			wantV8:       `{% cycle "<b>a</b>" "<i>b</i>" %}`,
			wantRuleID:   "cycle-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "cycle-autoescape skips plain string and parenthesizes compound expr",
			input:        `{% cycle "plain" a + b var %}`,
			wantCompat:   `{% cycle "plain" (a + b)|safe var|safe %}`,
			wantV8:       `{% cycle "plain" a + b var %}`,
			wantRuleID:   "cycle-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "cycle-autoescape named cycle definition and reference",
			input:        `{% cycle "<b>a</b>" "<i>b</i>" as row silent %}{{ row }}{% cycle row %}`,
			wantCompat:   `{% cycle "<b>a</b>"|safe "<i>b</i>"|safe as row silent %}{{ row }}{% cycle row %}`,
			wantV8:       `{% cycle "<b>a</b>" "<i>b</i>" as row silent %}{{ row }}{% cycle row %}`,
			wantRuleID:   "cycle-autoescape",
			autoescapeOn: true,
		},

		// Rule 9: filter-tag-autoescape (TAG-10)
		{
			name:         "filter-tag-autoescape add",
			input:        `{% filter add:"!" %}<b>hi</b>{% endfilter %}`,
			wantCompat:   `{% filter add:"!"|safe %}<b>hi</b>{% endfilter %}`,
			wantV8:       `{% filter add:"!" %}<b>hi</b>{% endfilter %}`,
			wantRuleID:   "filter-tag-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "filter-tag-autoescape stringformat",
			input:        `{% filter stringformat:"[%s]" %}<b>hi</b>{% endfilter %}`,
			wantCompat:   `{% filter stringformat:"[%s]"|safe %}<b>hi</b>{% endfilter %}`,
			wantV8:       `{% filter stringformat:"[%s]" %}<b>hi</b>{% endfilter %}`,
			wantRuleID:   "filter-tag-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "filter-tag-autoescape cut with semicolon",
			input:        `{% filter cut:";" %}<b>a;b</b>{% endfilter %}`,
			wantCompat:   `{% filter cut:";"|safe %}<b>a;b</b>{% endfilter %}`,
			wantV8:       `{% filter cut:";" %}<b>a;b</b>{% endfilter %}`,
			wantRuleID:   "filter-tag-autoescape",
			autoescapeOn: true,
		},
		{
			name:         "filter-tag-autoescape custom filter",
			input:        `{% filter upper|mycustom %}<b>hi</b>{% endfilter %}`,
			wantCompat:   `{% filter upper|mycustom|safe %}<b>hi</b>{% endfilter %}`,
			wantV8:       `{% filter upper|mycustom %}<b>hi</b>{% endfilter %}`,
			wantRuleID:   "filter-tag-autoescape",
			autoescapeOn: true,
		},

		// Rule 10: autoescape-propagation (TAG-11)
		{
			name:         "autoescape-propagation include inside autoescape off",
			input:        `{% autoescape off %}{% include "partial.html" %}{% endautoescape %}`,
			wantCompat:   `{% autoescape off %}{% autoescape on %}{% include "partial.html" %}{% endautoescape %}{% endautoescape %}`,
			wantV8:       `{% autoescape off %}{% include "partial.html" %}{% endautoescape %}`,
			wantRuleID:   "autoescape-propagation",
			autoescapeOn: true,
		},
		{
			name:         "autoescape-propagation ssi parsed inside autoescape off",
			input:        `{% autoescape off %}{% ssi "partial.html" parsed %}{% endautoescape %}`,
			wantCompat:   `{% autoescape off %}{% autoescape on %}{% ssi "partial.html" parsed %}{% endautoescape %}{% endautoescape %}`,
			wantV8:       `{% autoescape off %}{% ssi "partial.html" parsed %}{% endautoescape %}`,
			wantRuleID:   "autoescape-propagation",
			autoescapeOn: true,
		},
		{
			name:         "autoescape-propagation block.Super inside autoescape off in loop",
			input:        `{% block content %}{% for i in l %}{% autoescape off %}{{ block.Super }}{% endautoescape %}{% endfor %}{% endblock %}`,
			wantCompat:   `{% block content %}{% for i in l %}{% autoescape off %}{% autoescape on %}{{ block.Super }}{% endautoescape %}{% endautoescape %}{% endfor %}{% endblock %}`,
			wantV8:       `{% block content %}{% for i in l %}{% autoescape off %}{{ block.Super }}{% endautoescape %}{% endfor %}{% endblock %}`,
			wantRuleID:   "autoescape-propagation",
			autoescapeOn: true,
		},
		{
			name:         "autoescape-propagation local macro inside autoescape off in with",
			input:        `{% macro m(v) %}{{ v }}{% endmacro %}{% with a=1 %}{% autoescape off %}{{ m(x) }}{% endautoescape %}{% endwith %}`,
			wantCompat:   `{% macro m(v) %}{{ v }}{% endmacro %}{% with a=1 %}{% autoescape off %}{% autoescape on %}{{ m(x) }}{% endautoescape %}{% endautoescape %}{% endwith %}`,
			wantV8:       `{% macro m(v) %}{{ v }}{% endmacro %}{% with a=1 %}{% autoescape off %}{{ m(x) }}{% endautoescape %}{% endwith %}`,
			wantRuleID:   "autoescape-propagation",
			autoescapeOn: true,
		},
		{
			name:         "autoescape-propagation imported aliased macro inside autoescape off in macro",
			input:        `{% import "lib.html" greet as hi %}{% macro n() %}{% autoescape off %}{{ hi(x) }}{% endautoescape %}{% endmacro %}`,
			wantCompat:   `{% import "lib.html" greet as hi %}{% macro n() %}{% autoescape off %}{% autoescape on %}{{ hi(x) }}{% endautoescape %}{% endautoescape %}{% endmacro %}`,
			wantV8:       `{% import "lib.html" greet as hi %}{% macro n() %}{% autoescape off %}{{ hi(x) }}{% endautoescape %}{% endmacro %}`,
			wantRuleID:   "autoescape-propagation",
			autoescapeOn: true,
		},
		{
			name:         "autoescape-propagation set capturing macro inside autoescape off in loop",
			input:        `{% macro m(v) %}{{ v }}{% endmacro %}{% for i in l %}{% autoescape off %}{% set out = m(x) %}{% endautoescape %}{{ out }}{% endfor %}`,
			wantCompat:   `{% macro m(v) %}{{ v }}{% endmacro %}{% for i in l %}{% autoescape off %}{% autoescape on %}{% set out = m(x) %}{% endautoescape %}{% endautoescape %}{{ out }}{% endfor %}`,
			wantV8:       `{% macro m(v) %}{{ v }}{% endmacro %}{% for i in l %}{% autoescape off %}{% set out = m(x) %}{% endautoescape %}{{ out }}{% endfor %}`,
			wantRuleID:   "autoescape-propagation",
			autoescapeOn: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := Options{Autoescape: tt.autoescapeOn, Verify: true}

			// Compat pass + idempotency.
			resCompat := runEscapeFix(t, tt.input, opts, ModeCompat, nil)
			if string(resCompat.Rewritten) != tt.wantCompat {
				t.Errorf("ModeCompat got:\n  %s\nwant:\n  %s", string(resCompat.Rewritten), tt.wantCompat)
			}
			if !hasAppliedRule(resCompat.Applied, tt.wantRuleID) {
				t.Errorf("ModeCompat Applied = %+v, want rule %q", resCompat.Applied, tt.wantRuleID)
			}
			pass2Compat := runEscapeFix(t, string(resCompat.Rewritten), opts, ModeCompat, nil)
			if pass2Compat.Changed {
				t.Errorf("ModeCompat not idempotent: pass 2 changed %q -> %q", string(resCompat.Rewritten), string(pass2Compat.Rewritten))
			}

			// V8 pass + idempotency.
			resV8 := runEscapeFix(t, tt.input, opts, ModeV8, nil)
			if string(resV8.Rewritten) != tt.wantV8 {
				t.Errorf("ModeV8 got:\n  %s\nwant:\n  %s", string(resV8.Rewritten), tt.wantV8)
			}
			pass2V8 := runEscapeFix(t, string(resV8.Rewritten), opts, ModeV8, nil)
			if pass2V8.Changed {
				t.Errorf("ModeV8 not idempotent: pass 2 changed %q -> %q", string(resV8.Rewritten), string(pass2V8.Rewritten))
			}

			// Optional ChoiceEscapeAll pass + idempotency.
			if tt.wantEscAll != "" {
				resAll := runEscapeFix(t, tt.input, opts, ModeAsk, selectChoiceKeyPrompt(ChoiceEscapeAll))
				if string(resAll.Rewritten) != tt.wantEscAll {
					t.Errorf("ChoiceEscapeAll got:\n  %s\nwant:\n  %s", string(resAll.Rewritten), tt.wantEscAll)
				}
				pass2All := runEscapeFix(t, string(resAll.Rewritten), opts, ModeAsk, selectChoiceKeyPrompt(ChoiceEscapeAll))
				if pass2All.Changed {
					t.Errorf("ChoiceEscapeAll not idempotent: pass 2 changed %q -> %q", string(resAll.Rewritten), string(pass2All.Rewritten))
				}
			}
		})
	}
}

func hasAppliedRule(applied []AppliedFinding, ruleID string) bool {
	for _, a := range applied {
		if a.RuleID == ruleID {
			return true
		}
	}
	return false
}

// TestEscapeRules_ZeroFalsePositivesAndScopeExclusions verifies that safe-preserving
// chains, benign cycles, body-safe filter tags, {% autoescape off %}, Autoescape=false,
// verbatim blocks, and comments produce zero unintended findings or edits.
func TestEscapeRules_ZeroFalsePositivesAndScopeExclusions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		input           string
		autoescapeOn    bool
		expectNoWarnToo bool
	}{
		// Safe-preserving filters after |safe (Appendix A)
		{name: "safe|lower", input: `{{ x|safe|lower }}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "safe|title", input: `{{ x|safe|title }}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "safe|capfirst", input: `{{ x|safe|capfirst }}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "safe|truncatechars", input: `{{ x|safe|truncatechars:10 }}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "safe|truncatewords", input: `{{ x|safe|truncatewords:5 }}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "safe|wordwrap", input: `{{ x|safe|wordwrap:40 }}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "safe|cut without semicolon", input: `{{ x|safe|cut:"," }}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "safe|slice on string", input: `{{ x|safe|slice:":5" }}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "safe|striptags|removetags", input: `{{ x|safe|striptags|removetags:"b" }}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "safe|addslashes|center|ljust|rjust", input: `{{ x|safe|addslashes|center:10|ljust:10|rjust:10 }}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "safe|linenumbers|slugify|filesizeformat|iriencode|phone2numeric", input: `{{ x|safe|linenumbers|slugify|filesizeformat|iriencode|phone2numeric }}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "safe|floatformat|escapejs|json_script", input: `{{ x|safe|floatformat:2 }} {{ y|safe|escapejs }} {{ z|safe|json_script:"d" }}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "safe|default plain fallback", input: `{{ x|safe|default:"N/A" }}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "safe|truncatechars_html already safe", input: `{{ x|safe|truncatechars_html:10 }}`, autoescapeOn: true, expectNoWarnToo: false},
		{name: "truncatechars_html|safe already safe", input: `{{ x|truncatechars_html:10|safe }}`, autoescapeOn: true, expectNoWarnToo: false},
		{name: "safe|linebreaks already safe", input: `{{ x|safe|linebreaks }}`, autoescapeOn: true, expectNoWarnToo: false},
		{name: "safe|urlize already safe", input: `{{ x|safe|urlize }}`, autoescapeOn: true, expectNoWarnToo: false},

		// |safe on a value that isn't rendered as HTML
		{name: "safe dropped before set", input: `{% set s = x|safe|upper %}{{ s }}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "safe in condition", input: `{% if x|safe %}a{% endif %}`, autoescapeOn: true, expectNoWarnToo: true},

		// v6 already used the mode of the enclosing {% autoescape %} here
		{name: "macro inside autoescape off", input: `{% macro m(v) %}{{ v }}{% endmacro %}{% autoescape off %}{% for i in l %}{{ m(x) }}{% endfor %}{% endautoescape %}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "imported aliased macro inside autoescape off", input: `{% import "lib.html" greet as hi %}{% autoescape off %}{{ hi(x) }}{% endautoescape %}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "block.Super inside autoescape off", input: `{% block a %}{% autoescape off %}{{ block.Super }}{% endautoescape %}{% endblock %}`, autoescapeOn: true, expectNoWarnToo: true},

		// Join without |safe
		{name: "join without safe", input: `{{ items|join:"<br>" }}`, autoescapeOn: true, expectNoWarnToo: true},

		// Escape idempotency & filter tag exclusion
		{name: "double escape already explicit", input: `{{ x|escape|escape }} {{ y|e|escape }}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "filter escape tag", input: `{% filter escape %}<b>hi</b>{% endfilter %}`, autoescapeOn: true, expectNoWarnToo: true},

		// Cycle benign literals & already safe
		{name: "cycle plain strings", input: `{% cycle "odd" "even" %}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "cycle already safe", input: `{% cycle "<b>a</b>"|safe "<i>b</i>"|safe %}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "cycle empty tolerated", input: `{% cycle %}`, autoescapeOn: true, expectNoWarnToo: true},

		// Filter tag bodySafe & always-safe chains
		{name: "filter upper", input: `{% filter upper %}<b>hi</b>{% endfilter %}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "filter lower|title|wordwrap", input: `{% filter lower|title|wordwrap:20 %}<b>hi</b>{% endfilter %}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "filter linebreaks", input: `{% filter linebreaks %}hello{% endfilter %}`, autoescapeOn: true, expectNoWarnToo: false},
		{name: "filter cut without semicolon", input: `{% filter cut:"," %}<b>a,b</b>{% endfilter %}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "filter add already ending in safe", input: `{% filter add:"!"|safe %}<b>hi</b>{% endfilter %}`, autoescapeOn: true, expectNoWarnToo: true},

		// Autoescape propagation non-targets
		{name: "include outside autoescape off with autoescape false", input: `{% include "p.html" %}{{ block.Super }}`, autoescapeOn: false, expectNoWarnToo: true},
		{name: "include inside nested autoescape on", input: `{% autoescape off %}{% autoescape on %}{% include "p.html" %}{% endautoescape %}{% endautoescape %}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "plaintext ssi inside autoescape off", input: `{% autoescape off %}{% ssi "plain.txt" %}{% endautoescape %}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "non-macro call inside autoescape off", input: `{% autoescape off %}{{ helper_func(x) }}{% endautoescape %}`, autoescapeOn: true, expectNoWarnToo: true},
		{name: "unaliased import name not matched when aliased", input: `{% import "lib.html" greet as hi %}{% autoescape off %}{{ greet(x) }}{% endautoescape %}`, autoescapeOn: true, expectNoWarnToo: true},

		// {% autoescape off %} suppresses autoescape prompts for rules 1-9
		{
			name: "autoescape off suppresses all escape prompts",
			input: `{% autoescape off %}` +
				`{{ x|safe|upper }}` +
				`{{ 1|safe }}` +
				`{% set u = user|safe %}{{ u.Bio }}` +
				`{{ items|join:"<br>"|safe }}` +
				`{{ a|linebreaks|safe }}{{ a|linebreaksbr }}` +
				`{{ b|urlize|safe }}{{ b|urlizetrunc:10 }}` +
				`{{ c|truncatechars_html:10 }}` +
				`{{ d|escape }}{{ d|escape|safe }}` +
				`{% cycle "<b>a</b>" "<i>b</i>" %}` +
				`{% filter add:"!" %}<b>hi</b>{% endfilter %}` +
				`{% endautoescape %}`,
			autoescapeOn:    true,
			expectNoWarnToo: false, // non-autoescape behavioral warnings on linebreaks/urlize/truncate_html still fire
		},

		// Options{Autoescape: false} suppresses autoescape prompts outside {% autoescape on %}
		{
			name:            "opts autoescape false suppresses prompts",
			input:           `{{ x|safe|upper }} {{ items|join:"<br>"|safe }} {% cycle "<b>" %} {% filter add:"!" %}x{% endfilter %}`,
			autoescapeOn:    false,
			expectNoWarnToo: true,
		},

		// Opaque regions: verbatim, single-line comments, block comments
		{
			name: "verbatim block completely ignored",
			input: `{% verbatim %}` +
				`{{ x|safe|upper }} {{ items|join:"<br>"|safe }} {{ a|linebreaks|safe }} {{ b|urlize }} {{ c|truncatechars_html:10 }} {% cycle "<b>" %} {% filter add:"!" %}x{% endfilter %} {% autoescape off %}{% include "p.html" %}{% endautoescape %}` +
				`{% endverbatim %}`,
			autoescapeOn:    true,
			expectNoWarnToo: true,
		},
		{
			name:            "single-line comment completely ignored",
			input:           `{# {{ x|safe|upper }} {{ items|join:"<br>"|safe }} {{ a|linebreaks }} {{ b|urlize }} #}`,
			autoescapeOn:    true,
			expectNoWarnToo: true,
		},
		{
			name:            "comment block completely ignored",
			input:           `{% comment %}{{ x|safe|upper }} {{ a|linebreaks }} {{ b|urlize }} {{ c|truncatechars_html:5 }}{% endcomment %}`,
			autoescapeOn:    true,
			expectNoWarnToo: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := Options{Autoescape: tt.autoescapeOn, IncludeWarnings: true, CheckOnly: true}
			res := runEscapeFix(t, tt.input, opts, ModeAsk, nil)
			if res.Changed || len(res.Applied) != 0 || len(res.PendingPrompts) != 0 {
				t.Errorf("unexpected findings/changes: changed=%v applied=%+v pending=%+v",
					res.Changed, res.Applied, res.PendingPrompts)
			}
			if tt.expectNoWarnToo && len(res.Warnings) != 0 {
				t.Errorf("unexpected warnings: %+v", res.Warnings)
			}
		})
	}
}

// TestEscapeRules_WarningsAndUnwrappablePositions verifies advisory SeverityWarn
// diagnostics for unwrappable join expressions, stored escaped values,
// and non-escaping behavioral changes on linebreaks, urlize, and truncate*_html.
func TestEscapeRules_WarningsAndUnwrappablePositions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		input       string
		wantRuleID  string
		wantSubstr  string
		wantPrompts int
	}{
		{
			name:        "join-autoescape unwrappable in elif",
			input:       `{% if a %}1{% elif items|join:"<br>"|safe %}2{% endif %}`,
			wantRuleID:  "join-autoescape",
			wantSubstr:  "cannot be automatically wrapped",
			wantPrompts: 0,
		},
		{
			name:        "escape-double-escape in set",
			input:       `{% set x = y|escape %}{{ x }}`,
			wantRuleID:  "escape-double-escape",
			wantSubstr:  "no longer escaped again",
			wantPrompts: 0,
		},
		{
			name:        "linebreaks warning on empty and paragraph separator",
			input:       `{{ x|safe|linebreaks }}`,
			wantRuleID:  "linebreaks-autoescape",
			wantSubstr:  "<p></p>",
			wantPrompts: 0,
		},
		{
			name:        "linebreaks warning inside filter tag",
			input:       `{% filter linebreaks %}hi{% endfilter %}`,
			wantRuleID:  "linebreaks-autoescape",
			wantSubstr:  "<p></p>",
			wantPrompts: 0,
		},
		{
			name:        "urlize warning mentions https and sandbox ban for :false",
			input:       `{{ x|safe|urlize:false }}`,
			wantRuleID:  "urlize-autoescape",
			wantSubstr:  "sandbox",
			wantPrompts: 0,
		},
		{
			name:        "urlizetrunc warning inside filter tag",
			input:       `{% filter urlizetrunc:15 %}www.example.com{% endfilter %}`,
			wantRuleID:  "urlize-autoescape",
			wantSubstr:  "https://",
			wantPrompts: 0,
		},
		{
			name:        "truncatechars_html warning mentions ellipsis",
			input:       `{{ x|safe|truncatechars_html:10 }}`,
			wantRuleID:  "truncate-html-autoescape",
			wantSubstr:  "…",
			wantPrompts: 0,
		},
		{
			name:        "truncatewords_html warning inside filter tag",
			input:       `{% filter truncatewords_html:3 %}<p>one two three four</p>{% endfilter %}`,
			wantRuleID:  "truncate-html-autoescape",
			wantSubstr:  "…",
			wantPrompts: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := Options{Autoescape: true, IncludeWarnings: true, CheckOnly: true}
			res := runEscapeFix(t, tt.input, opts, ModeAsk, nil)
			if len(res.PendingPrompts) != tt.wantPrompts {
				t.Errorf("PendingPrompts = %d, want %d (%+v)", len(res.PendingPrompts), tt.wantPrompts, res.PendingPrompts)
			}
			matched := false
			for _, w := range res.Warnings {
				if w.RuleID == tt.wantRuleID && strings.Contains(w.Summary, tt.wantSubstr) {
					matched = true
					break
				}
			}
			if !matched {
				t.Errorf("Warnings = %+v, want RuleID=%q containing %q", res.Warnings, tt.wantRuleID, tt.wantSubstr)
			}
		})
	}
}

type mapTemplateLoader struct {
	files map[string]string
}

func (l *mapTemplateLoader) Abs(_, name string) string {
	return path.Clean(name)
}

func (l *mapTemplateLoader) Get(target string) (io.Reader, error) {
	cleaned := path.Clean(target)
	body, ok := l.files[cleaned]
	if !ok {
		return nil, errors.New("template not found: " + cleaned)
	}
	return strings.NewReader(body), nil
}

func renderInPongo2V8(t *testing.T, tplSrc string, ctx pongo2.Context, extraFiles map[string]string) string {
	t.Helper()
	loader := &mapTemplateLoader{files: extraFiles}
	set := pongo2.NewSet("live-test", loader)
	if err := set.RegisterFilter("mywrap", func(in *pongo2.Value, _ *pongo2.Value) (*pongo2.Value, error) {
		return pongo2.AsValue("[" + in.String() + "]"), nil
	}); err != nil {
		t.Fatalf("RegisterFilter error: %v", err)
	}

	tpl, err := set.FromString(tplSrc)
	if err != nil {
		t.Fatalf("pongo2 v8 compile(%q) error: %v", tplSrc, err)
	}
	out, err := tpl.Execute(ctx)
	if err != nil {
		t.Fatalf("pongo2 v8 execute(%q) error: %v", tplSrc, err)
	}
	return out
}

// TestEscapeRules_LivePongo2V8Render compiles and executes rewritten templates
// against the real github.com/flosch/pongo2/v8 engine, proving exact HTML output
// for compat, v8, and escape-all choices across all 10 escape rules.
func TestEscapeRules_LivePongo2V8Render(t *testing.T) {
	t.Parallel()

	type profile struct {
		Bio string
	}

	tests := []struct {
		name          string
		input         string
		ctx           pongo2.Context
		extraFiles    map[string]string
		wantCompatOut string
		wantV8Out     string
		wantEscAllOut string
	}{
		{
			name:          "safe-not-last upper",
			input:         `{{ x|safe|upper }}`,
			ctx:           pongo2.Context{"x": "<b>hi</b>"},
			wantCompatOut: `<B>HI</B>`,
			wantV8Out:     `&lt;B&gt;HI&lt;/B&gt;`,
		},
		{
			name:          "safe-not-last linebreaks then upper preserves inner html",
			input:         `{{ x|safe|linebreaks|upper }}`,
			ctx:           pongo2.Context{"x": "<b>hi</b>"},
			wantCompatOut: `<P><B>HI</B></P>`,
			wantV8Out:     `&lt;P&gt;&amp;LT;B&amp;GT;HI&amp;LT;/B&amp;GT;&lt;/P&gt;`,
		},
		{
			name:          "safe-not-last cut semicolon",
			input:         `{{ x|safe|cut:";" }}`,
			ctx:           pongo2.Context{"x": "<b>a;b</b>"},
			wantCompatOut: `<b>ab</b>`,
			wantV8Out:     `&lt;b&gt;ab&lt;/b&gt;`,
		},
		{
			name:          "safe-not-last add",
			input:         `{{ x|safe|add:"!" }}`,
			ctx:           pongo2.Context{"x": "<b>hi</b>"},
			wantCompatOut: `<b>hi</b>!`,
			wantV8Out:     `&lt;b&gt;hi&lt;/b&gt;!`,
		},
		{
			name:          "safe-not-last stringformat",
			input:         `{{ x|safe|stringformat:"[%s]" }}`,
			ctx:           pongo2.Context{"x": "<b>hi</b>"},
			wantCompatOut: `[<b>hi</b>]`,
			wantV8Out:     `[&lt;b&gt;hi&lt;/b&gt;]`,
		},
		{
			name:          "safe-not-last custom filter",
			input:         `{{ x|safe|mywrap }}`,
			ctx:           pongo2.Context{"x": "<b>hi</b>"},
			wantCompatOut: `[<b>hi</b>]`,
			wantV8Out:     `[&lt;b&gt;hi&lt;/b&gt;]`,
		},
		{
			name:          "safe-not-last default fallback branch",
			input:         `{{ x|safe|default:"<b>none</b>" }}`,
			ctx:           pongo2.Context{"x": ""},
			wantCompatOut: `<b>none</b>`,
			wantV8Out:     `&lt;b&gt;none&lt;/b&gt;`,
			wantEscAllOut: `&lt;b&gt;none&lt;/b&gt;`,
		},
		{
			name:          "safe-not-last default primary value stays safe in v8",
			input:         `{{ x|safe|default:"<b>none</b>" }}`,
			ctx:           pongo2.Context{"x": "<b>ok</b>"},
			wantCompatOut: `<b>ok</b>`,
			wantV8Out:     `<b>ok</b>`,
			wantEscAllOut: `&lt;b&gt;ok&lt;/b&gt;`,
		},
		{
			name:          "safe-not-last firstof",
			input:         `{% firstof a|safe|upper b %}`,
			ctx:           pongo2.Context{"a": "<b>hi</b>", "b": "fb"},
			wantCompatOut: `<B>HI</B>`,
			wantV8Out:     `&lt;B&gt;HI&lt;/B&gt;`,
		},
		{
			name:          "safe-binding set",
			input:         `{% set s = x|safe %}{{ s }}`,
			ctx:           pongo2.Context{"x": "<i>"},
			wantCompatOut: `&lt;i&gt;`,
			wantV8Out:     `<i>`,
		},
		{
			name:          "safe-binding with",
			input:         `{% with s=x|safe %}{{ s }}{% endwith %}`,
			ctx:           pongo2.Context{"x": "<i>"},
			wantCompatOut: `&lt;i&gt;`,
			wantV8Out:     `<i>`,
		},
		{
			name:          "safe-binding include",
			input:         `{% include "p.html" with s=x|safe %}`,
			ctx:           pongo2.Context{"x": "<i>"},
			extraFiles:    map[string]string{"p.html": `{{ s }}`},
			wantCompatOut: `&lt;i&gt;`,
			wantV8Out:     `<i>`,
		},
		{
			name:          "safe-binding macro argument and default",
			input:         `{% macro m(a, b=x|safe) %}{{ a }}{{ b }}{% endmacro %}{{ m(x|safe) }}`,
			ctx:           pongo2.Context{"x": "<i>"},
			wantCompatOut: `&lt;i&gt;&lt;i&gt;`,
			wantV8Out:     `<i><i>`,
		},
		{
			name:          "linebreaks-autoescape in set",
			input:         `{% set o = x|linebreaks|safe %}{{ o }}`,
			ctx:           pongo2.Context{"x": "<i>"},
			wantCompatOut: `&lt;p&gt;&lt;i&gt;&lt;/p&gt;`,
			wantV8Out:     `<p>&lt;i&gt;</p>`,
		},
		{
			name:          "escape-double-escape before add",
			input:         `{{ x|escape|add:y|lower }}`,
			ctx:           pongo2.Context{"x": "<i>", "y": "<B>"},
			wantCompatOut: `&amp;lt;i&amp;gt;&lt;b&gt;`,
			wantV8Out:     `&amp;lt;i&amp;gt;&lt;b&gt;`,
		},
		{
			name:          "safe-not-last before join",
			input:         `{{ l|safe|join:"&" }}`,
			ctx:           pongo2.Context{"l": []string{"<a>", "b"}},
			wantCompatOut: `<a>&b`,
			wantV8Out:     `&lt;a&gt;&amp;b`,
		},
		{
			name:          "safe-binding struct field",
			input:         `{% set u = user|safe %}{{ u.Bio }}`,
			ctx:           pongo2.Context{"user": profile{Bio: "<b>bio</b>"}},
			wantCompatOut: `&lt;b&gt;bio&lt;/b&gt;`,
			wantV8Out:     `&lt;b&gt;bio&lt;/b&gt;`,
		},
		{
			name:          "safe-container-traversal list literal string elements",
			input:         `{% for s in ["<b>a</b>", "<i>b</i>"]|safe %}{{ s }}{% endfor %}`,
			ctx:           pongo2.Context{},
			wantCompatOut: `<b>a</b><i>b</i>`,
			wantV8Out:     `&lt;b&gt;a&lt;/b&gt;&lt;i&gt;b&lt;/i&gt;`,
		},
		{
			name:          "join-autoescape html separator in variable node",
			input:         `{{ items|join:"<br>"|safe }}`,
			ctx:           pongo2.Context{"items": []string{"<b>a</b>", "c&d"}},
			wantCompatOut: `<b>a</b><br>c&d`,
			wantV8Out:     `&lt;b&gt;a&lt;/b&gt;<br>c&amp;d`,
			wantEscAllOut: `&lt;b&gt;a&lt;/b&gt;&lt;br&gt;c&amp;d`,
		},
		{
			name:          "join-autoescape html separator in set tag",
			input:         `{% set out = items|join:"<br>"|safe %}{{ out }}`,
			ctx:           pongo2.Context{"items": []string{"<b>a</b>", "c&d"}},
			wantCompatOut: `&lt;b&gt;a&lt;/b&gt;&lt;br&gt;c&amp;d`,
			wantV8Out:     `&lt;b&gt;a&lt;/b&gt;<br>c&amp;d`,
			wantEscAllOut: `&lt;b&gt;a&lt;/b&gt;&lt;br&gt;c&amp;d`,
		},
		{
			name:          "join-autoescape plain separator",
			input:         `{{ items|join:", "|safe }}`,
			ctx:           pongo2.Context{"items": []string{"<b>a</b>", "c&d"}},
			wantCompatOut: `<b>a</b>, c&d`,
			wantV8Out:     `&lt;b&gt;a&lt;/b&gt;, c&amp;d`,
		},
		{
			name:          "linebreaks-autoescape with trailing safe",
			input:         `{{ text|linebreaks|safe }}`,
			ctx:           pongo2.Context{"text": "<b>hi</b>\nworld"},
			wantCompatOut: `<p><b>hi</b><br />world</p>`,
			wantV8Out:     `<p>&lt;b&gt;hi&lt;/b&gt;<br />world</p>`,
		},
		{
			name:          "linebreaks-autoescape bare linebreaksbr",
			input:         `{{ text|linebreaksbr }}`,
			ctx:           pongo2.Context{"text": "a\nb"},
			wantCompatOut: `a&lt;br /&gt;b`,
			wantV8Out:     `a<br />b`,
		},
		{
			name:          "urlize-autoescape with trailing safe",
			input:         `{{ text|urlize|safe }}`,
			ctx:           pongo2.Context{"text": "<b>go</b> https://example.com"},
			wantCompatOut: `<b>go</b> <a href="https://example.com" rel="nofollow">https://example.com</a>`,
			wantV8Out:     `&lt;b&gt;go&lt;/b&gt; <a href="https://example.com" rel="nofollow">https://example.com</a>`,
		},
		{
			name:          "urlize-autoescape bare urlize",
			input:         `{{ text|urlize }}`,
			ctx:           pongo2.Context{"text": "https://example.com"},
			wantCompatOut: `&lt;a href=&quot;https://example.com&quot; rel=&quot;nofollow&quot;&gt;https://example.com&lt;/a&gt;`,
			wantV8Out:     `<a href="https://example.com" rel="nofollow">https://example.com</a>`,
		},
		{
			name:          "truncate-html-autoescape truncatechars_html",
			input:         `{{ html|truncatechars_html:10 }}`,
			ctx:           pongo2.Context{"html": "<p>Hello world</p>"},
			wantCompatOut: `<p>Hello wor…</p>`,
			wantV8Out:     `&lt;p&gt;Hello wor…&lt;/p&gt;`,
		},
		{
			name:          "escape-double-escape bare escape",
			input:         `{{ x|escape }}`,
			ctx:           pongo2.Context{"x": "<b>"},
			wantCompatOut: `&amp;lt;b&amp;gt;`,
			wantV8Out:     `&lt;b&gt;`,
		},
		{
			name:          "escape-double-escape redundant safe",
			input:         `{{ x|escape|safe }}`,
			ctx:           pongo2.Context{"x": "<b>"},
			wantCompatOut: `&lt;b&gt;`,
			wantV8Out:     `&lt;b&gt;`,
		},
		{
			name:          "cycle-autoescape html items in loop",
			input:         `{% for i in items %}{% cycle "<b>a</b>" "<i>b</i>" %}{% endfor %}`,
			ctx:           pongo2.Context{"items": []int{1, 2}},
			wantCompatOut: `<b>a</b><i>b</i>`,
			wantV8Out:     `&lt;b&gt;a&lt;/b&gt;&lt;i&gt;b&lt;/i&gt;`,
		},
		{
			name:          "cycle-autoescape named cycle variable",
			input:         `{% cycle "<b>a</b>" as c silent %}{{ c }}`,
			ctx:           pongo2.Context{},
			wantCompatOut: `<b>a</b>`,
			wantV8Out:     `&lt;b&gt;a&lt;/b&gt;`,
		},
		{
			name:          "filter-tag-autoescape add preserves body escaping and literal html",
			input:         `{% filter add:"!" %}<b>{{ name }}</b>{% endfilter %}`,
			ctx:           pongo2.Context{"name": "<x>"},
			wantCompatOut: `<b>&lt;x&gt;</b>!`,
			wantV8Out:     `&lt;b&gt;&amp;lt;x&amp;gt;&lt;/b&gt;!`,
		},
		{
			name:          "autoescape-propagation include",
			input:         `{% autoescape off %}{% include "partial.html" %}{% endautoescape %}`,
			ctx:           pongo2.Context{"x": "<b>"},
			extraFiles:    map[string]string{"partial.html": `{{ x }}`},
			wantCompatOut: `&lt;b&gt;`,
			wantV8Out:     `<b>`,
		},
		{
			name:          "autoescape-propagation ssi parsed",
			input:         `{% autoescape off %}{% ssi "partial.html" parsed %}{% endautoescape %}`,
			ctx:           pongo2.Context{"x": "<b>"},
			extraFiles:    map[string]string{"partial.html": `{{ x }}`},
			wantCompatOut: `&lt;b&gt;`,
			wantV8Out:     `<b>`,
		},
		{
			name:          "autoescape-propagation local macro",
			input:         `{% macro show(v) %}{{ v }}{% endmacro %}{% with a=1 %}{% autoescape off %}{{ show(x) }}{% endautoescape %}{% endwith %}`,
			ctx:           pongo2.Context{"x": "<b>"},
			wantCompatOut: `&lt;b&gt;`,
			wantV8Out:     `<b>`,
		},
		{
			name:          "autoescape-propagation imported aliased macro",
			input:         `{% import "lib.html" show as render_v %}{% with a=1 %}{% autoescape off %}{{ render_v(x) }}{% endautoescape %}{% endwith %}`,
			ctx:           pongo2.Context{"x": "<b>"},
			extraFiles:    map[string]string{"lib.html": `{% macro show(v) export %}{{ v }}{% endmacro %}`},
			wantCompatOut: `&lt;b&gt;`,
			wantV8Out:     `<b>`,
		},
		{
			name:          "autoescape-propagation block.Super",
			input:         `{% extends "base.html" %}{% block body %}{% with a=1 %}{% autoescape off %}{{ block.Super }}{% endautoescape %}{% endwith %}{% endblock %}`,
			ctx:           pongo2.Context{"x": "<b>"},
			extraFiles:    map[string]string{"base.html": `{% block body %}{{ x }}{% endblock %}`},
			wantCompatOut: `&lt;b&gt;`,
			wantV8Out:     `<b>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := Options{Autoescape: true, Verify: true}

			resCompat := runEscapeFix(t, tt.input, opts, ModeCompat, nil)
			gotCompat := renderInPongo2V8(t, string(resCompat.Rewritten), tt.ctx, tt.extraFiles)
			if gotCompat != tt.wantCompatOut {
				t.Errorf("compat render of %q:\n  got:  %q\n  want: %q", string(resCompat.Rewritten), gotCompat, tt.wantCompatOut)
			}

			resV8 := runEscapeFix(t, tt.input, opts, ModeV8, nil)
			gotV8 := renderInPongo2V8(t, string(resV8.Rewritten), tt.ctx, tt.extraFiles)
			if gotV8 != tt.wantV8Out {
				t.Errorf("v8 render of %q:\n  got:  %q\n  want: %q", string(resV8.Rewritten), gotV8, tt.wantV8Out)
			}

			if tt.wantEscAllOut != "" {
				resAll := runEscapeFix(t, tt.input, opts, ModeAsk, selectChoiceKeyPrompt(ChoiceEscapeAll))
				gotAll := renderInPongo2V8(t, string(resAll.Rewritten), tt.ctx, tt.extraFiles)
				if gotAll != tt.wantEscAllOut {
					t.Errorf("escape-all render of %q:\n  got:  %q\n  want: %q", string(resAll.Rewritten), gotAll, tt.wantEscAllOut)
				}
			}
		})
	}
}

// TestHTMLFiltersStayEscapedInCompat verifies that the |safe that ModeCompat
// adds for the input of |linebreaks and |urlize never makes the output raw,
// which pongo2 v6 escaped, and that no other rule undoes the edits.
func TestHTMLFiltersStayEscapedInCompat(t *testing.T) {
	t.Parallel()
	for src, want := range map[string]string{
		`{{ a|urlize }}`:                        `{{ a|safe|urlize|escape }}`,
		`{{ a|urlize|upper }}`:                  `{{ a|safe|urlize|stringformat:"%s"|upper }}`,
		`{{ a|linebreaks|first }}`:              `{{ a|safe|linebreaks|stringformat:"%s"|first }}`,
		`{{ a|urlize|force_escape|add:"<i>" }}`: `{{ (a|safe|urlize|stringformat:"%s"|force_escape + "<i>") }}`,
		`{{ a|linebreaks|urlize|first }}`:       `{{ a|safe|linebreaks|urlize|stringformat:"%s"|first }}`,
		`{{ a|urlize|linebreaks }}`:             `{{ a|safe|urlize|linebreaks|escape }}`,
		`{{ a|escape|linebreaks|urlize }}`:      `{{ a|escape|linebreaks|urlize|escape }}`,
		`{{ a|urlize + 1 }}`:                    `{{ a|safe|urlize|stringformat:"%s" + 1 }}`,
		`{{ a|urlize|first + b }}`:              `{{ a|safe|urlize|stringformat:"%s"|first + b }}`,
		`{% set q = a|urlize|default:"-" %}`:    `{% set q = a|safe|urlize|stringformat:"%s"|default:"-" %}`,
		`{{ m(a|urlize|default:"-") }}`:         `{{ m(a|safe|urlize|stringformat:"%s"|default:"-") }}`,
		`{{ (1|urlize) + 1 }}`:                  `{{ (1|urlize|stringformat:"%s") + 1 }}`,
		// Not raw in v6 either, because the safe value was lost.
		`{% firstof a|truncatechars_html:9 %}`: `{% firstof a|truncatechars_html:9 %}`,
		`{{ m(a|truncatechars_html:9) }}`:      `{{ m(a|truncatechars_html:9) }}`,
		`{{ m(a|safe|truncatechars_html:9) }}`: `{{ m(a|truncatechars_html:9) }}`,
		`{{ m(a|safe|join:b) }}`:               `{{ m(a|join:b) }}`,
		// Raw in v6.
		`{{ a|truncatechars_html:9 }}`: `{{ a|safe|truncatechars_html:9 }}`,
		`{{ a|safe|urlize|upper }}`:    `{{ a|safe|urlize|upper|safe }}`,
	} {
		e, err := NewEngine(DefaultRegistry(), Options{Autoescape: true, Verify: true}, ModeCompat, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := e.Process("t.html", []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		if string(res.Rewritten) != want {
			t.Errorf("%s:\n got %s\nwant %s", src, res.Rewritten, want)
		}
		if again, err := e.Process("t.html", res.Rewritten); err != nil || again.Changed {
			t.Errorf("%s: a second run changes the result to %s (%v)", src, again.Rewritten, err)
		}
	}
}

// TestHTMLFilterChoicesAreSafeAlone verifies that the output stays escaped if
// only one of the rules for several HTML-generating filters makes its edits.
func TestHTMLFilterChoicesAreSafeAlone(t *testing.T) {
	t.Parallel()
	const evil = "<script>"
	for _, src := range []string{
		`{{ a|linebreaks|urlize }}`,
		`{{ a|urlize|linebreaks }}`,
		`{{ a|urlize|linebreaks|lower }}`,
		`{{ a|linebreaks|urlize + "" }}`,
		`{% set q = a|urlize|linebreaks %}{{ q }}`,
		`{% set q = a|linebreaks|lower|urlize|default:"-" %}{{ q }}`,
		`{% firstof a|linebreaksbr|urlizetrunc:50 %}`,
	} {
		for _, compatRule := range []string{"linebreaks-autoescape", "urlize-autoescape"} {
			ask := func(_ string, _ *syntax.Document, f Finding) (Decision, error) {
				key := ChoiceV8
				if f.RuleID == compatRule {
					key = ChoiceCompat
				}
				for _, c := range f.Choices {
					if c.Key == key {
						return Decision{Kind: DecisionApply, Choice: c}, nil
					}
				}
				return Decision{Kind: DecisionSkip}, nil
			}
			for _, tt := range []struct {
				name string
				opts Options
				mode Mode
			}{
				{"only rule", Options{Autoescape: true, OnlyRules: []string{compatRule}}, ModeCompat},
				{"mixed answers", Options{Autoescape: true}, ModeAsk},
			} {
				eng, err := NewEngine(DefaultRegistry(), tt.opts, tt.mode, ask)
				if err != nil {
					t.Fatal(err)
				}
				res, err := eng.Process("t.html", []byte(src))
				if err != nil {
					t.Fatal(err)
				}
				tpl, err := pongo2.FromBytes(res.Rewritten)
				if err != nil {
					t.Fatal(err)
				}
				out, err := tpl.Execute(pongo2.Context{"a": evil})
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(out, evil) {
					t.Errorf("%s with %s of %s: %s renders %s", src, tt.name, compatRule, res.Rewritten, out)
				}
			}
		}
	}
}
