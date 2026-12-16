package pongo2

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestFSLoader(t *testing.T) {
	testFS := fstest.MapFS{
		"templates/base.tpl":  {Data: []byte("base content")},
		"templates/child.tpl": {Data: []byte("child content")},
	}

	loader := NewFSLoader(testFS)

	t.Run("Abs", func(t *testing.T) {
		absPath := loader.Abs("templates/base.tpl", "child.tpl")
		expected := "templates/child.tpl"
		if absPath != expected {
			t.Errorf("Abs = %q, want %q", absPath, expected)
		}
	})

	t.Run("Get existing file", func(t *testing.T) {
		reader, err := loader.Get("templates/base.tpl")
		if err != nil {
			t.Fatalf("Get failed: %v", err)
		}

		content, err := io.ReadAll(reader)
		if err != nil {
			t.Fatalf("ReadAll failed: %v", err)
		}

		if string(content) != "base content" {
			t.Errorf("Get content = %q, want %q", string(content), "base content")
		}
	})

	t.Run("Get non-existent file", func(t *testing.T) {
		_, err := loader.Get("nonexistent.tpl")
		if err == nil {
			t.Error("Get should fail for non-existent file")
		}
	})

	t.Run("os.Root directory access rejects without leaking host path", func(t *testing.T) {
		tmpDir := t.TempDir()
		realTmpDir, err := filepath.EvalSymlinks(tmpDir)
		if err != nil {
			realTmpDir = tmpDir
		}
		if err := os.Mkdir(filepath.Join(tmpDir, "subdir"), 0o700); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		root, err := os.OpenRoot(tmpDir)
		if err != nil {
			t.Fatalf("os.OpenRoot: %v", err)
		}
		defer func() { _ = root.Close() }()

		set := NewSet("fs-dir-leak", NewFSLoader(root.FS()))
		cases := []struct {
			name string
			tpl  string
			ctx  Context
		}{
			{"static dot", `{% include "." if_exists %}`, nil},
			{"static empty", `{% include "" if_exists %}`, nil},
			{"static subdir", `{% include "subdir" if_exists %}`, nil},
			{"lazy dot", `{% include target if_exists %}`, Context{"target": "."}},
			{"lazy subdir", `{% include target if_exists %}`, Context{"target": "subdir"}},
			{"ssi dot", `{% ssi "." %}`, nil},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tpl, err := set.FromString(tc.tpl)
				if err == nil && tc.ctx != nil {
					_, err = tpl.Execute(tc.ctx)
				}
				if err == nil {
					t.Fatalf("expected error for %s, got nil", tc.name)
				}
				msg := err.Error()
				if strings.Contains(msg, tmpDir) || strings.Contains(msg, realTmpDir) {
					t.Errorf("error leaked host root path (%q): %q", tmpDir, msg)
				}
			})
		}
	})
}

func TestMultipleLoaders(t *testing.T) {
	// Create two separate filesystems with different templates
	primaryFS := fstest.MapFS{
		"shared.tpl":  {Data: []byte("primary shared")},
		"primary.tpl": {Data: []byte("primary only")},
	}
	fallbackFS := fstest.MapFS{
		"shared.tpl":   {Data: []byte("fallback shared")},
		"fallback.tpl": {Data: []byte("fallback only")},
	}

	primaryLoader := NewFSLoader(primaryFS)
	fallbackLoader := NewFSLoader(fallbackFS)

	set := NewSet("multi", primaryLoader, fallbackLoader)

	t.Run("primary loader takes precedence", func(t *testing.T) {
		tpl, err := set.FromFile("shared.tpl")
		if err != nil {
			t.Fatalf("FromFile failed: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("Execute failed: %v", err)
		}
		if out != "primary shared" {
			t.Errorf("got %q, want %q", out, "primary shared")
		}
	})

	t.Run("primary only template", func(t *testing.T) {
		tpl, err := set.FromFile("primary.tpl")
		if err != nil {
			t.Fatalf("FromFile failed: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("Execute failed: %v", err)
		}
		if out != "primary only" {
			t.Errorf("got %q, want %q", out, "primary only")
		}
	})

	t.Run("fallback loader used when primary fails", func(t *testing.T) {
		tpl, err := set.FromFile("fallback.tpl")
		if err != nil {
			t.Fatalf("FromFile failed: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil {
			t.Fatalf("Execute failed: %v", err)
		}
		if out != "fallback only" {
			t.Errorf("got %q, want %q", out, "fallback only")
		}
	})

	t.Run("error when template not in any loader", func(t *testing.T) {
		_, err := set.FromFile("nonexistent.tpl")
		if err == nil {
			t.Error("FromFile should fail for template not in any loader")
		}
	})
}

func TestMultipleLoadersWithAddLoader(t *testing.T) {
	primaryFS := fstest.MapFS{
		"base.tpl": {Data: []byte("primary base")},
	}
	addedFS := fstest.MapFS{
		"added.tpl": {Data: []byte("added content")},
	}

	primaryLoader := NewFSLoader(primaryFS)
	set := NewSet("single", primaryLoader)

	// Template should not exist yet
	_, err := set.FromFile("added.tpl")
	if err == nil {
		t.Fatal("FromFile should fail before AddLoader")
	}

	// Add second loader
	addedLoader := NewFSLoader(addedFS)
	set.AddLoader(addedLoader)

	// Now the template should be found
	tpl, err := set.FromFile("added.tpl")
	if err != nil {
		t.Fatalf("FromFile failed after AddLoader: %v", err)
	}
	out, err := tpl.Execute(nil)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if out != "added content" {
		t.Errorf("got %q, want %q", out, "added content")
	}
}

func TestMultipleLoadersWithIncludes(t *testing.T) {
	// Test that includes work correctly across multiple loaders
	primaryFS := fstest.MapFS{
		"main.tpl": {Data: []byte("Main: {% include \"partial.tpl\" %}")},
	}
	fallbackFS := fstest.MapFS{
		"partial.tpl": {Data: []byte("Partial from fallback")},
	}

	primaryLoader := NewFSLoader(primaryFS)
	fallbackLoader := NewFSLoader(fallbackFS)

	set := NewSet("includes", primaryLoader, fallbackLoader)

	tpl, err := set.FromFile("main.tpl")
	if err != nil {
		t.Fatalf("FromFile failed: %v", err)
	}
	out, err := tpl.Execute(nil)
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	expected := "Main: Partial from fallback"
	if out != expected {
		t.Errorf("got %q, want %q", out, expected)
	}
}

func TestLocalFilesystemLoaderCleanAbsAndFSFallback(t *testing.T) {
	t.Run("LocalFilesystemLoader cleans absolute paths for cache deduplication", func(t *testing.T) {
		tmpDir := t.TempDir()
		file := filepath.Join(tmpDir, "a.html")
		if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
			t.Fatal(err)
		}
		loader := MustNewLocalFileSystemLoader(tmpDir)
		set := NewSet("clean-abs", loader)

		t1, err := set.FromCache(file)
		if err != nil {
			t.Fatalf("FromCache clean: %v", err)
		}
		t2, err := set.FromCache(tmpDir + "/./a.html")
		if err != nil {
			t.Fatalf("FromCache dirty: %v", err)
		}
		if t1 != t2 {
			t.Error("expected same cached *Template for clean and /./ absolute path")
		}
	})

	t.Run("LocalFilesystemLoader template extends fallback FSLoader template", func(t *testing.T) {
		tmpDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(tmpDir, "page.html"), []byte(`{% extends "base.html" %}{% block body %}CHILD{% endblock %}`), 0o600); err != nil {
			t.Fatal(err)
		}
		embedFS := fstest.MapFS{
			"base.html": {Data: []byte(`BASE:{% block body %}{% endblock %}`)},
		}
		set := NewSet("mixed-loaders", MustNewLocalFileSystemLoader(tmpDir), NewFSLoader(embedFS))
		tpl, err := set.FromFile("page.html")
		if err != nil {
			t.Fatalf("FromFile failed: %v", err)
		}
		out, err := tpl.Execute(nil)
		if err != nil || out != "BASE:CHILD" {
			t.Errorf("got %q, %v; want %q", out, err, "BASE:CHILD")
		}
	})

	t.Run("FSLoader.Abs strips multiple leading slashes on OS base fallback", func(t *testing.T) {
		loader := NewFSLoader(fstest.MapFS{})
		if got := loader.Abs("/var/templates/page.html", "//base.html"); got != "base.html" {
			t.Errorf("Abs = %q, want %q", got, "base.html")
		}
	})
}

func TestSSILimitsDepthAndArgValidation(t *testing.T) {
	t.Run("plaintext ssi respects MaxOutputBytes during parse", func(t *testing.T) {
		fsys := fstest.MapFS{"big.txt": {Data: []byte(strings.Repeat("A", 1024))}}
		set := NewSet("ssi-limit", NewFSLoader(fsys))
		if err := set.SetLimits(Limits{MaxOutputBytes: 64}); err != nil {
			t.Fatal(err)
		}
		if _, err := set.FromString(`{% ssi "big.txt" %}`); err == nil {
			t.Error("expected error when plaintext ssi file exceeds MaxOutputBytes")
		}
	})

	t.Run("malformed ssi rejects extra args before opening file", func(t *testing.T) {
		set := NewSet("ssi-args", NewFSLoader(fstest.MapFS{}))
		_, err := set.FromString(`{% ssi "missing.txt" bogus %}`)
		if err == nil || !strings.Contains(err.Error(), "Malformed SSI-tag") {
			t.Errorf("got %v, want Malformed SSI-tag error", err)
		}
	})

	t.Run("parsed ssi enforces maxRenderDepth", func(t *testing.T) {
		fsys := fstest.MapFS{
			"main.tpl": {Data: []byte(`{% macro m() %}{% ssi "step.tpl" parsed %}{% endmacro %}{{ m() }}`)},
			"step.tpl": {Data: []byte(`{{ m() }}`)},
		}

		set := NewSet("ssi-depth", NewFSLoader(fsys))
		tpl, err := set.FromFile("main.tpl")
		if err != nil {
			t.Fatalf("FromFile: %v", err)
		}
		if _, err := tpl.Execute(nil); err == nil {
			t.Error("expected maxRenderDepth error for recursive macro/ssi parsed loop")
		}
	})
}
