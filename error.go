package pongo2

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

const maxErrorTokenRunes = 100

// The Error type is being used to address an error during lexing, parsing or
// execution. If you want to return an error object (for example in your own
// tag or filter) fill this object with as much information as you have.
// Make sure "Sender" is always given (if you're returning an error within
// a filter, make Sender equals 'filter:yourfilter'; same goes for tags: 'tag:mytag').
// It's okay if you only fill in ErrorMsg if you don't have any other details at hand.
type Error struct {
	Template  *Template
	Filename  string
	Line      int
	Column    int
	Token     *Token
	Sender    string
	OrigError error

	origin *Error // the error without the location information added later
}

// updateFromTokenIfNeeded returns the error with the template and token
// information that hasn't been set yet, which helps to find its location. It
// leaves e unchanged, which may be shared by several renders.
func (e *Error) updateFromTokenIfNeeded(template *Template, t *Token) *Error {
	updated, changed := *e, false
	if e.Template == nil && template != nil {
		if e.Filename == "" || template.name == "" || e.Filename == template.name {
			updated.Template, changed = template, true
		}
	}

	if e.Filename == "" {
		if t != nil && t.Filename != "" {
			updated.Filename, changed = t.Filename, true
		} else if template != nil && template.name != "" {
			updated.Filename, changed = template.name, true
		}
	}

	if e.Token == nil && t != nil {
		if updated.Filename == "" || t.Filename == "" || updated.Filename == t.Filename {
			updated.Token, changed = t, true
			if e.Line <= 0 {
				updated.Line = t.Line
				updated.Column = t.Col
			}
		}
	}

	if !changed {
		return e
	}
	if updated.origin == nil {
		updated.origin = e
	}
	return &updated
}

// Is reports whether target is the error that e was created from by adding
// location information, for use with [errors.Is].
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && e != nil && e.origin != nil && e.origin == t
}

// updateErrorToken is a helper that updates token info on a *Error if the error
// is of that type, otherwise returns the error as-is.
func updateErrorToken(err error, template *Template, t *Token) error {
	if err == nil {
		return nil
	}
	if e, ok := err.(*Error); ok {
		return e.updateFromTokenIfNeeded(template, t)
	}
	return err
}

// Unwrap returns the underlying error for use with errors.Is and errors.As.
func (e *Error) Unwrap() error {
	return e.OrigError
}

// Returns a nice formatted error string.
func (e *Error) Error() string {
	s := "[Error"
	if e.Sender != "" {
		s += " (where: " + e.Sender + ")"
	}
	if e.Filename != "" {
		s += " in " + e.Filename
	}
	if e.Line > 0 {
		s += fmt.Sprintf(" | Line %d Col %d", e.Line, e.Column)
		if e.Token != nil {
			s += fmt.Sprintf(" near '%s'", truncateErrorToken(e.Token.Val))
		}
	}
	s += "] "
	if e.OrigError != nil {
		s += e.OrigError.Error()
	}
	return s
}

// truncateErrorToken limits a token snippet embedded in Error.Error() to
// maxErrorTokenRunes runes without splitting multi-byte UTF-8 sequences.
func truncateErrorToken(val string) string {
	if len(val) <= maxErrorTokenRunes {
		return val
	}
	runes := 0
	for i := range val {
		if runes == maxErrorTokenRunes {
			return val[:i] + "..."
		}
		runes++
	}
	return val
}

// rawLineLoader returns the TemplateLoader that originally loaded e.Filename
// along e.Template's inheritance chain, if recorded.
func (e *Error) rawLineLoader() TemplateLoader {
	if e.Template == nil {
		return nil
	}
	for t := e.Template; t != nil; t = t.parent {
		if t.loader != nil && t.name == e.Filename {
			return t.loader
		}
	}
	for t := e.Template.child; t != nil; t = t.child {
		if t.loader != nil && t.name == e.Filename {
			return t.loader
		}
	}
	return nil
}

// RawLine returns the affected line from the original template, read through the template's loader.
func (e *Error) RawLine() (line string, available bool, outErr error) {
	// Without a template there is no loader to read through, and the file
	// system is never accessed directly so the loader cannot be bypassed.
	if e.Line <= 0 || e.Filename == "<string>" || e.Template == nil || e.Template.set == nil {
		return "", false, nil
	}

	var (
		reader io.Reader
		err    error
	)
	if loader := e.rawLineLoader(); loader != nil {
		reader, err = loader.Get(e.Filename)
		if err != nil {
			return "", false, fmt.Errorf("unable to resolve template: %w", err)
		}
	} else {
		// Filename is already the name the loader resolved (it may belong to another
		// template, e.g. a base template), so it is not resolved relative to Template again.
		_, _, reader, err = e.Template.set.resolveTemplate(nil, e.Filename)
		if err != nil {
			return "", false, err
		}
	}
	if closer, ok := reader.(io.Closer); ok {
		defer func() {
			err := closer.Close()
			if err != nil && outErr == nil {
				outErr = err
			}
		}()
	}

	br := bufio.NewReader(reader)
	for l := 1; ; l++ {
		raw, err := br.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", false, fmt.Errorf("read template line: %w", err)
		}
		if raw == "" && errors.Is(err, io.EOF) {
			return "", false, nil
		}
		if l == e.Line {
			if strings.HasSuffix(raw, "\n") {
				raw = strings.TrimSuffix(raw[:len(raw)-1], "\r")
			}
			return raw, true, nil
		}
		if errors.Is(err, io.EOF) {
			return "", false, nil
		}
	}
}
