package fix

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"

	"github.com/flosch/pongo2/v8"
)

// TestDefaultRegistry_Completeness verifies that DefaultRegistry exposes every
// built-in rule with unique IDs, valid metadata, non-nil checkers, and working
// per-rule and per-category selection/exclusion filters.
func TestDefaultRegistry_Completeness(t *testing.T) {
	t.Parallel()

	reg := DefaultRegistry()
	rules := reg.Rules()
	if len(rules) == 0 {
		t.Fatal("DefaultRegistry() returned no rules")
	}

	validCategories := map[string]bool{
		"syntax":     true,
		"expr":       true,
		"escape":     true,
		"filter":     true,
		"tag":        true,
		"whitespace": true,
	}
	seenIDs := make(map[string]bool, len(rules))
	seenCats := make(map[string]int, len(validCategories))

	for i, r := range rules {
		if r.ID == "" {
			t.Errorf("rule[%d] has empty ID", i)
		}
		if seenIDs[r.ID] {
			t.Errorf("duplicate rule ID %q", r.ID)
		}
		seenIDs[r.ID] = true

		if !validCategories[r.Category] {
			t.Errorf("rule %q has invalid category %q", r.ID, r.Category)
		}
		seenCats[r.Category]++

		switch r.Severity {
		case SeverityAuto, SeverityPrompt, SeverityWarn:
		default:
			t.Errorf("rule %q has invalid severity %v", r.ID, r.Severity)
		}

		if strings.TrimSpace(r.Summary) == "" {
			t.Errorf("rule %q has empty summary", r.ID)
		}
		if r.Check == nil {
			t.Errorf("rule %q has nil Check function", r.ID)
		}

		from := VersionV6
		if r.MinFrom != 0 {
			from = r.MinFrom
		}
		only, err := reg.Select(Options{From: from, OnlyRules: []string{r.ID}})
		if err != nil {
			t.Errorf("Select(OnlyRules=[%q]) error: %v", r.ID, err)
		} else if len(only) != 1 || only[0].ID != r.ID {
			t.Errorf("Select(OnlyRules=[%q]) returned %d rules, want [%q]", r.ID, len(only), r.ID)
		}

		allForVer, err := reg.Select(Options{From: from})
		if err != nil {
			t.Fatalf("Select(From=%v) error: %v", from, err)
		}
		excl, err := reg.Select(Options{From: from, ExcludeRules: []string{r.ID}})
		if err != nil {
			t.Errorf("Select(ExcludeRules=[%q]) error: %v", r.ID, err)
		} else {
			if len(excl) != len(allForVer)-1 {
				t.Errorf("Select(ExcludeRules=[%q]) returned %d rules, want %d", r.ID, len(excl), len(allForVer)-1)
			}
			for _, got := range excl {
				if got.ID == r.ID {
					t.Errorf("excluded rule %q still present in result", r.ID)
				}
			}
		}
	}

	for cat := range validCategories {
		if seenCats[cat] == 0 {
			t.Errorf("category %q has no registered rules", cat)
		}
		got, err := reg.Select(Options{OnlyRules: []string{cat}})
		if err != nil {
			t.Errorf("Select(OnlyRules=[%q]) error: %v", cat, err)
		}
		if len(got) == 0 {
			t.Errorf("Select(OnlyRules=[%q]) returned 0 rules", cat)
		}
	}

	allCats := []string{"syntax", "expr", "escape", "filter", "tag", "whitespace"}
	none, err := reg.Select(Options{ExcludeRules: allCats})
	if err != nil {
		t.Fatalf("Select(ExcludeRules=all categories) error: %v", err)
	}
	if len(none) != 0 {
		t.Errorf("Select(ExcludeRules=all categories) returned %d rules, want 0", len(none))
	}
}

func runDefaultEngine(t *testing.T, opts Options, mode Mode, src string) Result {
	t.Helper()
	eng, err := NewEngine(DefaultRegistry(), opts, mode, nil)
	if err != nil {
		t.Fatalf("NewEngine(%v) error: %v", mode, err)
	}
	res, err := eng.Process("test.html", []byte(src))
	if err != nil {
		t.Fatalf("Process(%v, %q) error: %v", mode, src, err)
	}
	return res
}

func appliedRuleIDs(res Result) []string {
	ids := make([]string, 0, len(res.Applied))
	for _, a := range res.Applied {
		ids = append(ids, a.RuleID)
	}
	return ids
}

// TestDefaultRegistry_CrossRuleComposition exercises high-risk multi-rule
// interactions with all built-in rules active simultaneously under ModeCompat
// and ModeV8, verifying valid v8 output, expected semantics, and idempotency.
func TestDefaultRegistry_CrossRuleComposition(t *testing.T) {
	t.Parallel()

	defaultOpts := Options{Autoescape: true, IncludeWarnings: true, Verify: true}

	tests := []struct {
		name              string
		src               string
		wantCompat        string
		wantV8            string
		wantCompatRules   []string
		forbidCompatRules []string
		forbidV8Rules     []string
		skipV8Mode        bool // set only when prompt rule has no ChoiceV8 alongside an auto fix
		checkPass2Idemp   bool
	}{
		{
			name:            "and-or precedence + return value + add-filter + safe-not-last",
			src:             `{{ a and b or "10"|add:5|safe|upper }}`,
			wantCompat:      `{{ (a and (b or ("10" + 5)|upper|safe))|yesno:"True,False,False" }}`,
			wantV8:          `{{ (a and b) or "10"|add:5|upper }}`,
			wantCompatRules: []string{"and-or-precedence", "and-or-return-value", "add-filter", "safe-not-last"},
			checkPass2Idemp: true,
		},
		{
			name:              "unary-minus-filter with numeric add-filter does not trigger add-filter",
			src:               `{{ -5|add:10 }}`,
			wantCompat:        `{{ -(5|add:10) }}`,
			wantV8:            `{{ -5|add:10 }}`,
			wantCompatRules:   []string{"unary-minus-filter"},
			forbidCompatRules: []string{"add-filter"},
			checkPass2Idemp:   true,
		},
		{
			name:            "unary-minus-filter + string add-filter",
			src:             `{{ -5|add:"px" }}`,
			wantCompat:      `{{ -(5 + "px") }}`,
			wantV8:          `{{ -5|add:"px" }}`,
			wantCompatRules: []string{"unary-minus-filter", "add-filter"},
			checkPass2Idemp: true,
		},
		{
			name:            "unary-minus-filter + chained add-filter + upper",
			src:             `{{ -5|add:"px"|upper }}`,
			wantCompat:      `{{ -((5 + "px")|upper) }}`,
			wantV8:          `{{ -5|add:"px"|upper }}`,
			wantCompatRules: []string{"unary-minus-filter", "add-filter"},
			checkPass2Idemp: true,
		},
		{
			name:            "deprecated-ifequal + and-or-precedence + not-precedence",
			src:             `{% ifequal a and b or not c in d "10" %}yes{% endifequal %}`,
			wantCompat:      `{% ifequal ((a and (b or (not c) in d))|yesno:"1,," == "1") "10" %}yes{% endifequal %}`,
			wantV8:          `{% if ((a and b) or c not in d) == "10" %}yes{% endif %}`,
			wantCompatRules: []string{"and-or-precedence", "and-or-return-value", "not-precedence"},
			checkPass2Idemp: true,
		},
		{
			name:            "rhs-not-parens + and-or-precedence + ordered-string-comparison + if-branch-order",
			src:             `{% if a == not b and c or "10" > "9" %}ok{% elif d %}dead{% else %}e{% elif z %}after-else{% endif %}`,
			wantCompat:      `{% if a == (not b) and (c or "10"|integer > "9"|integer) %}ok{% elif d %}dead{% else %}e{% endif %}`,
			wantV8:          `{% if (a == (not b) and c) or "10" > "9" %}ok{% elif d %}dead{% else %}e{% endif %}`,
			wantCompatRules: []string{"rhs-not-parens", "and-or-precedence", "ordered-string-comparison", "if-branch-order"},
			checkPass2Idemp: true,
		},
		{
			name:            "empty-filter-tag + endtag-extra-args",
			src:             `{% filter %}{% endfilter extra %}`,
			wantCompat:      ``,
			wantV8:          ``,
			wantCompatRules: []string{"empty-filter-tag"},
			checkPass2Idemp: true,
		},
		{
			name:            "filter trailing pipe + endtag-extra-args",
			src:             `{% filter upper| %}body{% endfilter bogus %}`,
			wantCompat:      `{% filter upper %}body{% endfilter %}`,
			wantV8:          `{% filter upper %}body{% endfilter %}`,
			wantCompatRules: []string{"empty-filter-tag", "endtag-extra-args"},
			checkPass2Idemp: true,
		},
		{
			name:              "safe-not-last + linebreaks-autoescape keeps inner safe and appends trailing safe",
			src:               `{{ a|safe|linebreaks|upper }}`,
			wantCompat:        `{{ a|safe|linebreaks|upper|safe }}`,
			wantV8:            `{{ a|linebreaks|upper }}`,
			wantCompatRules:   []string{"safe-not-last"},
			forbidCompatRules: []string{"linebreaks-autoescape"},
			checkPass2Idemp:   true,
		},
		{
			name:              "linebreaks|safe does not trigger safe-not-last or escape-double-escape",
			src:               `{{ x|linebreaks|safe }}`,
			wantCompat:        `{{ x|safe|linebreaks }}`,
			wantV8:            `{{ x|linebreaks }}`,
			wantCompatRules:   []string{"linebreaks-autoescape"},
			forbidCompatRules: []string{"safe-not-last", "escape-double-escape"},
			forbidV8Rules:     []string{"safe-not-last", "escape-double-escape"},
			checkPass2Idemp:   true,
		},
		{
			name:              "bare linebreaks in compat appends |escape without retriggering escape-double-escape",
			src:               `{{ x|linebreaks }}`,
			wantCompat:        `{{ x|safe|linebreaks|escape }}`,
			wantV8:            `{{ x|linebreaks }}`,
			wantCompatRules:   []string{"linebreaks-autoescape"},
			forbidCompatRules: []string{"escape-double-escape"},
			checkPass2Idemp:   true,
		},
		{
			name:            "join-autoescape + and-or precedence and return value in same file",
			src:             "{{ items|join:\"<br>\"|safe }}\n{{ a and b or c }}",
			wantCompat:      "{% autoescape off %}{{ items|join:\"<br>\" }}{% endautoescape %}\n{{ (a and (b or c))|yesno:\"True,False,False\" }}",
			wantV8:          "{% with _sep=\"<br>\"|safe %}{{ items|join:_sep }}{% endwith %}\n{{ (a and b) or c }}",
			wantCompatRules: []string{"join-autoescape", "and-or-precedence", "and-or-return-value"},
			checkPass2Idemp: true,
		},
		{
			name:            "autoescape-propagation + include-empty-with",
			src:             `{% autoescape off %}{% include "part.html" with %}{% endautoescape %}`,
			wantCompat:      `{% autoescape off %}{% autoescape on %}{% include "part.html" %}{% endautoescape %}{% endautoescape %}`,
			wantV8:          `{% autoescape off %}{% include "part.html" %}{% endautoescape %}`,
			wantCompatRules: []string{"autoescape-propagation", "include-empty-with"},
			checkPass2Idemp: true,
		},
		{
			name:            "parenthesized add-filter + safe-not-last",
			src:             `{{ ("10"|add:5)|safe|upper }}`,
			wantCompat:      `{{ ("10" + 5)|upper|safe }}`,
			wantV8:          `{{ ("10"|add:5)|upper }}`,
			wantCompatRules: []string{"add-filter", "safe-not-last"},
			checkPass2Idemp: true,
		},
		{
			name:            "chained filter + add-filter + safe-not-last",
			src:             `{{ a|lower|add:b|safe|upper }}`,
			wantCompat:      `{{ (a|lower + b)|upper|safe }}`,
			wantV8:          `{{ a|lower|add:b|upper }}`,
			wantCompatRules: []string{"add-filter", "safe-not-last"},
			checkPass2Idemp: true,
		},
		{
			name:            "safe-not-last + trailing add-filter keeps entire sum safe",
			src:             `{{ a|safe|add:"!" }}`,
			wantCompat:      `{{ (a + "!")|safe }}`,
			wantV8:          `{{ a|add:"!" }}`,
			wantCompatRules: []string{"safe-not-last", "add-filter"},
			checkPass2Idemp: true,
		},
		{
			name:            "chained-comparison + ordered-string-comparison",
			src:             `{% if a < b < "10" %}x{% endif %}`,
			wantCompat:      `{% if a < (b|integer < "10"|integer)|integer %}x{% endif %}`,
			wantV8:          `{% if a < b < "10" %}x{% endif %}`,
			wantCompatRules: []string{"chained-comparison", "ordered-string-comparison"},
			checkPass2Idemp: true,
		},
		{
			name:            "parenthesized and-or-precedence + and-or-return-value",
			src:             `{{ (a and b or c) }}`,
			wantCompat:      `{{ (a and (b or c))|yesno:"True,False,False" }}`,
			wantV8:          `{{ ((a and b) or c) }}`,
			wantCompatRules: []string{"and-or-precedence", "and-or-return-value"},
			checkPass2Idemp: true,
		},
		{
			name:            "safe-binding + trailing add-filter keeps output escaped",
			src:             `{% set u = user|safe %}{{ u.bio|add:"!" }}`,
			wantCompat:      `{% set u = user %}{{ u.bio + "!" }}`,
			wantV8:          `{% set u = user|safe %}{{ u.bio|add:"!" }}`,
			wantCompatRules: []string{"safe-binding", "add-filter"},
			checkPass2Idemp: true,
		},
		{
			name:            "cycle-autoescape + add-filter keeps full sum safe",
			src:             `{% cycle a|add:b "<b>" %}`,
			wantCompat:      `{% cycle (a + b)|safe "<b>"|safe %}`,
			wantV8:          `{% cycle a|add:b "<b>" %}`,
			wantCompatRules: []string{"add-filter", "cycle-autoescape"},
			checkPass2Idemp: true,
		},
		{
			name:            "ordered-string-comparison + add-filter coerces full sum to integer",
			src:             `{% if a|add:b < "10" %}x{% endif %}`,
			wantCompat:      `{% if (a + b)|integer < "10"|integer %}x{% endif %}`,
			wantV8:          `{% if a|add:b < "10" %}x{% endif %}`,
			wantCompatRules: []string{"add-filter", "ordered-string-comparison"},
			checkPass2Idemp: true,
		},
		{
			name:            "deprecated-ssi with empty filename does not emit invalid empty include",
			src:             `{% ssi "" parsed %}{% custom_tag %}`,
			wantCompat:      `{% ssi "" parsed %}{% custom_tag %}`,
			wantV8:          `{% ssi "" parsed %}{% custom_tag %}`,
			checkPass2Idemp: true,
		},
		{
			name:            "multiple joins in one variable tag allocate distinct separator vars",
			src:             `{% with _sep="keep" %}{{ a|join:"<br>"|safe + b|join:"<hr>"|safe }}{% endwith %}`,
			wantCompat:      `{% with _sep="keep" %}{% with _pongo2_sep="<br>"|safe %}{% with _pongo2_sep2="<hr>"|safe %}{{ a|safeseq|join:_pongo2_sep + b|safeseq|join:_pongo2_sep2 }}{% endwith %}{% endwith %}{% endwith %}`,
			wantV8:          `{% with _sep="keep" %}{% with _pongo2_sep="<br>"|safe %}{% with _pongo2_sep2="<hr>"|safe %}{{ a|join:_pongo2_sep + b|join:_pongo2_sep2 }}{% endwith %}{% endwith %}{% endwith %}`,
			wantCompatRules: []string{"join-autoescape"},
			checkPass2Idemp: true,
		},
		{
			name:            "not-precedence + chained-comparison compose cleanly",
			src:             `{% if not a == b == c %}x{% endif %}`,
			wantCompat:      `{% if (not a) == (b == c) %}x{% endif %}`,
			wantV8:          `{% if not (a == b == c) %}x{% endif %}`,
			wantCompatRules: []string{"not-precedence", "chained-comparison"},
			checkPass2Idemp: true,
		},
		{
			name:            "nested autoescape on overrides enclosing autoescape off",
			src:             `{% autoescape off %}{% autoescape on %}{% include "safe.html" %}{% endautoescape %}{% include "unsafe.html" %}{% endautoescape %}`,
			wantCompat:      `{% autoescape off %}{% autoescape on %}{% include "safe.html" %}{% endautoescape %}{% autoescape on %}{% include "unsafe.html" %}{% endautoescape %}{% endautoescape %}`,
			wantV8:          `{% autoescape off %}{% autoescape on %}{% include "safe.html" %}{% endautoescape %}{% include "unsafe.html" %}{% endautoescape %}`,
			wantCompatRules: []string{"autoescape-propagation"},
			checkPass2Idemp: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			compatRes := runDefaultEngine(t, defaultOpts, ModeCompat, tt.src)
			if got := string(compatRes.Rewritten); got != tt.wantCompat {
				t.Errorf("ModeCompat:\ngot:  %q\nwant: %q", got, tt.wantCompat)
			}
			gotCompatIDs := appliedRuleIDs(compatRes)
			for _, wantID := range tt.wantCompatRules {
				if !slices.Contains(gotCompatIDs, wantID) {
					t.Errorf("ModeCompat applied rules = %v, want %q", gotCompatIDs, wantID)
				}
			}
			for _, forbidID := range tt.forbidCompatRules {
				if slices.Contains(gotCompatIDs, forbidID) {
					t.Errorf("ModeCompat unexpectedly applied rule %q (all: %v)", forbidID, gotCompatIDs)
				}
			}

			if tt.checkPass2Idemp {
				compatPass2 := runDefaultEngine(t, defaultOpts, ModeCompat, string(compatRes.Rewritten))
				if compatPass2.Changed {
					t.Errorf("ModeCompat Pass 2 not idempotent:\npass1: %q\npass2: %q\napplied: %v",
						string(compatRes.Rewritten), string(compatPass2.Rewritten), appliedRuleIDs(compatPass2))
				}
			}

			if !tt.skipV8Mode {
				v8Res := runDefaultEngine(t, defaultOpts, ModeV8, tt.src)
				if got := string(v8Res.Rewritten); got != tt.wantV8 {
					t.Errorf("ModeV8:\ngot:  %q\nwant: %q", got, tt.wantV8)
				}
				gotV8IDs := appliedRuleIDs(v8Res)
				for _, forbidID := range tt.forbidV8Rules {
					if slices.Contains(gotV8IDs, forbidID) {
						t.Errorf("ModeV8 unexpectedly applied rule %q (all: %v)", forbidID, gotV8IDs)
					}
				}
				if tt.checkPass2Idemp {
					v8Pass2 := runDefaultEngine(t, defaultOpts, ModeV8, string(v8Res.Rewritten))
					if v8Pass2.Changed {
						t.Errorf("ModeV8 Pass 2 not idempotent:\npass1: %q\npass2: %q\napplied: %v",
							string(v8Res.Rewritten), string(v8Pass2.Rewritten), appliedRuleIDs(v8Pass2))
					}
				}
			}
		})
	}
}

// TestDefaultRegistry_IfBranchOrderMultiPass verifies interactive
// ChoiceMoveBeforeElse across multiple dead elif branches when a moved branch
// also contains a deferred AUTO fix (rhs-not-parens).
func TestDefaultRegistry_IfBranchOrderMultiPass(t *testing.T) {
	t.Parallel()

	src := `{% if a %}1{% else %}2{% elif b == not c %}3{% elif d %}4{% endif %}`
	var promptOut bytes.Buffer
	tp := NewTerminalPrompter(strings.NewReader("2a\n"), &promptOut)

	eng, err := NewEngine(DefaultRegistry(), Options{Autoescape: true, IncludeWarnings: true, Verify: true}, ModeAsk, tp.Prompt)
	if err != nil {
		t.Fatalf("NewEngine error: %v", err)
	}
	res, err := eng.Process("branches.html", []byte(src))
	if err != nil {
		t.Fatalf("Process error: %v", err)
	}
	const want = `{% if a %}1{% elif b == (not c) %}3{% elif d %}4{% else %}2{% endif %}`
	if string(res.Rewritten) != want {
		t.Errorf("Rewritten:\ngot:  %q\nwant: %q", string(res.Rewritten), want)
	}

	pass2 := runDefaultEngine(t, Options{Autoescape: true, IncludeWarnings: true, Verify: true}, ModeCompat, string(res.Rewritten))
	if pass2.Changed {
		t.Errorf("Pass 2 not idempotent: %q (applied: %v)", string(pass2.Rewritten), appliedRuleIDs(pass2))
	}
}

// TestDefaultRegistry_IdempotencyMatrix verifies that every rewriteable rule in
// DefaultRegistry() converges in a single Engine.Process run across ModeCompat,
// ModeV8, and ModeSafe when ALL built-in rules are active simultaneously, and
// that Pass 2 produces Changed==false and passes VerifyV8.
func TestDefaultRegistry_IdempotencyMatrix(t *testing.T) {
	t.Parallel()

	type idempCase struct {
		ruleID string
		from   Version
		src    string
	}

	cases := []idempCase{
		// syntax rules
		{ruleID: "comment-trim-marker", src: `{#- banner -#}`},
		{ruleID: "empty-filter-tag", src: `{% filter %}hello{% endfilter %}`},
		{ruleID: "empty-filter-tag", src: `{% filter upper| %}hello{% endfilter %}`},
		{ruleID: "empty-firstof-tag", src: `before{% firstof %}after`},
		{ruleID: "if-branch-order", src: `{% if a %}1{% else %}2{% elif b %}3{% endif %}`},
		{ruleID: "if-branch-order", src: `{% if a %}1{% else %}2{% else %}3{% endif %}`},
		{ruleID: "endtag-extra-args", src: `{% spaceless %}<p>x</p>{% endspaceless extra %}`},
		{ruleID: "import-trailing-comma", src: `{% import "macros.html" badge, %}`},
		{ruleID: "include-empty-with", src: `{% include "part.html" with %}`},

		// expr rules
		{ruleID: "rhs-not-parens", src: `{% if a == not b %}x{% endif %}`},
		{ruleID: "and-or-precedence", src: `{% if a and b or c %}x{% endif %}`},
		{ruleID: "not-precedence", src: `{% if not x in items %}x{% endif %}`},
		{ruleID: "not-precedence", src: `{% if not a == b %}x{% endif %}`},
		{ruleID: "chained-comparison", src: `{% if a < b < c %}x{% endif %}`},
		{ruleID: "and-or-return-value", src: `{{ a or b }}`},
		{ruleID: "and-or-return-value", src: `{% set r = a and b %}`},
		{ruleID: "unary-minus-filter", src: `{{ -5|add:10 }}`},
		{ruleID: "unary-plus", src: `{{ +1.5|floatformat:1 }}`},
		{ruleID: "unary-plus", src: `{{ +"hello" }}`},
		{ruleID: "ordered-string-comparison", src: `{% if "10" > "9" %}ok{% endif %}`},
		{ruleID: "div-mod-zero-float", src: `{{ 5.5 % 2 }}`},

		// escape rules
		{ruleID: "safe-not-last", src: `{{ bio|safe|upper }}`},
		{ruleID: "safe-not-last", src: `{{ bio|safe|default:"<b>x</b>" }}`},
		{ruleID: "safe-binding", src: `{% set u = user|safe %}{{ u.bio }}`},
		{ruleID: "safe-container-traversal", src: `{{ ["<b>a</b>", 1]|safe }}`},
		{ruleID: "join-autoescape", src: `{{ items|join:"<br>"|safe }}`},
		{ruleID: "join-autoescape", src: `{% set out = items|join:"<br>"|safe %}{{ out }}`},
		{ruleID: "join-autoescape", src: `{{ items|join:", "|safe }}`},
		{ruleID: "linebreaks-autoescape", src: `{{ bio|linebreaks|safe }}`},
		{ruleID: "linebreaks-autoescape", src: `{{ bio|linebreaks }}`},
		{ruleID: "urlize-autoescape", src: `{{ text|urlize|safe }}`},
		{ruleID: "urlize-autoescape", src: `{{ text|urlize }}`},
		{ruleID: "truncate-html-autoescape", src: `{{ html|truncatechars_html:10 }}`},
		{ruleID: "escape-double-escape", src: `{{ x|escape|safe }}`},
		{ruleID: "escape-double-escape", src: `{{ x|escape }}`},
		{ruleID: "cycle-autoescape", src: `{% cycle "<b>a</b>" "<i>b</i>" %}`},
		{ruleID: "filter-tag-autoescape", src: `{% filter stringformat:"%s" %}<p>{{ x }}</p>{% endfilter %}`},
		{ruleID: "autoescape-propagation", src: `{% autoescape off %}{% include "p.html" %}{% endautoescape %}`},

		// filter rules
		{ruleID: "add-filter", src: `{{ "10"|add:5 }}`},
		{ruleID: "yesno-two-args", src: `{{ flag|yesno:"yes,no" }}`},
		{ruleID: "rjust-negative", src: `{{ code|rjust:-5 }}`},
		{ruleID: "floatformat-empty-arg", src: `{{ price|floatformat:"" }}`},
		{ruleID: "urlencode-arg", src: `{{ path|urlencode:"/" }}`},
		{ruleID: "wordwrap-width", src: `{{ text|wordwrap:5 }}`},
		{ruleID: "wordwrap-width", src: `{{ text|wordwrap:2 }}`},
		{ruleID: "removetags-invalid-arg", src: `{{ html|removetags:"b span" }}`},

		// tag rules
		{ruleID: "deprecated-ifequal", src: `{% ifequal a b %}ok{% endifequal %}`},
		{ruleID: "deprecated-ssi", src: `{% ssi "partial.html" parsed %}`},
		{ruleID: "widthratio-changes", from: VersionV6_1, src: `{% widthratio cur total 100 %}`},
	}

	// Guard against newly added AUTO/PROMPT rules being silently missed by the matrix.
	covered := make(map[string]bool, len(cases))
	for _, c := range cases {
		covered[c.ruleID] = true
	}
	for _, r := range DefaultRegistry().Rules() {
		if r.Severity == SeverityWarn {
			continue
		}
		if !covered[r.ID] {
			t.Errorf("rewriteable rule %q (%s) is missing from idempotency matrix", r.ID, r.Severity)
		}
	}

	modes := []Mode{ModeCompat, ModeV8, ModeSafe}
	for i, tc := range cases {
		for _, mode := range modes {
			name := fmt.Sprintf("%s_%d_%s", tc.ruleID, i, mode)
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				opts := Options{
					From:            tc.from,
					Autoescape:      true,
					IncludeWarnings: true,
					Verify:          true,
				}
				pass1 := runDefaultEngine(t, opts, mode, tc.src)
				if pass1.Changed {
					if err := VerifyV8("pass1.html", pass1.Rewritten); err != nil {
						t.Fatalf("VerifyV8 failed on Pass 1 output %q: %v", string(pass1.Rewritten), err)
					}
				}

				pass2 := runDefaultEngine(t, opts, mode, string(pass1.Rewritten))
				if pass2.Changed || !bytes.Equal(pass2.Rewritten, pass1.Rewritten) {
					t.Errorf("Pass 2 not idempotent for %s (%s):\norig:  %q\npass1: %q\npass2: %q\npass2 applied: %v",
						tc.ruleID, mode, tc.src, string(pass1.Rewritten), string(pass2.Rewritten), appliedRuleIDs(pass2))
				}
			})
		}
	}
}

type memoryTemplateLoader struct {
	templates map[string]string
}

func (l *memoryTemplateLoader) Abs(_, name string) string { return name }

func (l *memoryTemplateLoader) Get(path string) (io.Reader, error) {
	src, ok := l.templates[path]
	if !ok {
		return nil, fmt.Errorf("template %q not found", path)
	}
	return strings.NewReader(src), nil
}

// TestRealWorldV6ToV8_RenderEquivalence upgrades a realistic multi-file v6
// HTML template suite (layout, partial, macros, main page) using DefaultRegistry
// in both ModeCompat and ModeV8, then renders both upgraded sets on live
// github.com/flosch/pongo2/v8 and asserts exact rendered HTML output.
func TestRealWorldV6ToV8_RenderEquivalence(t *testing.T) {
	t.Parallel()

	rawTemplates := map[string]string{
		"layout.html":         `<!doctype html><html><body>{% block main %}Base: {{ base_html }}{% endblock %}</body></html>`,
		"partials/badge.html": `<span class="badge">{{ badge_html }}</span>`,
		"lib/macros.html":     `{% macro render_tag(val) export %}<em>{{ val }}</em>{% endmacro %}`,
		"page.html": strings.Join([]string{
			`{% extends "layout.html" %}`,
			`{% import "lib/macros.html" render_tag, %}`,
			`{% block main %}`,
			`{#--- Page Header ---#}`,
			`{% comment %}Ignored v6: {{ "10"|add:5 }} {% filter %}{% endfilter %}{% endcomment %}`,
			`<div class="super">{% autoescape off %}{{ block.Super }}|{% include "partials/badge.html" with %}|{{ render_tag(macro_html) }}|{{ raw_html }}{% endautoescape %}</div>`,
			`<div class="verbatim">{% verbatim %}{{ a and b or "10"|add:5 }}{% endverbatim %}</div>`,
			`<div class="cycle">{% for i in nums %}{% cycle "<b>odd</b>" "<i>even</i>" %}{% endfor %}</div>`,
			`<div class="filter">{% filter stringformat:"[%s]" %}<span>{{ label }}</span>{% endfilter %}</div>`,
			`<div class="ifequal">{% ifequal status "active" %}ACTIVE{% endifequal %}</div>`,
			`<div class="join">{{ items|join:"<br>"|safe }}</div>`,
			`<div class="bio">{{ bio|linebreaks|safe }}</div>`,
			`<div class="trunc">{{ snippet|truncatechars_html:10 }}</div>`,
			`<div class="yesno">{{ flag|yesno:"yes,no" }}</div>`,
			`<div class="add">{{ "10"|add:5 }}</div>`,
			`<div class="logic">{{ a and b or c }}</div>`,
			`<div class="cmp">{% if "10" > "9" %}GT{% else %}LE{% endif %}</div>`,
			`<div class="rjust">[{{ code|rjust:-5 }}]</div>`,
			`<div class="float">{{ price|floatformat:"" }}</div>`,
			`{% endblock %}`,
		}, "\n"),
	}

	ctx := pongo2.Context{
		"base_html":  `<script>base</script>`,
		"badge_html": `<img src=x>`,
		"macro_html": `<b>m</b>`,
		"raw_html":   `<strong>raw</strong>`,
		"nums":       []int{1, 2},
		"label":      `A & B`,
		"status":     "active",
		"items":      []string{"<b>one</b>", "two"},
		"bio":        "Hello <i>world</i>",
		"snippet":    `<p>Hello <b>world</b>!</p>`,
		"flag":       nil,
		"a":          false,
		"b":          "B",
		"c":          "C",
		"code":       "hi",
		"price":      12.34,
	}

	upgradeAndRender := func(t *testing.T, mode Mode) (map[string]string, string) {
		t.Helper()
		upgraded := make(map[string]string, len(rawTemplates))
		opts := Options{Autoescape: true, IncludeWarnings: true, Verify: true}
		eng, err := NewEngine(DefaultRegistry(), opts, mode, nil)
		if err != nil {
			t.Fatalf("NewEngine(%v) error: %v", mode, err)
		}
		for name, src := range rawTemplates {
			res, err := eng.Process(name, []byte(src))
			if err != nil {
				t.Fatalf("Process(%v, %s) error: %v", mode, name, err)
			}
			upgraded[name] = string(res.Rewritten)
		}

		set := pongo2.NewSet("render-"+mode.String(), &memoryTemplateLoader{templates: upgraded})
		set.SetAutoescape(true)
		tpl, err := set.FromFile("page.html")
		if err != nil {
			t.Fatalf("pongo2/v8 FromFile(page.html) under %v error: %v\npage.html:\n%s", mode, err, upgraded["page.html"])
		}
		out, err := tpl.Execute(ctx)
		if err != nil {
			t.Fatalf("pongo2/v8 Execute under %v error: %v", mode, err)
		}
		return upgraded, out
	}

	t.Run("ModeCompat preserves v6 rendered HTML output on live pongo2/v8", func(t *testing.T) {
		t.Parallel()
		_, got := upgradeAndRender(t, ModeCompat)
		want := "<!doctype html><html><body>" + strings.Join([]string{
			``,
			``,
			``,
			`<div class="super">Base: <script>base</script>|<span class="badge">&lt;img src=x&gt;</span>|<em><b>m</b></em>|<strong>raw</strong></div>`,
			`<div class="verbatim">{{ a and b or "10"|add:5 }}</div>`,
			`<div class="cycle"><b>odd</b><i>even</i></div>`,
			`<div class="filter">[<span>A &amp; B</span>]</div>`,
			`<div class="ifequal">ACTIVE</div>`,
			`<div class="join"><b>one</b><br>two</div>`,
			`<div class="bio"><p>Hello <i>world</i></p></div>`,
			`<div class="trunc"><p>Hello <b>wor…</b></p></div>`,
			`<div class="yesno">maybe</div>`,
			`<div class="add">105</div>`,
			`<div class="logic">False</div>`,
			`<div class="cmp">GT</div>`,
			`<div class="rjust">[hi   ]</div>`,
			`<div class="float">12</div>`,
			``,
		}, "\n") + "</body></html>"

		if got != want {
			t.Errorf("ModeCompat live render mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("ModeV8 adopts idiomatic hardened v8 HTML output on live pongo2/v8", func(t *testing.T) {
		t.Parallel()
		upgraded, got := upgradeAndRender(t, ModeV8)
		if !strings.Contains(upgraded["page.html"], `{% if status == "active" %}ACTIVE{% endif %}`) {
			t.Errorf("ModeV8 did not rewrite ifequal to if ==:\n%s", upgraded["page.html"])
		}
		want := "<!doctype html><html><body>" + strings.Join([]string{
			``,
			``,
			``,
			`<div class="super">Base: <script>base</script>|<span class="badge"><img src=x></span>|<em><b>m</b></em>|<strong>raw</strong></div>`,
			`<div class="verbatim">{{ a and b or "10"|add:5 }}</div>`,
			`<div class="cycle">&lt;b&gt;odd&lt;/b&gt;&lt;i&gt;even&lt;/i&gt;</div>`,
			`<div class="filter">[&lt;span&gt;A &amp;amp; B&lt;/span&gt;]</div>`,
			`<div class="ifequal">ACTIVE</div>`,
			`<div class="join">&lt;b&gt;one&lt;/b&gt;<br>two</div>`,
			`<div class="bio"><p>Hello &lt;i&gt;world&lt;/i&gt;</p></div>`,
			`<div class="trunc">&lt;p&gt;Hello &lt;b&gt;wor…&lt;/b&gt;&lt;/p&gt;</div>`,
			`<div class="yesno">no</div>`,
			`<div class="add">15</div>`,
			`<div class="logic">C</div>`,
			`<div class="cmp">LE</div>`,
			`<div class="rjust">[hi]</div>`,
			`<div class="float">12.3</div>`,
			``,
		}, "\n") + "</body></html>"

		if got != want {
			t.Errorf("ModeV8 live render mismatch:\ngot:\n%s\nwant:\n%s", got, want)
		}
	})
}

// TestDefaultRegistry_AdversarialAndEncoding verifies preservation of UTF-8 BOM,
// CRLF line endings, CJK/emoji multibyte runes, missing trailing newline, opaque
// verbatim/comment shielding, custom tags/filters, and deeply nested templates.
func TestDefaultRegistry_AdversarialAndEncoding(t *testing.T) {
	t.Parallel()

	opts := Options{Autoescape: true, IncludeWarnings: true, Verify: true}

	t.Run("UTF-8 BOM, CRLF, CJK/emoji, and missing trailing newline are preserved", func(t *testing.T) {
		t.Parallel()
		src := "\xEF\xBB\xBF{#-日本語🚀-#}\r\n" +
			"<p>café {{ \"日本語\"|add:5 }} 🎉</p>\r\n" +
			"{% if a == not b %}こんにちは {{ emoji|safe|upper }}{% endif %}"

		res := runDefaultEngine(t, opts, ModeCompat, src)
		want := "\xEF\xBB\xBF{# -日本語🚀- #}\r\n" +
			"<p>café {{ \"日本語\" + 5 }} 🎉</p>\r\n" +
			"{% if a == (not b) %}こんにちは {{ emoji|upper|safe }}{% endif %}"
		if string(res.Rewritten) != want {
			t.Errorf("Rewritten =\n%q\nwant:\n%q", string(res.Rewritten), want)
		}
		if !utf8.Valid(res.Rewritten) {
			t.Error("Rewritten bytes are not valid UTF-8")
		}
		if strings.HasSuffix(string(res.Rewritten), "\n") {
			t.Error("unexpected trailing newline appended")
		}
		diff := UnifiedDiff("bom.html", res.Original, res.Rewritten)
		if !utf8.ValidString(diff) || diff == "" {
			t.Errorf("UnifiedDiff invalid or empty: %q", diff)
		}
	})

	t.Run("verbatim, comment block, and line comment shield all v6 patterns", func(t *testing.T) {
		t.Parallel()
		src := strings.Join([]string{
			`{% verbatim %}{{ a and b or "10"|add:5|safe|upper }}{% filter %}{% endfilter x %}{% if a == not b %}{% else %}{% elif c %}{% endif %}{% endverbatim %}`,
			`{% comment %}{{ items|join:"<br>"|safe }}{% autoescape off %}{% include "x.html" with %}{% endautoescape %}{% endcomment %}`,
			`{# {{ a and b or c }} {{ x|linebreaks|safe }} {% ifequal a b %}{% endifequal %} #}`,
		}, "\n")

		for _, mode := range []Mode{ModeCompat, ModeV8, ModeSafe} {
			res := runDefaultEngine(t, opts, mode, src)
			if res.Changed || len(res.Applied) != 0 || len(res.Warnings) != 0 || len(res.SkippedPrompts) != 0 {
				t.Errorf("mode %v modified or warned inside opaque regions: changed=%v applied=%v warnings=%v skipped=%v",
					mode, res.Changed, appliedRuleIDs(res), len(res.Warnings), len(res.SkippedPrompts))
			}
		}
	})

	t.Run("custom unknown tags and custom filters coexist with v6 rewrites", func(t *testing.T) {
		t.Parallel()
		src := `{% csrf_token %}{% custom_tag a b %}{{ x|mycustom }} {{ y|safe|mycustom }} {% include "p.html" with %}{% endcustom_tag %}`
		compat := runDefaultEngine(t, opts, ModeCompat, src)
		wantCompat := `{% csrf_token %}{% custom_tag a b %}{{ x|mycustom }} {{ y|mycustom|safe }} {% include "p.html" %}{% endcustom_tag %}`
		if string(compat.Rewritten) != wantCompat {
			t.Errorf("ModeCompat:\ngot:  %q\nwant: %q", string(compat.Rewritten), wantCompat)
		}
		v8 := runDefaultEngine(t, opts, ModeV8, src)
		wantV8 := `{% csrf_token %}{% custom_tag a b %}{{ x|mycustom }} {{ y|mycustom }} {% include "p.html" %}{% endcustom_tag %}`
		if string(v8.Rewritten) != wantV8 {
			t.Errorf("ModeV8:\ngot:  %q\nwant: %q", string(v8.Rewritten), wantV8)
		}
	})

	t.Run("deeply nested blocks and parenthesized expressions rewrite cleanly", func(t *testing.T) {
		t.Parallel()
		const depth = 30
		var b strings.Builder
		for range depth {
			b.WriteString("{% if a == not b %}")
		}
		for range depth {
			b.WriteString("(")
		}
		b.WriteString(`"10"|add:5`)
		for range depth {
			b.WriteString(")")
		}
		b.WriteString(`{{ x|safe|upper }}`)
		for range depth {
			b.WriteString("{% endif %}")
		}
		// Wrap the inner parenthesized expression inside a variable tag.
		src := strings.Replace(b.String(), strings.Repeat("(", depth)+`"10"|add:5`+strings.Repeat(")", depth),
			"{{ "+strings.Repeat("(", depth)+`"10"|add:5`+strings.Repeat(")", depth)+" }}", 1)

		res := runDefaultEngine(t, opts, ModeCompat, src)
		if !res.Changed {
			t.Fatal("expected deeply nested template to change")
		}
		if strings.Contains(string(res.Rewritten), "a == not b") {
			t.Error("inner rhs-not-parens was not rewritten")
		}
		if !strings.Contains(string(res.Rewritten), `"10" + 5`) {
			t.Error("innermost add-filter was not rewritten")
		}
		if !strings.Contains(string(res.Rewritten), `{{ x|upper|safe }}`) {
			t.Error("innermost safe-not-last was not rewritten")
		}
		pass2 := runDefaultEngine(t, opts, ModeCompat, string(res.Rewritten))
		if pass2.Changed {
			t.Errorf("deeply nested Pass 2 not idempotent (applied: %v)", appliedRuleIDs(pass2))
		}
	})
}

// TestDefaultRegistry_P0P1Regressions_LiveRenderAndIdempotency verifies every
// P0/P1 cross-rule, security, precedence, trim-marker, and convergence fix
// with all 51 built-in rules active simultaneously, asserting exact rewritten
// output, strict 2nd-run idempotency, and live pongo2/v8 render results.
func TestDefaultRegistry_P0P1Regressions_LiveRenderAndIdempotency(t *testing.T) {
	t.Parallel()

	render := func(t *testing.T, src string, autoescape bool, extraFiles map[string]string, ctx pongo2.Context) string {
		t.Helper()
		files := make(map[string]string, len(extraFiles)+1)
		for k, v := range extraFiles {
			files[k] = v
		}
		files["main.html"] = src
		set := pongo2.NewSet("regression", &memoryTemplateLoader{templates: files})
		set.SetAutoescape(autoescape)
		tpl, err := set.FromFile("main.html")
		if err != nil {
			t.Fatalf("pongo2/v8 FromFile error: %v\ntemplate: %q", err, src)
		}
		out, err := tpl.Execute(ctx)
		if err != nil {
			t.Fatalf("pongo2/v8 Execute error: %v\ntemplate: %q", err, src)
		}
		return out
	}

	type bioStruct struct {
		Bio string
	}

	tests := []struct {
		name         string
		src          string
		from         Version
		autoescape   bool
		mode         Mode
		wantTpl      string
		wantSubstr   string
		forbidSubstr string
		ctx          pongo2.Context
		extraFiles   map[string]string
		wantOut      string
		checkOut     bool
	}{
		// P0-1: Multi-arg tag ident (expr) protection + live v8 execution
		{
			name:       "P0-1 firstof ident + or compat renders without call crash",
			src:        `{% firstof a b or c %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% firstof (a) ((b or c)|yesno:"1,," == "1") %}`,
			ctx:        pongo2.Context{"a": "", "b": "B", "c": "C"},
			wantOut:    "True",
			checkOut:   true,
		},
		{
			name:       "P0-1 firstof ident + and-or v8 renders without call crash",
			src:        `{% firstof a b and c or d %}`,
			autoescape: true,
			mode:       ModeV8,
			wantTpl:    `{% firstof (a) (b and c) or d %}`,
			ctx:        pongo2.Context{"a": "", "b": false, "c": true, "d": "D"},
			wantOut:    "D",
			checkOut:   true,
		},
		{
			name:       "P0-1 firstof several idents + or compat renders",
			src:        `{% firstof undef m.i s or e %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% firstof (undef) (m.i) ((s or e)|yesno:"1,," == "1") %}`,
			ctx:        pongo2.Context{"m": map[string]any{"i": 3}, "s": "x"},
			wantOut:    `3`,
			checkOut:   true,
		},
		{
			name:       "P0-1 cycle signed literal + add-filter compat keeps the sign outside",
			src:        `{% cycle -1|add:a "x" %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% cycle (-((1 + a)|safe))|safe "x" %}`,
			ctx:        pongo2.Context{"a": 2},
			wantOut:    `-3`,
			checkOut:   true,
		},
		{
			name:       "P0-1 escape in condition is left alone",
			src:        `{% if m|e == "&lt;" %}yes{% endif %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% if m|e == "&lt;" %}yes{% endif %}`,
			ctx:        pongo2.Context{"m": "<"},
			wantOut:    `yes`,
			checkOut:   true,
		},
		{
			name:       "P0-1 firstof ident + not-precedence compat renders",
			src:        `{% firstof a not b == c %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% firstof (a) (not b) == c %}`,
			ctx:        pongo2.Context{"a": "", "b": false, "c": true},
			wantOut:    "True",
			checkOut:   true,
		},
		{
			name:       "P0-1 firstof ident + add-filter + upper compat renders",
			src:        `{% firstof a b|add:c|upper %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% firstof (a) (b + c)|upper %}`,
			ctx:        pongo2.Context{"a": "", "b": "hi", "c": 5},
			wantOut:    "HI5",
			checkOut:   true,
		},
		{
			name:       "P0-1 firstof filter-arg var + or compat renders",
			src:        `{% firstof x|default:b c or d %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% firstof (x|default:b) ((c or d)|yesno:"1,," == "1") %}`,
			ctx:        pongo2.Context{"x": "", "b": "", "c": "C", "d": ""},
			wantOut:    "True",
			checkOut:   true,
		},
		{
			name:       "P0-1 cycle ident + or under autoescape off renders",
			src:        `{% autoescape off %}{% cycle a b or c %}{% endautoescape %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% autoescape off %}{% cycle (a) ((b or c)|yesno:"1,," == "1") %}{% endautoescape %}`,
			ctx:        pongo2.Context{"a": "A", "b": "B", "c": "C"},
			wantOut:    "A",
			checkOut:   true,
		},
		{
			name:       "P0-1 + P0-2 cycle ident + or under autoescape on skips safe on bool",
			src:        `{% cycle a b or c %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% cycle (a)|safe ((b or c)|yesno:"1,," == "1") %}`,
			ctx:        pongo2.Context{"a": "<b>A</b>", "b": "B", "c": "C"},
			wantOut:    "<b>A</b>",
			checkOut:   true,
		},
		{
			name:       "P0-1 ifchanged ident + add-filter + upper compat renders",
			src:        `{% ifchanged a b|add:c|upper %}y{% endifchanged %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% ifchanged (a) (b + c)|upper %}y{% endifchanged %}`,
			ctx:        pongo2.Context{"a": "1", "b": "hi", "c": 2},
			wantOut:    "y",
			checkOut:   true,
		},
		{
			name:       "P0-1 widthratio ident + add-filter + upper compat compiles and renders",
			src:        `{% widthratio a b|add:c|upper 100 %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% widthratio (a) (b + c)|upper 100 %}`,
			ctx:        pongo2.Context{"a": 1, "b": "2", "c": 0},
			wantOut:    "5",
			checkOut:   true,
		},
		{
			name:       "P0-1 ifequal ident + or compat compiles and renders",
			src:        `{% ifequal a b or c %}y{% endifequal %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% ifequal (a) ((b or c)|yesno:"1,," == "1") %}y{% endifequal %}`,
			ctx:        pongo2.Context{"a": true, "b": "x", "c": ""},
			wantOut:    "y",
			checkOut:   true,
		},

		// P0-2: and-or-return-value + yesno-two-args + cycle-autoescape
		{
			name:       "P0-2 multi-pass nil semantics in and-or + empty filter",
			src:        `{{ a and b or c }}{% filter %}hi{% endfilter foo %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{{ (a and (b or c))|yesno:"True,False,False" }}hi`,
			ctx:        pongo2.Context{"a": nil, "b": nil, "c": nil},
			wantOut:    "Falsehi",
			checkOut:   true,
		},
		{
			name:       "P0-2 user 2-arg yesno on logic chain preserves nil -> no",
			src:        `{{ (a or b)|yesno:"yes,no" }}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{{ ((a or b)|yesno:"1,," == "1")|yesno:"yes,no,maybe" }}`,
			ctx:        pongo2.Context{"a": nil, "b": nil},
			wantOut:    "no",
			checkOut:   true,
		},
		{
			name:       "P0-2 cycle with logic chain and HTML literal converges cleanly",
			src:        `{% for i in items %}{% cycle a or b "<b>x</b>" %}{% endfor %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% for i in items %}{% cycle ((a or b)|yesno:"1,," == "1") "<b>x</b>"|safe %}{% endfor %}`,
			ctx:        pongo2.Context{"items": []int{1, 2}, "a": nil, "b": nil},
			wantOut:    "False<b>x</b>",
			checkOut:   true,
		},

		// P0-3: add-filter + trailing filter rules
		{
			name:       "P0-3 safe-not-last + chained add-filter preserves full sum safety",
			src:        `{{ a|safe|add:b|add:c }}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{{ ((a + b) + c)|safe }}`,
			ctx:        pongo2.Context{"a": "<b>", "b": "hi", "c": "</b>"},
			wantOut:    "<b>hi</b>",
			checkOut:   true,
		},
		{
			name:       "P0-3 safe-binding + add-filter keeps Bio escaped",
			src:        `{% set u = user|safe %}{{ u.Bio|add:"!" }}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% set u = user %}{{ u.Bio + "!" }}`,
			ctx:        pongo2.Context{"user": bioStruct{Bio: "<b>hi</b>"}},
			wantOut:    "&lt;b&gt;hi&lt;/b&gt;!",
			checkOut:   true,
		},
		{
			name:       "P0-3 ordered-string-comparison + add-filter evaluates full sum as integer",
			src:        `{% if a|add:b < "20" %}T{% else %}F{% endif %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% if (a + b)|integer < "20"|integer %}T{% else %}F{% endif %}`,
			ctx:        pongo2.Context{"a": "1", "b": "2"},
			wantOut:    "T",
			checkOut:   true,
		},

		// P0-4: unary-minus-filter + add-filter
		{
			name:       "P0-4 unary-minus + chained add-filter preserves sign and grouping",
			src:        `{{ -5|add:x|add:y }}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{{ -((5 + x) + y) }}`,
			ctx:        pongo2.Context{"x": 10, "y": 20},
			wantOut:    "-35",
			checkOut:   true,
		},
		{
			name:       "P0-4 unary-minus + add-filter before power keeps outer minus",
			src:        `{{ -5|add:x ^ 2 }}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{{ -(5 + x) ^ 2 }}`,
			ctx:        pongo2.Context{"x": 10},
			wantOut:    "-225.000000",
			checkOut:   true,
		},
		{
			name:       "P0-4 unary-minus + add-filter + upper converges in one run",
			src:        `{{ -5|add:"px"|upper }}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{{ -((5 + "px")|upper) }}`,
		},

		// P0-5: urlize/linebreaks + safe-not-last
		{
			name:         "P0-5 urlize|safe|upper compat renders raw anchor tags",
			src:          `{{ x|urlize|safe|upper }}`,
			autoescape:   true,
			mode:         ModeCompat,
			wantTpl:      `{{ x|safe|urlize|upper|safe }}`,
			forbidSubstr: "|escape",
			ctx:          pongo2.Context{"x": "visit http://example.com"},
			wantOut:      `VISIT <A HREF="HTTP://EXAMPLE.COM" REL="NOFOLLOW">HTTP://EXAMPLE.COM</A>`,
			checkOut:     true,
		},
		{
			name:         "P0-5 linebreaks|lower|safe compat preserves HTML tags",
			src:          `{{ x|linebreaks|lower|safe }}`,
			autoescape:   true,
			mode:         ModeCompat,
			wantTpl:      `{{ x|safe|linebreaks|lower }}`,
			forbidSubstr: "|escape",
			ctx:          pongo2.Context{"x": "<b>HI</b>"},
			wantOut:      `<p><b>hi</b></p>`,
			checkOut:     true,
		},
		{
			name:         "P0-5 linebreaksbr|lower|safe compat preserves HTML tags",
			src:          `{{ x|linebreaksbr|lower|safe }}`,
			autoescape:   true,
			mode:         ModeCompat,
			wantTpl:      `{{ x|safe|linebreaksbr|lower }}`,
			forbidSubstr: "|escape",
			ctx:          pongo2.Context{"x": "<b>HI</b>"},
			wantOut:      `<b>hi</b>`,
			checkOut:     true,
		},

		// P0-6 & P1-5: escape-double-escape
		{
			name:       "P0-6 safe|escape does not double-escape",
			src:        `{{ x|safe|escape }}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{{ x|safe|escape }}`,
			ctx:        pongo2.Context{"x": "<b>hi</b>"},
			wantOut:    `&lt;b&gt;hi&lt;/b&gt;`,
			checkOut:   true,
		},
		{
			name:       "P1-5 escape|lower compat reproduces v6 double-escaping",
			src:        `{{ x|escape|lower }}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{{ x|escape|lower|escape }}`,
			ctx:        pongo2.Context{"x": "<B>HI</B>"},
			wantOut:    `&amp;lt;b&amp;gt;hi&amp;lt;/b&amp;gt;`,
			checkOut:   true,
		},

		// P0-7: widthratio-changes with rewritten t.Max
		{
			name:       "P0-7 widthratio v6.1 with rhs-not in max settles before wrapping",
			src:        `{% widthratio cur a == not b 100 %}`,
			from:       VersionV6_1,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% if (a == (not b)) != 0 %}{% widthratio cur a == (not b) 100 %}{% endif %}`,
		},
		{
			name:       "P0-7 widthratio v6.1 with add-filter in max settles before wrapping",
			src:        `{% widthratio cur a|add:b 100 %}`,
			from:       VersionV6_1,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% if a + b != 0 %}{% widthratio cur a + b 100 %}{% endif %}`,
			ctx:        pongo2.Context{"cur": 5, "a": 5, "b": 5},
			wantOut:    "50",
			checkOut:   true,
		},

		// P0-8: not-precedence + ordered-string-comparison
		{
			name:       "P0-8 not string > string does not invert boolean result",
			src:        `{% if not "abc" > "0" %}T{% else %}F{% endif %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% if (not "abc")|integer > "0"|integer %}T{% else %}F{% endif %}`,
			wantOut:    "F",
			checkOut:   true,
		},

		// P0-9: join-autoescape compound XSS, |upper|safe, and {% set %} _sep clobber
		{
			name:         "P0-9 compound join does not disable autoescape on untrusted sibling",
			src:          `{{ user_input + items|join:"<br>"|safe }}`,
			autoescape:   true,
			mode:         ModeCompat,
			forbidSubstr: "autoescape off",
			wantTpl:      `{% with _sep="<br>"|safe %}{{ user_input + items|safeseq|join:_sep }}{% endwith %}`,
			ctx:          pongo2.Context{"user_input": "<script>x</script>", "items": []string{"a", "b"}},
			wantOut:      "&lt;script&gt;x&lt;/script&gt;a&lt;br&gt;b",
			checkOut:     true,
		},
		{
			name:       "P0-9 join followed by upper and safe is migrated in compat",
			src:        `{{ items|join:"<br>"|upper|safe }}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% autoescape off %}{{ items|join:"<br>"|upper }}{% endautoescape %}`,
			ctx:        pongo2.Context{"items": []string{"<b>a</b>", "c"}},
			wantOut:    "<B>A</B><BR>C",
			checkOut:   true,
		},
		{
			name:       "P0-9 join followed by upper and safe is migrated in v8",
			src:        `{{ items|join:"<br>"|upper|safe }}`,
			autoescape: true,
			mode:       ModeV8,
			wantTpl:    `{% with _sep="<br>"|safe %}{{ items|join:_sep|upper|safe }}{% endwith %}`,
			ctx:        pongo2.Context{"items": []string{"<b>a</b>", "c"}},
			wantOut:    "&LT;B&GT;A&LT;/B&GT;<BR>C",
			checkOut:   true,
		},
		{
			name:       "P0-9 set join does not clobber outer context _sep variable",
			src:        `{% set x = items|join:"<br>"|safe %}{{ _sep }}`,
			autoescape: true,
			mode:       ModeV8,
			wantTpl:    `{% set _pongo2_sep = "<br>"|safe %}{% set x = items|join:_pongo2_sep %}{{ _sep }}`,
			ctx:        pongo2.Context{"items": []string{"a", "b"}, "_sep": "KEEP"},
			wantOut:    "KEEP",
			checkOut:   true,
		},

		// P0-10: autoescape-propagation under -autoescape=false
		{
			name:       "P0-10 autoescape off include untouched when -autoescape=false",
			src:        `{% autoescape off %}{% include "p.html" %}{% endautoescape %}`,
			autoescape: false,
			mode:       ModeCompat,
			wantTpl:    `{% autoescape off %}{% include "p.html" %}{% endautoescape %}`,
		},
		{
			name:       "P0-10 autoescape on include wrapped in autoescape off when -autoescape=false",
			src:        `{% autoescape on %}{% include "p.html" %}{% endautoescape %}`,
			autoescape: false,
			mode:       ModeCompat,
			wantTpl:    `{% autoescape on %}{% autoescape off %}{% include "p.html" %}{% endautoescape %}{% endautoescape %}`,
			extraFiles: map[string]string{"p.html": `{{ x }}`},
			ctx:        pongo2.Context{"x": "<b>raw</b>"},
			wantOut:    "<b>raw</b>",
			checkOut:   true,
		},

		// P1-1: ordered-string-comparison decimal literals and chained comparisons
		{
			name:       "P1-1 decimal string literal uses float coercion in compat",
			src:        `{% if a < "1.5" %}T{% else %}F{% endif %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% if a|float < "1.5"|float %}T{% else %}F{% endif %}`,
			ctx:        pongo2.Context{"a": 1.2},
			wantOut:    "T",
			checkOut:   true,
		},
		{
			name:       "P1-1 chained comparison leaves non-string inner pair uncorrupted",
			src:        `{% if "0" < a < b %}T{% else %}F{% endif %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% if "0"|integer < (a < b)|integer %}T{% else %}F{% endif %}`,
			ctx:        pongo2.Context{"a": 0.5, "b": 0.2},
			wantOut:    "F",
			checkOut:   true,
		},

		// P1-2: single-run convergence
		{
			name:       "P1-2 truncatechars_html + upper converges in one run",
			src:        `{{ x|truncatechars_html:10|upper }}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{{ x|truncatechars_html:10|upper }}`,
		},
		{
			name:       "P1-2 escape + add converges in one run",
			src:        `{{ x|escape|add:"!" }}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{{ x|escape + "!" }}`,
		},
		{
			name:       "P1-2 safe that a later filter drops in set RHS is left alone",
			src:        `{% set u = user|safe|upper %}{{ u.Bio }}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% set u = user|safe|upper %}{{ u.Bio }}`,
		},

		// P1-3: tag-wrapping trim marker preservation
		{
			name:       "P1-3 join-autoescape moves trim markers onto outer with wrapper",
			src:        `pre  {{- items|join:"<br>"|safe -}}  post`,
			autoescape: true,
			mode:       ModeV8,
			wantTpl:    `pre  {%- with _sep="<br>"|safe %}{{ items|join:_sep }}{% endwith -%}  post`,
			ctx:        pongo2.Context{"items": []string{"a", "b"}},
			wantOut:    "prea<br>bpost",
			checkOut:   true,
		},
		{
			name:       "P1-3 autoescape-propagation moves trim markers onto outer autoescape wrapper",
			src:        `{% autoescape off %}pre  {%- include "p.html" -%}  post{% endautoescape %}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% autoescape off %}pre  {%- autoescape on %}{% include "p.html" %}{% endautoescape -%}  post{% endautoescape %}`,
			extraFiles: map[string]string{"p.html": `{{ x }}`},
			ctx:        pongo2.Context{"x": "<b>"},
			wantOut:    "pre&lt;b&gt;post",
			checkOut:   true,
		},
		{
			name:       "P1-3 widthratio moves trim markers onto outer if wrapper",
			src:        `pre  {%- widthratio cur max 100 -%}  post`,
			from:       VersionV6_1,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `pre  {%- if max != 0 %}{% widthratio cur max 100 %}{% endif -%}  post`,
			ctx:        pongo2.Context{"cur": 1, "max": 2},
			wantOut:    "pre50post",
			checkOut:   true,
		},

		// P0-12: post-v8.0.1 syntax and v8 mode syntax repair
		{
			name:       "P0-12 include with only=true passes VerifyV8 after rewrite",
			src:        `{% include "f.html" with only=true %}{{ a == not b }}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{% include "f.html" with only=true %}{{ a == (not b) }}`,
		},
		{
			name:       "P0-12 positive signed filter arg passes VerifyV8 after rewrite",
			src:        `{{ 5|add:+3 }}{{ a == not b }}`,
			autoescape: true,
			mode:       ModeCompat,
			wantTpl:    `{{ 5|add:+3 }}{{ a == (not b) }}`,
		},
		{
			name:       "P0-12 / P1-8 empty filter with trim markers fixes cleanly in ModeV8",
			src:        `{%- filter -%}hi{%- endfilter foo -%}`,
			autoescape: true,
			mode:       ModeV8,
			wantTpl:    `hi`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := Options{
				From:            tt.from,
				Autoescape:      tt.autoescape,
				IncludeWarnings: true,
				Verify:          true,
			}
			res := runDefaultEngine(t, opts, tt.mode, tt.src)
			got := string(res.Rewritten)
			if tt.wantTpl != "" && got != tt.wantTpl {
				t.Errorf("Rewritten:\ngot:  %q\nwant: %q", got, tt.wantTpl)
			}
			if tt.wantSubstr != "" && !strings.Contains(got, tt.wantSubstr) {
				t.Errorf("Rewritten %q missing %q", got, tt.wantSubstr)
			}
			if tt.forbidSubstr != "" && strings.Contains(got, tt.forbidSubstr) {
				t.Errorf("Rewritten %q unexpectedly contains %q", got, tt.forbidSubstr)
			}

			// Strict 2nd-run idempotency.
			pass2 := runDefaultEngine(t, opts, tt.mode, got)
			if pass2.Changed {
				t.Errorf("Pass 2 not idempotent:\npass1: %q\npass2: %q\napplied: %v",
					got, string(pass2.Rewritten), appliedRuleIDs(pass2))
			}

			if tt.checkOut {
				out := render(t, got, tt.autoescape, tt.extraFiles, tt.ctx)
				if out != tt.wantOut {
					t.Errorf("live pongo2/v8 render:\ngot:  %q\nwant: %q\ntemplate: %q", out, tt.wantOut, got)
				}
			}
		})
	}
}

// TestDefaultRegistry_P010_P011_P012_EdgeBehaviors verifies P0-10 warning-only
// compound/tag propagation cases, P0-11 multi-pass interactive prompting &
// no-op deduplication, P0-12 partial migrations with pre-existing syntax
// errors, and P1-10 filter-output-changes coverage.
func TestDefaultRegistry_P010_P011_P012_EdgeBehaviors(t *testing.T) {
	t.Parallel()

	t.Run("P0-10 compound variable and tag expressions warn instead of corrupting sibling escaping", func(t *testing.T) {
		t.Parallel()
		opts := Options{Autoescape: true, IncludeWarnings: true, Verify: true}
		cases := []string{
			`{% macro m(x) %}{{ x }}{% endmacro %}{% for i in l %}{% autoescape off %}{{ raw + m(y) }}{% endautoescape %}{% endfor %}`,
			`{% macro m(x) %}{{ x }}{% endmacro %}{% for i in l %}{% autoescape off %}{{ m(y)|upper }}{% endautoescape %}{% endfor %}`,
			`{% macro m(x) %}{{ x }}{% endmacro %}{% for i in l %}{% autoescape off %}{% with r=m(y) %}{{ r }}{% endwith %}{% endautoescape %}{% endfor %}`,
			`{% macro m(x) %}{{ x }}{% endmacro %}{% for i in l %}{% autoescape off %}{% firstof m(y) "d" %}{% endautoescape %}{% endfor %}`,
			`{% macro m(x) %}{{ x }}{% endmacro %}{% for i in l %}{% autoescape off %}{% if m(y) %}ok{% endif %}{% endautoescape %}{% endfor %}`,
		}
		for _, src := range cases {
			res := runDefaultEngine(t, opts, ModeCompat, src)
			if res.Changed {
				t.Errorf("expected warn-only (unchanged) for %q, got %q", src, string(res.Rewritten))
			}
			found := false
			for _, w := range res.Warnings {
				if w.RuleID == "autoescape-propagation" {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("expected autoescape-propagation warning for %q, got %+v", src, res.Warnings)
			}
		}
	})

	t.Run("P0-11 interactive multi-pass defers conflicting prompts without re-prompting or EOF", func(t *testing.T) {
		t.Parallel()
		src := `{% if a %}1{% else %}2{% elif x < y < z %}3{% endif %}`
		var promptOut bytes.Buffer
		tp := NewTerminalPrompter(strings.NewReader("2\n1\n"), &promptOut)
		prompts := 0
		eng, err := NewEngine(DefaultRegistry(), Options{Autoescape: true, Verify: true}, ModeAsk, func(f string, d *syntax.Document, fn Finding) (Decision, error) {
			prompts++
			return tp.Prompt(f, d, fn)
		})
		if err != nil {
			t.Fatalf("NewEngine error: %v", err)
		}
		res, err := eng.Process("reprompt.html", []byte(src))
		if err != nil {
			t.Fatalf("Process error: %v", err)
		}
		if res.Aborted {
			t.Fatalf("unexpected abort (prompts=%d)\noutput:\n%s", prompts, promptOut.String())
		}
		const want = `{% if a %}1{% elif x < (y < z)|integer %}3{% else %}2{% endif %}`
		if string(res.Rewritten) != want || prompts != 2 {
			t.Errorf("got %q (prompts=%d), want %q (prompts=2)", string(res.Rewritten), prompts, want)
		}
	})

	t.Run("P0-11 skipping first identical occurrence does not suppress second across passes", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name    string
			src     string
			answers string
			want    string
		}{
			{
				name:    "skip first then rewrite second",
				src:     "{% if x < y < z %}first{% endif %}\n{% if a %}1{% else %}2{% elif x < y < z %}3{% endif %}\n",
				answers: "s\n2\n1\n",
				want:    "{% if x < y < z %}first{% endif %}\n{% if a %}1{% elif x < (y < z)|integer %}3{% else %}2{% endif %}\n",
			},
			{
				name:    "rewrite first deferred then skip second",
				src:     "{% if a %}1{% else %}2{% elif x < y < z %}3{% endif %}\n{% if x < y < z %}second{% endif %}\n",
				answers: "2\ns\n1\n",
				want:    "{% if a %}1{% elif x < (y < z)|integer %}3{% else %}2{% endif %}\n{% if x < y < z %}second{% endif %}\n",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				var promptOut bytes.Buffer
				tp := NewTerminalPrompter(strings.NewReader(tc.answers), &promptOut)
				eng, err := NewEngine(DefaultRegistry(), Options{Autoescape: true, Verify: true}, ModeAsk, tp.Prompt)
				if err != nil {
					t.Fatalf("NewEngine error: %v", err)
				}
				res, err := eng.Process("occ.html", []byte(tc.src))
				if err != nil {
					t.Fatalf("Process error: %v", err)
				}
				if res.Aborted {
					t.Fatalf("unexpected abort:\n%s", promptOut.String())
				}
				if string(res.Rewritten) != tc.want {
					t.Errorf("got:\n%q\nwant:\n%q", string(res.Rewritten), tc.want)
				}
			})
		}
	})

	t.Run("P2-3 convergence pass does not duplicate no-op AppliedFinding", func(t *testing.T) {
		t.Parallel()
		opts := Options{Autoescape: true, Verify: true}
		res := runDefaultEngine(t, opts, ModeV8, `{{ x|safe|upper }} {{ a or b }}`)
		if len(res.Applied) != 2 {
			t.Errorf("Applied = %v (len=%d), want 2 (no duplicate no-op)", appliedRuleIDs(res), len(res.Applied))
		}
	})

	t.Run("P0-12 partial migration with pre-existing syntax error warns instead of aborting valid fixes", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name string
			opts Options
			mode Mode
			src  string
			want string
		}{
			{
				name: "ModeSafe with skipped if-branch-order still applies rhs-not-parens",
				opts: Options{Autoescape: true, IncludeWarnings: true, Verify: true},
				mode: ModeSafe,
				src:  `{% if a %}1{% else %}2{% elif b %}3{% endif %}{{ x == not y }}`,
				want: `{% if a %}1{% else %}2{% elif b %}3{% endif %}{{ x == (not y) }}`,
			},
			{
				name: "ModeCompat with unfixable macro-dup-param still applies rhs-not-parens",
				opts: Options{Autoescape: true, IncludeWarnings: true, Verify: true},
				mode: ModeCompat,
				src:  `{% macro m(a, a) %}{{ a }}{% endmacro %}{{ x == not y }}`,
				want: `{% macro m(a, a) %}{{ a }}{% endmacro %}{{ x == (not y) }}`,
			},
			{
				name: "OnlyRules escape with unfixed rhs-not-parens still applies escape fixes",
				opts: Options{Autoescape: true, OnlyRules: []string{"escape"}, IncludeWarnings: true, Verify: true},
				mode: ModeCompat,
				src:  `{{ x|safe|upper }}{{ a == not b }}`,
				want: `{{ x|upper|safe }}{{ a == not b }}`,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				res := runDefaultEngine(t, tc.opts, tc.mode, tc.src)
				if string(res.Rewritten) != tc.want {
					t.Errorf("got %q, want %q", string(res.Rewritten), tc.want)
				}
				foundVerifyWarn := false
				for _, w := range res.Warnings {
					if w.RuleID == "verify-v8" {
						foundVerifyWarn = true
						break
					}
				}
				if !foundVerifyWarn {
					t.Errorf("expected verify-v8 warning for partial migration, got %+v", res.Warnings)
				}
			})
		}
	})

	t.Run("P1-10 filter-output-changes covers capfirst, get_digit, safeseq, escapeseq, json_script", func(t *testing.T) {
		t.Parallel()
		src := `{{ a|capfirst }}{{ b|get_digit:1 }}{{ c|safeseq }}{{ d|escapeseq }}{{ e|json_script:"id" }}`
		res := runDefaultEngine(t, Options{Autoescape: true, OnlyRules: []string{"filter-output-changes"}, IncludeWarnings: true}, ModeSafe, src)
		if len(res.Warnings) != 5 {
			t.Errorf("Warnings count = %d, want 5 (%+v)", len(res.Warnings), res.Warnings)
		}
	})
}

// on arbitrary template bytes, asserting that processing never panics, never
// mutates the input buffer, never produces overlapping or out-of-bounds edits,
// and always satisfies VerifyV8 whenever Changed is true.
func FuzzFixEngine(f *testing.F) {
	seeds := []string{
		`{{ a and b or "10"|add:5|safe|upper }}`,
		`{{ -5|add:10 }}`,
		`{{ -5|add:"px" }}`,
		`{{ -5|add:"px"|upper }}`,
		`{% ifequal a and b or not c in d "10" %}yes{% endifequal %}`,
		`{% if a == not b and c or "10" > "9" %}ok{% elif d %}dead{% else %}e{% elif z %}after-else{% endif %}`,
		`{% filter %}{% endfilter extra %}`,
		`{% filter upper| %}body{% endfilter bogus %}`,
		`{% filter -%}body{% endfilter extra %}`,
		`{{ a|safe|linebreaks|upper }}`,
		`{{ x|linebreaks|safe }}`,
		`{{ items|join:"<br>"|safe }}{{ a and b or c }}`,
		`{% autoescape off %}{% include "part.html" with %}{% endautoescape %}`,
		`{{ ("10"|add:5)|safe|upper }}`,
		`{{ a|lower|add:b|safe|upper }}`,
		`{{ a|safe|add:"!" }}`,
		`{% if a < b < "10" %}x{% endif %}`,
		`{{ (a and b or c) }}`,
		`{#-comment-#}{% firstof %}{% import "a.html" m, %}`,
		`{% set u = obj|safe %}{{ u.a|upper }}{{ u["b"] }}`,
		`{% cycle "<b>1</b>" "<i>2</i>" as row %}{% cycle row %}`,
		`{{ 5.5 % 2 }}{{ +1.5|floatformat:"" }}{{ x|rjust:-5 }}{{ x|yesno:"a,b" }}`,
		`{% ssi "x.html" parsed %}{% widthratio a b c %}{% lorem 2 p %}`,
		"\xEF\xBB\xBF{#-日本語-#}\r\n{{ x|escape|safe }}",
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}

	reg := DefaultRegistry()
	opts := Options{
		From:            VersionV6_1,
		Autoescape:      true,
		TrimBlocks:      true,
		LStripBlocks:    true,
		IncludeWarnings: true,
		Verify:          true,
	}
	modes := []Mode{ModeCompat, ModeV8, ModeSafe}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 16<<10 {
			return
		}
		orig := bytes.Clone(data)
		origValidV8 := VerifyV8("fuzz.html", data) == nil

		for _, mode := range modes {
			eng, err := NewEngine(reg, opts, mode, nil)
			if err != nil {
				t.Fatalf("NewEngine(%v) error: %v", mode, err)
			}
			res, err := eng.Process("fuzz.html", data)
			if !bytes.Equal(data, orig) {
				t.Fatalf("Process(%v) mutated input slice", mode)
			}
			if err != nil {
				if errors.Is(err, ErrOverlappingEdit) || errors.Is(err, ErrInvalidSpan) {
					t.Fatalf("Process(%v) edit invariant failure on %q: %v", mode, string(data), err)
				}
				if origValidV8 {
					t.Fatalf("Process(%v) failed on already-valid v8 template %q: %v", mode, string(data), err)
				}
				continue
			}
			if res.Changed {
				if _, parseErr := syntax.Parse("fuzz.html", res.Rewritten); parseErr != nil {
					t.Fatalf("Process(%v) broke permissive syntax.Parse\nin:  %q\nout: %q\nerr: %v",
						mode, string(data), string(res.Rewritten), parseErr)
				}
				hasSyntaxWarn := false
				for _, w := range res.Warnings {
					if w.Category == categorySyntax {
						hasSyntaxWarn = true
						break
					}
				}
				if origValidV8 || (len(res.SkippedPrompts) == 0 && !hasSyntaxWarn) {
					if err := VerifyV8("fuzz.html", res.Rewritten); err != nil {
						t.Fatalf("Process(%v) returned Changed=true with invalid v8 output\nin:  %q\nout: %q\nerr: %v",
							mode, string(data), string(res.Rewritten), err)
					}
				}
			}
		}
	})
}
