package pongo2

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"testing/iotest"
)

type erringReaderLoader struct {
	err error
}

func (l erringReaderLoader) Abs(_, name string) string { return name }

func (l erringReaderLoader) Get(_ string) (io.Reader, error) {
	return iotest.ErrReader(l.err), nil
}

func TestErrorUnwrap(t *testing.T) {
	origErr := errors.New("original error")
	pErr := &Error{
		Sender:    "test",
		OrigError: origErr,
	}

	unwrapped := pErr.Unwrap()
	if unwrapped != origErr {
		t.Errorf("Unwrap() = %v, want %v", unwrapped, origErr)
	}

	if !errors.Is(pErr, origErr) {
		t.Error("errors.Is should return true for the original error")
	}
}

func TestErrorRawLine(t *testing.T) {
	t.Run("line <= 0", func(t *testing.T) {
		e := &Error{Line: 0}
		line, available, err := e.RawLine()
		if available || err != nil || line != "" {
			t.Error("RawLine should return empty for Line <= 0")
		}
	})

	t.Run("filename is <string>", func(t *testing.T) {
		e := &Error{Line: 1, Filename: "<string>"}
		line, available, err := e.RawLine()
		if available || err != nil || line != "" {
			t.Error("RawLine should return empty for <string> filename")
		}
	})

	t.Run("non-existent file", func(t *testing.T) {
		e := &Error{Template: rawLineTemplate(t), Line: 1, Filename: "missing.tpl"}
		_, available, err := e.RawLine()
		if err == nil || available {
			t.Error("RawLine should return an error for a file the loader cannot find")
		}
	})

	t.Run("no template does not read the file system", func(t *testing.T) {
		path := writeRawLineSecret(t)
		e := &Error{Line: 1, Filename: path}
		line, available, err := e.RawLine()
		if available || line != "" || err != nil {
			t.Errorf("RawLine = %q, %v, %v; want no line without a template", line, available, err)
		}
	})

	t.Run("loader is not bypassed", func(t *testing.T) {
		// error.go exists in the working directory but not in the loader's file system.
		e := &Error{Template: rawLineTemplate(t), Line: 1, Filename: "error.go"}
		line, available, _ := e.RawLine()
		if available || line != "" {
			t.Errorf("RawLine = %q, %v; want no line from outside the loader", line, available)
		}
	})

	t.Run("line exceeds file length", func(t *testing.T) {
		e := &Error{Template: rawLineTemplate(t), Line: 100, Filename: "test.tpl"}
		_, available, err := e.RawLine()
		if err != nil {
			t.Fatalf("RawLine returned error: %v", err)
		}
		if available {
			t.Error("RawLine should return available=false when line exceeds file length")
		}
	})

	t.Run("lexer error", func(t *testing.T) {
		src := "line 1\n{{ \"unterminated }}\nline 3"
		set := NewSet("test", NewFSLoader(fstest.MapFS{"bad.tpl": &fstest.MapFile{Data: []byte(src)}}))
		_, err := set.FromFile("bad.tpl")
		var e *Error
		if !errors.As(err, &e) {
			t.Fatalf("expected *Error, got %v", err)
		}
		line, available, rawErr := e.RawLine()
		if rawErr != nil || !available || line != strings.Split(src, "\n")[e.Line-1] {
			t.Errorf("RawLine = %q, %v, %v for line %d", line, available, rawErr, e.Line)
		}
	})

	t.Run("FSLoader subdirectory", func(t *testing.T) {
		memFS := fstest.MapFS{
			"sub/test.tpl":     &fstest.MapFile{Data: []byte("sub line 1\nsub line 2")},
			"sub/sub/test.tpl": &fstest.MapFile{Data: []byte("decoy line 1\ndecoy line 2")},
		}
		tpl, err := NewSet("test", NewFSLoader(memFS)).FromFile("sub/test.tpl")
		if err != nil {
			t.Fatalf("Failed to load template: %v", err)
		}

		e := &Error{Template: tpl, Filename: tpl.name, Line: 2}
		line, available, err := e.RawLine()
		if err != nil || !available || line != "sub line 2" {
			t.Errorf("RawLine = %q, %v, %v; want %q, true, <nil>", line, available, err, "sub line 2")
		}
	})

	t.Run("FSLoader virtual filesystem", func(t *testing.T) {
		// Create an in-memory filesystem with a template
		memFS := fstest.MapFS{
			"test.tpl": &fstest.MapFile{
				Data: []byte("virtual line 1\nvirtual line 2\nvirtual line 3"),
			},
		}

		// Create a template set with FSLoader
		loader := NewFSLoader(memFS)
		set := NewSet("test", loader)

		// Load a template that will trigger an error
		tpl, err := set.FromFile("test.tpl")
		if err != nil {
			t.Fatalf("Failed to load template: %v", err)
		}

		// Create an error with the template reference
		e := &Error{
			Template: tpl,
			Filename: "test.tpl",
			Line:     2,
		}

		line, available, err := e.RawLine()
		if err != nil {
			t.Fatalf("RawLine returned error: %v", err)
		}
		if !available {
			t.Error("RawLine should return available=true for FSLoader")
		}
		if line != "virtual line 2" {
			t.Errorf("RawLine = %q, want %q", line, "virtual line 2")
		}
	})
}

func TestErrorRawLineCrossTemplateAndMultiLoader(t *testing.T) {
	t.Run("cross-template cycle error does not read wrong file line", func(t *testing.T) {
		memFS := fstest.MapFS{
			"a.html": {Data: []byte("{% include \"b.html\" %}\na-line2\na-line3\na-line4\nA_LINE5_WRONG_FILE_SECRET\n")},
			"b.html": {Data: []byte("b-line1\nb-line2\nb-line3\nb-line4\n{% import \"a.html\" foo %}\n")},
		}
		_, err := NewSet("rawline-cycle", NewFSLoader(memFS)).FromFile("a.html")
		if err == nil {
			t.Fatal("expected cycle error, got nil")
		}
		var pErr *Error
		if !errors.As(err, &pErr) {
			t.Fatalf("expected *Error, got %T: %v", err, err)
		}
		line, avail, rawErr := pErr.RawLine()
		if strings.Contains(line, "A_LINE5_WRONG_FILE_SECRET") {
			t.Errorf("RawLine() read wrong file a.html: (%q, %v, %v)", line, avail, rawErr)
		}
		if avail && line != `{% import "a.html" foo %}` {
			t.Errorf("RawLine() = (%q, %v, %v), want unavailable or caller line from b.html", line, avail, rawErr)
		}
	})

	t.Run("multi-loader RawLine reads from originating loader not CWD", func(t *testing.T) {
		cwdDir := t.TempDir()
		otherDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cwdDir, "base.html"), []byte("CWD_WRONG_FILE_LINE_1\n"), 0o600); err != nil {
			t.Fatalf("write cwd base.html: %v", err)
		}
		pagePath := filepath.Join(otherDir, "page.html")
		if err := os.WriteFile(pagePath, []byte(`{% extends "base.html" %}`), 0o600); err != nil {
			t.Fatalf("write page.html: %v", err)
		}
		embedFS := fstest.MapFS{
			"base.html": {Data: []byte("{% unknown_tag_in_embedfs %}\n")},
		}
		t.Chdir(cwdDir)
		localLoader, err := NewLocalFileSystemLoader("")
		if err != nil {
			t.Fatalf("NewLocalFileSystemLoader: %v", err)
		}
		set := NewSet("rawline-multi", localLoader, NewFSLoader(embedFS))
		_, err = set.FromFile(pagePath)
		if err == nil {
			t.Fatal("expected parse error from embedFS base.html")
		}
		var pErr *Error
		if !errors.As(err, &pErr) {
			t.Fatalf("expected *Error, got %T: %v", err, err)
		}
		line, avail, rawErr := pErr.RawLine()
		if rawErr != nil || !avail || line != "{% unknown_tag_in_embedfs %}" {
			t.Errorf("RawLine() = (%q, %v, %v), want ({%% unknown_tag_in_embedfs %%}, true, nil)", line, avail, rawErr)
		}
	})
}

// rawLineTemplate returns a template loaded through an in-memory FSLoader.
func rawLineTemplate(t *testing.T) *Template {
	t.Helper()
	set := NewSet("test", NewFSLoader(fstest.MapFS{"test.tpl": &fstest.MapFile{Data: []byte("line 1\nline 2")}}))
	tpl, err := set.FromFile("test.tpl")
	if err != nil {
		t.Fatalf("Failed to load template: %v", err)
	}
	return tpl
}

// writeRawLineSecret writes a file outside any loader and returns its path.
func writeRawLineSecret(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(path, []byte("secret line"), 0o600); err != nil {
		t.Fatalf("Failed to write file: %v", err)
	}
	return path
}

func TestErrorEdgeCases(t *testing.T) {
	t.Run("filter error populates Filename for Error() and RawLine()", func(t *testing.T) {
		fs := fstest.MapFS{"page.tpl": {Data: []byte(`{{ "bad"|date:"2006" }}`)}}
		set := NewSet("err-fn", NewFSLoader(fs))
		tpl, err := set.FromFile("page.tpl")
		if err != nil {
			t.Fatalf("FromFile: %v", err)
		}
		_, err = tpl.Execute(nil)
		var pErr *Error
		if !errors.As(err, &pErr) {
			t.Fatalf("expected *Error, got %T", err)
		}
		if pErr.Filename != "page.tpl" {
			t.Errorf("Filename = %q, want %q", pErr.Filename, "page.tpl")
		}
		if !strings.Contains(pErr.Error(), "in page.tpl") {
			t.Errorf("Error() = %q, want filename included", pErr.Error())
		}
		line, ok, rawErr := pErr.RawLine()
		if rawErr != nil || !ok || line != `{{ "bad"|date:"2006" }}` {
			t.Errorf("RawLine() = (%q, %v, %v), want line 1", line, ok, rawErr)
		}
	})

	t.Run("Error.Error with nil OrigError and updateFromTokenIfNeeded with nil token do not panic", func(t *testing.T) {
		e := &Error{Sender: "tag:custom", Line: 1}
		if got := e.Error(); !strings.Contains(got, "tag:custom") {
			t.Errorf("Error() = %q", got)
		}
		_ = e.updateFromTokenIfNeeded(nil, nil)
	})

	t.Run("RawLine supports lines exceeding 64 KiB", func(t *testing.T) {
		longLine := strings.Repeat("a", 70*1024)
		fs := fstest.MapFS{"long.tpl": {Data: []byte("first\r\n" + longLine + "\r\nthird")}}
		set := NewSet("err-long", NewFSLoader(fs))
		tpl, err := set.FromFile("long.tpl")
		if err != nil {
			t.Fatalf("FromFile: %v", err)
		}
		e := &Error{Template: tpl, Filename: "long.tpl", Line: 2}
		line, ok, rawErr := e.RawLine()
		if rawErr != nil || !ok || line != longLine {
			t.Errorf("RawLine() = (len=%d, %v, %v), want (len=%d, true, nil)", len(line), ok, rawErr, len(longLine))
		}
	})

	t.Run("RawLine reports reader error", func(t *testing.T) {
		readBoom := errors.New("disk read failed")
		loader := erringReaderLoader{err: readBoom}
		set := NewSet("err-read", loader)
		tpl, err := set.FromString("ok")
		if err != nil {
			t.Fatalf("FromString: %v", err)
		}
		e := &Error{Template: tpl, Filename: "broken.tpl", Line: 1}
		_, ok, rawErr := e.RawLine()
		if ok || !errors.Is(rawErr, readBoom) {
			t.Errorf("RawLine() = (_, %v, %v), want (false, wrapping %v)", ok, rawErr, readBoom)
		}
	})

	t.Run("Error.Error truncates huge token values rune-safely", func(t *testing.T) {
		longVal := strings.Repeat("ä", 200)
		e := &Error{
			Sender:    "parser",
			Line:      1,
			Column:    1,
			Token:     &Token{Val: longVal},
			OrigError: errors.New("boom"),
		}
		got := e.Error()
		if strings.Contains(got, longVal) {
			t.Error("Error() should truncate huge token values")
		}
		if !strings.Contains(got, "...") {
			t.Errorf("Error() = %q, want ellipsis for truncated token", got)
		}
	})
}

// TestErrorUnwrapPreservedInVariableAndFilterTag ensures variable evaluation
// and {% filter %} preserve underlying errors for errors.Is/errors.As and do
// not double-wrap an existing *Error.
func TestErrorUnwrapPreservedInVariableAndFilterTag(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("boom sentinel")

	t.Run("Go function error in variable expression", func(t *testing.T) {
		t.Parallel()
		tpl, err := FromString(`{{ fail() }}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		_, err = tpl.Execute(Context{
			"fail": func() (string, error) { return "", sentinel },
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("errors.Is(%v, sentinel) = false, want true", err)
		}
		if strings.Count(err.Error(), "[Error") != 1 {
			t.Errorf("Error() double-wrapped: %q", err.Error())
		}
	})

	t.Run("nested macro error is not double-wrapped", func(t *testing.T) {
		t.Parallel()
		tpl, err := FromString(`{% macro m() %}{{ fail() }}{% endmacro %}{{ m() }}`)
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		_, err = tpl.Execute(Context{
			"fail": func() (string, error) { return "", sentinel },
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("errors.Is(%v, sentinel) = false, want true", err)
		}
		if strings.Count(err.Error(), "[Error") != 1 {
			t.Errorf("Error() double-wrapped: %q", err.Error())
		}
	})

	t.Run("filter tag preserves sentinel and avoids double-wrapping", func(t *testing.T) {
		t.Parallel()
		set := NewSet("filter-tag-err", &DummyLoader{})
		if err := set.RegisterFilter("failraw", func(in, param *Value) (*Value, error) {
			return nil, sentinel
		}); err != nil {
			t.Fatalf("RegisterFilter: %v", err)
		}
		if err := set.RegisterFilter("failpongo", func(in, param *Value) (*Value, error) {
			return nil, &Error{Sender: "filter:failpongo", OrigError: sentinel}
		}); err != nil {
			t.Fatalf("RegisterFilter: %v", err)
		}

		for _, src := range []string{
			`{% filter failraw %}hi{% endfilter %}`,
			`{% filter failpongo %}hi{% endfilter %}`,
		} {
			tpl, err := set.FromString(src)
			if err != nil {
				t.Fatalf("parse %q: %v", src, err)
			}
			_, err = tpl.Execute(nil)
			if !errors.Is(err, sentinel) {
				t.Errorf("%q: errors.Is(%v, sentinel) = false, want true", src, err)
			}
			if strings.Count(err.Error(), "[Error") != 1 {
				t.Errorf("%q: Error() double-wrapped: %q", src, err.Error())
			}
		}

		tplBuiltin, err := set.FromString(`{% filter date:"2006" %}not-a-date{% endfilter %}`)
		if err != nil {
			t.Fatalf("parse builtin: %v", err)
		}
		_, err = tplBuiltin.Execute(nil)
		if err == nil {
			t.Fatal("expected error from invalid date filter")
		}
		if strings.Count(err.Error(), "[Error") != 1 {
			t.Errorf("builtin filter tag Error() double-wrapped: %q", err.Error())
		}
	})
}

// TestSharedErrorIsNotChanged verifies that an *Error a filter returns again
// and again gets the location of each failure without being changed itself.
func TestSharedErrorIsNotChanged(t *testing.T) {
	shared := &Error{Sender: "filter:shared", OrigError: errors.New("no luck")}
	want := *shared
	set := NewSet("shared-error", MustNewLocalFileSystemLoader(""))
	if err := set.RegisterFilter("shared", func(*Value, *Value) (*Value, error) { return nil, shared }); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for line := 1; line <= 8; line++ {
		wg.Go(func() {
			tpl, err := set.FromString(strings.Repeat("\n", line-1) + "{{ 1|shared }}")
			if err != nil {
				t.Error(err)
				return
			}
			_, err = tpl.Execute(nil)
			var e *Error
			if !errors.As(err, &e) || e.Line != line {
				t.Errorf("error = %v, want line %d", err, line)
			}
			if !errors.Is(err, shared) || errors.Is(err, &Error{}) {
				t.Errorf("errors.Is doesn't identify %v", err)
			}
		})
	}
	wg.Wait()
	if *shared != want {
		t.Errorf("shared error was changed to %+v", shared)
	}
}
