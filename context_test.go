package pongo2

import (
	"strings"
	"testing"
)

func TestSetAutoescape(t *testing.T) {
	original := DefaultSet.getAutoescape()

	SetAutoescape(false)
	if DefaultSet.getAutoescape() != false {
		t.Error("SetAutoescape(false) did not set autoescape to false")
	}

	SetAutoescape(true)
	if DefaultSet.getAutoescape() != true {
		t.Error("SetAutoescape(true) did not set autoescape to true")
	}

	SetAutoescape(original)
}

func TestExecutionContextLogf(t *testing.T) {
	set := NewSet("test-logf", &DummyLoader{})
	set.Debug = true

	tpl, err := set.FromString("test")
	if err != nil {
		t.Fatalf("Failed to create template: %v", err)
	}

	ctx := newExecutionContext(tpl, Context{})
	ctx.Logf("test message %s", "arg")
}

func TestIsValidIdentifier(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected bool
	}{
		{"empty string", "", false},
		{"valid identifier", "foo", true},
		{"valid with underscore", "foo_bar", true},
		{"valid with numbers", "foo123", true},
		{"valid single char", "x", true},
		{"invalid with hyphen", "foo-bar", false},
		{"invalid with dot", "foo.bar", false},
		{"invalid with space", "foo bar", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := isValidIdentifier(tt.input)
			if result != tt.expected {
				t.Errorf("isValidIdentifier(%q) = %v, want %v", tt.input, result, tt.expected)
			}
		})
	}
}

func TestCheckForValidIdentifiersWithEmptyKey(t *testing.T) {
	ctx := Context{
		"":    "some value",
		"foo": "bar",
	}

	err := ctx.checkForValidIdentifiers()
	if err == nil {
		t.Error("expected error for empty key, got nil")
	}
}

// TestCheckForValidIdentifiersHidesValue ensures the error for an invalid key
// does not echo the key's value, which may be a secret.
func TestCheckForValidIdentifiersHidesValue(t *testing.T) {
	err := Context{"bad-key": "s3cr3t-token"}.checkForValidIdentifiers()
	if err == nil {
		t.Fatal("expected error for invalid key, got nil")
	}
	if strings.Contains(err.Error(), "s3cr3t-token") {
		t.Errorf("error leaks the context value: %v", err)
	}
	if !strings.Contains(err.Error(), "bad-key") {
		t.Errorf("error does not name the key: %v", err)
	}
}
