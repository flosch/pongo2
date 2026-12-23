package fix

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"

	"github.com/flosch/pongo2/v8"
)

func allSyntaxExprWhitespaceRegistry() *Registry {
	var all []Rule
	all = append(all, syntaxRules()...)
	all = append(all, exprRules()...)
	all = append(all, whitespaceRules()...)
	return NewRegistry(all...)
}

func runRules(t *testing.T, rules []Rule, opts Options, mode Mode, prompt PromptFunc, src string) Result {
	t.Helper()
	eng, err := NewEngine(NewRegistry(rules...), opts, mode, prompt)
	if err != nil {
		t.Fatalf("NewEngine error: %v", err)
	}
	res, err := eng.Process("test.html", []byte(src))
	if err != nil {
		t.Fatalf("Process(%q) error: %v", src, err)
	}
	return res
}

func assertRulesIdempotent(t *testing.T, rules []Rule, opts Options, mode Mode, rewritten []byte) {
	t.Helper()
	eng, err := NewEngine(NewRegistry(rules...), opts, mode, nil)
	if err != nil {
		t.Fatalf("NewEngine (2nd pass) error: %v", err)
	}
	res2, err := eng.Process("test.html", rewritten)
	if err != nil {
		t.Fatalf("2nd pass Process(%q) error: %v", string(rewritten), err)
	}
	if res2.Changed {
		t.Errorf("not idempotent: 1st=%q, 2nd=%q", string(rewritten), string(res2.Rewritten))
	}
	if len(res2.Applied) != 0 {
		t.Errorf("2nd pass applied %d findings on %q: %+v", len(res2.Applied), string(rewritten), res2.Applied)
	}
	if len(res2.PendingPrompts) != 0 || len(res2.SkippedPrompts) != 0 {
		t.Errorf("2nd pass left prompts on %q: pending=%d skipped=%d",
			string(rewritten), len(res2.PendingPrompts), len(res2.SkippedPrompts))
	}
}

func selectChoiceByKey(key ChoiceKey) PromptFunc {
	return func(_ string, _ *syntax.Document, f Finding) (Decision, error) {
		for _, ch := range f.Choices {
			if ch.Key == key {
				return Decision{Kind: DecisionApply, Choice: ch}, nil
			}
		}
		return Decision{}, fmt.Errorf("rule %s did not offer choice key %q", f.RuleID, key)
	}
}

func TestSyntaxRules_AutoAndPromptRewrites(t *testing.T) {
	t.Parallel()

	rules := syntaxRules()
	opts := Options{Autoescape: true, IncludeWarnings: true, Verify: true}

	tests := []struct {
		name         string
		ruleID       string
		mode         Mode
		prompt       PromptFunc
		src          string
		want         string
		wantChanged  bool
		checkIdempot bool
	}{
		// LEX-01: comment-trim-marker
		{
			name:         "comment banner both markers",
			ruleID:       "comment-trim-marker",
			mode:         ModeSafe,
			src:          "{#--- banner ---#}",
			want:         "{# --- banner --- #}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "comment left minus only",
			ruleID:       "comment-trim-marker",
			mode:         ModeSafe,
			src:          "{#-note#}",
			want:         "{# -note#}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "comment right minus only",
			ruleID:       "comment-trim-marker",
			mode:         ModeSafe,
			src:          "{#note-#}",
			want:         "{#note- #}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "comment single dash body pads both sides for idempotency",
			ruleID:       "comment-trim-marker",
			mode:         ModeSafe,
			src:          "{#-#}",
			want:         "{# - #}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "comment plus markers both sides",
			ruleID:       "comment-trim-marker",
			mode:         ModeSafe,
			src:          "{#+note+#}",
			want:         "{# +note+ #}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "comment already padded unchanged",
			ruleID:       "comment-trim-marker",
			mode:         ModeSafe,
			src:          "{# --- banner --- #}{##}",
			want:         "{# --- banner --- #}{##}",
			wantChanged:  false,
			checkIdempot: true,
		},

		// TAG-01: empty-filter-tag
		{
			name:         "empty filter tag unwraps body",
			ruleID:       "empty-filter-tag",
			mode:         ModeSafe,
			src:          "pre{% filter %}<b>hello</b>{% endfilter %}post",
			want:         "pre<b>hello</b>post",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "empty filter tag with trim markers unwraps",
			ruleID:       "empty-filter-tag",
			mode:         ModeCompat,
			src:          "pre{%- filter %}hello{% endfilter -%}post",
			want:         "prehellopost",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "empty filter tag with trim markers removes the trimmed whitespace",
			ruleID:       "empty-filter-tag",
			mode:         ModeSafe,
			src:          "pre \t{%- filter -%}\r\n hello\n{%- endfilter -%} post",
			want:         "prehellopost",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "empty filter tag keeps whitespace without trim markers",
			ruleID:       "empty-filter-tag",
			mode:         ModeSafe,
			src:          "pre {% filter -%} hello {% endfilter %} post",
			want:         "pre hello  post",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "empty filter tag trims a blank body once",
			ruleID:       "empty-filter-tag",
			mode:         ModeSafe,
			src:          "a {%- filter -%} \n {%- endfilter -%} b",
			want:         "ab",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "filter trailing pipe removed",
			ruleID:       "empty-filter-tag",
			mode:         ModeSafe,
			src:          "{% filter upper| %}hello{% endfilter %}",
			want:         "{% filter upper %}hello{% endfilter %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "filter trailing pipe with surrounding spaces removed cleanly",
			ruleID:       "empty-filter-tag",
			mode:         ModeSafe,
			src:          "{% filter upper | %}hello{% endfilter %}",
			want:         "{% filter upper %}hello{% endfilter %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "valid filter chain unchanged",
			ruleID:       "empty-filter-tag",
			mode:         ModeSafe,
			src:          "{% filter upper|escape %}hello{% endfilter %}",
			want:         "{% filter upper|escape %}hello{% endfilter %}",
			wantChanged:  false,
			checkIdempot: true,
		},

		// TAG-02: empty-firstof-tag
		{
			name:         "empty firstof removed automatically",
			ruleID:       "empty-firstof-tag",
			mode:         ModeSafe,
			src:          "a{% firstof %}b",
			want:         "ab",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "empty firstof with trim markers removed",
			ruleID:       "empty-firstof-tag",
			mode:         ModeCompat,
			src:          "a{%- firstof -%}b",
			want:         "ab",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "empty firstof tags with trim markers remove the trimmed whitespace",
			ruleID:       "empty-firstof-tag",
			mode:         ModeSafe,
			src:          "a {%- firstof %} b {%- firstof -%} {%- firstof -%}\n c",
			want:         "a bc",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "non-empty firstof unchanged",
			ruleID:       "empty-firstof-tag",
			mode:         ModeSafe,
			src:          `{% firstof a b "fallback" %}`,
			want:         `{% firstof a b "fallback" %}`,
			wantChanged:  false,
			checkIdempot: true,
		},

		// TAG-04: if-branch-order
		{
			name:         "elif after else compat drops dead branch",
			ruleID:       "if-branch-order",
			mode:         ModeCompat,
			src:          "{% if a %}A{% else %}B{% elif c %}C{% endif %}",
			want:         "{% if a %}A{% else %}B{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "elif after else move-before-else relocates branch",
			ruleID:       "if-branch-order",
			mode:         ModeAsk,
			prompt:       selectChoiceByKey(ChoiceMoveBeforeElse),
			src:          "{% if a %}A{% else %}B{% elif c %}C{% endif %}",
			want:         "{% if a %}A{% elif c %}C{% else %}B{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "duplicate else compat drops unreachable branch",
			ruleID:       "if-branch-order",
			mode:         ModeCompat,
			src:          "{% if a %}A{% else %}B{% else %}C{% endif %}",
			want:         "{% if a %}A{% else %}B{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "multiple consecutive dead branches removed cleanly in compat",
			ruleID:       "if-branch-order",
			mode:         ModeCompat,
			src:          "{% if a %}A{% else %}B{% elif c %}C{% elif d %}D{% else %}E{% endif %}",
			want:         "{% if a %}A{% else %}B{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "multiple elifs after else moved in order",
			ruleID:       "if-branch-order",
			mode:         ModeAsk,
			prompt:       selectChoiceByKey(ChoiceMoveBeforeElse),
			src:          "{% if a %}A{% else %}B{% elif c %}C{% elif d %}D{% endif %}",
			want:         "{% if a %}A{% elif c %}C{% elif d %}D{% else %}B{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "valid if elif else unchanged",
			ruleID:       "if-branch-order",
			mode:         ModeCompat,
			src:          "{% if a %}A{% elif b %}B{% else %}C{% endif %}",
			want:         "{% if a %}A{% elif b %}B{% else %}C{% endif %}",
			wantChanged:  false,
			checkIdempot: true,
		},

		// TAG-05: endtag-extra-args
		{
			name:         "endautoescape extra args stripped",
			ruleID:       "endtag-extra-args",
			mode:         ModeSafe,
			src:          "{% autoescape on %}x{% endautoescape off %}",
			want:         "{% autoescape on %}x{% endautoescape %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "endfilter extra args stripped preserving trim markers",
			ruleID:       "endtag-extra-args",
			mode:         ModeSafe,
			src:          "{%- filter upper -%}x{%- endfilter upper -%}",
			want:         "{%- filter upper -%}x{%- endfilter -%}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "endspaceless extra args stripped",
			ruleID:       "endtag-extra-args",
			mode:         ModeSafe,
			src:          "{% spaceless %}<b>x</b>{% endspaceless foo bar %}",
			want:         "{% spaceless %}<b>x</b>{% endspaceless %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "valid endblock matching name untouched",
			ruleID:       "endtag-extra-args",
			mode:         ModeSafe,
			src:          "{% block content %}x{% endblock content %}",
			want:         "{% block content %}x{% endblock content %}",
			wantChanged:  false,
			checkIdempot: true,
		},

		// TAG-07: import-trailing-comma
		{
			name:         "import trailing comma removed",
			ruleID:       "import-trailing-comma",
			mode:         ModeSafe,
			src:          `{% import "lib.html" m1, m2, %}`,
			want:         `{% import "lib.html" m1, m2 %}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "import trailing comma with alias and spaces removed",
			ruleID:       "import-trailing-comma",
			mode:         ModeSafe,
			src:          `{%- import "lib.html" m1 as a1 , -%}`,
			want:         `{%- import "lib.html" m1 as a1 -%}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "valid import without trailing comma unchanged",
			ruleID:       "import-trailing-comma",
			mode:         ModeSafe,
			src:          `{% import "lib.html" m1, m2 as a2 %}`,
			want:         `{% import "lib.html" m1, m2 as a2 %}`,
			wantChanged:  false,
			checkIdempot: true,
		},

		// TAG-08: include-empty-with
		{
			name:         "include empty with removed",
			ruleID:       "include-empty-with",
			mode:         ModeSafe,
			src:          `{% include "f.html" with %}`,
			want:         `{% include "f.html" %}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "include empty with only keeps only",
			ruleID:       "include-empty-with",
			mode:         ModeSafe,
			src:          `{% include "f.html" with only %}`,
			want:         `{% include "f.html" only %}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "include if_exists empty with only",
			ruleID:       "include-empty-with",
			mode:         ModeSafe,
			src:          `{%- include "f.html" if_exists with only -%}`,
			want:         `{%- include "f.html" if_exists only -%}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "valid include with pairs unchanged",
			ruleID:       "include-empty-with",
			mode:         ModeSafe,
			src:          `{% include "f.html" with a=1 only %}`,
			want:         `{% include "f.html" with a=1 only %}`,
			wantChanged:  false,
			checkIdempot: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o := opts
			o.OnlyRules = []string{tt.ruleID}
			res := runRules(t, rules, o, tt.mode, tt.prompt, tt.src)
			if string(res.Rewritten) != tt.want {
				t.Errorf("got %q, want %q", string(res.Rewritten), tt.want)
			}
			if res.Changed != tt.wantChanged {
				t.Errorf("Changed = %v, want %v", res.Changed, tt.wantChanged)
			}
			if tt.checkIdempot {
				checkMode := tt.mode
				if checkMode == ModeAsk {
					checkMode = ModeCompat
				}
				assertRulesIdempotent(t, rules, o, checkMode, res.Rewritten)
			}
		})
	}
}

// TestRemovedTagsTrimBlocks verifies that removing a tag also removes the
// whitespace that v6 trimmed because of TrimBlocks and LStripBlocks.
func TestRemovedTagsTrimBlocks(t *testing.T) {
	t.Parallel()
	const src = "a\n  {% filter %}\n b\n  {% endfilter %}\nc {% firstof %}\nd {% if x %}1{% else %}2 {%- elif y %}3{% endif %}"
	for _, tt := range []struct {
		opts Options
		want string
	}{
		{Options{}, "a\n  \n b\n  \nc \nd {% if x %}1{% else %}2{% endif %}"},
		{Options{TrimBlocks: true}, "a\n   b\n  c d {% if x %}1{% else %}2{% endif %}"},
		{Options{LStripBlocks: true}, "a\n\n b\n\nc\nd {% if x %}1{% else %}2{% endif %}"},
	} {
		res := runRules(t, syntaxRules(), tt.opts, ModeCompat, nil, src)
		if got := string(res.Rewritten); got != tt.want {
			t.Errorf("TrimBlocks=%v, LStripBlocks=%v:\ngot  %q\nwant %q", tt.opts.TrimBlocks, tt.opts.LStripBlocks, got, tt.want)
		}
	}
}

func TestSyntaxRules_Warnings(t *testing.T) {
	t.Parallel()

	rules := syntaxRules()
	tests := []struct {
		name      string
		ruleID    string
		src       string
		wantCount int
	}{
		{
			name:      "empty cycle warns",
			ruleID:    "empty-cycle-tag",
			src:       "{% cycle %}",
			wantCount: 1,
		},
		{
			name:      "non-empty cycle does not warn",
			ruleID:    "empty-cycle-tag",
			src:       `{% cycle "odd" "even" %}`,
			wantCount: 0,
		},
		{
			name:      "macro duplicate param warns",
			ruleID:    "macro-dup-param",
			src:       "{% macro m(a, b, a) %}{{ a }}{% endmacro %}",
			wantCount: 1,
		},
		{
			name:      "macro unique params do not warn",
			ruleID:    "macro-dup-param",
			src:       "{% macro m(a, b=1) %}{{ a }}{% endmacro %}",
			wantCount: 0,
		},
		{
			name:      "include empty static filename warns",
			ruleID:    "include-empty-with",
			src:       `{% include "" %}`,
			wantCount: 1,
		},
		{
			name:      "include non-empty static filename does not warn",
			ruleID:    "include-empty-with",
			src:       `{% include "header.html" %}`,
			wantCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o := Options{OnlyRules: []string{tt.ruleID}, IncludeWarnings: true, Verify: false}
			res := runRules(t, rules, o, ModeSafe, nil, tt.src)
			if len(res.Warnings) != tt.wantCount {
				t.Fatalf("Warnings = %d (%+v), want %d", len(res.Warnings), res.Warnings, tt.wantCount)
			}
			for _, w := range res.Warnings {
				if w.RuleID != tt.ruleID {
					t.Errorf("warning RuleID = %q, want %q", w.RuleID, tt.ruleID)
				}
			}
		})
	}
}

func TestExprRules_RewritesAndIdempotency(t *testing.T) {
	t.Parallel()

	rules := exprRules()
	opts := Options{Autoescape: true, IncludeWarnings: true, Verify: true}

	tests := []struct {
		name         string
		ruleID       string
		mode         Mode
		prompt       PromptFunc
		src          string
		want         string
		wantChanged  bool
		checkIdempot bool
	}{
		// EXPR-02: rhs-not-parens
		{
			name:         "rhs not in equality",
			ruleID:       "rhs-not-parens",
			mode:         ModeSafe,
			src:          "{% if a == not b %}x{% endif %}",
			want:         "{% if a == (not b) %}x{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "rhs bang in inequality",
			ruleID:       "rhs-not-parens",
			mode:         ModeSafe,
			src:          "{% if a != !b %}x{% endif %}",
			want:         "{% if a != (!b) %}x{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "rhs not in membership",
			ruleID:       "rhs-not-parens",
			mode:         ModeSafe,
			src:          "{% if a in not b %}x{% endif %}",
			want:         "{% if a in (not b) %}x{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "rhs not before additive preserves v6 term binding",
			ruleID:       "rhs-not-parens",
			mode:         ModeSafe,
			src:          "{% if a == not b + c %}x{% endif %}",
			want:         "{% if a == (not b) + c %}x{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "rhs not in arithmetic addition",
			ruleID:       "rhs-not-parens",
			mode:         ModeSafe,
			src:          "{{ 1 + not a }}",
			want:         "{{ 1 + (not a) }}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "not in operator is not rhs-not",
			ruleID:       "rhs-not-parens",
			mode:         ModeSafe,
			src:          "{% if a not in b %}x{% endif %}",
			want:         "{% if a not in b %}x{% endif %}",
			wantChanged:  false,
			checkIdempot: true,
		},
		{
			name:         "already parenthesized rhs not unchanged",
			ruleID:       "rhs-not-parens",
			mode:         ModeSafe,
			src:          "{% if a == (not b) %}x{% endif %}",
			want:         "{% if a == (not b) %}x{% endif %}",
			wantChanged:  false,
			checkIdempot: true,
		},

		// EXPR-01: and-or-precedence
		{
			name:         "a and b or c compat",
			ruleID:       "and-or-precedence",
			mode:         ModeCompat,
			src:          "{% if a and b or c %}x{% endif %}",
			want:         "{% if a and (b or c) %}x{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "a and b or c v8",
			ruleID:       "and-or-precedence",
			mode:         ModeV8,
			src:          "{% if a and b or c %}x{% endif %}",
			want:         "{% if (a and b) or c %}x{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "a or b and c or d compat minimal parens",
			ruleID:       "and-or-precedence",
			mode:         ModeCompat,
			src:          "{% if a or b and c or d %}x{% endif %}",
			want:         "{% if a or b and (c or d) %}x{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "a and b and c or d compat minimal parens",
			ruleID:       "and-or-precedence",
			mode:         ModeCompat,
			src:          "{% if a and b and c or d %}x{% endif %}",
			want:         "{% if a and b and (c or d) %}x{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "a and b or c and d or e nested compat parens",
			ruleID:       "and-or-precedence",
			mode:         ModeCompat,
			src:          "{% if a and b or c and d or e %}x{% endif %}",
			want:         "{% if a and (b or c and (d or e)) %}x{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "a and b or c and d or e v8 wraps each and run",
			ruleID:       "and-or-precedence",
			mode:         ModeV8,
			src:          "{% if a and b or c and d or e %}x{% endif %}",
			want:         "{% if (a and b) or (c and d) or e %}x{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "symbol operators && and || compat",
			ruleID:       "and-or-precedence",
			mode:         ModeCompat,
			src:          "{% if a && b || c %}x{% endif %}",
			want:         "{% if a && (b || c) %}x{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "a or b and c unchanged (same in v6 and v8)",
			ruleID:       "and-or-precedence",
			mode:         ModeCompat,
			src:          "{% if a or b and c %}x{% endif %}",
			want:         "{% if a or b and c %}x{% endif %}",
			wantChanged:  false,
			checkIdempot: true,
		},
		{
			name:         "pure and / pure or chains unchanged",
			ruleID:       "and-or-precedence",
			mode:         ModeCompat,
			src:          "{% if a and b and c %}{% elif d or e or f %}x{% endif %}",
			want:         "{% if a and b and c %}{% elif d or e or f %}x{% endif %}",
			wantChanged:  false,
			checkIdempot: true,
		},

		// EXPR-03: not-precedence
		{
			name:         "not x in y compat",
			ruleID:       "not-precedence",
			mode:         ModeCompat,
			src:          "{% if not x in y %}ok{% endif %}",
			want:         "{% if (not x) in y %}ok{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "not x in y v8 rewrites to x not in y",
			ruleID:       "not-precedence",
			mode:         ModeV8,
			src:          "{% if not x in y %}ok{% endif %}",
			want:         "{% if x not in y %}ok{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "bang x in y v8 parenthesizes inner",
			ruleID:       "not-precedence",
			mode:         ModeV8,
			src:          "{% if !x in y %}ok{% endif %}",
			want:         "{% if !(x in y) %}ok{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "not a == b compat",
			ruleID:       "not-precedence",
			mode:         ModeCompat,
			src:          "{% if not a == b %}ok{% endif %}",
			want:         "{% if (not a) == b %}ok{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "not a == b v8",
			ruleID:       "not-precedence",
			mode:         ModeV8,
			src:          "{% if not a == b %}ok{% endif %}",
			want:         "{% if not (a == b) %}ok{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "not a + b + c compat binds to leftmost term",
			ruleID:       "not-precedence",
			mode:         ModeCompat,
			src:          "{{ not a + b + c }}",
			want:         "{{ (not a) + b + c }}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "not a + b v8",
			ruleID:       "not-precedence",
			mode:         ModeV8,
			src:          "{{ not a + b }}",
			want:         "{{ not (a + b) }}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "already parenthesized not (a == b) and x not in y unchanged",
			ruleID:       "not-precedence",
			mode:         ModeCompat,
			src:          "{% if not (a == b) and x not in y and not z %}ok{% endif %}",
			want:         "{% if not (a == b) and x not in y and not z %}ok{% endif %}",
			wantChanged:  false,
			checkIdempot: true,
		},

		// EXPR-04: chained-comparison
		{
			name:         "a < b < c compat",
			ruleID:       "chained-comparison",
			mode:         ModeCompat,
			src:          "{% if a < b < c %}ok{% endif %}",
			want:         "{% if a < (b < c)|integer %}ok{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "3-link chain compat right-associative",
			ruleID:       "chained-comparison",
			mode:         ModeCompat,
			src:          "{% if a < b < c < d %}ok{% endif %}",
			want:         "{% if a < (b < (c < d)|integer)|integer %}ok{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "a == b in c compat",
			ruleID:       "chained-comparison",
			mode:         ModeCompat,
			src:          "{% if is_admin == \"admin\" in roles %}ok{% endif %}",
			want:         "{% if is_admin == (\"admin\" in roles) %}ok{% endif %}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "a < b < c v8 keeps unchanged",
			ruleID:       "chained-comparison",
			mode:         ModeV8,
			src:          "{% if a < b < c %}ok{% endif %}",
			want:         "{% if a < b < c %}ok{% endif %}",
			wantChanged:  false,
			checkIdempot: false,
		},

		// EXPR-05: and-or-return-value
		{
			name:         "variable output a or b compat uses yesno True,False,False",
			ruleID:       "and-or-return-value",
			mode:         ModeCompat,
			src:          "{{ a or b }}",
			want:         `{{ (a or b)|yesno:"True,False,False" }}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "parenthesized variable output (a or b) compat avoids double parens",
			ruleID:       "and-or-return-value",
			mode:         ModeCompat,
			src:          "{{ (a or b) }}",
			want:         `{{ (a or b)|yesno:"True,False,False" }}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "set x = a or b compat produces real bool",
			ruleID:       "and-or-return-value",
			mode:         ModeCompat,
			src:          "{% set x = a or b %}",
			want:         `{% set x = ((a or b)|yesno:"1,," == "1") %}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "with x=a and b compat produces real bool",
			ruleID:       "and-or-return-value",
			mode:         ModeCompat,
			src:          "{% with x=a and b %}{{ x }}{% endwith %}",
			want:         `{% with x=((a and b)|yesno:"1,," == "1") %}{{ x }}{% endwith %}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "comparison against (a or b) in if condition triggers",
			ruleID:       "and-or-return-value",
			mode:         ModeCompat,
			src:          "{% if (a or b) == true %}ok{% endif %}",
			want:         `{% if ((a or b)|yesno:"1,," == "1") == true %}ok{% endif %}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "not (a or b) in variable output triggers bool coercion",
			ruleID:       "and-or-return-value",
			mode:         ModeCompat,
			src:          "{{ not (a or b) }}",
			want:         `{{ not ((a or b)|yesno:"1,," == "1") }}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "firstof, cycle, call arg, and filter base trigger",
			ruleID:       "and-or-return-value",
			mode:         ModeCompat,
			src:          `{% firstof a or b %}{% cycle a and b %}{{ fn(a or b) }}{{ (a or b)|lower }}`,
			want:         `{% firstof ((a or b)|yesno:"1,," == "1") %}{% cycle ((a and b)|yesno:"1,," == "1") %}{{ fn(((a or b)|yesno:"1,," == "1")) }}{{ ((a or b)|yesno:"1,," == "1")|lower }}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "3-arg yesno on (a or b) still triggers because nil maps to maybe",
			ruleID:       "and-or-return-value",
			mode:         ModeCompat,
			src:          `{{ (a or b)|yesno:"yes,no,maybe" }}`,
			want:         `{{ ((a or b)|yesno:"1,," == "1")|yesno:"yes,no,maybe" }}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "if condition and provably bool expressions do not trigger",
			ruleID:       "and-or-return-value",
			mode:         ModeCompat,
			src:          "{% if a or b %}{% elif (c and d) or e %}{{ x == 1 or y == 2 }}{{ true and false }}{% endif %}",
			want:         "{% if a or b %}{% elif (c and d) or e %}{{ x == 1 or y == 2 }}{{ true and false }}{% endif %}",
			wantChanged:  false,
			checkIdempot: true,
		},
		{
			name:         "variable output v8 keeps unchanged",
			ruleID:       "and-or-return-value",
			mode:         ModeV8,
			src:          "{{ a or b }}",
			want:         "{{ a or b }}",
			wantChanged:  false,
			checkIdempot: false,
		},

		// EXPR-06: unary-minus-filter
		{
			name:         "negative int literal with filter compat",
			ruleID:       "unary-minus-filter",
			mode:         ModeCompat,
			src:          "{{ -5|add:10 }}",
			want:         "{{ -(5|add:10) }}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "negative float literal with filter compat",
			ruleID:       "unary-minus-filter",
			mode:         ModeCompat,
			src:          "{{ -1.5|floatformat:1 }}",
			want:         "{{ -(1.5|floatformat:1) }}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "parenthesized (-5)|add:10 and -x|add:10 unchanged",
			ruleID:       "unary-minus-filter",
			mode:         ModeCompat,
			src:          "{{ (-5)|add:10 }}{{ -x|add:10 }}{{ -(5|add:10) }}{{ -5 + 10 }}",
			want:         "{{ (-5)|add:10 }}{{ -x|add:10 }}{{ -(5|add:10) }}{{ -5 + 10 }}",
			wantChanged:  false,
			checkIdempot: true,
		},

		// EXPR-07: unary-plus
		{
			name:         "unary plus on string, bool, and filtered float removed",
			ruleID:       "unary-plus",
			mode:         ModeSafe,
			src:          `{{ +"str" }}{{ +true }}{{ +false }}{{ +1.5|floatformat:1 }}`,
			want:         `{{ "str" }}{{ true }}{{ false }}{{ 1.5|floatformat:1 }}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "unary plus on plain numeric literal untouched",
			ruleID:       "unary-plus",
			mode:         ModeSafe,
			src:          "{{ +5 }}{{ +2 ^ 2 }}",
			want:         "{{ +5 }}{{ +2 ^ 2 }}",
			wantChanged:  false,
			checkIdempot: true,
		},

		// EXPR-08: ordered-string-comparison
		{
			name:         "two string literals compat integer",
			ruleID:       "ordered-string-comparison",
			mode:         ModeCompat,
			src:          `{% if "10" > "9" %}ok{% endif %}`,
			want:         `{% if "10"|integer > "9"|integer %}ok{% endif %}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "two string literals compat float",
			ruleID:       "ordered-string-comparison",
			mode:         ModeAsk,
			prompt:       selectChoiceByKey(ChoiceCompatFloat),
			src:          `{% if "3.5" > "3.1" %}ok{% endif %}`,
			want:         `{% if "3.5"|float > "3.1"|float %}ok{% endif %}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "mixed string literal and number skips numeric literal",
			ruleID:       "ordered-string-comparison",
			mode:         ModeCompat,
			src:          `{% if "5" < 9 %}ok{% endif %}`,
			want:         `{% if "5"|integer < 9 %}ok{% endif %}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "compound additive expression wrapped before |integer",
			ruleID:       "ordered-string-comparison",
			mode:         ModeCompat,
			src:          `{% if a + b > "0" %}ok{% endif %}`,
			want:         `{% if (a + b)|integer > "0"|integer %}ok{% endif %}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "string-returning filter vs already-integer operand",
			ruleID:       "ordered-string-comparison",
			mode:         ModeCompat,
			src:          `{% if x|floatformat:1 > y|integer %}ok{% endif %}`,
			want:         `{% if x|floatformat:1|integer > y|integer %}ok{% endif %}`,
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "numeric and forloop/length comparisons untouched",
			ruleID:       "ordered-string-comparison",
			mode:         ModeCompat,
			src:          `{% if 10 > 9 and forloop.Counter <= 5 and items|length > 0 %}ok{% endif %}`,
			want:         `{% if 10 > 9 and forloop.Counter <= 5 and items|length > 0 %}ok{% endif %}`,
			wantChanged:  false,
			checkIdempot: true,
		},

		// EXPR-10: div-mod-zero-float
		{
			name:         "float modulo int compat",
			ruleID:       "div-mod-zero-float",
			mode:         ModeCompat,
			src:          "{{ 5.5 % 2 }}",
			want:         "{{ 5.5|integer % 2 }}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "float modulo float compat",
			ruleID:       "div-mod-zero-float",
			mode:         ModeCompat,
			src:          "{{ 5.5 % 2.5 }}",
			want:         "{{ 5.5|integer % 2.5|integer }}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "signed negative float modulo compat wraps signed literal to avoid unary-minus-filter",
			ruleID:       "div-mod-zero-float",
			mode:         ModeCompat,
			src:          "{{ -5.5 % 2 }}",
			want:         "{{ (-5.5)|integer % 2 }}",
			wantChanged:  true,
			checkIdempot: true,
		},
		{
			name:         "integer modulo unchanged",
			ruleID:       "div-mod-zero-float",
			mode:         ModeCompat,
			src:          "{{ 5 % 2 }}",
			want:         "{{ 5 % 2 }}",
			wantChanged:  false,
			checkIdempot: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o := opts
			o.OnlyRules = []string{tt.ruleID}
			res := runRules(t, rules, o, tt.mode, tt.prompt, tt.src)
			if string(res.Rewritten) != tt.want {
				t.Errorf("got %q, want %q", string(res.Rewritten), tt.want)
			}
			if res.Changed != tt.wantChanged {
				t.Errorf("Changed = %v, want %v", res.Changed, tt.wantChanged)
			}
			if tt.checkIdempot {
				checkMode := tt.mode
				if checkMode == ModeAsk {
					checkMode = ModeCompat
				}
				assertRulesIdempotent(t, rules, o, checkMode, res.Rewritten)
			}
		})
	}
}

func TestExprRules_Warnings(t *testing.T) {
	t.Parallel()

	rules := exprRules()
	tests := []struct {
		name      string
		ruleID    string
		src       string
		wantCount int
	}{
		// unary-plus warn on dynamic expr
		{
			name:      "unary plus on variable warns",
			ruleID:    "unary-plus",
			src:       "{{ +x }}",
			wantCount: 1,
		},
		{
			name:      "unary plus on numeric power does not warn",
			ruleID:    "unary-plus",
			src:       "{{ +2 ^ 2 }}",
			wantCount: 0,
		},

		// ordered-string-comparison dynamic vs numeric literal warn
		{
			name:      "dynamic var vs numeric literal warns",
			ruleID:    "ordered-string-comparison",
			src:       "{% if x > 0 %}ok{% endif %}",
			wantCount: 1,
		},
		{
			name:      "forloop and length filters vs numeric literal do not warn",
			ruleID:    "ordered-string-comparison",
			src:       "{% if forloop.Counter > 0 and items|length >= 1 and n|integer < 5 and s|wordcount > 2 and v|add:1 > 0 %}ok{% endif %}",
			wantCount: 0,
		},

		// div-mod-zero-float literal zero warn
		{
			name:      "division and modulo by zero warn",
			ruleID:    "div-mod-zero-float",
			src:       "{{ a / 0 }}{{ b % 0.0 }}",
			wantCount: 2,
		},
		{
			name:      "division by non-zero does not warn",
			ruleID:    "div-mod-zero-float",
			src:       "{{ a / 2 }}{{ b % 3 }}",
			wantCount: 0,
		},

		// range-var-shadow
		{
			name:      "unbound range variable warns",
			ruleID:    "range-var-shadow",
			src:       `{% if range %}{{ range|default:"all" }}{% endif %}`,
			wantCount: 2,
		},
		{
			name:      "range() builtin call does not warn",
			ruleID:    "range-var-shadow",
			src:       "{% for i in range(5) %}{{ i }}{% endfor %}",
			wantCount: 0,
		},
		{
			name:      "locally bound range variable does not warn",
			ruleID:    "range-var-shadow",
			src:       "{% set range = 10 %}{{ range }}{% with range=5 %}{{ range }}{% endwith %}",
			wantCount: 0,
		},
		{
			name:      "for-loop bound range does not warn inside body but warns after loop",
			ruleID:    "range-var-shadow",
			src:       "{% for range in items %}{{ range }}{% endfor %}{{ range }}",
			wantCount: 1,
		},

		// string-index-ascii
		{
			name:      "dot-index and bracket-index compared to int literal warn",
			ruleID:    "string-index-ascii",
			src:       "{% if word.0 == 104 or word[1] >= 65 or 97 != s.0 %}ok{% endif %}",
			wantCount: 3,
		},
		{
			name:      "indexing variable bound to string literal warns when not compared to string",
			ruleID:    "string-index-ascii",
			src:       `{% set s = "hello" %}{{ s.0 }}{% with t="world" %}{{ t[0] }}{% endwith %}`,
			wantCount: 2,
		},
		{
			name:      "indexing compared to string literal does not warn",
			ruleID:    "string-index-ascii",
			src:       `{% set s = "hello" %}{% if word.0 == "h" and s.0 == "h" %}ok{% endif %}`,
			wantCount: 0,
		},
		{
			name:      "with string binding does not leak after endwith",
			ruleID:    "string-index-ascii",
			src:       `{% with s="hello" %}{{ s.0 == "h" }}{% endwith %}{{ s.0 }}`,
			wantCount: 0,
		},

		// pongo2-meta-update
		{
			name:      "pongo2.Update call warns",
			ruleID:    "pongo2-meta-update",
			src:       "{{ pongo2.Update(ctx) }}",
			wantCount: 1,
		},
		{
			name:      "pongo2.version read does not warn",
			ruleID:    "pongo2-meta-update",
			src:       "{{ pongo2.version }}",
			wantCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			o := Options{OnlyRules: []string{tt.ruleID}, IncludeWarnings: true, Verify: false}
			res := runRules(t, rules, o, ModeSafe, nil, tt.src)
			if len(res.Warnings) != tt.wantCount {
				t.Fatalf("Warnings = %d (%+v), want %d", len(res.Warnings), res.Warnings, tt.wantCount)
			}
			for _, w := range res.Warnings {
				if w.RuleID != tt.ruleID {
					t.Errorf("warning RuleID = %q, want %q", w.RuleID, tt.ruleID)
				}
			}
		})
	}
}

func TestWhitespaceRules(t *testing.T) {
	t.Parallel()

	rules := whitespaceRules()

	t.Run("inactive when neither TrimBlocks nor LStripBlocks is set", func(t *testing.T) {
		t.Parallel()
		src := "{% extends \"base.html\" %}\r\n{% import \"m.html\" fn %}\r\n{# note #}\r\n{% verbatim %}x{% endverbatim %}\r\n"
		res := runRules(t, rules, Options{IncludeWarnings: true}, ModeCompat, nil, src)
		if len(res.Warnings) != 0 || res.Changed {
			t.Errorf("got %d warnings (changed=%v), want 0 and unchanged", len(res.Warnings), res.Changed)
		}
	})

	t.Run("warns on comments and verbatim when TrimBlocks or LStripBlocks enabled without emitting plus markers", func(t *testing.T) {
		t.Parallel()
		src := "{# comment #}\n{% verbatim %}{{ a and b or c }}{% endverbatim %}\n"
		for _, opts := range []Options{
			{TrimBlocks: true, IncludeWarnings: true, Verify: true},
			{LStripBlocks: true, IncludeWarnings: true, Verify: true},
		} {
			res := runRules(t, rules, opts, ModeCompat, nil, src)
			if res.Changed {
				t.Fatalf("whitespace rules must not rewrite template; got %q", string(res.Rewritten))
			}
			if len(res.Warnings) != 2 {
				t.Fatalf("Warnings = %d (%+v), want 2", len(res.Warnings), res.Warnings)
			}
			for _, w := range res.Warnings {
				if w.RuleID != "whitespace-comments-verbatim" {
					t.Errorf("RuleID = %q, want whitespace-comments-verbatim", w.RuleID)
				}
			}
		}
	})

	t.Run("warns on extends, import, and CRLF with block tags", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name      string
			src       string
			wantCount int
		}{
			{
				name:      "extends warns",
				src:       `{% extends "base.html" %}` + "\n",
				wantCount: 1,
			},
			{
				name:      "import warns",
				src:       `{% import "macros.html" btn %}` + "\n",
				wantCount: 1,
			},
			{
				name:      "CRLF with block tag warns",
				src:       "{% if ok %}\r\nhi\r\n{% endif %}\r\n",
				wantCount: 1,
			},
			{
				name:      "CRLF with plain text and variable only does not warn",
				src:       "hello {{ name }}\r\nworld\r\n",
				wantCount: 0,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				opts := Options{
					TrimBlocks:      true,
					IncludeWarnings: true,
					OnlyRules:       []string{"whitespace-extends-import"},
				}
				res := runRules(t, rules, opts, ModeCompat, nil, tc.src)
				if len(res.Warnings) != tc.wantCount {
					t.Errorf("Warnings = %d (%+v), want %d", len(res.Warnings), res.Warnings, tc.wantCount)
				}
			})
		}
	})
}

func TestOpaqueRegionsExcluded(t *testing.T) {
	t.Parallel()

	reg := allSyntaxExprWhitespaceRegistry()
	src := strings.Join([]string{
		`{% verbatim %}{#--- keep ---#}{% filter %}x{% endfilter %}{% if a and b or not c == not d %}{{ -5|add:10 }}{{ range }}{{ pongo2.Update(x) }}{% endif %}{% endverbatim %}`,
		`{% comment %}{#--- keep ---#}{% firstof %}{% if a and b or c %}{{ "10" > "9" }}{% endif %}{% endcomment %}`,
		`{# inside comment: {% filter %} {{ a and b or c }} {{ range }} #}`,
	}, "\n")

	eng, err := NewEngine(reg, Options{Autoescape: true, IncludeWarnings: true, Verify: true}, ModeCompat, nil)
	if err != nil {
		t.Fatalf("NewEngine error: %v", err)
	}
	res, err := eng.Process("opaque.html", []byte(src))
	if err != nil {
		t.Fatalf("Process error: %v", err)
	}
	if res.Changed {
		t.Errorf("opaque regions were modified:\ngot:  %q\nwant: %q", string(res.Rewritten), src)
	}
	if len(res.Applied) != 0 || len(res.Warnings) != 0 {
		t.Errorf("unexpected findings inside opaque regions: applied=%+v warnings=%+v", res.Applied, res.Warnings)
	}
}

func TestNestedRuleCompositions(t *testing.T) {
	t.Parallel()

	reg := allSyntaxExprWhitespaceRegistry()
	opts := Options{Autoescape: true, IncludeWarnings: true, Verify: true}

	tests := []struct {
		name   string
		mode   Mode
		prompt PromptFunc
		src    string
		want   string
	}{
		{
			name: "and-or + not-precedence compat",
			mode: ModeCompat,
			src:  "{% if a and b or not c in d %}ok{% endif %}",
			want: "{% if a and (b or (not c) in d) %}ok{% endif %}",
		},
		{
			name: "and-or + not-precedence v8",
			mode: ModeV8,
			src:  "{% if a and b or not c in d %}ok{% endif %}",
			want: "{% if (a and b) or c not in d %}ok{% endif %}",
		},
		{
			name: "rhs-not + and-or compat",
			mode: ModeCompat,
			src:  "{% if a == not b and c or d %}ok{% endif %}",
			want: "{% if a == (not b) and (c or d) %}ok{% endif %}",
		},
		{
			name: "rhs-not + and-or v8",
			mode: ModeV8,
			src:  "{% if a == not b and c or d %}ok{% endif %}",
			want: "{% if (a == (not b) and c) or d %}ok{% endif %}",
		},
		{
			name: "and-or-precedence + and-or-return-value in variable output compat",
			mode: ModeCompat,
			src:  "{{ a and b or c }}",
			want: `{{ (a and (b or c))|yesno:"True,False,False" }}`,
		},
		{
			name: "and-or-precedence + and-or-return-value in set compat",
			mode: ModeCompat,
			src:  "{% set x = a and b or c %}",
			want: `{% set x = ((a and (b or c))|yesno:"1,," == "1") %}`,
		},
		{
			name: "not-precedence + and-or-return-value compat",
			mode: ModeCompat,
			src:  "{% if not (a or b) == false %}ok{% endif %}",
			want: `{% if (not ((a or b)|yesno:"1,," == "1")) == false %}ok{% endif %}`,
		},
		{
			name: "rhs-not + chained-comparison compat",
			mode: ModeCompat,
			src:  "{% if a == not b in c %}ok{% endif %}",
			want: "{% if a == ((not b) in c) %}ok{% endif %}",
		},
		{
			name: "chained-comparison + ordered-string-comparison compat",
			mode: ModeCompat,
			src:  `{% if "1" < x < "9" %}ok{% endif %}`,
			want: `{% if "1"|integer < (x|integer < "9"|integer)|integer %}ok{% endif %}`,
		},
		{
			name: "empty filter + inner rhs-not + endfilter extra args converges cleanly",
			mode: ModeCompat,
			src:  "{% filter %}{% if a == not b %}ok{% endif %}{% endfilter extra %}",
			want: "{% if a == (not b) %}ok{% endif %}",
		},
		{
			name: "move elif before else + fix inner and-or expression across passes",
			mode: ModeAsk,
			prompt: func(_ string, _ *syntax.Document, f Finding) (Decision, error) {
				target := ChoiceCompat
				if f.RuleID == "if-branch-order" {
					target = ChoiceMoveBeforeElse
				}
				return selectChoiceByKey(target)("", nil, f)
			},
			src:  "{% if a %}A{% else %}B{% elif c and d or e %}C{% endif %}",
			want: "{% if a %}A{% elif c and (d or e) %}C{% else %}B{% endif %}",
		},
		{
			name: "signed float mod + all expr rules stays idempotent without triggering unary-minus-filter",
			mode: ModeCompat,
			src:  "{{ -5.5 % 2 }}",
			want: "{{ (-5.5)|integer % 2 }}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			eng, err := NewEngine(reg, opts, tt.mode, tt.prompt)
			if err != nil {
				t.Fatalf("NewEngine error: %v", err)
			}
			res, err := eng.Process("nested.html", []byte(tt.src))
			if err != nil {
				t.Fatalf("Process(%q) error: %v", tt.src, err)
			}
			if string(res.Rewritten) != tt.want {
				t.Fatalf("got  %q\nwant %q", string(res.Rewritten), tt.want)
			}

			// Verify full-registry idempotency for compat/auto outputs.
			if tt.mode == ModeCompat {
				eng2, err := NewEngine(reg, opts, ModeCompat, nil)
				if err != nil {
					t.Fatalf("NewEngine 2nd pass error: %v", err)
				}
				res2, err := eng2.Process("nested.html", res.Rewritten)
				if err != nil {
					t.Fatalf("2nd pass Process(%q) error: %v", string(res.Rewritten), err)
				}
				if res2.Changed || len(res2.Applied) != 0 {
					t.Errorf("2nd pass not idempotent: got %q (applied=%+v)", string(res2.Rewritten), res2.Applied)
				}
			}
		})
	}
}

func TestLivePongo2V8Execution(t *testing.T) {
	t.Parallel()

	reg := allSyntaxExprWhitespaceRegistry()
	opts := Options{Autoescape: true, Verify: true}

	tests := []struct {
		name   string
		mode   Mode
		prompt PromptFunc
		src    string
		ctx    pongo2.Context
		extras map[string]string
		want   string
	}{
		{
			name: "and-or compat preserves v6 false and true or true == False",
			mode: ModeCompat,
			src:  "{{ false and true or true }}",
			want: "False",
		},
		{
			name: "and-or v8 evaluates false and true or true == True",
			mode: ModeV8,
			src:  "{{ false and true or true }}",
			want: "True",
		},
		{
			name: "and-or nested compat preserves v6 right-assoc",
			mode: ModeCompat,
			src:  "{% if false and true or true and false or true %}yes{% else %}no{% endif %}",
			want: "no",
		},
		{
			name: "and-or nested v8 evaluates standard precedence",
			mode: ModeV8,
			src:  "{% if false and true or true and false or true %}yes{% else %}no{% endif %}",
			want: "yes",
		},
		{
			name: "rhs-not auto-fix executes cleanly in v8",
			mode: ModeCompat,
			src:  "{% if a == not b and x == not y + 1 %}yes{% else %}no{% endif %}",
			ctx:  pongo2.Context{"a": true, "b": false, "x": 2, "y": 0},
			want: "yes",
		},
		{
			name: "not-precedence compat preserves (not a) == b",
			mode: ModeCompat,
			src:  "{% if not a == b %}yes{% else %}no{% endif %}",
			ctx:  pongo2.Context{"a": 1, "b": 2},
			want: "no",
		},
		{
			name: "not-precedence v8 evaluates not (a == b)",
			mode: ModeV8,
			src:  "{% if not a == b %}yes{% else %}no{% endif %}",
			ctx:  pongo2.Context{"a": 1, "b": 2},
			want: "yes",
		},
		{
			name: "not x in y compat preserves (not x) in y",
			mode: ModeCompat,
			src:  "{% if not x in y %}yes{% else %}no{% endif %}",
			ctx:  pongo2.Context{"x": true, "y": []bool{true, false}},
			want: "yes",
		},
		{
			name: "not x in y v8 evaluates x not in y",
			mode: ModeV8,
			src:  "{% if not x in y %}yes{% else %}no{% endif %}",
			ctx:  pongo2.Context{"x": true, "y": []bool{true, false}},
			want: "no",
		},
		{
			name: "not 0 + 1 compat yields 2, matching v6",
			mode: ModeCompat,
			src:  "{{ not 0 + 1 }}",
			want: "2",
		},
		{
			name: "chained comparison compat preserves v6 right-assoc",
			mode: ModeCompat,
			src:  "{{ false == false == false }}",
			want: "False",
		},
		{
			name: "chained comparison v8 evaluates Python chaining",
			mode: ModeV8,
			src:  "{{ false == false == false }}",
			want: "True",
		},
		{
			name: "and-or-return-value variable output compat renders True/False for ints and nil",
			mode: ModeCompat,
			src:  `{{ 5 or "" }}|{{ 0 or "" }}|{{ missing or 0 }}`,
			want: "True|False|False",
		},
		{
			name: "and-or-return-value variable output v8 renders winning operand",
			mode: ModeV8,
			src:  `{{ 5 or "" }}|{{ 0 or "fb" }}`,
			want: "5|fb",
		},
		{
			name: "and-or-return-value set compat yields real Go bool",
			mode: ModeCompat,
			src:  `{% set x = 5 or "" %}{% set y = 0 or "" %}{% if x == true and y == false %}real-bool{% else %}other{% endif %}`,
			want: "real-bool",
		},
		{
			name: "and-or-return-value not (5 or '') compat yields False instead of int 0",
			mode: ModeCompat,
			src:  `{{ not (5 or "") }}`,
			want: "False",
		},
		{
			name: "unary-minus-filter compat yields -15",
			mode: ModeCompat,
			src:  "{{ -5|add:10 }}",
			want: "-15",
		},
		{
			name: "unary-minus-filter v8 yields 5",
			mode: ModeV8,
			src:  "{{ -5|add:10 }}",
			want: "5",
		},
		{
			name: "unary-plus auto-fix renders cleanly in v8.0.1",
			mode: ModeSafe,
			src:  `{{ +"hi" }}|{{ +true }}|{{ +1.5|floatformat:1 }}`,
			want: "hi|True|1.5",
		},
		{
			name: "ordered-string-comparison compat integer preserves numeric order",
			mode: ModeCompat,
			src:  `{{ "10" > "9" }}|{{ "5" < 9 }}`,
			want: "True|True",
		},
		{
			name:   "ordered-string-comparison compat-float preserves fractional order",
			mode:   ModeAsk,
			prompt: selectChoiceByKey(ChoiceCompatFloat),
			src:    `{{ "3.5" > "3.1" }}`,
			want:   "True",
		},
		{
			name: "ordered-string-comparison v8 uses lexical/strict comparison",
			mode: ModeV8,
			src:  `{{ "10" > "9" }}|{{ "5" < 9 }}`,
			want: "False|False",
		},
		{
			name: "div-mod-zero-float compat truncates operands like v6",
			mode: ModeCompat,
			src:  "{{ 5.5 % 2 }}|{{ 5.5 % 2.5 }}|{{ -5.5 % 2 }}",
			want: "1|1|-1",
		},
		{
			name: "div-mod-zero-float v8 uses math.Mod",
			mode: ModeV8,
			src:  "{{ 5.5 % 2 }}|{{ 5.5 % 2.5 }}",
			want: "1.500000|0.500000",
		},
		{
			name: "syntax fixes compile and render in live v8",
			mode: ModeCompat,
			src: strings.Join([]string{
				`{#--- banner ---#}`,
				`{% filter %}ok{% endfilter %}`,
				`{% filter upper| %}hi{% endfilter upper %}`,
				`{% firstof %}`,
				`{% if false %}A{% else %}B{% elif true %}C{% endif %}`,
				`{% autoescape on %}{{ "<b>" }}{% endautoescape off %}`,
				`{% spaceless %} <i>x</i> {% endspaceless extra %}`,
				`{% include "part.html" with %}`,
				`{% include "part.html" with only %}`,
				`{% import "lib.html" greet, %}{{ greet() }}`,
			}, "|"),
			extras: map[string]string{
				"part.html": "P",
				"lib.html":  "{% macro greet() export %}G{% endmacro %}",
			},
			want: "|ok|HI||B|&lt;b&gt;|<i>x</i>|P|P|G",
		},
		{
			name:   "if-branch-order move-before-else executes moved elif branch",
			mode:   ModeAsk,
			prompt: selectChoiceByKey(ChoiceMoveBeforeElse),
			src:    "{% if false %}A{% else %}B{% elif true %}C{% endif %}",
			want:   "C",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			eng, err := NewEngine(reg, opts, tt.mode, tt.prompt)
			if err != nil {
				t.Fatalf("NewEngine error: %v", err)
			}
			res, err := eng.Process("live.html", []byte(tt.src))
			if err != nil {
				t.Fatalf("Process(%q) error: %v", tt.src, err)
			}
			got := renderInPongo2V8(t, string(res.Rewritten), tt.ctx, tt.extras)
			if got != tt.want {
				t.Errorf("rendered %q (from rewritten %q), want %q", got, string(res.Rewritten), tt.want)
			}
		})
	}
}

// TestExprCompatKeepsV6Output verifies the rewrites of expressions whose value
// changed, and that they render what pongo2 v6.0.0 and v6.1.0 rendered.
func TestExprCompatKeepsV6Output(t *testing.T) {
	t.Parallel()
	ctx := pongo2.Context{"a": 1, "b": 2, "t": true, "fl": 2.5}
	for _, tt := range []struct{ src, want, v6 string }{
		{`{{ 0 >= a == b }}`, `{{ 0 >= (a == b)|integer }}`, `True`},
		{`{{ 0 < a < b }}`, `{{ 0 < (a < b)|integer }}`, `False`},
		{`{{ 3 > 2 > 1 == true }}`, `{{ 3 > (2 > (1 == true)|integer)|integer }}`, `True`},
		{`{{ t == 1 < 2 }}`, `{{ t == (1 < 2) }}`, `True`},
		{`{{ fl > (a == a) }}`, `{{ fl > (a == a)|integer }}`, `True`},
		{`{{ true < 1 }}`, `{{ true|integer < 1 }}`, `True`},
		{`{{ "3" > (a == b) }}`, `{{ "3"|integer > (a == b)|integer }}`, `True`},
		{`{{ fl|float % 2 }}`, `{{ fl|float|integer % 2 }}`, `0`},
		{`{{ (fl + 1.0) % 2 }}`, `{{ (fl + 1.0)|integer % 2 }}`, `1`},
		{`{{ a * 1.5 % 2 }}`, `{{ (a * 1.5)|integer % 2 }}`, `1`},
		{`{{ fl % 3.5 }}`, `{{ fl|integer % 3.5|integer }}`, `2`},
		{`{{ -fl|float % 2 }}`, `{{ (-fl|float)|integer % 2 }}`, `0`},
		{`{% firstof undef fl * 1.0 % 2 a %}`, `{% firstof (undef) (fl * 1.0)|integer % 2 a %}`, `1`},
	} {
		opts := Options{Autoescape: true, Verify: true}
		res := runDefaultEngine(t, opts, ModeCompat, tt.src)
		if got := string(res.Rewritten); got != tt.want {
			t.Errorf("%s:\n got %s\nwant %s", tt.src, got, tt.want)
			continue
		}
		if out := renderInPongo2V8(t, tt.want, ctx, nil); out != tt.v6 {
			t.Errorf("%s renders %q, want the v6 output %q", tt.want, out, tt.v6)
		}
		if again := runDefaultEngine(t, opts, ModeCompat, tt.want); again.Changed {
			t.Errorf("a second run changes %s to %s", tt.want, again.Rewritten)
		}
	}
}

// TestSilentValueChangesAreReported verifies the warnings for changes that can't
// be fixed automatically and that similar templates don't cause any.
func TestSilentValueChangesAreReported(t *testing.T) {
	t.Parallel()
	for ruleID, tests := range map[string]struct{ warn, quiet []string }{
		"float-int-equality": {
			warn: []string{
				`{{ 1.0 == a }}`, `{{ a != 1.0 }}`, `{{ a|float == b }}`, `{{ (a * 2.0) == 2 }}`, `{{ a|float in l }}`,
				`{% ifequal 1.0 a %}x{% endifequal %}`, `{% ifnotequal a|float b %}x{% endifnotequal %}`,
			},
			quiet: []string{
				`{{ 1.5 == a }}`, `{{ a == 1 }}`, `{{ a|float == 1.0 }}`, `{{ a|float > 1 }}`, `{{ 1.0 == "1" }}`, `{{ 1.0 + "x" == a }}`,
				`{% ifequal a 1 %}x{% endifequal %}`,
			},
		},
		"unary-minus-product": {
			warn:  []string{`{{ -a * 2 }}`, `{{ -a * b * 2 }}`, `{{ -a.b / 2 + 1 }}`},
			quiet: []string{`{{ -2 * a }}`, `{{ -a + 2 }}`, `{{ -(a * 2) }}`, `{{ -a|integer * 2 }}`, `{{ 2 * a }}`},
		},
		"for-loop-scope": {
			warn: []string{
				`{% for i in l %}{% for j in l %}{% ifchanged a %}x{% endifchanged %}{% endfor %}{% endfor %}`,
				`{% for i in l %}{% for j in l %}{% ifchanged %}x{% endifchanged %}{% endfor %}{% endfor %}`,
			},
			quiet: []string{
				`{% for i in l %}{% ifchanged a %}x{% endifchanged %}{% endfor %}`,
				`{% for i in l %}{% ifchanged a %}x{% endifchanged %}{% for j in l %}y{% endfor %}{% endfor %}`,
			},
		},
		"escape-double-escape": {
			warn: []string{
				`{% set q = s|escape|slice:":3" %}{{ q }}`, `{% with q=s|e|default:"-" %}{{ q }}{% endwith %}`,
				`{% macro m(q=s|escape|addslashes) %}{{ q }}{% endmacro %}`,
			},
			quiet: []string{`{% set q = s|escape|upper %}{{ q }}`, `{% set q = s|escape|length %}{{ q }}`},
		},
	} {
		for wantWarning, srcs := range map[bool][]string{true: tests.warn, false: tests.quiet} {
			for _, src := range srcs {
				res := runDefaultEngine(t, Options{Autoescape: true, IncludeWarnings: true}, ModeCompat, src)
				if got := slices.ContainsFunc(res.Warnings, func(f Finding) bool { return f.RuleID == ruleID }); got != wantWarning {
					t.Errorf("%s: %s warning = %v, want %v", src, ruleID, got, wantWarning)
				}
			}
		}
	}
}
