package pongo2

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

func TestTemplateExecuteWriter(t *testing.T) {
	tpl, err := FromString("Hello {{ name }}!")
	if err != nil {
		t.Fatalf("FromString failed: %v", err)
	}

	var buf bytes.Buffer
	err = tpl.ExecuteWriter(Context{"name": "World"}, &buf)
	if err != nil {
		t.Fatalf("ExecuteWriter failed: %v", err)
	}

	if buf.String() != "Hello World!" {
		t.Errorf("ExecuteWriter result = %q, want %q", buf.String(), "Hello World!")
	}
}

func TestTemplateExecuteWriterUnbuffered(t *testing.T) {
	tpl, err := FromString("Hello {{ name }}!")
	if err != nil {
		t.Fatalf("FromString failed: %v", err)
	}

	var buf bytes.Buffer
	err = tpl.ExecuteWriterUnbuffered(Context{"name": "World"}, &buf)
	if err != nil {
		t.Fatalf("ExecuteWriterUnbuffered failed: %v", err)
	}

	if buf.String() != "Hello World!" {
		t.Errorf("ExecuteWriterUnbuffered result = %q, want %q", buf.String(), "Hello World!")
	}
}

func TestMust(t *testing.T) {
	t.Run("successful Must", func(t *testing.T) {
		tpl := Must(FromString("test"))
		if tpl == nil {
			t.Error("Must should return template on success")
		}
	})

	t.Run("Must with error", func(t *testing.T) {
		defer func() {
			if r := recover(); r == nil {
				t.Error("Must should panic on error")
			}
		}()
		Must(FromString("{% invalid %}"))
	})
}

func TestTokenString(t *testing.T) {
	token := &Token{
		Typ:      TokenHTML,
		Val:      "test",
		Line:     1,
		Col:      5,
		Filename: "test.tpl",
	}

	str := token.String()
	if !strings.Contains(str, "test") {
		t.Errorf("Token.String() should contain value, got %q", str)
	}
}

func TestInheritanceBlocksSuperAndOverrides(t *testing.T) {
	t.Run("nested block restores outer block.Super", func(t *testing.T) {
		fs := fstest.MapFS{
			"base.html":  {Data: []byte(`{% block outer %}BASE_OUTER({% block inner %}BASE_INNER{% endblock %}){% endblock %}`)},
			"child.html": {Data: []byte(`{% extends "base.html" %}{% block outer %}{% block inner %}CHILD_INNER{% endblock %}|{{ block.Super }}{% endblock %}`)},
		}
		tpl, err := NewSet("nested-block", NewFSLoader(fs)).FromFile("child.html")
		if err != nil {
			t.Fatalf("FromFile: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		want := "CHILD_INNER|BASE_OUTER(CHILD_INNER)"
		if out != want {
			t.Errorf("got %q, want %q", out, want)
		}
	})

	t.Run("3-level block.Super and for-loop block.Super preserve context", func(t *testing.T) {
		fs := fstest.MapFS{
			"base.html": {Data: []byte(`{% block c %}[{{ msg }}]{% endblock %}`)},
			"mid.html":  {Data: []byte(`{% extends "base.html" %}{% block c %}{% set msg = "hi" %}{{ block.Super }}{% endblock %}`)},
			"leaf.html": {Data: []byte(`{% extends "mid.html" %}{% block c %}{{ block.Super }}{% endblock %}`)},
		}
		tpl, err := NewSet("three-level", NewFSLoader(fs)).FromFile("leaf.html")
		if err != nil {
			t.Fatalf("FromFile: %v", err)
		}
		if out, err := tpl.Execute(nil); err != nil || out != "[hi]" {
			t.Errorf("3-level super: got %q, %v; want %q", out, err, "[hi]")
		}

		fs2 := fstest.MapFS{
			"base.html":  {Data: []byte(`{% block c %}[{{ x }}]{% endblock %}`)},
			"child.html": {Data: []byte(`{% extends "base.html" %}{% block c %}{% for x in ["a", "b"] %}{{ block.Super }}{% endfor %}{% endblock %}`)},
		}
		tpl2, err := NewSet("for-super", NewFSLoader(fs2)).FromFile("child.html")
		if err != nil {
			t.Fatalf("FromFile: %v", err)
		}
		if out, err := tpl2.Execute(nil); err != nil || out != "[a][b]" {
			t.Errorf("for-loop super: got %q, %v; want %q", out, err, "[a][b]")
		}
	})

	t.Run("ExecuteBlocks supports block.Super and isolates Private across blocks", func(t *testing.T) {
		fs := fstest.MapFS{
			"base.html":  {Data: []byte(`{% block a %}BASE_A{% endblock %}{% block b %}{% block c %}BASE_C{% endblock %}{% endblock %}`)},
			"child.html": {Data: []byte(`{% extends "base.html" %}{% block a %}{{ block.Super }}_CHILD_A{% endblock %}{% block b %}{% set leaked = "yes" %}{% block c %}CHILD_C{% endblock %}{% endblock %}`)},
		}
		tpl, err := NewSet("exec-blocks-super", NewFSLoader(fs)).FromFile("child.html")
		if err != nil {
			t.Fatalf("FromFile: %v", err)
		}
		res, err := tpl.ExecuteBlocks(nil, []string{"b", "a"})
		if err != nil {
			t.Fatalf("ExecuteBlocks: %v", err)
		}
		if res["a"] != "BASE_A_CHILD_A" {
			t.Errorf("block a = %q, want %q", res["a"], "BASE_A_CHILD_A")
		}
	})

	t.Run("child macro override wins in Execute as well as ExecuteBlocks", func(t *testing.T) {
		fs := fstest.MapFS{
			"base.html":  {Data: []byte(`{% macro greet() %}BASE{% endmacro %}{% block content %}{{ greet() }}{% endblock %}`)},
			"child.html": {Data: []byte(`{% extends "base.html" %}{% macro greet() %}CHILD{% endmacro %}`)},
		}
		tpl, err := NewSet("macro-override", NewFSLoader(fs)).FromFile("child.html")
		if err != nil {
			t.Fatalf("FromFile: %v", err)
		}
		if out, err := tpl.Execute(nil); err != nil || out != "CHILD" {
			t.Errorf("Execute = %q, %v; want %q", out, err, "CHILD")
		}
		if res, err := tpl.ExecuteBlocks(nil, []string{"content"}); err != nil || res["content"] != "CHILD" {
			t.Errorf("ExecuteBlocks = %q, %v; want %q", res["content"], err, "CHILD")
		}
	})
}

func TestExecuteBlocksWhitespaceConsistencyAndRace(t *testing.T) {
	fs := fstest.MapFS{
		"base.tpl":  {Data: []byte("{% block outer %}{% block inner %}default{% endblock %}{% endblock %}")},
		"child.tpl": {Data: []byte("{% extends \"base.tpl\" %}{% block inner %}\nhello\n{% endblock %}")},
	}
	set := NewSet("ws-race", NewFSLoader(fs))
	set.Options.TrimBlocks = true

	tpl, err := set.FromFile("child.tpl")
	if err != nil {
		t.Fatal(err)
	}
	res1, err := tpl.ExecuteBlocks(nil, []string{"outer"})
	if err != nil {
		t.Fatal(err)
	}
	if res1["outer"] != "hello\n" {
		t.Errorf("ExecuteBlocks before Execute = %q, want %q", res1["outer"], "hello\n")
	}

	for range 30 {
		tpl2, err := set.FromFile("child.tpl")
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, _ = tpl2.ExecuteBlocks(nil, []string{"outer"})
		}()
		go func() {
			defer wg.Done()
			<-start
			_, _ = tpl2.Execute(nil)
		}()
		close(start)
		wg.Wait()
	}
}

// TestLStripBlocksLineBoundaries distinguishes indentation from spaces between inline elements.
func TestLStripBlocksLineBoundaries(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, source, want string
	}{
		{"after variable", "{{ name }} {% if true %}Smith{% endif %}", "John Smith"},
		{"after block", "{% if true %}John{% endif %}\t{% if true %}Smith{% endif %}", "John\tSmith"},
		{"after verbatim", "{% verbatim %}John{% endverbatim %} {% if true %}Smith{% endif %}", "John Smith"},
		{"first line", " \t{% if true %}Smith{% endif %}", "Smith"},
		{"next line", "{{ name }}\r\n \t{% if true %}Smith{% endif %}", "John\r\nSmith"},
		{"after trimmed newline", "{% if true %}\n  {% if true %}Smith{% endif %}{% endif %}", "Smith"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			set := NewSet("lstrip", &DummyLoader{})
			set.Options.LStripBlocks = true
			set.Options.TrimBlocks = true
			tpl, err := set.FromString(tc.source)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := tpl.Execute(Context{"name": "John"}); err != nil || got != tc.want {
				t.Errorf("Execute() = %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

// TestWhitespaceControls checks that each delimiter controls its own side on repeated renders.
func TestWhitespaceControls(t *testing.T) {
	t.Parallel()
	both := Options{LStripBlocks: true, TrimBlocks: true}
	for _, tc := range []struct {
		name, source, want string
		options            Options
	}{
		{"defaults", "  {# note #}\n  {% if true %}\nX{% endif %}\n", "  \n  \nX\n", Options{}},
		{"left minus", "A \t\r\n {#- note #}  B", "A  B", Options{}},
		{"right minus", "A  {# note -#} \t\r\n\n B", "A  B", Options{}},
		{"both minus", "A \n {#- note -#} \n B", "AB", Options{}},
		{"empty comment", "A  {#-#}  B", "A  B", Options{}},
		{"adjacent comments", "A  {#- a -#}{# b #}  B", "A  B", Options{}},
		{"separate comments", "A  {# a #}  {#- b -#}  B", "A  B", Options{}},
		{"comment before variable", "A {# note -#}{{ ' B ' }} C", "A  B  C", Options{}},
		{"comment lstrip", "A\n \t{# note #}\nB", "A\n\nB", Options{LStripBlocks: true}},
		{"comment trim", "A\n  {# note #}\r\n\r\nB", "A\n  \r\nB", Options{TrimBlocks: true}},
		{"space before newline", "A{# note #} \nB", "A \nB", both},
		{"comment both", "A\n  {# note #}\nB", "A\nB", both},
		{"inline comment", "{{ 'A' }} {# note #} B", "A  B", both},
		{"comment left plus", "A\n  {#+ note #}\nB", "A\n  B", both},
		{"comment right plus", "A\n  {# note +#}\nB", "A\n\nB", both},
		{"comment both plus", "A\n  {#+ note +#}\nB", "A\n  \nB", both},
		{"mixed comment", "A\n  {#- note +#}\nB", "A\nB", both},
		{"block left plus", "A\n  {%+ if true %}\nB{% endif %}", "A\n  B", both},
		{"block right plus", "A\n  {% if true +%}\r\nB{% endif %}", "A\n\r\nB", both},
		{"block both plus", "A\n  {%+ if true +%}\nB{% endif %}", "A\n  \nB", both},
		{"end tag plus", "{% if true %}X\n  {%+ endif +%}\nY", "X\n  \nY", both},
		{"mixed block", "A\n  {%+ if true -%}\n B \n{%- endif +%}\nC", "A\n  B\nC", both},
		{"plus with defaults", "  {%+ if true +%}\nX{% endif %}", "  \nX", Options{}},
		{"plus is local", "  {%+ if true +%}\nX\n  {% endif %}\nY", "  \nX\nY", both},
		{"comment before tag", "A\n  {# note #}  {% if true %}\nB{% endif %}", "A\n  B", both},
		{"block minus across comment", "{% if true -%}  {# note #}\nB{% endif %}", "B", Options{}},
		{"variable preserves whitespace", "A\n  {{ 'X' }}\nB", "A\n  X\nB", both},
		{"addition", "{% if 1+2 == 3 +%}\n{{ 1+2 }}{% endif %}", "\n3", both},
		{"literal markers", "{% verbatim %} {#- x -#} {%+ if true +%} {% endverbatim %}", " {#- x -#} {%+ if true +%} ", both},
		{"verbatim outside", "  {% verbatim %}\n X\n  {% endverbatim %}\nY", "\n X\n  Y", both},
		{"verbatim plus", "  {%+ verbatim %}\n X\n  {% endverbatim +%}\nY", "  \n X\n  \nY", both},
		{"endverbatim minus across comment", "{% verbatim %}X{% endverbatim -%}{# note #}  B", "XB", Options{}},
		{"endverbatim minus across spaced comment", "{% verbatim %}X{% endverbatim -%}  {# note #}  B", "XB", Options{}},
		{"endverbatim minus stops at next tag", "{% verbatim %}X{% endverbatim -%}  {% if true %}  Y{% endif %}", "X  Y", Options{}},
		{"verbatim left minus across comment", "A  {# note #}  {%- verbatim %}X{% endverbatim %}", "AX", Options{}},
		{"verbatim left minus preserves prior verbatim", "{% verbatim %}A  {% endverbatim %}  {# note #}  {%- verbatim %}B{% endverbatim %}", "A  B", Options{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tpl, err := NewSet("whitespace", &DummyLoader{}).FromString(tc.source)
			if err != nil {
				t.Fatal(err)
			}
			if tc.options != (Options{}) {
				tpl.Options.Update(&tc.options)
			}
			for range 2 {
				if got, err := tpl.Execute(nil); err != nil || got != tc.want {
					t.Errorf("Execute() = %q, %v, want %q", got, err, tc.want)
				}
			}
		})
	}
}

func TestWhitespaceOptionsAndEstimatedSize(t *testing.T) {
	t.Run("LStripBlocks only strips at start of line", func(t *testing.T) {
		set := NewSet("lstrip", &DummyLoader{})
		set.Options.LStripBlocks = true
		tpl, err := set.FromString("Hello   {% if true %}World{% endif %}\n   {% if true %}Line2{% endif %}")
		if err != nil {
			t.Fatal(err)
		}
		out, err := tpl.Execute(nil)
		if err != nil {
			t.Fatal(err)
		}
		want := "Hello   World\nLine2"
		if out != want {
			t.Errorf("got %q, want %q", out, want)
		}
	})

	t.Run("TrimBlocks strips CRLF", func(t *testing.T) {
		set := NewSet("trim-crlf", &DummyLoader{})
		set.Options.TrimBlocks = true
		tpl, err := set.FromString("{% if true %}\r\nhello\r\n{% endif %}")
		if err != nil {
			t.Fatal(err)
		}
		out, err := tpl.Execute(nil)
		if err != nil {
			t.Fatal(err)
		}
		want := "hello\r\n"
		if out != want {
			t.Errorf("got %q, want %q", out, want)
		}
	})

	t.Run("estimatedSize respects MaxOutputBytes", func(t *testing.T) {
		set := NewSet("est-size", &DummyLoader{})
		if err := set.SetLimits(Limits{MaxOutputBytes: 64}); err != nil {
			t.Fatal(err)
		}
		tpl, err := set.FromString("{# " + strings.Repeat("x", 10000) + " #}ok")
		if err != nil {
			t.Fatal(err)
		}
		if est := tpl.estimatedSize(); est > 64 {
			t.Errorf("estimatedSize() = %d, want <= 64", est)
		}
	})

	t.Run("nil Template.Options does not panic", func(t *testing.T) {
		set := NewSet("nil-opts", &DummyLoader{})
		tpl, err := set.FromString("{% block body %}hello{% endblock %}")
		if err != nil {
			t.Fatal(err)
		}
		tpl.Options = nil
		got, err := tpl.Execute(nil)
		if err != nil || got != "hello" {
			t.Fatalf("Execute() = %q, %v; want %q, nil", got, err, "hello")
		}
		blocks, err := tpl.ExecuteBlocks(nil, []string{"body"})
		if err != nil || blocks["body"] != "hello" {
			t.Fatalf("ExecuteBlocks() = %v, %v; want body=%q", blocks, err, "hello")
		}
	})
}

// TestExecuteBlocksChildMacroClash ensures ExecuteBlocks rejects context keys
// that clash with a child template's exported macro even when rendering a block
// inherited from a parent template.
func TestExecuteBlocksChildMacroClash(t *testing.T) {
	t.Parallel()
	memFS := fstest.MapFS{
		"base.html":  {Data: []byte(`{% block a %}{{ m() }}{% endblock %}`)},
		"child.html": {Data: []byte(`{% extends "base.html" %}{% macro m() export %}M{% endmacro %}`)},
	}
	tpl, err := NewSet("blocks-macro-clash", NewFSLoader(memFS)).FromFile("child.html")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, err := tpl.ExecuteBlocks(Context{"m": "clash"}, []string{"a"}); err == nil {
		t.Fatal("ExecuteBlocks() succeeded; want context key clash error with exported macro 'm'")
	} else if !strings.Contains(err.Error(), "clashes with macro 'm'") {
		t.Fatalf("ExecuteBlocks() err = %q, want clash with macro 'm'", err)
	}
}

func TestExtendsIncludeNoCrossBranchLeakOrRace(t *testing.T) {
	t.Parallel()
	memFS := fstest.MapFS{
		"main.html":   {Data: []byte(`{% if branch == 1 %}{% include "leaf1.html" %}{% else %}{% include "leaf2.html" %}{% endif %}`)},
		"leaf1.html":  {Data: []byte(`{% extends "mid.html" %}{% block secret %}{% if true %}` + "\n" + `LEAF1_SECRET{% endif %}{% endblock %}`)},
		"leaf2.html":  {Data: []byte(`{% extends "mid.html" %}{% block secret %}LEAF2_PUBLIC{% endblock %}`)},
		"mid.html":    {Data: []byte(`{% block secret %}MID_DEFAULT{% endblock %}{% if not stop %}|{% include "helper.html" %}{% endif %}`)},
		"helper.html": {Data: []byte(`{% include "mid.html" with stop=1 %}`)},
	}

	t.Run("branch 2 does not leak branch 1 block overrides", func(t *testing.T) {
		t.Parallel()
		set := NewSet("extends-inc-leak", NewFSLoader(memFS))
		tpl, err := set.FromFile("main.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		got, err := tpl.Execute(Context{"branch": 2})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if strings.Contains(got, "LEAF1_SECRET") {
			t.Errorf("branch 2 leaked leaf1 block override: got %q", got)
		}
		if got != "LEAF2_PUBLIC|MID_DEFAULT" {
			t.Errorf("got %q, want %q", got, "LEAF2_PUBLIC|MID_DEFAULT")
		}
	})

	t.Run("concurrent execution with TrimBlocks has no data race", func(t *testing.T) {
		t.Parallel()
		set := NewSet("extends-inc-race", NewFSLoader(memFS))
		set.Options.TrimBlocks = true
		tpl, err := set.FromFile("main.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(2)
			go func() {
				defer wg.Done()
				got, err := tpl.Execute(Context{"branch": 2})
				if err != nil || got != "LEAF2_PUBLIC|MID_DEFAULT" {
					t.Errorf("branch 2 = %q, %v; want LEAF2_PUBLIC|MID_DEFAULT", got, err)
				}
			}()
			go func() {
				defer wg.Done()
				got, err := tpl.Execute(Context{"branch": 1})
				if err != nil || got != "LEAF1_SECRET|MID_DEFAULT" {
					t.Errorf("branch 1 = %q, %v; want LEAF1_SECRET|MID_DEFAULT", got, err)
				}
			}()
		}
		wg.Wait()
	})

	t.Run("direct self-include of extended parent uses standalone default block", func(t *testing.T) {
		t.Parallel()
		selfFS := fstest.MapFS{
			"child.html": {Data: []byte(`{% extends "base.html" %}{% block b %}CHILD{% endblock %}`)},
			"base.html":  {Data: []byte(`{% block b %}BASE{% endblock %}{% if not stop %}|{% include "base.html" with stop=1 %}{% endif %}`)},
		}
		tpl, err := NewSet("self-inc-ext", NewFSLoader(selfFS)).FromFile("child.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		got, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if got != "CHILD|BASE" {
			t.Errorf("got %q, want %q", got, "CHILD|BASE")
		}
	})
}

// TestRecursiveIncludeDiamondParsesLinearly ensures templates that include one
// of their ancestors are parsed once, not once per path leading to them.
func TestRecursiveIncludeDiamondParsesLinearly(t *testing.T) {
	const depth = 30
	files := fstest.MapFS{}
	for i := range depth {
		next := (i + 1) % depth
		files[fmt.Sprintf("t%d", i)] = &fstest.MapFile{Data: fmt.Appendf(nil,
			`%d{%% if n > %d %%}{%% include "t%d" with n=n-1 %%}{%% if 0 %%}{%% include "t%d" %%}{%% endif %%}{%% endif %%}`, i%10, 0, next, next)}
	}
	loader := &openCountingLoader{TemplateLoader: NewFSLoader(files)}
	set := NewSet("recursive-diamond", loader)
	done := make(chan error, 1)
	go func() {
		tpl, err := set.FromFile("t0")
		if err == nil {
			var out string
			out, err = tpl.Execute(Context{"n": depth + 2})
			if want := strings.Repeat("0123456789", 3) + "012"; err == nil && out != want {
				err = fmt.Errorf("got %q, want %q", out, want)
			}
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("parsing did not finish; exponential include parsing")
	}
	if n := loader.gets.Load(); n > 3*depth {
		t.Errorf("loader opened %d files, want at most %d", n, 3*depth)
	}
}

// openCountingLoader counts the files opened through a TemplateLoader.
type openCountingLoader struct {
	TemplateLoader
	gets atomic.Int64
}

// Get opens path and counts it.
func (l *openCountingLoader) Get(path string) (io.Reader, error) {
	l.gets.Add(1)
	return l.TemplateLoader.Get(path)
}
