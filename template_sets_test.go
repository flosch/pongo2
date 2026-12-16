package pongo2

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
)

func TestTemplateSetAddLoader(t *testing.T) {
	loader1 := MustNewLocalFileSystemLoader("")
	set := NewSet("test", loader1)

	loader2 := MustNewLocalFileSystemLoader("")
	set.AddLoader(loader2)

	if len(set.loaders) != 2 {
		t.Errorf("AddLoader: got %d loaders, want 2", len(set.loaders))
	}
}

func TestTemplateSetCleanCache(t *testing.T) {
	tmpDir := t.TempDir()

	tplPath1 := filepath.Join(tmpDir, "file1.tpl")
	tplPath2 := filepath.Join(tmpDir, "file2.tpl")
	if err := os.WriteFile(tplPath1, []byte("template 1"), 0o600); err != nil {
		t.Fatalf("Failed to write temp file: %v", err)
	}
	if err := os.WriteFile(tplPath2, []byte("template 2"), 0o600); err != nil {
		t.Fatalf("Failed to write temp file: %v", err)
	}

	loader := MustNewLocalFileSystemLoader(tmpDir)
	set := NewSet("test-cache", loader)

	if _, err := set.FromCache("file1.tpl"); err != nil {
		t.Fatalf("FromCache file1 failed: %v", err)
	}
	if _, err := set.FromCache("file2.tpl"); err != nil {
		t.Fatalf("FromCache file2 failed: %v", err)
	}

	set.templateCacheMutex.Lock()
	initialCacheSize := len(set.templateCache)
	set.templateCacheMutex.Unlock()

	if initialCacheSize != 2 {
		t.Errorf("Cache should have 2 entries, got %d", initialCacheSize)
	}

	set.CleanCache("file1.tpl")
	set.templateCacheMutex.Lock()
	cacheAfterClean := len(set.templateCache)
	set.templateCacheMutex.Unlock()

	if cacheAfterClean != 1 {
		t.Errorf("Cache should have 1 entry after cleaning file1, got %d", cacheAfterClean)
	}

	set.CleanCache()
	set.templateCacheMutex.Lock()
	if len(set.templateCache) != 0 {
		t.Error("CleanCache() did not clear all cache")
	}
	set.templateCacheMutex.Unlock()
}

func TestTemplateSetFromCache(t *testing.T) {
	tmpDir := t.TempDir()

	tplPath := filepath.Join(tmpDir, "test.tpl")
	if err := os.WriteFile(tplPath, []byte("cached template"), 0o600); err != nil {
		t.Fatalf("Failed to write temp file: %v", err)
	}

	loader := MustNewLocalFileSystemLoader(tmpDir)
	set := NewSet("test-fromcache", loader)

	tpl1, err := set.FromCache("test.tpl")
	if err != nil {
		t.Fatalf("FromCache failed: %v", err)
	}

	tpl2, err := set.FromCache("test.tpl")
	if err != nil {
		t.Fatalf("FromCache second call failed: %v", err)
	}

	if tpl1 != tpl2 {
		t.Error("FromCache should return cached template")
	}

	set.Debug = true
	tpl3, err := set.FromCache("test.tpl")
	if err != nil {
		t.Fatalf("FromCache with debug failed: %v", err)
	}

	if tpl3 == tpl2 {
		t.Error("FromCache with Debug=true should recompile")
	}
}

func TestTemplateSetRenderTemplateString(t *testing.T) {
	set := NewSet("test-render", &DummyLoader{})

	result, err := set.RenderTemplateString("Hello {{ name }}!", Context{"name": "World"})
	if err != nil {
		t.Fatalf("RenderTemplateString failed: %v", err)
	}

	if result != "Hello World!" {
		t.Errorf("RenderTemplateString = %q, want %q", result, "Hello World!")
	}
}

func TestTemplateSetRenderTemplateBytes(t *testing.T) {
	set := NewSet("test-render-bytes", &DummyLoader{})

	result, err := set.RenderTemplateBytes([]byte("Hello {{ name }}!"), Context{"name": "World"})
	if err != nil {
		t.Fatalf("RenderTemplateBytes failed: %v", err)
	}

	if result != "Hello World!" {
		t.Errorf("RenderTemplateBytes = %q, want %q", result, "Hello World!")
	}
}

func TestTemplateSetRenderTemplateFile(t *testing.T) {
	tmpDir := t.TempDir()

	tplPath := filepath.Join(tmpDir, "test.tpl")
	if err := os.WriteFile(tplPath, []byte("Hello {{ name }}!"), 0o600); err != nil {
		t.Fatalf("Failed to write temp file: %v", err)
	}

	loader := MustNewLocalFileSystemLoader(tmpDir)
	set := NewSet("test-render-file", loader)

	result, err := set.RenderTemplateFile("test.tpl", Context{"name": "World"})
	if err != nil {
		t.Fatalf("RenderTemplateFile failed: %v", err)
	}

	if result != "Hello World!" {
		t.Errorf("RenderTemplateFile = %q, want %q", result, "Hello World!")
	}
}

func TestNewSetPanicWithNoLoaders(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Error("NewSet should panic with no loaders")
		}
	}()
	NewSet("test")
}

func TestNewSetPanicWithNilLoader(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Error("NewSet should panic with nil loader")
		}
	}()
	NewSet("test", nil)
}

func TestBanTagAndFilter(t *testing.T) {
	set := NewSet("test-ban", &DummyLoader{})

	t.Run("ban existing tag", func(t *testing.T) {
		err := set.BanTag("for")
		if err != nil {
			t.Fatalf("BanTag failed: %v", err)
		}
	})

	t.Run("ban non-existent tag", func(t *testing.T) {
		err := set.BanTag("nonexistent")
		if err == nil {
			t.Error("BanTag should fail for non-existent tag")
		}
	})

	t.Run("ban already banned tag", func(t *testing.T) {
		err := set.BanTag("for")
		if err == nil {
			t.Error("BanTag should fail for already banned tag")
		}
	})

	t.Run("ban existing filter", func(t *testing.T) {
		err := set.BanFilter("upper")
		if err != nil {
			t.Fatalf("BanFilter failed: %v", err)
		}
	})

	t.Run("ban non-existent filter", func(t *testing.T) {
		err := set.BanFilter("nonexistent")
		if err == nil {
			t.Error("BanFilter should fail for non-existent filter")
		}
	})

	t.Run("ban already banned filter", func(t *testing.T) {
		err := set.BanFilter("upper")
		if err == nil {
			t.Error("BanFilter should fail for already banned filter")
		}
	})
}

func TestOptions(t *testing.T) {
	set := NewSet("test-options", &DummyLoader{})

	if set.Options == nil {
		t.Error("Options should not be nil")
	}

	set.Options.TrimBlocks = true
	set.Options.LStripBlocks = true

	tpl, err := set.FromString("{% if true %}\nyes\n{% endif %}")
	if err != nil {
		t.Fatalf("FromString failed: %v", err)
	}

	tpl.Options.TrimBlocks = true
	tpl.Options.LStripBlocks = true

	result, err := tpl.Execute(Context{})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}

	if strings.HasPrefix(result, "\n") {
		t.Errorf("TrimBlocks should remove leading newline, got %q", result)
	}
}

// TestBanFilterAppliesToFilterTag ensures a banned filter cannot be used
// through the {% filter %} tag either.
func TestBanFilterAppliesToFilterTag(t *testing.T) {
	set := NewSet("ban-filter-tag", &DummyLoader{})
	if err := set.BanFilter("upper"); err != nil {
		t.Fatalf("BanFilter failed: %v", err)
	}
	for _, src := range []string{
		"{% filter upper %}bypassed{% endfilter %}",
		"{% filter lower|upper %}bypassed{% endfilter %}",
	} {
		_, err := set.FromString(src)
		if err == nil || !strings.Contains(err.Error(), "not allowed") {
			t.Errorf("FromString(%q) error = %v, want sandbox restriction error", src, err)
		}
	}
}

// absMarkingLoader serves only names that were resolved through its Abs.
type absMarkingLoader struct{}

// Abs marks name as resolved.
func (absMarkingLoader) Abs(base, name string) string {
	return "resolved/" + name
}

// Get serves names resolved through Abs and rejects all others.
func (absMarkingLoader) Get(path string) (io.Reader, error) {
	if !strings.HasPrefix(path, "resolved/") {
		return nil, fmt.Errorf("loader received %q without Abs", path)
	}
	return strings.NewReader("content"), nil
}

// TestStringTemplateLookupsGoThroughAbs checks that file lookups from a
// template created from a string reach the loader's Get only via its Abs,
// so loaders can rely on Abs to restrict names.
func TestStringTemplateLookupsGoThroughAbs(t *testing.T) {
	for _, src := range []string{
		`{% include "x.html" %}`,
		`{% ssi "x.html" parsed %}`,
		`{% ssi "x.html" %}`,
	} {
		set := NewSet("abs-only", absMarkingLoader{})
		tpl, err := set.FromString(src)
		if err != nil {
			t.Errorf("FromString(%q) error = %v", src, err)
			continue
		}
		out, err := tpl.Execute(nil)
		if err != nil || out != "content" {
			t.Errorf("Execute(%q) = %q, %v; want %q", src, out, err, "content")
		}
	}
}

// methodBanAccount is context data with methods, one of them mutating it.
type methodBanAccount struct {
	Name    string
	Balance int
	Notify  func() string
}

// Withdraw empties the account, a side effect templates must not trigger.
func (a *methodBanAccount) Withdraw() int {
	amount := a.Balance
	a.Balance = 0
	return amount
}

// Greeting returns a harmless greeting.
func (a *methodBanAccount) Greeting() string { return "hi " + a.Name }

// TestBanMethodCallsBlocksMethods ensures a set with BanMethodCalls rejects
// methods of context values, called with or without parentheses, while
// fields, functions in the context and block.Super keep working.
func TestBanMethodCallsBlocksMethods(t *testing.T) {
	set := NewSet("ban-methods", &DummyLoader{})
	if err := set.BanMethodCalls(); err != nil {
		t.Fatalf("BanMethodCalls failed: %v", err)
	}
	account := &methodBanAccount{Name: "ann", Balance: 100, Notify: func() string { return "sent" }}
	ctx := Context{"account": account, "accounts": []*methodBanAccount{account}, "shout": strings.ToUpper}

	for _, src := range []string{
		"{{ account.Withdraw() }}",
		"{{ account.Withdraw }}",
		"{{ accounts.0.Withdraw }}",
		"{{ account.Greeting|upper }}",
		"{% for a in accounts %}{{ a.Withdraw() }}{% endfor %}",
	} {
		tpl, err := set.FromString(src)
		if err != nil {
			t.Fatalf("FromString(%q): %v", src, err)
		}
		// A second render must not get the method from a lookup cache.
		for range 2 {
			_, err = tpl.Execute(ctx)
			if err == nil || !strings.Contains(err.Error(), "not allowed") {
				t.Errorf("Execute(%q) error = %v, want sandbox restriction error", src, err)
			}
		}
	}
	if account.Balance != 100 {
		t.Errorf("a template called Withdraw: balance is %d", account.Balance)
	}

	tpl, err := set.FromString(`{{ account.Name }} {{ account.Notify() }} {{ shout("x") }} {{ account.Missing }}`)
	if err != nil {
		t.Fatalf("FromString: %v", err)
	}
	if out, err := tpl.Execute(ctx); err != nil || out != "ann sent X " {
		t.Errorf("got %q, %v; want %q", out, err, "ann sent X ")
	}

	fsys := fstest.MapFS{
		"base.html":  {Data: []byte(`{% block b %}parent{% endblock %}`)},
		"child.html": {Data: []byte(`{% extends "base.html" %}{% block b %}child+{{ block.Super }}{% endblock %}`)},
	}
	blockSet := NewSet("ban-methods-block", NewFSLoader(fsys))
	if err := blockSet.BanMethodCalls(); err != nil {
		t.Fatalf("BanMethodCalls failed: %v", err)
	}
	child, err := blockSet.FromFile("child.html")
	if err != nil {
		t.Fatalf("FromFile: %v", err)
	}
	if out, err := child.Execute(nil); err != nil || out != "child+parent" {
		t.Errorf("block.Super: got %q, %v; want %q", out, err, "child+parent")
	}
}

// TestBanMethodCallsTiming ensures methods can only be banned before the
// first template, as the ban is read during concurrent renders.
func TestBanMethodCallsTiming(t *testing.T) {
	set := NewSet("ban-methods-late", &DummyLoader{})
	if _, err := set.FromString("x"); err != nil {
		t.Fatalf("FromString: %v", err)
	}
	if err := set.BanMethodCalls(); err == nil {
		t.Error("BanMethodCalls succeeded after the first template")
	}
}

func TestEscapeAliasBanAndReplace(t *testing.T) {
	t.Run("BanFilter escape also bans e alias", func(t *testing.T) {
		set := NewSet("ban-esc", &DummyLoader{})
		if err := set.BanFilter("escape"); err != nil {
			t.Fatalf("BanFilter: %v", err)
		}
		if _, err := set.FromString(`{{ x|e }}`); err == nil {
			t.Error("expected |e to be rejected when escape is banned")
		}
	})

	t.Run("ReplaceFilter escape also replaces e alias", func(t *testing.T) {
		set := NewSet("rep-esc", &DummyLoader{})
		err := set.ReplaceFilter("escape", func(in, _ *Value) (*Value, error) {
			return AsSafeValue("CUSTOM:" + in.String()), nil
		})
		if err != nil {
			t.Fatalf("ReplaceFilter: %v", err)
		}
		tpl, err := set.FromString(`{{ x }}|{{ x|escape }}|{{ x|e }}`)
		if err != nil {
			t.Fatalf("FromString: %v", err)
		}
		out, err := tpl.Execute(Context{"x": "<b>"})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		want := "CUSTOM:<b>|CUSTOM:<b>|CUSTOM:<b>"
		if out != want {
			t.Errorf("got %q, want %q", out, want)
		}
	})

	t.Run("ReplaceFilter e also replaces escape and autoescaping", func(t *testing.T) {
		set := NewSet("rep-e", &DummyLoader{})
		err := set.ReplaceFilter("e", func(in, _ *Value) (*Value, error) {
			return AsSafeValue("CUSTOM:" + in.String()), nil
		})
		if err != nil {
			t.Fatalf("ReplaceFilter(e): %v", err)
		}
		tpl, err := set.FromString(`{{ x }}|{{ x|escape }}|{{ x|e }}`)
		if err != nil {
			t.Fatalf("FromString: %v", err)
		}
		out, err := tpl.Execute(Context{"x": "<b>"})
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		want := "CUSTOM:<b>|CUSTOM:<b>|CUSTOM:<b>"
		if out != want {
			t.Errorf("got %q, want %q", out, want)
		}
	})

	t.Run("ReplaceFilter escape applies to all built-in escaping filters", func(t *testing.T) {
		customRepl := strings.NewReplacer(
			"&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;",
			"`", "&#96;", `\`, "&#92;",
		)
		customEsc := func(in, _ *Value) (*Value, error) {
			return AsSafeValue(customRepl.Replace(in.String())), nil
		}
		const tplSrc = `direct={{ u }}|join_str={{ u|join:"" }}|join_str_sep={{ "a` + "`" + `b"|join:sep }}|join_list={{ list|join:sep }}|escapeseq={{ [u]|escapeseq|first }}|linebreaksbr={{ u|linebreaksbr }}|linebreaks={{ u|linebreaks }}|urlize={{ u|urlize }}|urlizetrunc={{ u|urlizetrunc:50 }}|unordered_list={{ list|unordered_list }}`
		const want = "direct=&#96;&#92;cmd|join_str=&#96;&#92;cmd|join_str_sep=a-&#92;-&#96;-&#92;-b|join_list=&#96;&#92;cmd-&#92;-&#96;&#92;cmd|escapeseq=&#96;&#92;cmd|linebreaksbr=&#96;&#92;cmd|linebreaks=<p>&#96;&#92;cmd</p>|urlize=&#96;&#92;cmd|urlizetrunc=&#96;&#92;cmd|unordered_list=\t<li>&#96;&#92;cmd</li>\n\t<li>&#96;&#92;cmd</li>"
		ctx := Context{"u": "`\\cmd", "sep": "-\\-", "list": []string{"`\\cmd", "`\\cmd"}}

		for _, lim := range []Limits{{}, {MaxValueBytes: 4096}} {
			set := NewSet("rep-esc-all", &DummyLoader{})
			if lim != (Limits{}) {
				if err := set.SetLimits(lim); err != nil {
					t.Fatalf("SetLimits: %v", err)
				}
			}
			if err := set.ReplaceFilter("escape", customEsc); err != nil {
				t.Fatalf("ReplaceFilter: %v", err)
			}
			if err := set.BanFilter("safe"); err != nil {
				t.Fatalf("BanFilter(safe): %v", err)
			}
			if err := set.BanFilter("safeseq"); err != nil {
				t.Fatalf("BanFilter(safeseq): %v", err)
			}
			if err := set.BanTag("autoescape"); err != nil {
				t.Fatalf("BanTag(autoescape): %v", err)
			}
			tpl, err := set.FromString(tplSrc)
			if err != nil {
				t.Fatalf("FromString (limits=%+v): %v", lim, err)
			}
			out, err := tpl.Execute(ctx)
			if err != nil {
				t.Fatalf("Execute (limits=%+v): %v", lim, err)
			}
			if out != want {
				t.Errorf("limits=%+v:\ngot  %q\nwant %q", lim, out, want)
			}
		}
	})

	t.Run("ReplaceFilter after compile updates compiled templates and disables autoescaping flag", func(t *testing.T) {
		set := NewSet("rep-after", &DummyLoader{})
		tpl, err := set.FromString(`{{ "a"|upper }}|{% filter upper %}a{% endfilter %}`)
		if err != nil {
			t.Fatalf("FromString: %v", err)
		}
		if err := set.ReplaceFilter("upper", func(_, _ *Value) (*Value, error) {
			return AsValue("REPLACED"), nil
		}); err != nil {
			t.Fatalf("ReplaceFilter: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if out != "REPLACED|REPLACED" {
			t.Errorf("got %q, want %q", out, "REPLACED|REPLACED")
		}

		set2 := NewSet("rep-ae", &DummyLoader{})
		var sawSafe bool
		if err := set2.ReplaceFilter("linebreaks", func(in, _ *Value) (*Value, error) {
			sawSafe = in.isMarkedSafe()
			return in, nil
		}); err != nil {
			t.Fatalf("ReplaceFilter linebreaks: %v", err)
		}
		tpl2, err := set2.FromString(`{% autoescape off %}{{ x|linebreaks }}{% endautoescape %}`)
		if err != nil {
			t.Fatalf("FromString: %v", err)
		}
		if _, err := tpl2.Execute(Context{"x": "hi"}); err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if sawSafe {
			t.Error("replaced linebreaks filter should not receive artificially safe input")
		}
	})
}

func TestRenderTemplateReturnsErrorInsteadOfPanicking(t *testing.T) {
	set := NewSet("render-err", NewFSLoader(fstest.MapFS{}))
	if _, err := set.RenderTemplateString("{% invalid %}", nil); err == nil {
		t.Error("RenderTemplateString should return parse error")
	}
	if _, err := set.RenderTemplateBytes([]byte("{% invalid %}"), nil); err == nil {
		t.Error("RenderTemplateBytes should return parse error")
	}
	if _, err := set.RenderTemplateFile("missing.tpl", nil); err == nil {
		t.Error("RenderTemplateFile should return load error")
	}
}

func TestTemplateSetAPISafetyAndValidation(t *testing.T) {
	t.Run("ApplyFilter nil value does not panic", func(t *testing.T) {
		val, err := ApplyFilter("upper", nil, nil)
		if err != nil || val.String() != "" {
			t.Errorf("ApplyFilter(nil) = %q, %v; want empty", val.String(), err)
		}
		set := NewSet("af", &DummyLoader{})
		val, err = set.ApplyFilter("upper", nil, nil)
		if err != nil || val.String() != "" {
			t.Errorf("set.ApplyFilter(nil) = %q, %v; want empty", val.String(), err)
		}
	})

	t.Run("Register and Replace reject nil functions", func(t *testing.T) {
		set := NewSet("nil-fn", &DummyLoader{})
		if err := set.RegisterFilter("nilf", nil); err == nil {
			t.Error("RegisterFilter(nil) should fail")
		}
		if err := set.ReplaceFilter("upper", nil); err == nil {
			t.Error("ReplaceFilter(nil) should fail")
		}
		if err := set.RegisterTag("nilt", nil); err == nil {
			t.Error("RegisterTag(nil) should fail")
		}
		if err := set.ReplaceTag("comment", nil); err == nil {
			t.Error("ReplaceTag(nil) should fail")
		}
	})

	t.Run("Options.Update(nil) and nil Context.Update do not panic", func(t *testing.T) {
		opts := newOptions()
		opts.TrimBlocks = true
		opts.Update(nil)
		if !opts.TrimBlocks {
			t.Error("Options.Update(nil) mutated options")
		}
		var nilCtx Context
		nilCtx.Update(Context{"a": 1})
	})

	t.Run("Globals validation and inherited exportedMacros run when context is nil", func(t *testing.T) {
		set := NewSet("globals-nil", &DummyLoader{})
		set.Globals["bad-key"] = 1
		tpl, err := set.FromString("hi")
		if err != nil {
			t.Fatalf("FromString: %v", err)
		}
		if _, err := tpl.Execute(nil); err == nil {
			t.Error("expected identifier validation error for bad Globals key when context is nil")
		}

		fs := fstest.MapFS{
			"base.html":  {Data: []byte(`{% macro foo() export %}ok{% endmacro %}{% block c %}{% endblock %}`)},
			"child.html": {Data: []byte(`{% extends "base.html" %}{% block c %}hi{% endblock %}`)},
		}
		set2 := NewSet("inh-macro", NewFSLoader(fs))
		child, err := set2.FromFile("child.html")
		if err != nil {
			t.Fatalf("FromFile: %v", err)
		}
		if _, err := child.Execute(Context{"foo": 1}); err == nil {
			t.Error("expected macro clash error for inherited exported macro")
		}
	})

	t.Run("FromCache allows re-entrant FromCache without deadlock", func(t *testing.T) {
		fs := fstest.MapFS{
			"main.html": {Data: []byte(`{% myinc "sub.html" %}`)},
			"sub.html":  {Data: []byte(`hello`)},
		}
		set := NewSet("reentrant-cache", NewFSLoader(fs))
		if err := set.RegisterTag("myinc", func(doc *Parser, start *Token, arguments *Parser) (INodeTag, error) {
			nameTok := arguments.MatchType(TokenString)
			sub, err := doc.template.set.FromCache(nameTok.Val)
			if err != nil {
				return nil, err
			}
			return &tagIncludeNode{tpl: sub}, nil
		}); err != nil {
			t.Fatal(err)
		}
		tpl, err := set.FromCache("main.html")
		if err != nil {
			t.Fatalf("FromCache: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil || out != "hello" {
			t.Errorf("got %q, %v; want %q", out, err, "hello")
		}
	})

	t.Run("AddLoader clears stale cache entries", func(t *testing.T) {
		fs1 := fstest.MapFS{"a.html": {Data: []byte("v1")}}
		fs2 := fstest.MapFS{"b.html": {Data: []byte("v2")}}
		set := NewSet("add-loader", NewFSLoader(fs1))
		if _, err := set.FromCache("a.html"); err != nil {
			t.Fatalf("FromCache: %v", err)
		}
		set.AddLoader(NewFSLoader(fs2))
		set.templateCacheMutex.RLock()
		cacheLen := len(set.templateCache)
		set.templateCacheMutex.RUnlock()
		if cacheLen != 0 {
			t.Errorf("cache still holds %d stale entries after AddLoader", cacheLen)
		}
	})
}

func TestTemplateSetConcurrentSafety(t *testing.T) {
	t.Run("BanTag concurrent with FromString", func(t *testing.T) {
		for range 30 {
			set := NewSet("race-ban", &DummyLoader{})
			var wg sync.WaitGroup
			start := make(chan struct{})
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				_ = set.BanTag("if")
			}()
			go func() {
				defer wg.Done()
				<-start
				_, _ = set.FromString("{% if true %}ok{% endif %}")
			}()
			close(start)
			wg.Wait()
		}
	})

	t.Run("ReplaceFilter concurrent with Execute", func(t *testing.T) {
		set := NewSet("race-replace", &DummyLoader{})
		tpl, err := set.FromString(`{{ x|upper }}`)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range 100 {
				_, _ = tpl.Execute(Context{"x": "hello"})
			}
		}()
		go func() {
			defer wg.Done()
			for range 100 {
				_ = set.ReplaceFilter("upper", func(in, _ *Value) (*Value, error) {
					return AsValue(strings.ToUpper(in.String())), nil
				})
			}
		}()
		wg.Wait()
	})
}

type blockingTestLoader struct {
	mu      sync.Mutex
	content string
	started chan struct{}
	proceed chan struct{}
	block   bool
}

func (l *blockingTestLoader) Abs(_, name string) string { return name }

func (l *blockingTestLoader) Get(_ string) (io.Reader, error) {
	l.mu.Lock()
	c := l.content
	blk := l.block
	l.block = false
	l.mu.Unlock()
	if blk {
		close(l.started)
		<-l.proceed
	}
	return strings.NewReader(c), nil
}

// TestFromCacheDoesNotRepopulateAfterInvalidation ensures an in-flight FromCache
// compilation does not store a stale or miskeyed entry after CleanCache or AddLoader.
func TestFromCacheDoesNotRepopulateAfterInvalidation(t *testing.T) {
	t.Parallel()

	t.Run("CleanCache while compiling", func(t *testing.T) {
		t.Parallel()
		loader := &blockingTestLoader{
			content: "v1",
			started: make(chan struct{}),
			proceed: make(chan struct{}),
			block:   true,
		}
		set := NewSet("cache-clean-race", loader)

		var wg sync.WaitGroup
		wg.Go(func() {
			_, _ = set.FromCache("a.html")
		})
		<-loader.started
		loader.mu.Lock()
		loader.content = "v2"
		loader.mu.Unlock()
		set.CleanCache("a.html")
		close(loader.proceed)
		wg.Wait()

		tpl, err := set.FromCache("a.html")
		if err != nil {
			t.Fatalf("FromCache: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if out != "v2" {
			t.Errorf("got %q, want %q after CleanCache", out, "v2")
		}
	})

	t.Run("AddLoader while compiling", func(t *testing.T) {
		t.Parallel()
		loader := &blockingTestLoader{
			content: "v1",
			started: make(chan struct{}),
			proceed: make(chan struct{}),
			block:   true,
		}
		set := NewSet("cache-addloader-race", loader)

		var wg sync.WaitGroup
		wg.Go(func() {
			_, _ = set.FromCache("a.html")
		})
		<-loader.started
		set.AddLoader(NewFSLoader(fstest.MapFS{"b.html": {Data: []byte("v2")}}))
		close(loader.proceed)
		wg.Wait()

		set.templateCacheMutex.RLock()
		n := len(set.templateCache)
		set.templateCacheMutex.RUnlock()
		if n != 0 {
			t.Errorf("cache holds %d stale/miskeyed entries after concurrent AddLoader", n)
		}
	})

	t.Run("SetBaseDir between cacheKey and open does not poison cache key", func(t *testing.T) {
		t.Parallel()
		dirA := t.TempDir()
		dirB := t.TempDir()
		if err := os.WriteFile(filepath.Join(dirA, "page.html"), []byte("DIR_A_CONTENT"), 0o600); err != nil {
			t.Fatalf("write dirA: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dirB, "page.html"), []byte("DIR_B_CONTENT"), 0o600); err != nil {
			t.Fatalf("write dirB: %v", err)
		}
		inner := MustNewLocalFileSystemLoader(dirA)
		switched := false
		loader := &absHookLoader{
			inner: inner,
			onAbs: func() {
				if !switched {
					switched = true
					if err := inner.SetBaseDir(dirB); err != nil {
						t.Errorf("SetBaseDir(dirB): %v", err)
					}
				}
			},
		}
		set := NewSet("cache-basedir-race", loader)
		if _, err := set.FromCache("page.html"); err != nil {
			t.Fatalf("first FromCache: %v", err)
		}
		if err := inner.SetBaseDir(dirA); err != nil {
			t.Fatalf("SetBaseDir(dirA): %v", err)
		}
		tpl, err := set.FromCache("page.html")
		if err != nil {
			t.Fatalf("second FromCache: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("Execute: %v", err)
		}
		if out != "DIR_A_CONTENT" {
			t.Errorf("got %q for dirA/page.html, want %q (cross-directory cache poisoning)", out, "DIR_A_CONTENT")
		}
	})
}

type absHookLoader struct {
	inner TemplateLoader
	onAbs func()
}

func (l *absHookLoader) Abs(base, name string) string {
	p := l.inner.Abs(base, name)
	if l.onAbs != nil {
		l.onAbs()
	}
	return p
}

func (l *absHookLoader) Get(path string) (io.Reader, error) {
	return l.inner.Get(path)
}

type errOnlyLoader struct {
	err error
}

func (l errOnlyLoader) Abs(_, name string) string { return name }
func (l errOnlyLoader) Get(string) (io.Reader, error) {
	return nil, l.err
}

func TestMultiLoaderPreservesNonMissingErrorOnIfExists(t *testing.T) {
	t.Parallel()
	emptyFallback := NewFSLoader(fstest.MapFS{})

	t.Run("static and lazy if_exists preserve permission error across fallback loader", func(t *testing.T) {
		t.Parallel()
		permLoader := errOnlyLoader{err: fs.ErrPermission}
		set := NewSet("multi-perm", permLoader, emptyFallback)

		if _, err := set.FromString(`{% include "secret.tpl" if_exists %}`); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("static include if_exists err = %v, want wrapping fs.ErrPermission", err)
		}
		tpl, err := set.FromString(`{% include target if_exists %}`)
		if err != nil {
			t.Fatalf("FromString lazy: %v", err)
		}
		if _, err := tpl.Execute(Context{"target": "secret.tpl"}); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("lazy include if_exists err = %v, want wrapping fs.ErrPermission", err)
		}
		if _, err := set.FromCache("secret.tpl"); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("FromCache err = %v, want wrapping fs.ErrPermission", err)
		}
	})

	t.Run("os.Root symlink escape error preserved across fallback loader", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		outside := filepath.Join(t.TempDir(), "outside.tpl")
		if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
			t.Fatalf("write outside: %v", err)
		}
		if err := os.Symlink(outside, filepath.Join(tmpDir, "escape.tpl")); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
		root, err := os.OpenRoot(tmpDir)
		if err != nil {
			t.Fatalf("OpenRoot: %v", err)
		}
		defer func() { _ = root.Close() }()

		set := NewSet("multi-root-escape", NewFSLoader(root.FS()), emptyFallback)
		if _, err := set.FromString(`{% include "escape.tpl" if_exists %}`); err == nil {
			t.Error("static include if_exists suppressed os.Root symlink escape error")
		}
		tpl, err := set.FromString(`{% include target if_exists %}`)
		if err != nil {
			t.Fatalf("FromString lazy: %v", err)
		}
		if _, err := tpl.Execute(Context{"target": "escape.tpl"}); err == nil {
			t.Error("lazy include if_exists suppressed os.Root symlink escape error")
		}
	})
}
