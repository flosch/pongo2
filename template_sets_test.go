package pongo2

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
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
