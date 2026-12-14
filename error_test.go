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
