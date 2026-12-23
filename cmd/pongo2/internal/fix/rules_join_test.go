package fix

import (
	"strings"
	"testing"

	"github.com/flosch/pongo2/v8"
)

// TestRawJoinKeepsV6Output verifies the rewrites of |join where v6 used the raw
// text, and that they render what pongo2 v6.0.0 and v6.1.0 rendered.
func TestRawJoinKeepsV6Output(t *testing.T) {
	t.Parallel()
	ctx := pongo2.Context{"n": []int{1, 2, 3}, "l": []string{"p", "<q>"}, "s": "x<b>", "m": map[string]int{"p,<q>": 7}}
	for _, tt := range []struct {
		name, src, want, v6 string
	}{
		{
			"cycle with a plain separator",
			`{% for i in n %}{% cycle l|join:"," s %}{% endfor %}`,
			`{% for i in n %}{% cycle l|safeseq|join:"," s|safe %}{% endfor %}`,
			`p,<q>x<b>p,<q>`,
		},
		{
			"named cycle with an HTML separator",
			`{% for i in n %}{%- cycle l|join:"<br>" s as c %}[{{ c }}]{% endfor %}`,
			`{% for i in n %}{%- set _sep = "<br>"|safe %}{% cycle (l|safeseq|join:_sep) s|safe as c %}[{{ c }}]{% endfor %}`,
			`p<br><q>[p<br><q>]x<b>[x<b>]p<br><q>[p<br><q>]`,
		},
		{
			"cycle with |safe",
			`{% for i in n %}{% cycle l|join:"<br>"|safe s %}{% endfor %}`,
			`{% for i in n %}{% set _sep = "<br>"|safe %}{% cycle (l|safeseq|join:_sep) s|safe %}{% endfor %}`,
			`p<br><q>x<b>p<br><q>`,
		},
		{
			"cycle with a later filter",
			`{% for i in n %}{% cycle l|join:","|upper s %}{% endfor %}`,
			`{% for i in n %}{% cycle l|safeseq|join:","|upper|safe s|safe %}{% endfor %}`,
			`P,<Q>x<b>P,<Q>`,
		},
		{
			"cycle with a parenthesized next argument",
			`{% for i in n %}{% cycle s l|join:"&" (s) %}{% endfor %}`,
			`{% for i in n %}{% set _sep = "&"|safe %}{% cycle s|safe (l|safeseq|join:_sep) (s)|safe %}{% endfor %}`,
			`x<b>p&<q>x<b>`,
		},
		{
			"cycle with an operand",
			`{% for i in n %}{% cycle l|join:"," + s l|join:","|length -1 %}{% endfor %}`,
			`{% for i in n %}{% cycle (l|safeseq|join:","|stringformat:"%s" + s)|safe (l|safeseq|join:","|length -1)|safe %}{% endfor %}`,
			`p,<q>x<b>4p,<q>x<b>`,
		},
		{
			"firstof with |safe",
			`{% firstof l|join:"<br>"|safe (s) %}`,
			`{% set _sep = "<br>"|safe %}{% firstof (l|safeseq|join:_sep) (s) %}`,
			`p<br><q>`,
		},
		{
			"firstof with |safe before another filter",
			`{% firstof l|join:"<br>"|safe|upper s %}`,
			`{% set _sep = "<br>"|safe %}{% firstof l|safeseq|join:_sep|upper|safe s %}`,
			`P<BR><Q>`,
		},
		{
			"output of an unsafe string",
			`{{ l|join:","|upper }}`,
			`{{ l|safeseq|join:","|upper }}`,
			`P,&lt;Q&gt;`,
		},
		{
			"output with a filter that keeps values safe",
			`{{ l|join:"<br>"|slice:":3" }}`,
			`{% with _sep="<br>"|safe %}{{ l|safeseq|join:_sep|stringformat:"%s"|slice:":3" }}{% endwith %}`,
			`p&lt;b`,
		},
		{
			"output of the length",
			`{{ l|join:","|length }}`,
			`{{ l|safeseq|join:","|length }}`,
			`5`,
		},
		{
			"output of linebreaks",
			`{{ l|join:","|linebreaks }}`,
			`{{ l|safeseq|join:","|stringformat:"%s"|safe|linebreaks|escape }}`,
			`&lt;p&gt;p,&lt;q&gt;&lt;/p&gt;`,
		},
		{
			"operands",
			`{{ l|join:"," + l|join:"," }}`,
			`{{ l|safeseq|join:","|stringformat:"%s" + l|safeseq|join:","|stringformat:"%s" }}`,
			`p,&lt;q&gt;p,&lt;q&gt;`,
		},
		{
			"set with |safe",
			`{% set q = l|join:"<br>"|safe|upper %}{{ q }}`,
			`{% set _sep = "<br>"|safe %}{% set q = l|safeseq|join:_sep|upper %}{{ q }}`,
			`P&lt;BR&gt;&lt;Q&gt;`,
		},
		{
			"with",
			`{% with q=l|join:","|safe|slice:":3" %}{{ q }}{% endwith %}`,
			`{% with q=l|safeseq|join:","|stringformat:"%s"|slice:":3" %}{{ q }}{% endwith %}`,
			`p,&lt;`,
		},
		{
			"with and an HTML truncating filter",
			`{% with q=n|join:" & "|truncatechars_html:20 %}{{ q }}{% endwith %}`,
			`{% set _sep = " & "|safe %}{% with q=n|safeseq|join:_sep|stringformat:"%s"|safe|truncatechars_html:20 %}{{ q }}{% endwith %}`,
			`1 & 2 & 3`,
		},
		{
			"macro argument",
			`{% macro w(a) %}{{ a }}{% endmacro %}{{ w(l|join:"<br>"|safe|upper) }}`,
			`{% macro w(a) %}{{ a }}{% endmacro %}{% with _sep="<br>"|safe %}{{ w(l|safeseq|join:_sep|upper) }}{% endwith %}`,
			`P&lt;BR&gt;&lt;Q&gt;`,
		},
		{
			"comparison",
			`{% if l|join:"," == "p,<q>" %}Y{% else %}N{% endif %}`,
			`{% if l|safeseq|join:"," == "p,<q>" %}Y{% else %}N{% endif %}`,
			`Y`,
		},
		{
			"subscript",
			`{{ m[l|join:","] }}`,
			`{{ m[l|safeseq|join:","] }}`,
			`7`,
		},
		{
			"same output in both versions",
			`{{ l|join:", " }}{{ l|join:"<br>"|lower|default:"-" }}{% if l|join:"," %}Y{% endif %}{% set q = l|join:"," %}{{ q }}`,
			`{{ l|join:", " }}{{ l|join:"<br>"|lower|default:"-" }}{% if l|join:"," %}Y{% endif %}{% set q = l|join:"," %}{{ q }}`,
			`p, &lt;q&gt;p&lt;br&gt;&lt;q&gt;Yp,&lt;q&gt;`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			opts := Options{Autoescape: true, Verify: true}
			res := runDefaultEngine(t, opts, ModeCompat, tt.src)
			if got := string(res.Rewritten); got != tt.want {
				t.Fatalf("\n got %s\nwant %s", got, tt.want)
			}
			if len(res.Applied) > 9 {
				t.Errorf("the rules undo each other: %d findings applied", len(res.Applied))
			}
			if out := renderInPongo2V8(t, tt.want, ctx, nil); out != tt.v6 {
				t.Errorf("%s renders %q, want the v6 output %q", tt.want, out, tt.v6)
			}
			if again := runDefaultEngine(t, opts, ModeCompat, tt.want); again.Changed {
				t.Errorf("a second run changes the result to %s", again.Rewritten)
			}
			if v8 := runDefaultEngine(t, opts, ModeV8, tt.src); strings.Contains(string(v8.Rewritten), "safeseq") {
				t.Errorf("ModeV8 marks items safe: %s", v8.Rewritten)
			}
		})
	}
}

// TestRawJoinInMacroDefault verifies that a separator that can't be bound to a
// variable is reported instead.
func TestRawJoinInMacroDefault(t *testing.T) {
	t.Parallel()
	const src = `{% macro m(a=l|join:"<br>"|upper) %}{{ a }}{% endmacro %}`
	res := runEscapeFix(t, src, Options{Autoescape: true, IncludeWarnings: true}, ModeCompat, nil)
	if res.Changed || len(res.Warnings) != 1 || res.Warnings[0].RuleID != "join-autoescape" {
		t.Errorf("got %s with warnings %+v, want one for join-autoescape", res.Rewritten, res.Warnings)
	}
}

// TestPassThroughFiltersStayEscapedInCompat verifies that values v6 escaped stay
// escaped if a later filter returns its input, and with it the safe flag, as it is.
func TestPassThroughFiltersStayEscapedInCompat(t *testing.T) {
	t.Parallel()
	set := pongo2.NewSet("pass-through", pongo2.DefaultLoader)
	if err := set.RegisterFilter("same", func(in, _ *pongo2.Value) (*pongo2.Value, error) { return in, nil }); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{
		`{{ l|join:","|# }}`,
		`{{ l|join:","|# + s }}`,
		`{{ l|join:"<br>"|upper|# }}`,
		`{% firstof l|join:","|# %}`,
		`{% set q = l|join:","|# %}{{ q }}`,
		`{% set q = l|join:","|safe|# %}{{ q }}`,
		`{% set q = s|safe|# %}{{ q }}`,
		`{% with q=s|safe|lower|# %}{{ q }}{% endwith %}`,
		`{% macro m(a) %}{{ a }}{% endmacro %}{{ m(s|safe|#) }}`,
		`{% set q = s|urlize|# %}{{ q }}`,
		`{{ s|linebreaks|# }}`,
	} {
		for _, filter := range []string{"same", "get_digit:1", "random|same"} {
			in := strings.ReplaceAll(src, "#", filter)
			res := runDefaultEngine(t, Options{Autoescape: true, Verify: true}, ModeCompat, in)
			tpl, err := set.FromBytes(res.Rewritten)
			if err != nil {
				t.Fatal(err)
			}
			out, err := tpl.Execute(pongo2.Context{"l": []string{"<", "<"}, "s": "<<"})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out, "<") {
				t.Errorf("%s: %s renders raw %q", in, res.Rewritten, out)
			}
		}
	}
}
