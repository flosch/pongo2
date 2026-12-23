package pongo2_test

import (
	"io"
	"io/fs"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/flosch/pongo2/v8"
)

// limitedSet returns a template set over fsys with limits applied.
func limitedSet(t *testing.T, fsys fstest.MapFS, limits pongo2.Limits) *pongo2.TemplateSet {
	t.Helper()
	set := pongo2.NewSet("limits", pongo2.NewFSLoader(fsys))
	if err := set.SetLimits(limits); err != nil {
		t.Fatalf("SetLimits: %v", err)
	}
	return set
}

// TestLimitsStopResourceExhaustion ensures short templates that would need
// gigabytes of memory or hours of CPU fail with a limit error instead.
func TestLimitsStopResourceExhaustion(t *testing.T) {
	loop := strings.Repeat("x", 60)
	a := strings.Repeat("a", 100)
	cases := map[string]string{
		"string doubling with +":    `{% set s = "aaaaaaaa" %}{% for i in "` + loop + `" %}{% set s = s + s %}{% endfor %}`,
		"string doubling with add":  `{% set s = "aaaaaaaa" %}{% for i in "` + loop + `" %}{% set s = s|add:s %}{% endfor %}`,
		"chained join":              `{{ "` + a + `"|join:"` + a + `"|join:"` + a + `"|join:"` + a + `"|length }}`,
		"join in filter tag":        `{% filter join:"` + a + `"|join:"` + a + `"|join:"` + a + `"|length %}` + a + `{% endfilter %}`,
		"list literal doubling":     `{% set l = ["x"] %}{% for i in "` + loop + `" %}{% set l = [l, "x", l] %}{% endfor %}{{ l|unordered_list }}`,
		"nested empty loops":        `{% for a in s %}{% for b in s %}{% for c in s %}{% endfor %}{% endfor %}{% endfor %}`,
		"output in a loop":          `{% for a in s %}{% for b in s %}{{ s }}{% endfor %}{% endfor %}`,
		"output of unprinted macro": `{% macro m() %}{% for a in s %}{% for b in s %}{{ s }}{% endfor %}{% endfor %}{% endmacro %}{% set x = m() %}`,
		"range above value limit":   `{% set l = range(99999) %}`,
		"slice doubling with add":   `{% set l = [1] %}{% for i in "` + strings.Repeat("x", 18) + `" %}{% set l = l|add:l %}{% endfor %}`,
		"empty-body macro DAG":      emptyMacroDAG(10),
		"cycle string in list":      `{% cycle s as c silent %}{% set l = [` + strings.Repeat("c,", 9) + `c] %}{% set l = l|add:l %}{% set l = l|add:l %}{% set l = l|add:l %}`,
		"pointer string in list":    `{% set l = [` + strings.Repeat("p,", 9) + `p] %}{% set l = l|add:l %}{% set l = l|add:l %}{% set l = l|add:l %}`,
		"linenumbers amplification": `{{ newlines|linenumbers }}`,
		"escapeseq amplification":   `{{ angles|escapeseq }}`,
		"make_list amplification":   `{{ bigstr|make_list }}`,
		"join large strings empty":  `{{ biglist|join:"" }}`,
		"repeated range allocation": `{% for i in "` + strings.Repeat("x", 50) + `" %}{% set r = range(5000) %}{% endfor %}`,
		"repeated slice in scan":    `{% set r = range(10000) %}{% for i in "` + strings.Repeat("x", 20) + `" %}{% if -1 in r %}x{% endif %}{% endfor %}`,
	}
	limits := pongo2.Limits{MaxSteps: 100000, MaxOutputBytes: 1 << 20, MaxValueBytes: 1 << 16}
	pStr := strings.Repeat("p", 1000)
	bigList := make([]string, 100)
	for i := range bigList {
		bigList[i] = pStr
	}
	ctx := pongo2.Context{
		"s":        strings.Repeat("s", 1000),
		"p":        &pStr,
		"newlines": strings.Repeat("\n", 20000),
		"angles":   strings.Repeat("<", 20000),
		"bigstr":   strings.Repeat("a", 40000),
		"biglist":  bigList,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			set := limitedSet(t, fstest.MapFS{}, limits)
			tpl, err := set.FromString(src)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			_, err = tpl.Execute(ctx)
			if err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
				t.Errorf("Execute error = %v, want a render limit error", err)
			}
		})
	}
}

// TestLimitsAreExact ensures each limit allows exactly its amount, counting
// included, parsed ssi and buffered output once, and shares it across them.
func TestLimitsAreExact(t *testing.T) {
	fsys := fstest.MapFS{
		"ten.html":       {Data: []byte(`0123456789`)},
		"include.html":   {Data: []byte(`{% include "ten.html" %}`)},
		"twice.html":     {Data: []byte(`{% include "ten.html" %}{% include "ten.html" %}`)},
		"ssi.html":       {Data: []byte(`{% ssi "ten.html" parsed %}`)},
		"spaceless.html": {Data: []byte(`{% spaceless %}{% include "ten.html" %}{% endspaceless %}`)},
		"ifchanged.html": {Data: []byte(`{% for i in "ab" %}{% ifchanged %}{{ i }}{% include "ten.html" %}{% endifchanged %}{% endfor %}`)},
		"steps.html":     {Data: []byte(`{% for i in "abc" %}{{ i }}{% endfor %}`)},
		"value.html":     {Data: []byte(`{{ "ab" + "cd" }}{{ "abcd"|join:"-"|length }}{{ ["ab", ["c"]]|length }}`)},
	}
	cases := []struct {
		file   string
		limits pongo2.Limits
		want   string
	}{
		{"include.html", pongo2.Limits{MaxOutputBytes: 10}, "0123456789"},
		{"twice.html", pongo2.Limits{MaxOutputBytes: 20}, strings.Repeat("0123456789", 2)},
		{"ssi.html", pongo2.Limits{MaxOutputBytes: 10}, "0123456789"},
		{"spaceless.html", pongo2.Limits{MaxOutputBytes: 10}, "0123456789"},
		{"ifchanged.html", pongo2.Limits{MaxOutputBytes: 22}, "a0123456789b0123456789"},
		// The loop, three iterations and their three nodes.
		{"steps.html", pongo2.Limits{MaxSteps: 7}, "abc"},
		// "abcd" is 4 bytes, "a-b-c-d" 7 and ["ab", ["c"]] 1+2 + 1+(1+1) = 6.
		{"value.html", pongo2.Limits{MaxValueBytes: 7}, "abcd72"},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			tpl, err := limitedSet(t, fsys, tc.limits).FromFile(tc.file)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			if out, err := tpl.Execute(nil); err != nil || out != tc.want {
				t.Errorf("at the limit: got %q, %v; want %q", out, err, tc.want)
			}

			tight := tc.limits
			tight.MaxSteps -= min(tight.MaxSteps, 1)
			tight.MaxOutputBytes -= min(tight.MaxOutputBytes, 1)
			tight.MaxValueBytes -= min(tight.MaxValueBytes, 1)
			if tight.MaxSteps+tight.MaxOutputBytes+tight.MaxValueBytes == 0 {
				t.Fatal("test case sets no limit")
			}
			tpl, err = limitedSet(t, fsys, tight).FromFile(tc.file)
			if err != nil {
				t.Fatalf("parse error: %v", err)
			}
			if _, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
				t.Errorf("one below the limit: error = %v, want a render limit error", err)
			}
		})
	}
}

// TestLimitsArePerRender ensures that concurrent and repeated renders, which
// reuse pooled contexts, each get a budget of their own.
func TestLimitsArePerRender(t *testing.T) {
	fsys := fstest.MapFS{
		"ten.html":   {Data: []byte(`0123456789`)},
		"twice.html": {Data: []byte(`{% include "ten.html" %}{% include "ten.html" %}`)},
	}
	tpl, err := limitedSet(t, fsys, pongo2.Limits{MaxOutputBytes: 20}).FromFile("twice.html")
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 100 {
				if _, err := tpl.Execute(nil); err != nil {
					t.Errorf("Execute: %v", err)
					return
				}
			}
		})
	}
	wg.Wait()
}

// TestSetLimitsValidates ensures limits cannot be negative or changed once
// templates exist, as they are read during concurrent renders.
func TestSetLimitsValidates(t *testing.T) {
	set := pongo2.NewSet("limits", pongo2.NewFSLoader(fstest.MapFS{}))
	if err := set.SetLimits(pongo2.Limits{MaxSteps: -1}); err == nil {
		t.Error("negative limit accepted")
	}
	if _, err := set.FromString("x"); err != nil {
		t.Fatalf("parse error: %v", err)
	}
	if err := set.SetLimits(pongo2.Limits{MaxSteps: 1}); err == nil {
		t.Error("limits changed after the first template")
	}
}

func emptyMacroDAG(levels int) string {
	var b strings.Builder
	b.WriteString("{% macro m0() %}{% endmacro %}")
	for i := 1; i <= levels; i++ {
		prev := "m" + strconv.Itoa(i-1)
		curr := "m" + strconv.Itoa(i)
		b.WriteString("{% macro " + curr + "(x=" + prev + "() or " + prev + "() or " + prev + "() or " + prev + "()) %}{% endmacro %}")
	}
	b.WriteString("{{ m" + strconv.Itoa(levels) + "() }}")
	return b.String()
}

func TestLimitsJoinSingleElementAndEmptySeparator(t *testing.T) {
	// Joining a 1-element list adds 0 separators and must not trip MaxValueBytes.
	set := limitedSet(t, fstest.MapFS{}, pongo2.Limits{MaxValueBytes: 10})
	tpl, err := set.FromString(`{{ ["a"]|join:"01234567890" }}`)
	if err != nil {
		t.Fatalf("parse error: %v", err)
	}
	out, err := tpl.Execute(nil)
	if err != nil || out != "a" {
		t.Fatalf("got %q, %v; want %q", out, err, "a")
	}
}

func TestLimitsSortedLoopAndLazyIncludeCache(t *testing.T) {
	t.Run("sorted loop over large slice rejects before sorting", func(t *testing.T) {
		set := limitedSet(t, fstest.MapFS{}, pongo2.Limits{MaxSteps: 500})
		tpl, err := set.FromString(`{% for x in items sorted %}{{ x }}{% endfor %}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		items := make([]int, 1000)
		if _, err := tpl.Execute(pongo2.Context{"items": items}); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("got %v, want render limit error", err)
		}
	})

	t.Run("dynamic include in loop loads file once per render", func(t *testing.T) {
		loads := 0
		loader := &countingLoader{
			files: map[string]string{
				"main.html": `{% for i in range(10) %}{% include name %}{% endfor %}`,
				"part.html": `x`,
			},
			onGet: func(path string) {
				if path == "part.html" {
					loads++
				}
			},
		}
		set := pongo2.NewSet("lazy-cache", loader)
		tpl, err := set.FromFile("main.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		out, err := tpl.Execute(pongo2.Context{"name": "part.html"})
		if err != nil {
			t.Fatalf("execute: %v", err)
		}
		if out != "xxxxxxxxxx" {
			t.Errorf("got %q, want %q", out, "xxxxxxxxxx")
		}
		if loads != 1 {
			t.Errorf("part.html loaded %d times, want 1", loads)
		}
	})

	t.Run("MaxValueBytes enforced on final escape and e filters", func(t *testing.T) {
		set := pongo2.NewSet("escape-limit", &pongo2.DummyLoader{})
		if err := set.SetLimits(pongo2.Limits{MaxValueBytes: 10}); err != nil {
			t.Fatal(err)
		}
		for _, tplStr := range []string{`{{ x|escape }}`, `{{ x|e }}`} {
			tpl, err := set.FromString(tplStr)
			if err != nil {
				t.Fatalf("parse %q: %v", tplStr, err)
			}
			// "<<<" escapes to "&lt;&lt;&lt;" (12 bytes > 10).
			if out, err := tpl.Execute(pongo2.Context{"x": "<<<"}); err == nil {
				t.Errorf("%s: got %q, want MaxValueBytes error", tplStr, out)
			}
			// "<<" escapes to "&lt;&lt;" (8 bytes <= 10).
			if out, err := tpl.Execute(pongo2.Context{"x": "<<"}); err != nil || out != "&lt;&lt;" {
				t.Errorf("%s: got %q, %v; want %q, nil", tplStr, out, err, "&lt;&lt;")
			}
		}
	})
}

type countingLoader struct {
	files map[string]string
	onGet func(path string)
}

func (l *countingLoader) Abs(_, name string) string { return name }

func (l *countingLoader) Get(path string) (io.Reader, error) {
	if l.onGet != nil {
		l.onGet(path)
	}
	s, ok := l.files[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	return strings.NewReader(s), nil
}

func TestBlockSuperRecursionDepthAndSteps(t *testing.T) {
	t.Run("aliased block.Super stops at maxRenderDepth without MaxSteps", func(t *testing.T) {
		fsys := fstest.MapFS{
			"base.html":  {Data: []byte(`{% block content %}{% block inner %}hi{% endblock %}{% endblock %}`)},
			"child.html": {Data: []byte(`{% extends "base.html" %}{% block content %}{% set b = block %}{{ b.Super }}{% endblock %}{% block inner %}{{ tick() }}{{ b.Super }}{% endblock %}`)},
		}
		set := pongo2.NewSet("super-depth", pongo2.NewFSLoader(fsys))
		if err := set.BanMethodCalls(); err != nil {
			t.Fatalf("BanMethodCalls: %v", err)
		}
		tpl, err := set.FromFile("child.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		calls := 0
		_, err = tpl.Execute(pongo2.Context{
			"tick": func() (string, error) {
				calls++
				if calls > 1050 {
					return "", io.ErrUnexpectedEOF
				}
				return "", nil
			},
		})
		if err == nil {
			t.Fatalf("expected recursion depth error, got nil (calls=%d)", calls)
		}
		if !strings.Contains(err.Error(), "recursion depth") {
			t.Errorf("got error %v (calls=%d), want recursion depth error", err, calls)
		}
		if calls > 1000 {
			t.Errorf("block.Super exceeded maxRenderDepth: calls=%d", calls)
		}
	})

	t.Run("block.Super charges MaxSteps", func(t *testing.T) {
		fsys := fstest.MapFS{
			"base.html":  {Data: []byte(`{% block content %}base{% endblock %}`)},
			"child.html": {Data: []byte(`{% extends "base.html" %}{% block content %}{{ block.Super }}{{ block.Super }}{{ block.Super }}{% endblock %}`)},
		}
		// Without block.Super charging steps, 1 block + 3 variable nodes + 3 base text nodes = 7 steps.
		// With block.Super charging 1 step per call, 3 calls require 10 steps, so MaxSteps=8 must fail.
		tpl, err := limitedSet(t, fsys, pongo2.Limits{MaxSteps: 8}).FromFile("child.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if _, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("MaxSteps=8: got %v, want render limit exceeded", err)
		}
	})
}

func TestIfchangedReleasesCompletedLoopState(t *testing.T) {
	// Each inner loop evaluates 4 distinct ~4 KiB strings in {% ifchanged %}.
	// Across 300 inner loops, retaining completed loop state pins ~4.8 MiB of
	// live heap until Execute returns; releasing on loop exit keeps live heap
	// growth near zero.
	src := `{% set b = pad %}{% for i in range(300) %}{% for j in [1] %}{% ifchanged "1"+b "2"+b "3"+b "4"+b %}{% endifchanged %}{% endfor %}{% endfor %}{{ probe() }}`
	set := limitedSet(t, fstest.MapFS{}, pongo2.Limits{
		MaxSteps:       10000,
		MaxOutputBytes: 64,
		MaxValueBytes:  8192,
	})
	tpl, err := set.FromString(src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	var before, during runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&before)

	out, err := tpl.Execute(pongo2.Context{
		"pad": strings.Repeat("x", 4096),
		"probe": func() string {
			runtime.GC()
			runtime.GC()
			runtime.ReadMemStats(&during)
			return ""
		},
	})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if out != "" {
		t.Fatalf("got %q, want empty output", out)
	}

	var retained uint64
	if during.HeapAlloc > before.HeapAlloc {
		retained = during.HeapAlloc - before.HeapAlloc
	}
	const maxAllowed = 1 << 20 // 1 MiB (vs ~4.8 MiB when leaked)
	if retained > maxAllowed {
		t.Errorf("live heap retained during render = %d bytes (> %d); completed inner-loop ifchanged state was not released", retained, maxAllowed)
	}

	// Replaying saved ended forloop references via {% set forloop = ... %} must
	// also not re-attach retained ifchanged state to completed loops.
	replaySrc := `{% set saved = [] %}{% for i in range(200) %}{% for j in [1] %}{% set saved = saved|add:[forloop] %}{% endfor %}{% endfor %}{% for s in saved %}{% set forloop = s %}{% ifchanged "1"+pad "2"+pad "3"+pad "4"+pad %}{% endifchanged %}{% endfor %}{{ probe() }}`
	replayTpl, err := set.FromString(replaySrc)
	if err != nil {
		t.Fatalf("parse replay: %v", err)
	}
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&before)
	if _, err := replayTpl.Execute(pongo2.Context{
		"pad": strings.Repeat("y", 4096),
		"probe": func() string {
			runtime.GC()
			runtime.GC()
			runtime.ReadMemStats(&during)
			return ""
		},
	}); err != nil {
		t.Fatalf("Execute replay: %v", err)
	}
	retained = 0
	if during.HeapAlloc > before.HeapAlloc {
		retained = during.HeapAlloc - before.HeapAlloc
	}
	if retained > maxAllowed {
		t.Errorf("live heap retained via replayed forloop = %d bytes (> %d)", retained, maxAllowed)
	}
}

type limitTestStringer struct {
	text  string
	calls *int
}

func (s limitTestStringer) String() string {
	*s.calls++
	return s.text
}

func TestLimitsMaxValueBytesBoundedAllocations(t *testing.T) {
	t.Run("join escapeseq unordered_list abort early on non-string elements", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			src   string
			count int
		}{
			{"join", `{{ items|join:"" }}`, 256},
			{"escapeseq", `{{ items|escapeseq }}`, 256},
			{"unordered_list", `{{ items|unordered_list }}`, 16},
		} {
			t.Run(tc.name, func(t *testing.T) {
				calls := 0
				item := limitTestStringer{text: strings.Repeat(`"`, 512), calls: &calls}
				items := make([]limitTestStringer, tc.count)
				for i := range items {
					items[i] = item
				}
				set := limitedSet(t, fstest.MapFS{}, pongo2.Limits{MaxSteps: 1000, MaxOutputBytes: 256, MaxValueBytes: 256})
				tpl, err := set.FromString(tc.src)
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				if _, err := tpl.Execute(pongo2.Context{"items": items}); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
					t.Fatalf("got err=%v, want render limit exceeded", err)
				}
				if calls > 2 {
					t.Errorf("%s materialized %d elements before aborting on MaxValueBytes (want <= 2)", tc.name, calls)
				}
			})
		}
	})

	t.Run("zero-context float1e308 join and escapeseq bound allocations", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			src  string
		}{
			{"join", `{% set f = 10.0 ^ 308 %}{% set l = [f] %}{% for i in "12345678" %}{% set l = l|add:l %}{% if forloop.Last %}{{ l|join:"" }}{% endif %}{% endfor %}`},
			{"escapeseq", `{% set f = 10.0 ^ 308 %}{% set l = [f] %}{% for i in "12345678" %}{% set l = l|add:l %}{% if forloop.Last %}{{ l|escapeseq }}{% endif %}{% endfor %}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				set := limitedSet(t, fstest.MapFS{}, pongo2.Limits{MaxSteps: 1000, MaxOutputBytes: 256, MaxValueBytes: 256})
				tpl, err := set.FromString(tc.src)
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				_, err = tpl.Execute(nil)
				runtime.ReadMemStats(&after)
				if err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
					t.Fatalf("got err=%v, want render limit exceeded", err)
				}
				if delta := after.TotalAlloc - before.TotalAlloc; delta > 128<<10 {
					t.Errorf("%s allocated %d bytes (> 128 KiB) before MaxValueBytes abort", tc.name, delta)
				}
			})
		}
	})

	t.Run("json_script bounds unwrap and marshal allocations", func(t *testing.T) {
		set := limitedSet(t, fstest.MapFS{}, pongo2.Limits{MaxSteps: 1000, MaxOutputBytes: 256, MaxValueBytes: 256})
		tpl, err := set.FromString(`{% set l = [item] %}{% for i in "12345678" %}{% set l = l|add:l %}{% if forloop.Last %}{{ l|json_script }}{% endif %}{% endfor %}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		item := map[string]any{"k": strings.Repeat("a", 512)}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err = tpl.Execute(pongo2.Context{"item": item})
		runtime.ReadMemStats(&after)
		if err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Fatalf("got err=%v, want render limit exceeded", err)
		}
		if delta := after.TotalAlloc - before.TotalAlloc; delta > 128<<10 {
			t.Errorf("json_script allocated %d bytes (> 128 KiB) before MaxValueBytes abort", delta)
		}
	})

	t.Run("linenumbers pre-rejects CR-separated lines", func(t *testing.T) {
		set := limitedSet(t, fstest.MapFS{}, pongo2.Limits{MaxSteps: 100, MaxOutputBytes: 512, MaxValueBytes: 512})
		tpl, err := set.FromString(`{{ s|linenumbers }}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		s := strings.Repeat("\r", 400)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err = tpl.Execute(pongo2.Context{"s": s})
		runtime.ReadMemStats(&after)
		if err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Fatalf("got err=%v, want render limit exceeded", err)
		}
		if delta := after.TotalAlloc - before.TotalAlloc; delta > 16<<10 {
			t.Errorf("linenumbers allocated %d bytes (> 16 KiB) on CR input", delta)
		}
	})

	t.Run("make_list urlize escapejs linebreaks slugify bound allocations", func(t *testing.T) {
		cases := []struct {
			name      string
			src       string
			ctx       pongo2.Context
			limit     int
			wantErr   bool
			maxAllocs uint64
		}{
			{
				name:      "make_list non-string",
				src:       `{{ v|make_list }}`,
				ctx:       pongo2.Context{"v": limitTestStringer{text: strings.Repeat("a", 2048), calls: new(int)}},
				limit:     64,
				wantErr:   true,
				maxAllocs: 24 << 10,
			},
			{
				name:      "urlize many urls",
				src:       `{{ s|urlize }}`,
				ctx:       pongo2.Context{"s": strings.Repeat("a.com ", 200)},
				limit:     64,
				wantErr:   true,
				maxAllocs: 32 << 10,
			},
			{
				name:      "escapejs quotes",
				src:       `{{ s|escapejs }}`,
				ctx:       pongo2.Context{"s": strings.Repeat(`"`, 4096)},
				limit:     64,
				wantErr:   true,
				maxAllocs: 24 << 10,
			},
			{
				name:      "linebreaks newlines",
				src:       `{{ s|linebreaks }}`,
				ctx:       pongo2.Context{"s": strings.Repeat("a\n", 4000)},
				limit:     64,
				wantErr:   true,
				maxAllocs: 24 << 10,
			},
			{
				name:      "linebreaksbr newlines",
				src:       `{{ s|linebreaksbr }}`,
				ctx:       pongo2.Context{"s": strings.Repeat("a\n", 4000)},
				limit:     64,
				wantErr:   true,
				maxAllocs: 24 << 10,
			},
			{
				name:      "slugify NFKD streaming",
				src:       `{{ s|slugify }}`,
				ctx:       pongo2.Context{"s": strings.Repeat("\uFDFA", 500)},
				limit:     64,
				wantErr:   false,
				maxAllocs: 16 << 10,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				set := limitedSet(t, fstest.MapFS{}, pongo2.Limits{MaxSteps: 100, MaxOutputBytes: tc.limit, MaxValueBytes: tc.limit})
				tpl, err := set.FromString(tc.src)
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				out, err := tpl.Execute(tc.ctx)
				runtime.ReadMemStats(&after)
				if tc.wantErr {
					if err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
						t.Fatalf("got out=%q err=%v, want render limit exceeded", out, err)
					}
				} else if err != nil {
					t.Fatalf("unexpected err: %v", err)
				}
				if delta := after.TotalAlloc - before.TotalAlloc; delta > tc.maxAllocs {
					t.Errorf("%s allocated %d bytes (> %d)", tc.name, delta, tc.maxAllocs)
				}
			})
		}
	})
}

func diamondImportFS(depth int, callLeaf bool) fstest.MapFS {
	fsys := fstest.MapFS{
		"main.html": {Data: []byte(`{% import "t0.html" m %}done`)},
	}
	if callLeaf {
		fsys["main.html"] = &fstest.MapFile{Data: []byte(`{% import "t0.html" m %}{{ m() }}`)}
	}
	for i := range depth {
		next := "t" + strconv.Itoa(i+1) + ".html"
		var body string
		if callLeaf {
			body = `{% import "` + next + `" m as a %}{% import "` + next + `" m as b %}{% macro m() export %}{{ a() }}{{ b() }}{% endmacro %}`
		} else {
			body = `{% import "` + next + `" m as a %}{% import "` + next + `" m as b %}{% macro m() export %}{% if false %}{{ a }}{{ b }}{% endif %}{% endmacro %}`
		}
		fsys["t"+strconv.Itoa(i)+".html"] = &fstest.MapFile{Data: []byte(body)}
	}
	leaf := `{% macro m() export %}{% if false %}{{ m }}{% endif %}{% endmacro %}`
	if callLeaf {
		leaf = `{% macro m() export %}x{% endmacro %}`
	}
	fsys["t"+strconv.Itoa(depth)+".html"] = &fstest.MapFile{Data: []byte(leaf)}
	return fsys
}

func TestImportDiamondDAGMemoizedAndBounded(t *testing.T) {
	t.Run("diamond import enforces MaxSteps", func(t *testing.T) {
		fsys := diamondImportFS(12, false)
		tpl, err := limitedSet(t, fsys, pongo2.Limits{MaxSteps: 10, MaxOutputBytes: 4096, MaxValueBytes: 64}).FromFile("main.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if _, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("got err=%v, want render limit exceeded", err)
		}
	})

	t.Run("diamond import memoizes scope construction in linear memory", func(t *testing.T) {
		fsys := diamondImportFS(14, false)
		tpl, err := limitedSet(t, fsys, pongo2.Limits{MaxSteps: 1000, MaxOutputBytes: 4096, MaxValueBytes: 64}).FromFile("main.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		out, err := tpl.Execute(nil)
		runtime.ReadMemStats(&after)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if out != "done" {
			t.Fatalf("got %q, want %q", out, "done")
		}
		if delta := after.TotalAlloc - before.TotalAlloc; delta > 256<<10 {
			t.Errorf("diamond import depth=14 allocated %d bytes (> 256 KiB); newMacroScope is not memoized", delta)
		}
	})

	t.Run("diamond imported macros execute correctly", func(t *testing.T) {
		fsys := diamondImportFS(4, true)
		tpl, err := limitedSet(t, fsys, pongo2.Limits{MaxSteps: 500, MaxOutputBytes: 256, MaxValueBytes: 64}).FromFile("main.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		want := strings.Repeat("x", 16)
		if out != want {
			t.Errorf("got %q, want %q", out, want)
		}
	})
}

func TestLimitsDictsortChargesMaxSteps(t *testing.T) {
	items := make([]map[string]int, 1000)
	for i := range items {
		items[i] = map[string]int{"k": 1000 - i}
	}

	for _, tc := range []struct {
		name   string
		src    string
		limits pongo2.Limits
		ctx    pongo2.Context
	}{
		{
			name:   "dictsort with MaxValueBytes unset",
			src:    `{{ items|dictsort:"k"|length }}`,
			limits: pongo2.Limits{MaxSteps: 500},
			ctx:    pongo2.Context{"items": items},
		},
		{
			name:   "dictsortreversed with MaxValueBytes unset",
			src:    `{{ items|dictsortreversed:"k"|length }}`,
			limits: pongo2.Limits{MaxSteps: 500},
			ctx:    pongo2.Context{"items": items},
		},
		{
			name:   "zero-context doubled list dictsort",
			src:    `{% set l = [1] %}{% for i in "0123456789ab" %}{% set l = l|add:l %}{% if forloop.Last %}{{ l|dictsort:"k"|length }}{% endif %}{% endfor %}`,
			limits: pongo2.Limits{MaxSteps: 80, MaxOutputBytes: 100, MaxValueBytes: 5000},
			ctx:    nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tpl, err := limitedSet(t, fstest.MapFS{}, tc.limits).FromString(tc.src)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if _, err := tpl.Execute(tc.ctx); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
				t.Errorf("got err=%v, want render limit exceeded", err)
			}
		})
	}

	t.Run("small slice succeeds within MaxSteps", func(t *testing.T) {
		small := []map[string]int{{"k": 3}, {"k": 1}, {"k": 2}}
		tpl, err := limitedSet(t, fstest.MapFS{}, pongo2.Limits{MaxSteps: 20}).FromString(`{% for x in items|dictsort:"k" %}{{ x.k }}{% endfor %}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		out, err := tpl.Execute(pongo2.Context{"items": small})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if out != "123" {
			t.Errorf("got %q, want %q", out, "123")
		}
	})
}

type countingFS struct {
	fs.FS
	onOpen func(name string)
}

func (c countingFS) Open(name string) (fs.File, error) {
	if c.onOpen != nil {
		c.onOpen(name)
	}
	return c.FS.Open(name) //nolint:wrapcheck // transparent test fs.FS wrapper preserves underlying fs.PathError
}

func TestLimitsLazyIncludeCanonicalCacheAndParseBudget(t *testing.T) {
	t.Run("unnormalized path aliases hit the same lazy include cache entry", func(t *testing.T) {
		baseFS := fstest.MapFS{
			"main.html": {Data: []byte(`{% set p = "part.html" %}{% for i in range(10) %}{% include p %}{% set p = "/./" + p %}{% endfor %}`)},
			"part.html": {Data: []byte(`x`)},
		}
		opens := 0
		cfs := countingFS{
			FS: baseFS,
			onOpen: func(name string) {
				if name == "part.html" {
					opens++
				}
			},
		}
		set := pongo2.NewSet("lazy-canon", pongo2.NewFSLoader(cfs))
		tpl, err := set.FromFile("main.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if out != "xxxxxxxxxx" {
			t.Errorf("got %q, want %q", out, "xxxxxxxxxx")
		}
		if opens != 1 {
			t.Errorf("part.html opened %d times across /./ aliases, want 1", opens)
		}
	})

	t.Run("dynamic include charges parsed tokens and bytes against SetLimits", func(t *testing.T) {
		dead := `{% if false %}` + strings.Repeat(`{{ x }}`, 95) + `{% endif %}`
		fsys := fstest.MapFS{
			"main.html": {Data: []byte(`{% set p = "part.html" %}{% include p %}`)},
			"part.html": {Data: []byte(dead)},
		}
		tpl, err := limitedSet(t, fsys, pongo2.Limits{MaxSteps: 200, MaxOutputBytes: 64, MaxValueBytes: 128}).FromFile("main.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if _, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("got err=%v, want render limit exceeded", err)
		}
	})
}

func TestLimitsMacroAndBlockSuperEnforceMaxValueBytes(t *testing.T) {
	t.Run("doubling macro enforces MaxValueBytes when MaxOutputBytes is zero", func(t *testing.T) {
		src := `{% macro dbl(x) %}{{ x }}{{ x }}{% endmacro %}{% set s = "aaaaaaaa" %}{% for i in "12345678" %}{% set s = dbl(s) %}{% if forloop.Last %}{{ s|length }}{% endif %}{% endfor %}`
		tpl, err := limitedSet(t, fstest.MapFS{}, pongo2.Limits{MaxSteps: 500, MaxValueBytes: 64}).FromString(src)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if out, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("got out=%q err=%v, want render limit exceeded", out, err)
		}
	})

	t.Run("macro enforces MaxValueBytes below larger MaxOutputBytes", func(t *testing.T) {
		src := `{% macro big() %}{% for i in range(50) %}0123456789{% endfor %}{% endmacro %}{% set s = big() %}{{ s|length }}`
		tpl, err := limitedSet(t, fstest.MapFS{}, pongo2.Limits{MaxSteps: 500, MaxValueBytes: 64, MaxOutputBytes: 1024}).FromString(src)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if out, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("got out=%q err=%v, want render limit exceeded", out, err)
		}
	})

	t.Run("block.Super enforces MaxValueBytes below larger MaxOutputBytes", func(t *testing.T) {
		fsys := fstest.MapFS{
			"base.html":  {Data: []byte(`{% block b %}` + strings.Repeat("0123456789", 50) + `{% endblock %}`)},
			"child.html": {Data: []byte(`{% extends "base.html" %}{% block b %}{% set s = block.Super %}{{ s|length }}{% endblock %}`)},
		}
		set := limitedSet(t, fsys, pongo2.Limits{MaxSteps: 500, MaxValueBytes: 64, MaxOutputBytes: 1024})
		if err := set.BanMethodCalls(); err != nil {
			t.Fatalf("BanMethodCalls: %v", err)
		}
		tpl, err := set.FromFile("child.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if out, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("got out=%q err=%v, want render limit exceeded", out, err)
		}
	})

	t.Run("macro and block.Super at exact MaxValueBytes succeed", func(t *testing.T) {
		payload := strings.Repeat("a", 64)
		fsys := fstest.MapFS{
			"base.html":  {Data: []byte(`{% block b %}` + payload + `{% endblock %}`)},
			"child.html": {Data: []byte(`{% extends "base.html" %}{% macro m() %}` + payload + `{% endmacro %}{% block b %}{% set a = m() %}{% set b = block.Super %}{{ a|length }}:{{ b|length }}{% endblock %}`)},
		}
		tpl, err := limitedSet(t, fsys, pongo2.Limits{MaxSteps: 500, MaxValueBytes: 64, MaxOutputBytes: 1024}).FromFile("child.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if out != "64:64" {
			t.Errorf("got %q, want %q", out, "64:64")
		}
	})
}

func TestLimitsPrivateContextCopyChargesMaxSteps(t *testing.T) {
	var sets strings.Builder
	for i := range 200 {
		sets.WriteString("{% set v")
		sets.WriteString(strconv.Itoa(i))
		sets.WriteString(" = 1 %}")
	}

	t.Run("with scope loop copying large Private map hits MaxSteps", func(t *testing.T) {
		src := sets.String() + `{% for i in range(50) %}{% with a = 1 %}{% endwith %}{% endfor %}`
		tpl, err := limitedSet(t, fstest.MapFS{}, pongo2.Limits{MaxSteps: 2000, MaxOutputBytes: 64, MaxValueBytes: 1024}).FromString(src)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if _, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("got err=%v, want render limit exceeded", err)
		}
	})

	t.Run("recursive macro copying large Private map hits MaxSteps", func(t *testing.T) {
		src := sets.String() + `{% macro m(n) %}{% if n > 0 %}{{ m(n - 1) }}{% endif %}{% endmacro %}{{ m(50) }}`
		tpl, err := limitedSet(t, fstest.MapFS{}, pongo2.Limits{MaxSteps: 2000, MaxOutputBytes: 64, MaxValueBytes: 1024}).FromString(src)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if _, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("got err=%v, want render limit exceeded", err)
		}
	})
}

func TestLimitsSSIAndParseFileBounds(t *testing.T) {
	t.Run("repeated plaintext ssi deduplicates reads and caps cumulative bytes", func(t *testing.T) {
		okData := strings.Repeat("a", 512)
		loads := 0
		loader := &countingLoader{
			files: map[string]string{
				"dup.tpl": `{% if false %}` + strings.Repeat(`{% ssi "ok.txt" %}`, 20) + `{% endif %}`,
				"sum.tpl": `{% if false %}{% ssi "a.txt" %}{% ssi "b.txt" %}{% endif %}`,
				"ok.txt":  okData,
				"a.txt":   strings.Repeat("a", 300),
				"b.txt":   strings.Repeat("b", 300),
			},
			onGet: func(path string) {
				if path == "ok.txt" {
					loads++
				}
			},
		}
		set := pongo2.NewSet("ssi-dedup", loader)
		if err := set.SetLimits(pongo2.Limits{MaxSteps: 1000, MaxOutputBytes: 512, MaxValueBytes: 512}); err != nil {
			t.Fatalf("SetLimits: %v", err)
		}
		if _, err := set.FromFile("dup.tpl"); err != nil {
			t.Fatalf("dup.tpl should succeed via deduplication: %v", err)
		}
		if loads != 1 {
			t.Errorf("ok.txt loaded %d times across 20 plaintext ssi tags, want 1", loads)
		}
		if _, err := set.FromFile("sum.tpl"); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("sum.tpl (600B > 512B cumulative): got err=%v, want render limit exceeded", err)
		}
	})

	t.Run("self-referencing plaintext ssi is rejected as a cycle", func(t *testing.T) {
		fsys := fstest.MapFS{
			"self.tpl": {Data: []byte(`{% ssi "self.tpl" %}`)},
		}
		set := limitedSet(t, fsys, pongo2.Limits{MaxOutputBytes: 2048})
		if _, err := set.FromFile("self.tpl"); err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Errorf("got err=%v, want cycle error", err)
		}
	})

	t.Run("parsed ssi and static include bound source bytes under MaxOutputBytes", func(t *testing.T) {
		fsys := fstest.MapFS{
			"ssi_parsed.tpl": {Data: []byte(`{% if false %}{% ssi "big.tpl" parsed %}{% endif %}`)},
			"inc.tpl":        {Data: []byte(`{% if false %}{% include "big.tpl" %}{% endif %}`)},
			"big.tpl":        {Data: []byte(strings.Repeat("x", 4096))},
		}
		for _, name := range []string{"ssi_parsed.tpl", "inc.tpl"} {
			set := limitedSet(t, fsys, pongo2.Limits{MaxOutputBytes: 128})
			if _, err := set.FromFile(name); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
				t.Errorf("%s: got err=%v, want render limit exceeded", name, err)
			}
		}
	})

	t.Run("LocalFilesystemLoader.Get streams via io.Closer", func(t *testing.T) {
		dir := t.TempDir()
		p := dir + "/big.txt"
		if err := os.WriteFile(p, []byte(strings.Repeat("z", 8192)), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		loader := pongo2.MustNewLocalFileSystemLoader(dir)
		r, err := loader.Get(p)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		closer, ok := r.(io.Closer)
		if !ok {
			t.Fatalf("LocalFilesystemLoader.Get returned %T without io.Closer (expected streaming *os.File)", r)
		}
		_ = closer.Close()
	})
}

func TestLimitsMultiExprTagsChargeMaxSteps(t *testing.T) {
	var elifs, firstofArgs, withPairs, watched strings.Builder
	for i := range 50 {
		if i > 0 {
			elifs.WriteString("{% elif false %}")
			firstofArgs.WriteByte(' ')
			withPairs.WriteByte(' ')
			watched.WriteByte(' ')
		}
		firstofArgs.WriteString("false")
		withPairs.WriteString("v")
		withPairs.WriteString(strconv.Itoa(i))
		withPairs.WriteString("=false")
		watched.WriteString("false")
	}

	cases := []struct {
		name string
		src  string
	}{
		{"if/elif", `{% if false %}` + elifs.String() + `{% endif %}`},
		{"firstof", `{% firstof ` + firstofArgs.String() + ` %}`},
		{"with", `{% with ` + withPairs.String() + ` %}{% endwith %}`},
		{"ifchanged", `{% ifchanged ` + watched.String() + ` %}{% endifchanged %}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tpl, err := limitedSet(t, fstest.MapFS{}, pongo2.Limits{MaxSteps: 10, MaxOutputBytes: 64, MaxValueBytes: 1024}).FromString(tc.src)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if _, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
				t.Errorf("%s: got err=%v, want render limit exceeded", tc.name, err)
			}
		})
	}
}

func TestLimitsRegisterDefinitionsChargesMaxSteps(t *testing.T) {
	var macros strings.Builder
	for i := range 200 {
		macros.WriteString("{% macro m")
		macros.WriteString(strconv.Itoa(i))
		macros.WriteString("() %}x{% endmacro %}")
	}

	t.Run("standalone ExecuteBlocks charges top-level macros", func(t *testing.T) {
		set := limitedSet(t, fstest.MapFS{}, pongo2.Limits{MaxSteps: 5})
		tpl, err := set.FromString(macros.String() + `{% block b %}ok{% endblock %}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if _, err := tpl.ExecuteBlocks(nil, []string{"b"}); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("got err=%v, want render limit exceeded", err)
		}
	})

	t.Run("extending Execute charges child top-level macros", func(t *testing.T) {
		fsys := fstest.MapFS{
			"base.html":  {Data: []byte(`{% block c %}base{% endblock %}`)},
			"child.html": {Data: []byte(`{% extends "base.html" %}` + macros.String() + `{% block c %}ok{% endblock %}`)},
		}
		tpl, err := limitedSet(t, fsys, pongo2.Limits{MaxSteps: 5}).FromFile("child.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if _, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("got err=%v, want render limit exceeded", err)
		}
	})

	t.Run("multi-parent ExecuteBlocks charges imported macro bindings", func(t *testing.T) {
		var lib, impNames strings.Builder
		for i := range 50 {
			name := "imp" + strconv.Itoa(i)
			lib.WriteString("{% macro " + name + "() export %}x{% endmacro %}")
			if i > 0 {
				impNames.WriteString(", ")
			}
			impNames.WriteString(name)
		}
		fsys := fstest.MapFS{
			"lib.html":   {Data: []byte(lib.String())},
			"base.html":  {Data: []byte(`{% import "lib.html" ` + impNames.String() + ` %}{% block a %}a{% endblock %}`)},
			"child.html": {Data: []byte(`{% extends "base.html" %}{% block b %}b{% endblock %}`)},
		}
		tpl, err := limitedSet(t, fsys, pongo2.Limits{MaxSteps: 10}).FromFile("child.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if _, err := tpl.ExecuteBlocks(nil, []string{"a", "b"}); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("got err=%v, want render limit exceeded", err)
		}
	})

	t.Run("plain import with many macros charges MaxSteps", func(t *testing.T) {
		var lib, impNames strings.Builder
		for i := range 50 {
			name := "imp" + strconv.Itoa(i)
			lib.WriteString("{% macro " + name + "() export %}x{% endmacro %}")
			if i > 0 {
				impNames.WriteString(", ")
			}
			impNames.WriteString(name)
		}
		fsys := fstest.MapFS{
			"lib.html":  {Data: []byte(lib.String())},
			"main.html": {Data: []byte(`{% import "lib.html" ` + impNames.String() + ` %}ok`)},
		}
		tpl, err := limitedSet(t, fsys, pongo2.Limits{MaxSteps: 10}).FromFile("main.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if _, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("got err=%v, want render limit exceeded", err)
		}
	})
}

// TestStepsCountExpressionsAndCopies ensures the work of expressions, call
// arguments and scope copies counts as documented, and exactly once.
func TestStepsCountExpressionsAndCopies(t *testing.T) {
	fsys := fstest.MapFS{
		"x.html":   {Data: []byte(`x`)},
		"lib.html": {Data: []byte(`{% macro a() export %}a{% endmacro %}{% macro m() export %}{% if 0 %}{{ a() }}{{ m }}{% endif %}m{% endmacro %}`)},
	}
	for _, tc := range []struct {
		name, src string
		steps     int
	}{
		{"variable", `{{ s }}`, 1},
		{"filters", `{{ s|lower|upper|lower }}`, 1 + 3},
		{"filters in expression", `{{ (s|lower|upper) == s }}`, 1 + 2 + 1},
		{"filter tag", `{% filter lower|upper %}x{% endfilter %}`, 1 + 2 + 1},
		{"operators", `{{ 1 + 2 * 3 ^ 1 - 1 }}`, 1 + 4},
		{"comparisons", `{{ 1 < 2 and 2 < 3 }}`, 1 + 3},
		{"list items", `{{ [1, [2, 3]]|length }}`, 1 + 1 + 4},
		{"string index", `{{ s[1] }}{{ s.1 }}`, 2 + 2},
		{"function arguments", `{{ f(1, 2) }}`, 1 + 2},
		{"macro arguments", `{% macro m(a, b, c=3) %}{% endmacro %}{{ m(1, b=2) }}`, 2 + 2 + 1 + 1 + 1}, // arguments, default, call and scope with m
		// Two nodes, one import, two definitions, the call and its scope with
		// m, the two definitions again, and the two nodes of the body.
		{"imported macro scope", `{% import "lib.html" m %}{{ m() }}`, 2 + 1 + 2 + 1 + 1 + 2 + 2},
		{"include", `{% include "x.html" %}`, 1 + 1},
		{"include with pairs", `{% include "x.html" with a=1 b=2 only %}`, 1 + 2 + 1},
		{"include copies", `{% set a = 1 %}{% set b = 2 %}{% include "x.html" %}`, 3 + 2 + 1},
		{"ssi copies", `{% set a = 1 %}{% set b = 2 %}{% ssi "x.html" parsed %}`, 3 + 2 + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := pongo2.Context{"s": "ab", "f": func(a, _ int) int { return a }, "unused": 1}
			for _, limit := range []int{tc.steps, tc.steps - 1} {
				limits := pongo2.Limits{MaxSteps: limit}
				if limit == 0 {
					continue // would mean no limit
				}
				tpl, err := limitedSet(t, fsys, limits).FromString(tc.src)
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				_, err = tpl.Execute(ctx)
				if limit == tc.steps && err != nil {
					t.Errorf("%d steps: %v", limit, err)
				}
				if limit < tc.steps && (err == nil || !strings.Contains(err.Error(), "render limit exceeded")) {
					t.Errorf("%d steps: error = %v, want a render limit error", limit, err)
				}
			}
		})
	}

	t.Run("variables an outer include defined", func(t *testing.T) {
		var pairs strings.Builder
		for i := range 400 {
			pairs.WriteString(" a" + strconv.Itoa(i) + "=1")
		}
		fsys := fstest.MapFS{
			"x.html":     {Data: []byte(`x`)},
			"outer.html": {Data: []byte(`{% for i in "` + strings.Repeat("i", 100) + `" %}{% include "x.html" %}{% endfor %}`)},
		}
		tpl, err := limitedSet(t, fsys, pongo2.Limits{MaxSteps: 5000}).FromString(`{% include "outer.html" with` + pairs.String() + ` %}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if _, err := tpl.Execute(nil); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("error = %v, want a render limit error", err)
		}
	})

	t.Run("variables of the application are free", func(t *testing.T) {
		ctx := pongo2.Context{}
		for i := range 1000 {
			ctx["v"+strconv.Itoa(i)] = i
		}
		fsys := fstest.MapFS{
			"x.html":    {Data: []byte(`{% block b %}x{% endblock %}`)},
			"main.html": {Data: []byte(`{% block a %}{% include "x.html" %}{% endblock %}`)},
		}
		tpl, err := limitedSet(t, fsys, pongo2.Limits{MaxSteps: 20}).FromFile("main.html")
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if out, err := tpl.Execute(ctx); err != nil || out != "x" {
			t.Errorf("Execute = %q, %v; want x", out, err)
		}
		if out, err := tpl.ExecuteBlocks(ctx, []string{"a"}); err != nil || out["a"] != "x" {
			t.Errorf("ExecuteBlocks = %q, %v; want x", out, err)
		}
	})
}

// TestDynamicIncludeCountsSubTemplates ensures templates that a dynamically
// included template loads in turn count against the parse budget.
func TestDynamicIncludeCountsSubTemplates(t *testing.T) {
	big := &fstest.MapFile{Data: []byte(strings.Repeat("{# comment #}x{{ 1 }}", 200))}
	for _, tag := range []string{`{% include "big.html" %}`, `{% extends "big.html" %}`, `{% ssi "big.html" parsed %}`, `{% ssi "big.html" %}`} {
		t.Run(tag, func(t *testing.T) {
			fsys := fstest.MapFS{"small.html": {Data: []byte(tag)}, "big.html": big}
			for _, tc := range []struct {
				limits pongo2.Limits
				ok     bool
			}{
				{pongo2.Limits{MaxOutputBytes: 2000}, false},
				{pongo2.Limits{MaxValueBytes: 2000}, false},
				{pongo2.Limits{MaxOutputBytes: 1 << 20, MaxValueBytes: 1 << 20, MaxSteps: 1 << 20}, true},
			} {
				tpl, err := limitedSet(t, fsys, tc.limits).FromString(`{% include name %}`)
				if err != nil {
					t.Fatalf("parse: %v", err)
				}
				_, err = tpl.Execute(pongo2.Context{"name": "small.html"})
				if tc.ok != (err == nil) || !tc.ok && !strings.Contains(err.Error(), "render limit exceeded") {
					t.Errorf("%+v: error = %v, want success %t", tc.limits, err, tc.ok)
				}
			}
		})
	}

	t.Run("tokens count as steps", func(t *testing.T) {
		fsys := fstest.MapFS{"small.html": {Data: []byte(`{% if 0 %}{% include "big.html" %}{% endif %}`)}, "big.html": big}
		tpl, err := limitedSet(t, fsys, pongo2.Limits{MaxSteps: 500}).FromString(`{% include name %}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		if _, err := tpl.Execute(pongo2.Context{"name": "small.html"}); err == nil || !strings.Contains(err.Error(), "render limit exceeded") {
			t.Errorf("error = %v, want a render limit error", err)
		}
	})
}

// TestManyNamedArguments ensures calls with many named arguments are parsed
// and bound in linear time.
func TestManyNamedArguments(t *testing.T) {
	const n = 30000
	var params, args strings.Builder
	for i := range n {
		params.WriteString("a" + strconv.Itoa(i) + ",")
		args.WriteString("a" + strconv.Itoa(i) + "=1,")
	}
	start := time.Now()
	tpl, err := pongo2.FromString(`{% macro m(` + params.String() + `) %}{{ a7 }}{% endmacro %}{{ m(` + args.String() + `) }}`)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if out, err := tpl.Execute(nil); err != nil || out != "1" {
		t.Errorf("Execute = %q, %v; want 1", out, err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("took %v (> 1s); quadratic argument lookup", elapsed)
	}
}

// TestJSONScriptCyclicData verifies that data that contains itself several
// times is rejected quickly.
func TestJSONScriptCyclicData(t *testing.T) {
	t.Parallel()
	m := map[string]any{}
	m["a"], m["b"] = m, m
	l := make([]any, 2)
	l[0], l[1] = l, l
	for name, v := range map[string]any{"map": m, "list": l} {
		tpl, err := pongo2.FromString(`{{ v|json_script }}`)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := tpl.Execute(pongo2.Context{"v": v})
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s: Execute() must fail", name)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("%s: Execute() doesn't end", name)
		}
	}
}

// TestEscapeseqFitsLimit verifies that the size of escaped apostrophes isn't
// overestimated.
func TestEscapeseqFitsLimit(t *testing.T) {
	t.Parallel()
	set := pongo2.NewSet("escapeseq", pongo2.MustNewLocalFileSystemLoader(""))
	if err := set.SetLimits(pongo2.Limits{MaxValueBytes: 60}); err != nil {
		t.Fatal(err)
	}
	tpl, err := set.FromString(`{% for c in s|escapeseq %}{{ c }}{% endfor %}`)
	if err != nil {
		t.Fatal(err)
	}
	// Each item takes 5 bytes for &#39; and 1 byte for the list.
	if out, err := tpl.Execute(pongo2.Context{"s": strings.Repeat("'", 10)}); err != nil || len(out) != 50 {
		t.Errorf("Execute() = %q, %v, want 10 escaped apostrophes", out, err)
	}
	if _, err := tpl.Execute(pongo2.Context{"s": strings.Repeat("'", 11)}); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("Execute() error = %v, want the value size limit", err)
	}
}

// TestBuiltinFiltersSameWithLimits verifies that a value size limit that isn't
// reached changes neither the output of a filter nor its escaping.
func TestBuiltinFiltersSameWithLimits(t *testing.T) {
	t.Parallel()
	ctx := pongo2.Context{
		"text": "<b>it's \"x\"</b>\n\nwww.example.com & y",
		"list": []string{"<i>", "b", "c&"},
	}
	limited := pongo2.NewSet("limited", pongo2.MustNewLocalFileSystemLoader(""))
	if err := limited.SetLimits(pongo2.Limits{MaxValueBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	for _, chain := range []string{
		`linenumbers`, `linebreaks`, `linebreaksbr`, `urlize`, `urlizetrunc:9`, `escapejs`, `slugify`,
		`make_list`, `make_list|join:"<"`, `json_script:"i"`, `join:"<b>"`, `escapeseq|join:"<"`, `unordered_list`,
	} {
		for _, in := range []string{"text", "text|safe", "list", "list|safeseq"} {
			src := "{{ " + in + "|" + chain + " }}"
			render := func(from func(string) (*pongo2.Template, error)) string {
				tpl, err := from(src)
				if err != nil {
					t.Fatal(err)
				}
				out, err := tpl.Execute(ctx)
				if err != nil {
					return err.Error()
				}
				return out
			}
			if got, want := render(limited.FromString), render(pongo2.FromString); got != want {
				t.Errorf("%s with limit = %q, want %q", src, got, want)
			}
		}
	}
}
