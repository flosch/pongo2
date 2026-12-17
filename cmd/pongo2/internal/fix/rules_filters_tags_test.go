package fix

import (
	"strings"
	"testing"

	"github.com/flosch/pongo2/cmd/pongo2/internal/syntax"

	"github.com/flosch/pongo2/v8"
)

func allFilterAndTagRegistry() *Registry {
	rules := make([]Rule, 0, len(filterRules())+len(tagRules()))
	rules = append(rules, filterRules()...)
	rules = append(rules, tagRules()...)
	return NewRegistry(rules...)
}

func runFixCase(t *testing.T, reg *Registry, opts Options, mode Mode, src string) Result {
	t.Helper()
	opts.Verify = true
	eng, err := NewEngine(reg, opts, mode, nil)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	res, err := eng.Process("test.html", []byte(src))
	if err != nil {
		t.Fatalf("Process(%q) failed: %v", src, err)
	}
	return res
}

func assertIdempotent(t *testing.T, reg *Registry, opts Options, mode Mode, rewritten []byte) {
	t.Helper()
	opts.Verify = true
	opts.IncludeWarnings = false
	eng, err := NewEngine(reg, opts, mode, nil)
	if err != nil {
		t.Fatalf("NewEngine (pass 2) failed: %v", err)
	}
	res2, err := eng.Process("test.html", rewritten)
	if err != nil {
		t.Fatalf("Process pass 2(%q) failed: %v", string(rewritten), err)
	}
	if res2.Changed {
		t.Errorf("not idempotent:\npass 1: %q\npass 2: %q", string(rewritten), string(res2.Rewritten))
	}
	if mode == ModeCompat {
		checkOpts := opts
		checkOpts.CheckOnly = true
		checkEng, err := NewEngine(reg, checkOpts, ModeAsk, nil)
		if err != nil {
			t.Fatalf("NewEngine (check pass 2) failed: %v", err)
		}
		checkRes, err := checkEng.Process("test.html", rewritten)
		if err != nil {
			t.Fatalf("Process check pass 2(%q) failed: %v", string(rewritten), err)
		}
		if len(checkRes.PendingPrompts) > 0 {
			t.Errorf("expected 0 pending prompts after compat rewrite %q, got %d (%s)",
				string(rewritten), len(checkRes.PendingPrompts), checkRes.PendingPrompts[0].RuleID)
		}
	}
}

func renderV8(t *testing.T, tplSrc string, ctx pongo2.Context) string {
	t.Helper()
	set := pongo2.NewSet("render-test", newVerifyStubLoader(nil))
	tpl, err := set.FromString(tplSrc)
	if err != nil {
		t.Fatalf("pongo2/v8 compile(%q) failed: %v", tplSrc, err)
	}
	out, err := tpl.Execute(ctx)
	if err != nil {
		t.Fatalf("pongo2/v8 execute(%q) failed: %v", tplSrc, err)
	}
	return out
}

// TestFilterRules_PromptRewrites verifies compat and v8 rewrite choices,
// negative/unchanged cases, and idempotency for every prompt rule in filterRules.
func TestFilterRules_PromptRewrites(t *testing.T) {
	t.Parallel()

	reg := NewRegistry(filterRules()...)

	tests := []struct {
		name           string
		ruleID         string
		src            string
		wantCompat     string
		wantV8         string
		wantApplied    bool
		checkV8Idemp   bool
		skipIdempCheck bool
	}{
		// add-filter: positive cases
		{
			name:        "add two int strings",
			ruleID:      "add-filter",
			src:         `{{ "1"|add:"2" }}`,
			wantCompat:  `{{ "1" + "2" }}`,
			wantV8:      `{{ "1"|add:"2" }}`,
			wantApplied: true,
		},
		{
			name:        "add padded underscored int strings",
			ruleID:      "add-filter",
			src:         `{{ " 1_000 "|add:"-5" }}`,
			wantCompat:  `{{ " 1_000 " + "-5" }}`,
			wantV8:      `{{ " 1_000 "|add:"-5" }}`,
			wantApplied: true,
		},
		{
			name:        "add int string and int",
			ruleID:      "add-filter",
			src:         `{{ "10"|add:5 }}`,
			wantCompat:  `{{ "10" + 5 }}`,
			wantV8:      `{{ "10"|add:5 }}`,
			wantApplied: true,
		},
		{
			name:        "add int and non-numeric string",
			ruleID:      "add-filter",
			src:         `{{ 5|add:"test" }}`,
			wantCompat:  `{{ 5 + "test" }}`,
			wantV8:      `{{ 5|add:"test" }}`,
			wantApplied: true,
		},
		{
			name:        "add float string and int",
			ruleID:      "add-filter",
			src:         `{{ "1.5"|add:1 }}`,
			wantCompat:  `{{ "1.5" + 1 }}`,
			wantV8:      `{{ "1.5"|add:1 }}`,
			wantApplied: true,
		},
		{
			name:        "add var and suffix string",
			ruleID:      "add-filter",
			src:         `{{ x|add:"px" }}`,
			wantCompat:  `{{ x + "px" }}`,
			wantV8:      `{{ x|add:"px" }}`,
			wantApplied: true,
		},
		{
			name:        "add prefix string and var",
			ruleID:      "add-filter",
			src:         `{{ "prefix"|add:n }}`,
			wantCompat:  `{{ "prefix" + n }}`,
			wantV8:      `{{ "prefix"|add:n }}`,
			wantApplied: true,
		},
		{
			name:        "add two vars",
			ruleID:      "add-filter",
			src:         `{{ x|add:y }}`,
			wantCompat:  `{{ x + y }}`,
			wantV8:      `{{ x|add:y }}`,
			wantApplied: true,
		},
		{
			name:        "add with signed negative literal arg",
			ruleID:      "add-filter",
			src:         `{{ a|add:-5 }}`,
			wantCompat:  `{{ a + -5 }}`,
			wantV8:      `{{ a|add:-5 }}`,
			wantApplied: true,
		},
		{
			name:        "add followed by another filter wraps prefix in parens",
			ruleID:      "add-filter",
			src:         `{{ a|add:b|upper }}`,
			wantCompat:  `{{ (a + b)|upper }}`,
			wantV8:      `{{ a|add:b|upper }}`,
			wantApplied: true,
		},
		{
			name:        "add in middle of filter chain wraps preceding chain",
			ruleID:      "add-filter",
			src:         `{{ a|lower|add:b|upper }}`,
			wantCompat:  `{{ (a|lower + b)|upper }}`,
			wantV8:      `{{ a|lower|add:b|upper }}`,
			wantApplied: true,
		},
		{
			name:        "chained add filters compose cleanly in one pass",
			ruleID:      "add-filter",
			src:         `{{ a|add:b|add:c }}`,
			wantCompat:  `{{ (a + b) + c }}`,
			wantV8:      `{{ a|add:b|add:c }}`,
			wantApplied: true,
		},
		{
			name:        "chained add filters followed by upper",
			ruleID:      "add-filter",
			src:         `{{ a|lower|add:b|add:c|upper }}`,
			wantCompat:  `{{ ((a|lower + b) + c)|upper }}`,
			wantV8:      `{{ a|lower|add:b|add:c|upper }}`,
			wantApplied: true,
		},
		{
			name:        "add inside multiplication adds outer parens",
			ruleID:      "add-filter",
			src:         `{{ a|add:b * 2 }}`,
			wantCompat:  `{{ (a + b) * 2 }}`,
			wantV8:      `{{ a|add:b * 2 }}`,
			wantApplied: true,
		},
		{
			name:        "add inside unary minus adds outer parens",
			ruleID:      "add-filter",
			src:         `{{ -a|add:b }}`,
			wantCompat:  `{{ -(a + b) }}`,
			wantV8:      `{{ -a|add:b }}`,
			wantApplied: true,
		},
		{
			name:        "add on RHS of subtraction adds outer parens",
			ruleID:      "add-filter",
			src:         `{{ 10 - a|add:b }}`,
			wantCompat:  `{{ 10 - (a + b) }}`,
			wantV8:      `{{ 10 - a|add:b }}`,
			wantApplied: true,
		},
		{
			name:        "add inside not adds outer parens",
			ruleID:      "add-filter",
			src:         `{% if not a|add:b %}ok{% endif %}`,
			wantCompat:  `{% if not (a + b) %}ok{% endif %}`,
			wantV8:      `{% if not a|add:b %}ok{% endif %}`,
			wantApplied: true,
		},
		{
			name:        "add already parenthesized avoids redundant double parens",
			ruleID:      "add-filter",
			src:         `{{ (a|add:b) * 2 }}`,
			wantCompat:  `{{ (a + b) * 2 }}`,
			wantV8:      `{{ (a|add:b) * 2 }}`,
			wantApplied: true,
		},
		// add-filter: negative / provably unchanged cases
		{
			name:        "add two int literals skipped",
			ruleID:      "add-filter",
			src:         `{{ 5|add:3 }}`,
			wantCompat:  `{{ 5|add:3 }}`,
			wantV8:      `{{ 5|add:3 }}`,
			wantApplied: false,
		},
		{
			name:        "add float and int literals skipped",
			ruleID:      "add-filter",
			src:         `{{ 1.5|add:2 }}`,
			wantCompat:  `{{ 1.5|add:2 }}`,
			wantV8:      `{{ 1.5|add:2 }}`,
			wantApplied: false,
		},
		{
			name:        "add two non-int string literals skipped",
			ruleID:      "add-filter",
			src:         `{{ "abc"|add:"def" }}`,
			wantCompat:  `{{ "abc"|add:"def" }}`,
			wantV8:      `{{ "abc"|add:"def" }}`,
			wantApplied: false,
		},
		{
			name:        "add non-int string and int string skipped",
			ruleID:      "add-filter",
			src:         `{{ "hello"|add:"1" }}`,
			wantCompat:  `{{ "hello"|add:"1" }}`,
			wantV8:      `{{ "hello"|add:"1" }}`,
			wantApplied: false,
		},
		// yesno-two-args
		{
			name:        "yesno two double-quoted options",
			ruleID:      "yesno-two-args",
			src:         `{{ val|yesno:"ja,nein" }}`,
			wantCompat:  `{{ val|yesno:"ja,nein,maybe" }}`,
			wantV8:      `{{ val|yesno:"ja,nein" }}`,
			wantApplied: true,
		},
		{
			name:        "yesno two single-quoted options preserves quote style",
			ruleID:      "yesno-two-args",
			src:         `{{ val|yesno:'on,off' }}`,
			wantCompat:  `{{ val|yesno:'on,off,maybe' }}`,
			wantV8:      `{{ val|yesno:'on,off' }}`,
			wantApplied: true,
		},
		{
			name:        "yesno inside filter tag",
			ruleID:      "yesno-two-args",
			src:         `{% filter yesno:"yes,no" %}x{% endfilter %}`,
			wantCompat:  `{% filter yesno:"yes,no,maybe" %}x{% endfilter %}`,
			wantV8:      `{% filter yesno:"yes,no" %}x{% endfilter %}`,
			wantApplied: true,
		},
		{
			name:        "yesno zero args skipped",
			ruleID:      "yesno-two-args",
			src:         `{{ val|yesno }}`,
			wantCompat:  `{{ val|yesno }}`,
			wantV8:      `{{ val|yesno }}`,
			wantApplied: false,
		},
		{
			name:        "yesno three args skipped",
			ruleID:      "yesno-two-args",
			src:         `{{ val|yesno:"a,b,c" }}`,
			wantCompat:  `{{ val|yesno:"a,b,c" }}`,
			wantV8:      `{{ val|yesno:"a,b,c" }}`,
			wantApplied: false,
		},
		// rjust-negative
		{
			name:        "rjust negative width rewrites to ljust",
			ruleID:      "rjust-negative",
			src:         `{{ x|rjust:-10 }}`,
			wantCompat:  `{{ x|ljust:10 }}`,
			wantV8:      `{{ x|rjust:-10 }}`,
			wantApplied: true,
		},
		{
			name:        "rjust negative inside filter tag",
			ruleID:      "rjust-negative",
			src:         `{% filter rjust:-5 %}x{% endfilter %}`,
			wantCompat:  `{% filter ljust:5 %}x{% endfilter %}`,
			wantV8:      `{% filter rjust:-5 %}x{% endfilter %}`,
			wantApplied: true,
		},
		{
			name:        "rjust positive width skipped",
			ruleID:      "rjust-negative",
			src:         `{{ x|rjust:10 }}`,
			wantCompat:  `{{ x|rjust:10 }}`,
			wantV8:      `{{ x|rjust:10 }}`,
			wantApplied: false,
		},
		// floatformat-empty-arg
		{
			name:         "floatformat empty double-quoted arg",
			ruleID:       "floatformat-empty-arg",
			src:          `{{ num|floatformat:"" }}`,
			wantCompat:   `{{ num|floatformat:0 }}`,
			wantV8:       `{{ num|floatformat }}`,
			wantApplied:  true,
			checkV8Idemp: true,
		},
		{
			name:         "floatformat empty single-quoted arg",
			ruleID:       "floatformat-empty-arg",
			src:          `{{ num|floatformat:'' }}`,
			wantCompat:   `{{ num|floatformat:0 }}`,
			wantV8:       `{{ num|floatformat }}`,
			wantApplied:  true,
			checkV8Idemp: true,
		},
		// urlencode-arg
		{
			name:        "urlencode with non-empty literal arg",
			ruleID:      "urlencode-arg",
			src:         `{{ path|urlencode:"/" }}`,
			wantCompat:  `{{ path|urlencode }}`,
			wantV8:      `{{ path|urlencode:"/" }}`,
			wantApplied: true,
		},
		{
			name:        "urlencode with variable arg",
			ruleID:      "urlencode-arg",
			src:         `{{ path|urlencode:safe_chars }}`,
			wantCompat:  `{{ path|urlencode }}`,
			wantV8:      `{{ path|urlencode:safe_chars }}`,
			wantApplied: true,
		},
		{
			name:        "urlencode with empty string arg does not prompt",
			ruleID:      "urlencode-arg",
			src:         `{{ path|urlencode:"" }}`,
			wantCompat:  `{{ path|urlencode:"" }}`,
			wantV8:      `{{ path|urlencode:"" }}`,
			wantApplied: false,
		},
		// wordwrap-width
		{
			name:        "wordwrap small positive width estimates char columns",
			ruleID:      "wordwrap-width",
			src:         `{{ body|wordwrap:5 }}`,
			wantCompat:  `{{ body|wordwrap:30 }}`,
			wantV8:      `{{ body|wordwrap:5 }}`,
			wantApplied: true,
		},
		{
			name:        "wordwrap boundary width 20 estimates char columns",
			ruleID:      "wordwrap-width",
			src:         `{{ body|wordwrap:20 }}`,
			wantCompat:  `{{ body|wordwrap:120 }}`,
			wantV8:      `{{ body|wordwrap:20 }}`,
			wantApplied: true,
		},
		{
			name:        "wordwrap width above 20 emits warning only",
			ruleID:      "wordwrap-width",
			src:         `{{ body|wordwrap:80 }}`,
			wantCompat:  `{{ body|wordwrap:80 }}`,
			wantV8:      `{{ body|wordwrap:80 }}`,
			wantApplied: false,
		},
		// removetags-invalid-arg
		{
			name:         "removetags space-separated tag list removes dead filter in compat and converts in v8",
			ruleID:       "removetags-invalid-arg",
			src:          `{{ html|removetags:"b span" }}`,
			wantCompat:   `{{ html }}`,
			wantV8:       `{{ html|removetags:"b,span" }}`,
			wantApplied:  true,
			checkV8Idemp: true,
		},
		{
			name:         "removetags single-quoted multi-whitespace tag list preserves quotes in v8",
			ruleID:       "removetags-invalid-arg",
			src:          `{{ html|removetags:'b   i  em' }}`,
			wantCompat:   `{{ html }}`,
			wantV8:       `{{ html|removetags:'b,i,em' }}`,
			wantApplied:  true,
			checkV8Idemp: true,
		},
		{
			name:        "removetags valid comma-separated list does not prompt",
			ruleID:      "removetags-invalid-arg",
			src:         `{{ html|removetags:"b, span" }}`,
			wantCompat:  `{{ html|removetags:"b, span" }}`,
			wantV8:      `{{ html|removetags:"b, span" }}`,
			wantApplied: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := Options{
				OnlyRules:       []string{tt.ruleID},
				IncludeWarnings: false,
			}

			compatRes := runFixCase(t, reg, opts, ModeCompat, tt.src)
			if got := string(compatRes.Rewritten); got != tt.wantCompat {
				t.Errorf("ModeCompat(%q) = %q, want %q", tt.src, got, tt.wantCompat)
			}
			if (len(compatRes.Applied) > 0) != tt.wantApplied {
				t.Errorf("ModeCompat applied count = %d, wantApplied = %v", len(compatRes.Applied), tt.wantApplied)
			}
			if !tt.skipIdempCheck {
				assertIdempotent(t, reg, opts, ModeCompat, compatRes.Rewritten)
			}

			v8Res := runFixCase(t, reg, opts, ModeV8, tt.src)
			if got := string(v8Res.Rewritten); got != tt.wantV8 {
				t.Errorf("ModeV8(%q) = %q, want %q", tt.src, got, tt.wantV8)
			}
			if tt.checkV8Idemp {
				assertIdempotent(t, reg, opts, ModeV8, v8Res.Rewritten)
			}
		})
	}
}

// TestFilterRules_Warnings verifies all advisory warnings emitted by filterRules
// (both positive matches and clean negative controls).
func TestFilterRules_Warnings(t *testing.T) {
	t.Parallel()

	reg := NewRegistry(filterRules()...)

	tests := []struct {
		name        string
		ruleID      string
		src         string
		wantCount   int
		wantSubstrs []string
	}{
		// rjust-negative >10000 warnings
		{
			name:        "rjust width above 10000 warns",
			ruleID:      "rjust-negative",
			src:         `{{ s|rjust:10001 }}`,
			wantCount:   1,
			wantSubstrs: []string{"10,000"},
		},
		{
			name:        "ljust width above 10000 warns",
			ruleID:      "rjust-negative",
			src:         `{{ s|ljust:20000 }}`,
			wantCount:   1,
			wantSubstrs: []string{"10,000"},
		},
		{
			name:        "center width above 10000 warns",
			ruleID:      "rjust-negative",
			src:         `{{ s|center:15000 }}`,
			wantCount:   1,
			wantSubstrs: []string{"10,000"},
		},
		{
			name:      "rjust width at exact limit 10000 does not warn",
			ruleID:    "rjust-negative",
			src:       `{{ s|rjust:10000 }}`,
			wantCount: 0,
		},
		// floatformat warnings
		{
			name:        "floatformat decimals above 1000 warns",
			ruleID:      "floatformat-empty-arg",
			src:         `{{ n|floatformat:1001 }}`,
			wantCount:   1,
			wantSubstrs: []string{"1000"},
		},
		{
			name:        "floatformat negative decimals below -1000 warns",
			ruleID:      "floatformat-empty-arg",
			src:         `{{ n|floatformat:-1001 }}`,
			wantCount:   1,
			wantSubstrs: []string{"1000"},
		},
		{
			name:        "floatformat string decimals above 1000 warns",
			ruleID:      "floatformat-empty-arg",
			src:         `{{ n|floatformat:"2000g" }}`,
			wantCount:   1,
			wantSubstrs: []string{"1000"},
		},
		{
			name:        "floatformat normal usage warns on rounding",
			ruleID:      "floatformat-empty-arg",
			src:         `{{ n|floatformat:2 }}`,
			wantCount:   1,
			wantSubstrs: []string{"half-up"},
		},
		// urlencode / iriencode space warning
		{
			name:        "urlencode warns on space encoding",
			ruleID:      "urlencode-arg",
			src:         `{{ q|urlencode }}`,
			wantCount:   1,
			wantSubstrs: []string{"%20"},
		},
		{
			name:        "iriencode warns on space encoding",
			ruleID:      "urlencode-arg",
			src:         `{{ q|iriencode }}`,
			wantCount:   1,
			wantSubstrs: []string{"%20"},
		},
		// wordwrap dynamic/large warning
		{
			name:        "wordwrap dynamic arg warns",
			ruleID:      "wordwrap-width",
			src:         `{{ body|wordwrap:cols }}`,
			wantCount:   1,
			wantSubstrs: []string{"character column width"},
		},
		// removetags / striptags warnings
		{
			name:        "removetags hyphenated custom element warns runtime error",
			ruleID:      "removetags-invalid-arg",
			src:         `{{ html|removetags:"my-tag" }}`,
			wantCount:   1,
			wantSubstrs: []string{"invalid in v8"},
		},
		{
			name:        "removetags wildcard warns runtime error",
			ruleID:      "removetags-invalid-arg",
			src:         `{{ html|removetags:"b*" }}`,
			wantCount:   1,
			wantSubstrs: []string{"invalid in v8"},
		},
		{
			name:        "removetags empty string warns",
			ruleID:      "removetags-invalid-arg",
			src:         `{{ html|removetags:"" }}`,
			wantCount:   1,
			wantSubstrs: []string{"empty tag list"},
		},
		{
			name:        "removetags valid arg warns whitespace change",
			ruleID:      "removetags-invalid-arg",
			src:         `{{ html|removetags:"b,i" }}`,
			wantCount:   1,
			wantSubstrs: []string{"whitespace"},
		},
		{
			name:        "striptags warns non-tag and 50-pass cap",
			ruleID:      "removetags-invalid-arg",
			src:         `{{ html|striptags }}`,
			wantCount:   1,
			wantSubstrs: []string{"50-pass"},
		},
		// stringformat-validation
		{
			name:        "stringformat arg index warns runtime error",
			ruleID:      "stringformat-validation",
			src:         `{{ x|stringformat:"%[1]s" }}`,
			wantCount:   1,
			wantSubstrs: []string{"argument index"},
		},
		{
			name:        "stringformat dynamic star width warns runtime error",
			ruleID:      "stringformat-validation",
			src:         `{{ x|stringformat:"%*s" }}`,
			wantCount:   1,
			wantSubstrs: []string{"'*'"},
		},
		{
			name:        "stringformat dynamic star precision warns runtime error",
			ruleID:      "stringformat-validation",
			src:         `{{ x|stringformat:"%.*f" }}`,
			wantCount:   1,
			wantSubstrs: []string{"'*'"},
		},
		{
			name:        "stringformat width above 10000 warns runtime error",
			ruleID:      "stringformat-validation",
			src:         `{{ x|stringformat:"%10001s" }}`,
			wantCount:   1,
			wantSubstrs: []string{"10000"},
		},
		{
			name:        "stringformat precision above 10000 warns runtime error",
			ruleID:      "stringformat-validation",
			src:         `{{ x|stringformat:"%.10001f" }}`,
			wantCount:   1,
			wantSubstrs: []string{"10000"},
		},
		{
			name:        "stringformat malformed flag before percent warns runtime error",
			ruleID:      "stringformat-validation",
			src:         `{{ x|stringformat:"%-%" }}`,
			wantCount:   1,
			wantSubstrs: []string{"malformed"},
		},
		{
			name:        "stringformat %+v warns struct/map/slice string conversion",
			ruleID:      "stringformat-validation",
			src:         `{{ x|stringformat:"%+v" }}`,
			wantCount:   1,
			wantSubstrs: []string{"structs, maps, slices"},
		},
		{
			name:        "stringformat %#v warns",
			ruleID:      "stringformat-validation",
			src:         `{{ x|stringformat:"%#v" }}`,
			wantCount:   1,
			wantSubstrs: []string{"structs, maps, slices"},
		},
		{
			name:        "stringformat %T warns",
			ruleID:      "stringformat-validation",
			src:         `{{ x|stringformat:"%T" }}`,
			wantCount:   1,
			wantSubstrs: []string{"defined scalars"},
		},
		{
			name:      "stringformat clean format with literal %% does not warn",
			ruleID:    "stringformat-validation",
			src:       `{{ n|stringformat:"%+05d%% %.2f %#x" }}`,
			wantCount: 0,
		},
		// truncate-ellipsis
		{
			name:        "truncatechars warns on Unicode ellipsis",
			ruleID:      "truncate-ellipsis",
			src:         `{{ s|truncatechars:20 }}`,
			wantCount:   1,
			wantSubstrs: []string{"U+2026"},
		},
		{
			name:        "truncatewords warns on Unicode ellipsis",
			ruleID:      "truncate-ellipsis",
			src:         `{{ s|truncatewords:5 }}`,
			wantCount:   1,
			wantSubstrs: []string{"U+2026"},
		},
		{
			name:      "truncatechars_html not flagged by truncate-ellipsis",
			ruleID:    "truncate-ellipsis",
			src:       `{{ s|truncatechars_html:20 }}`,
			wantCount: 0,
		},
		// strict-int-filters
		{
			name:        "length_is:0 gives specific nil warning",
			ruleID:      "strict-int-filters",
			src:         `{% if items|length_is:0 %}empty{% endif %}`,
			wantCount:   1,
			wantSubstrs: []string{"length_is:0", "nil"},
		},
		{
			name:        "length_is non-zero warns",
			ruleID:      "strict-int-filters",
			src:         `{% if items|length_is:3 %}three{% endif %}`,
			wantCount:   1,
			wantSubstrs: []string{"length_is"},
		},
		{
			name:        "divisibleby warns",
			ruleID:      "strict-int-filters",
			src:         `{% if n|divisibleby:2 %}even{% endif %}`,
			wantCount:   1,
			wantSubstrs: []string{"divisibleby"},
		},
		// filter-output-changes (both expression and {% filter %} tag)
		{
			name:        "filter-output-changes covers expression filters",
			ruleID:      "filter-output-changes",
			src:         `{{ a|title }}{{ b|linenumbers }}{{ c|pluralize }}{{ d|escapejs }}{{ e|center:10 }}{{ f|timesince }}{{ g|timeuntil }}{{ h|filesizeformat }}{{ i|unordered_list }}{{ j|slugify }}{{ k|dictsort:"name" }}{{ l|dictsortreversed:"name" }}`,
			wantCount:   12,
			wantSubstrs: []string{"|title"},
		},
		{
			name:        "filter-output-changes covers filter block tag",
			ruleID:      "filter-output-changes",
			src:         `{% filter title|escapejs %}hello world{% endfilter %}`,
			wantCount:   2,
			wantSubstrs: []string{"|title"},
		},
		{
			name:      "unrelated filters produce zero warnings",
			ruleID:    "filter-output-changes",
			src:       `{{ a|upper|lower|length }}`,
			wantCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := Options{
				OnlyRules:       []string{tt.ruleID},
				IncludeWarnings: true,
			}
			res := runFixCase(t, reg, opts, ModeSafe, tt.src)
			if len(res.Warnings) != tt.wantCount {
				t.Fatalf("Warnings(%q) count = %d, want %d (warnings: %+v)",
					tt.src, len(res.Warnings), tt.wantCount, res.Warnings)
			}
			for _, sub := range tt.wantSubstrs {
				found := false
				for _, w := range res.Warnings {
					if strings.Contains(w.Summary, sub) || strings.Contains(w.LongHelp, sub) {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("warnings for %q missing substring %q; got %+v", tt.src, sub, res.Warnings)
				}
			}
		})
	}
}

// TestTagRules_PromptRewrites verifies compat and v8 rewrites, precedence
// parenthesization, trim-marker preservation, version gating, and idempotency
// for every prompt rule in tagRules.
func TestTagRules_PromptRewrites(t *testing.T) {
	t.Parallel()

	reg := NewRegistry(tagRules()...)

	tests := []struct {
		name         string
		ruleID       string
		from         Version
		src          string
		wantCompat   string
		wantV8       string
		checkV8Idemp bool
		checkCompat  bool
	}{
		{
			name:         "ifequal basic rewrite",
			ruleID:       "deprecated-ifequal",
			src:          `{% ifequal a b %}yes{% else %}no{% endifequal %}`,
			wantCompat:   `{% ifequal a b %}yes{% else %}no{% endifequal %}`,
			wantV8:       `{% if a == b %}yes{% else %}no{% endif %}`,
			checkV8Idemp: true,
		},
		{
			name:         "ifnotequal basic rewrite",
			ruleID:       "deprecated-ifequal",
			src:          `{% ifnotequal a b %}diff{% endifnotequal %}`,
			wantCompat:   `{% ifnotequal a b %}diff{% endifnotequal %}`,
			wantV8:       `{% if a != b %}diff{% endif %}`,
			checkV8Idemp: true,
		},
		{
			name:         "ifequal parenthesizes unparenthesized logic chain on LHS",
			ruleID:       "deprecated-ifequal",
			src:          `{% ifequal a or b c %}yes{% endifequal %}`,
			wantCompat:   `{% ifequal a or b c %}yes{% endifequal %}`,
			wantV8:       `{% if (a or b) == c %}yes{% endif %}`,
			checkV8Idemp: true,
		},
		{
			name:         "ifequal parenthesizes not on RHS and rel chain on LHS",
			ruleID:       "deprecated-ifequal",
			src:          `{% ifequal a < b not c %}yes{% endifequal %}`,
			wantCompat:   `{% ifequal a < b not c %}yes{% endifequal %}`,
			wantV8:       `{% if (a < b) == (not c) %}yes{% endif %}`,
			checkV8Idemp: true,
		},
		{
			name:         "ifequal preserves already parenthesized operands without double parens",
			ruleID:       "deprecated-ifequal",
			src:          `{% ifequal (a or b) (not c) %}yes{% endifequal %}`,
			wantCompat:   `{% ifequal (a or b) (not c) %}yes{% endifequal %}`,
			wantV8:       `{% if (a or b) == (not c) %}yes{% endif %}`,
			checkV8Idemp: true,
		},
		{
			name:         "ifequal preserves whitespace trim markers",
			ruleID:       "deprecated-ifequal",
			src:          `{%- ifequal a b -%}yes{%- else -%}no{%- endifequal -%}`,
			wantCompat:   `{%- ifequal a b -%}yes{%- else -%}no{%- endifequal -%}`,
			wantV8:       `{%- if a == b -%}yes{%- else -%}no{%- endif -%}`,
			checkV8Idemp: true,
		},
		{
			name:         "ifequal with adjacent quoted literals and zero gap",
			ruleID:       "deprecated-ifequal",
			src:          `{% ifequal "a""b" %}yes{% endifequal %}`,
			wantCompat:   `{% ifequal "a""b" %}yes{% endifequal %}`,
			wantV8:       `{% if "a" == "b" %}yes{% endif %}`,
			checkV8Idemp: true,
		},
		{
			name:         "ssi parsed rewrites to include preserving quotes and trim markers",
			ruleID:       "deprecated-ssi",
			src:          `{%- ssi 'partials/nav.html' parsed -%}`,
			wantCompat:   `{%- ssi 'partials/nav.html' parsed -%}`,
			wantV8:       `{%- include 'partials/nav.html' -%}`,
			checkV8Idemp: true,
		},
		{
			name:        "widthratio under v6.1 wraps standalone tag in if max != 0",
			ruleID:      "widthratio-changes",
			from:        VersionV6_1,
			src:         `{% widthratio cur max 100 %}`,
			wantCompat:  `{% if max != 0 %}{% widthratio cur max 100 %}{% endif %}`,
			wantV8:      `{% widthratio cur max 100 %}`,
			checkCompat: true,
		},
		{
			name:        "widthratio under v6.1 parenthesizes logic expr in guard",
			ruleID:      "widthratio-changes",
			from:        VersionV6_1,
			src:         `{% widthratio cur max_a or max_b 100 %}`,
			wantCompat:  `{% if (max_a or max_b) != 0 %}{% widthratio cur max_a or max_b 100 %}{% endif %}`,
			wantV8:      `{% widthratio cur max_a or max_b 100 %}`,
			checkCompat: true,
		},
		{
			name:        "widthratio under v6.1 skips wrapping when already guarded",
			ruleID:      "widthratio-changes",
			from:        VersionV6_1,
			src:         `{% if max != 0 %}{% widthratio cur max 100 %}{% endif %}`,
			wantCompat:  `{% if max != 0 %}{% widthratio cur max 100 %}{% endif %}`,
			wantV8:      `{% if max != 0 %}{% widthratio cur max 100 %}{% endif %}`,
			checkCompat: true,
		},
		{
			name:        "widthratio under v6.1 skips wrapping when as var is present",
			ruleID:      "widthratio-changes",
			from:        VersionV6_1,
			src:         `{% widthratio cur max 100 as pct %}`,
			wantCompat:  `{% widthratio cur max 100 as pct %}`,
			wantV8:      `{% widthratio cur max 100 as pct %}`,
			checkCompat: true,
		},
		{
			name:        "widthratio under v6.1 skips wrapping when max is non-zero literal",
			ruleID:      "widthratio-changes",
			from:        VersionV6_1,
			src:         `{% widthratio cur 100 200 %}`,
			wantCompat:  `{% widthratio cur 100 200 %}`,
			wantV8:      `{% widthratio cur 100 200 %}`,
			checkCompat: true,
		},
		{
			name:        "widthratio under v6.0 does not wrap",
			ruleID:      "widthratio-changes",
			from:        VersionV6,
			src:         `{% widthratio cur max 100 %}`,
			wantCompat:  `{% widthratio cur max 100 %}`,
			wantV8:      `{% widthratio cur max 100 %}`,
			checkCompat: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := Options{
				From:            tt.from,
				OnlyRules:       []string{tt.ruleID},
				IncludeWarnings: false,
			}

			compatRes := runFixCase(t, reg, opts, ModeCompat, tt.src)
			if got := string(compatRes.Rewritten); got != tt.wantCompat {
				t.Errorf("ModeCompat(%q) = %q, want %q", tt.src, got, tt.wantCompat)
			}
			if tt.checkCompat {
				assertIdempotent(t, reg, opts, ModeCompat, compatRes.Rewritten)
			}

			v8Res := runFixCase(t, reg, opts, ModeV8, tt.src)
			if got := string(v8Res.Rewritten); got != tt.wantV8 {
				t.Errorf("ModeV8(%q) = %q, want %q", tt.src, got, tt.wantV8)
			}
			if tt.checkV8Idemp {
				assertIdempotent(t, reg, opts, ModeV8, v8Res.Rewritten)
			}
		})
	}
}

// TestTagRules_Warnings verifies all tag warning rules and negative controls.
func TestTagRules_Warnings(t *testing.T) {
	t.Parallel()

	reg := NewRegistry(tagRules()...)

	tests := []struct {
		name        string
		ruleID      string
		from        Version
		src         string
		wantCount   int
		wantSubstrs []string
	}{
		{
			name:        "plaintext ssi warns",
			ruleID:      "deprecated-ssi",
			src:         `{% ssi "footer.txt" %}`,
			wantCount:   1,
			wantSubstrs: []string{"TemplateLoader", "-sandbox"},
		},
		{
			name:        "for loop with two vars warns",
			ruleID:      "for-loop-scope",
			src:         `{% for k, v in items %}{{ k }}={{ v }}{% endfor %}`,
			wantCount:   1,
			wantSubstrs: []string{`"v"`, "nil"},
		},
		{
			name:      "for loop with single var does not warn",
			ruleID:    "for-loop-scope",
			src:       `{% for item in items %}{{ item }}{% empty %}none{% endfor %}`,
			wantCount: 0,
		},
		{
			name:        "nested for empty referencing forloop warns",
			ruleID:      "for-loop-scope",
			src:         `{% for group in groups %}{% for x in group %}{{ x }}{% empty %}{{ forloop.Counter }}{% endfor %}{% endfor %}`,
			wantCount:   1,
			wantSubstrs: []string{"forloop", "outer loop"},
		},
		{
			name:      "top-level for empty referencing forloop does not warn",
			ruleID:    "for-loop-scope",
			src:       `{% for x in items %}{{ x }}{% empty %}{{ forloop.Counter }}{% endfor %}`,
			wantCount: 0,
		},
		{
			name:      "nested for empty with deeper forloop inside deeper body does not warn",
			ruleID:    "for-loop-scope",
			src:       `{% for g in groups %}{% for x in g %}{{ x }}{% empty %}{% for y in fallback %}{{ forloop.Counter }}{% endfor %}{% endfor %}{% endfor %}`,
			wantCount: 0,
		},
		{
			name:        "dynamic include variable warns",
			ruleID:      "dynamic-include-path",
			src:         `{% include partial_name %}`,
			wantCount:   1,
			wantSubstrs: []string{"containing template"},
		},
		{
			name:        "dynamic include expression warns",
			ruleID:      "dynamic-include-path",
			src:         `{% include "partials/" + name %}`,
			wantCount:   1,
			wantSubstrs: []string{"containing template"},
		},
		{
			name:      "static include string does not warn",
			ruleID:    "dynamic-include-path",
			src:       `{% include "partials/header.html" with title="Hi" only %}`,
			wantCount: 0,
		},
		{
			name:        "widthratio under v6 warns on rounding and max=0",
			ruleID:      "widthratio-changes",
			from:        VersionV6,
			src:         `{% widthratio cur max 100 %}`,
			wantCount:   1,
			wantSubstrs: []string{"banker's rounding"},
		},
		{
			name:        "widthratio with as var under v6.1 warns",
			ruleID:      "widthratio-changes",
			from:        VersionV6_1,
			src:         `{% widthratio cur max 100 as pct %}`,
			wantCount:   1,
			wantSubstrs: []string{"banker's rounding"},
		},
		{
			name:        "spaceless warns on leading/trailing trim",
			ruleID:      "spaceless-trim",
			src:         `{% spaceless %}  <p> <b>hi</b> </p>  {% endspaceless %}`,
			wantCount:   1,
			wantSubstrs: []string{"leading and trailing whitespace"},
		},
		{
			name:        "lorem count > 1 default paragraphs warns",
			ruleID:      "lorem-changes",
			src:         `{% lorem 3 %}`,
			wantCount:   1,
			wantSubstrs: []string{`\n\n`},
		},
		{
			name:        "lorem count > 1 html paragraphs warns",
			ruleID:      "lorem-changes",
			src:         `{% lorem 2 p random %}`,
			wantCount:   1,
			wantSubstrs: []string{`\n\n`},
		},
		{
			name:        "lorem count > 100000 warns runtime error",
			ruleID:      "lorem-changes",
			src:         `{% lorem 100001 w %}`,
			wantCount:   1,
			wantSubstrs: []string{"100000"},
		},
		{
			name:      "lorem default single paragraph does not warn",
			ruleID:    "lorem-changes",
			src:       `{% lorem %}`,
			wantCount: 0,
		},
		{
			name:      "lorem words count <= 100000 does not warn",
			ruleID:    "lorem-changes",
			src:       `{% lorem 10 w %}`,
			wantCount: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := Options{
				From:            tt.from,
				OnlyRules:       []string{tt.ruleID},
				IncludeWarnings: true,
			}
			res := runFixCase(t, reg, opts, ModeSafe, tt.src)
			if len(res.Warnings) != tt.wantCount {
				t.Fatalf("Warnings(%q) count = %d, want %d (warnings: %+v)",
					tt.src, len(res.Warnings), tt.wantCount, res.Warnings)
			}
			for _, sub := range tt.wantSubstrs {
				found := false
				for _, w := range res.Warnings {
					if strings.Contains(w.Summary, sub) || strings.Contains(w.LongHelp, sub) {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("warnings for %q missing substring %q; got %+v", tt.src, sub, res.Warnings)
				}
			}
		})
	}
}

// TestFilterAndTagRules_OpaqueRegions verifies that verbatim blocks, single-line
// comments, and {% comment %} blocks never trigger any filter or tag findings.
func TestFilterAndTagRules_OpaqueRegions(t *testing.T) {
	t.Parallel()

	reg := allFilterAndTagRegistry()
	src := `{% verbatim %}
{{ "10"|add:5 }}
{{ x|yesno:"a,b" }}
{{ x|rjust:-5 }}
{{ x|floatformat:"" }}
{{ x|urlencode:"/" }}
{{ x|wordwrap:5 }}
{{ x|removetags:"b span" }}
{{ x|stringformat:"%[1]s" }}
{{ x|truncatechars:5|length_is:0|title }}
{% ifequal a b %}yes{% endifequal %}
{% ssi "a.html" parsed %}
{% for k, v in items %}{% endfor %}
{% include dyn %}
{% widthratio cur max 100 %}
{% spaceless %}<p>x</p>{% endspaceless %}
{% lorem 3 %}
{% endverbatim %}
{# {{ "10"|add:5 }} {% ifequal a b %}{% endifequal %} {% spaceless %}{% endspaceless %} #}
{% comment %}
{{ x|yesno:"a,b" }} {{ x|floatformat:"" }} {% ssi "a.html" %} {% lorem 5 %}
{% endcomment %}`

	opts := Options{
		From:            VersionV6_1,
		Autoescape:      true,
		IncludeWarnings: true,
		CheckOnly:       true,
		Verify:          true,
	}
	eng, err := NewEngine(reg, opts, ModeAsk, nil)
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	res, err := eng.Process("opaque.html", []byte(src))
	if err != nil {
		t.Fatalf("Process failed: %v", err)
	}
	if res.Changed || len(res.Applied) > 0 || len(res.PendingPrompts) > 0 || len(res.Warnings) > 0 {
		t.Errorf("expected zero findings inside opaque regions; changed=%v applied=%d pending=%d warnings=%d",
			res.Changed, len(res.Applied), len(res.PendingPrompts), len(res.Warnings))
	}
}

// TestFilterAndTagRules_NestedComposition verifies surgical non-overlapping
// composition when multiple filter and tag rules fire inside the same tag.
func TestFilterAndTagRules_NestedComposition(t *testing.T) {
	t.Parallel()

	reg := allFilterAndTagRegistry()

	t.Run("ifequal with inner add-filter under mixed prompt choices", func(t *testing.T) {
		t.Parallel()
		src := `{% ifequal a|add:b c %}match{% endifequal %}`
		opts := Options{
			OnlyRules: []string{"add-filter", "deprecated-ifequal"},
			Verify:    true,
		}
		prompt := func(_ string, _ *syntax.Document, f Finding) (Decision, error) {
			switch f.RuleID {
			case "add-filter":
				ch, _ := selectCompatChoice(f.Choices)
				return Decision{Kind: DecisionApply, Choice: ch}, nil
			case "deprecated-ifequal":
				ch, _ := selectV8Choice(f.Choices)
				return Decision{Kind: DecisionApply, Choice: ch}, nil
			default:
				return Decision{Kind: DecisionSkip}, nil
			}
		}
		eng, err := NewEngine(reg, opts, ModeAsk, prompt)
		if err != nil {
			t.Fatalf("NewEngine failed: %v", err)
		}
		res, err := eng.Process("compose.html", []byte(src))
		if err != nil {
			t.Fatalf("Process failed: %v", err)
		}
		want := `{% if a + b == c %}match{% endif %}`
		if got := string(res.Rewritten); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		out := renderV8(t, string(res.Rewritten), pongo2.Context{"a": "10", "b": 5, "c": "105"})
		if out != "match" {
			t.Errorf("rendered %q, want %q", out, "match")
		}
	})

	t.Run("add-filter composes with yesno-two-args in same filter chain", func(t *testing.T) {
		t.Parallel()
		src := `{{ a|add:b|yesno:"ja,nein" }}`
		opts := Options{
			OnlyRules: []string{"add-filter", "yesno-two-args"},
		}
		res := runFixCase(t, reg, opts, ModeCompat, src)
		want := `{{ (a + b)|yesno:"ja,nein,maybe" }}`
		if got := string(res.Rewritten); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		assertIdempotent(t, reg, opts, ModeCompat, res.Rewritten)
	})

	t.Run("add-filter composes with safe-not-last at shared offset", func(t *testing.T) {
		t.Parallel()
		combined := DefaultRegistry()
		src := `{{ a|add:b|safe|upper }}`
		opts := Options{
			Autoescape: true,
			OnlyRules:  []string{"add-filter", "safe-not-last"},
		}
		res := runFixCase(t, combined, opts, ModeCompat, src)
		want := `{{ (a + b)|upper|safe }}`
		if got := string(res.Rewritten); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		assertIdempotent(t, combined, opts, ModeCompat, res.Rewritten)
	})
}

// TestFilterAndTagRules_LiveV8CompileAndRender runs rewrites through real
// github.com/flosch/pongo2/v8 compilation and execution to prove that rewritten
// templates produce exact expected runtime outputs.
func TestFilterAndTagRules_LiveV8CompileAndRender(t *testing.T) {
	t.Parallel()

	reg := allFilterAndTagRegistry()

	tests := []struct {
		name    string
		ruleID  string
		from    Version
		mode    Mode
		src     string
		wantTpl string
		ctx     pongo2.Context
		wantOut string
	}{
		{
			name:    "add-filter compat string + int concatenates like v6",
			ruleID:  "add-filter",
			mode:    ModeCompat,
			src:     `{{ "10"|add:5 }}`,
			wantTpl: `{{ "10" + 5 }}`,
			wantOut: "105",
		},
		{
			name:    "add-filter v8 string + int parses int like Django",
			ruleID:  "add-filter",
			mode:    ModeV8,
			src:     `{{ "10"|add:5 }}`,
			wantTpl: `{{ "10"|add:5 }}`,
			wantOut: "15",
		},
		{
			name:    "add-filter compat two int strings concatenates",
			ruleID:  "add-filter",
			mode:    ModeCompat,
			src:     `{{ "1"|add:"2" }}`,
			wantTpl: `{{ "1" + "2" }}`,
			wantOut: "12",
		},
		{
			name:    "add-filter compat int + non-int string concatenates instead of empty",
			ruleID:  "add-filter",
			mode:    ModeCompat,
			src:     `{{ 5|add:"test" }}`,
			wantTpl: `{{ 5 + "test" }}`,
			wantOut: "5test",
		},
		{
			name:    "add-filter compat negative literal arg parses and computes",
			ruleID:  "add-filter",
			mode:    ModeCompat,
			src:     `{{ a|add:-5 }}`,
			wantTpl: `{{ a + -5 }}`,
			ctx:     pongo2.Context{"a": 12},
			wantOut: "7",
		},
		{
			name:    "add-filter compat middle of chain lower/add/upper",
			ruleID:  "add-filter",
			mode:    ModeCompat,
			src:     `{{ a|lower|add:b|upper }}`,
			wantTpl: `{{ (a|lower + b)|upper }}`,
			ctx:     pongo2.Context{"a": "Hi", "b": 42},
			wantOut: "HI42",
		},
		{
			name:    "add-filter compat chained add filters",
			ruleID:  "add-filter",
			mode:    ModeCompat,
			src:     `{{ a|add:b|add:c }}`,
			wantTpl: `{{ (a + b) + c }}`,
			ctx:     pongo2.Context{"a": "v", "b": 1, "c": 2},
			wantOut: "v12",
		},
		{
			name:    "add-filter compat inside multiplication",
			ruleID:  "add-filter",
			mode:    ModeCompat,
			src:     `{{ a|add:b * 2 }}`,
			wantTpl: `{{ (a + b) * 2 }}`,
			ctx:     pongo2.Context{"a": 3, "b": 4},
			wantOut: "14",
		},
		{
			name:    "yesno-two-args compat renders maybe on nil",
			ruleID:  "yesno-two-args",
			mode:    ModeCompat,
			src:     `{{ x|yesno:"ja,nein" }}`,
			wantTpl: `{{ x|yesno:"ja,nein,maybe" }}`,
			ctx:     pongo2.Context{"x": nil},
			wantOut: "maybe",
		},
		{
			name:    "yesno-two-args v8 renders second option on nil",
			ruleID:  "yesno-two-args",
			mode:    ModeV8,
			src:     `{{ x|yesno:"ja,nein" }}`,
			wantTpl: `{{ x|yesno:"ja,nein" }}`,
			ctx:     pongo2.Context{"x": nil},
			wantOut: "nein",
		},
		{
			name:    "rjust-negative compat left-aligns via ljust",
			ruleID:  "rjust-negative",
			mode:    ModeCompat,
			src:     `[{{ "x"|rjust:-5 }}]`,
			wantTpl: `[{{ "x"|ljust:5 }}]`,
			wantOut: "[x    ]",
		},
		{
			name:    "floatformat-empty-arg compat compiles and rounds to int",
			ruleID:  "floatformat-empty-arg",
			mode:    ModeCompat,
			src:     `{{ 3.14|floatformat:"" }}`,
			wantTpl: `{{ 3.14|floatformat:0 }}`,
			wantOut: "3",
		},
		{
			name:    "floatformat-empty-arg v8 compiles and uses default -1",
			ruleID:  "floatformat-empty-arg",
			mode:    ModeV8,
			src:     `{{ 3.14|floatformat:"" }}`,
			wantTpl: `{{ 3.14|floatformat }}`,
			wantOut: "3.1",
		},
		{
			name:    "urlencode-arg compat escapes slash like v6",
			ruleID:  "urlencode-arg",
			mode:    ModeCompat,
			src:     `{{ "a/b"|urlencode:"/" }}`,
			wantTpl: `{{ "a/b"|urlencode }}`,
			wantOut: "a%2Fb",
		},
		{
			name:    "urlencode-arg v8 keeps slash unescaped",
			ruleID:  "urlencode-arg",
			mode:    ModeV8,
			src:     `{{ "a/b"|urlencode:"/" }}`,
			wantTpl: `{{ "a/b"|urlencode:"/" }}`,
			wantOut: "a/b",
		},
		{
			name:    "removetags space-separated rewrite compiles and removes both tags",
			ruleID:  "removetags-invalid-arg",
			mode:    ModeV8,
			src:     `{{ "<b>hi</b> <span>yo</span>"|removetags:"b span" }}`,
			wantTpl: `{{ "<b>hi</b> <span>yo</span>"|removetags:"b,span" }}`,
			wantOut: "hi yo",
		},
		{
			name:    "deprecated-ifequal with logic expr compiles and evaluates with parens",
			ruleID:  "deprecated-ifequal",
			mode:    ModeV8,
			src:     `{% ifequal a or b c %}yes{% else %}no{% endifequal %}`,
			wantTpl: `{% if (a or b) == c %}yes{% else %}no{% endif %}`,
			ctx:     pongo2.Context{"a": false, "b": "hi", "c": "hi"},
			wantOut: "yes",
		},
		{
			name:    "deprecated-ifequal with not on RHS compiles and evaluates",
			ruleID:  "deprecated-ifequal",
			mode:    ModeV8,
			src:     `{% ifequal a not b %}same{% else %}diff{% endifequal %}`,
			wantTpl: `{% if a == (not b) %}same{% else %}diff{% endif %}`,
			ctx:     pongo2.Context{"a": true, "b": false},
			wantOut: "same",
		},
		{
			name:    "deprecated-ifnotequal renders body when unequal",
			ruleID:  "deprecated-ifequal",
			mode:    ModeV8,
			src:     `{% ifnotequal a b %}diff{% endifnotequal %}`,
			wantTpl: `{% if a != b %}diff{% endif %}`,
			ctx:     pongo2.Context{"a": 1, "b": 2},
			wantOut: "diff",
		},
		{
			name:    "widthratio v6.1 compat renders empty string when max is 0",
			ruleID:  "widthratio-changes",
			from:    VersionV6_1,
			mode:    ModeCompat,
			src:     `[{% widthratio cur max 100 %}]`,
			wantTpl: `[{% if max != 0 %}{% widthratio cur max 100 %}{% endif %}]`,
			ctx:     pongo2.Context{"cur": 5, "max": 0},
			wantOut: "[]",
		},
		{
			name:    "widthratio v6.1 compat renders normal ratio when max is non-zero",
			ruleID:  "widthratio-changes",
			from:    VersionV6_1,
			mode:    ModeCompat,
			src:     `[{% widthratio cur max 100 %}]`,
			wantTpl: `[{% if max != 0 %}{% widthratio cur max 100 %}{% endif %}]`,
			ctx:     pongo2.Context{"cur": 50, "max": 100},
			wantOut: "[50]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := Options{
				From:            tt.from,
				OnlyRules:       []string{tt.ruleID},
				IncludeWarnings: false,
			}
			res := runFixCase(t, reg, opts, tt.mode, tt.src)
			gotTpl := string(res.Rewritten)
			if gotTpl != tt.wantTpl {
				t.Fatalf("rewritten = %q, want %q", gotTpl, tt.wantTpl)
			}
			gotOut := renderV8(t, gotTpl, tt.ctx)
			if gotOut != tt.wantOut {
				t.Errorf("renderV8(%q) = %q, want %q", gotTpl, gotOut, tt.wantOut)
			}
		})
	}
}

// TestFilterAndTagRules_RegistrySelection verifies that filterRules() and
// tagRules() select cleanly by category and expose unique non-empty rule metadata.
func TestFilterAndTagRules_RegistrySelection(t *testing.T) {
	t.Parallel()

	reg := allFilterAndTagRegistry()
	seen := make(map[string]bool)
	for _, r := range reg.Rules() {
		if r.ID == "" || r.Summary == "" || r.Check == nil {
			t.Errorf("rule %+v missing required metadata or Check", r)
		}
		if seen[r.ID] {
			t.Errorf("duplicate rule ID %q", r.ID)
		}
		seen[r.ID] = true
	}

	selectedFilters, err := reg.Select(Options{OnlyRules: []string{"filter"}})
	if err != nil {
		t.Fatalf("Select(filter) failed: %v", err)
	}
	if len(selectedFilters) != len(filterRules()) {
		t.Errorf("Select(filter) returned %d rules, want %d", len(selectedFilters), len(filterRules()))
	}

	selectedTags, err := reg.Select(Options{OnlyRules: []string{"tag"}})
	if err != nil {
		t.Fatalf("Select(tag) failed: %v", err)
	}
	if len(selectedTags) != len(tagRules()) {
		t.Errorf("Select(tag) returned %d rules, want %d", len(selectedTags), len(tagRules()))
	}
}
