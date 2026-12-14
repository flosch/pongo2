package pongo2

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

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

	t.Run("RawLine reports scanner error on lines exceeding scanner limit", func(t *testing.T) {
		longLine := strings.Repeat("a", 70*1024)
		fs := fstest.MapFS{"long.tpl": {Data: []byte(longLine)}}
		set := NewSet("err-long", NewFSLoader(fs))
		tpl, err := set.FromFile("long.tpl")
		if err != nil {
			t.Fatalf("FromFile: %v", err)
		}
		e := &Error{Template: tpl, Filename: "long.tpl", Line: 1}
		_, _, rawErr := e.RawLine()
		if rawErr == nil {
			t.Error("expected scanner error for 70 KiB line, got nil")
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
